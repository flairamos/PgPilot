// Package export SQL 文件导出与导入（流式，不整载内存）。
//
// 导出：以 INSERT 语句（含列名）流式写出，支持可选 CREATE TABLE 前置、
// 批量多值 INSERT（默认每 100 行一条）；采用服务器端游标分块读取，
// 内存占用与表大小无关。UTF-8 编码。
// 导入：流式读取文件、逐语句执行，支持单事务/逐语句两种模式。
package export

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/pgpilot/pgpilot/internal/driver"
	"github.com/pgpilot/pgpilot/internal/sqlsplit"
)

// ExportMode 导出内容模式。
type ExportMode string

const (
	// ExportModeBoth 同时导出结构和数据（默认）。
	ExportModeBoth ExportMode = "both"
	// ExportModeSchema 仅导出结构。
	ExportModeSchema ExportMode = "schema"
	// ExportModeData 仅导出数据。
	ExportModeData ExportMode = "data"
)

// Options 导出选项。
type Options struct {
	// IncludeCreateTable 是否前置 CREATE TABLE 语句（仅 both 模式有效）。
	IncludeCreateTable bool `json:"includeCreateTable"`
	// BatchRows 每条 INSERT 包含的行数（0 = 默认 100）。
	BatchRows int `json:"batchRows"`
	// Mode 导出内容；空值按 both 处理，兼容旧调用。
	Mode ExportMode `json:"mode"`
}

func (o Options) normalizedMode() (ExportMode, error) {
	switch o.Mode {
	case "", ExportModeBoth:
		return ExportModeBoth, nil
	case ExportModeSchema, ExportModeData:
		return o.Mode, nil
	default:
		return "", &driver.ErrorInfo{Message: "未知的导出模式: " + string(o.Mode), Kind: "other"}
	}
}

// Progress 导出/导入进度回调。total < 0 表示未知总量。
type Progress func(phase string, current, total int64, done bool, err error)

// quoteSQLValue 将文本值转为 SQL 字面量。统一加引号（PG 对字符串字面量
// 向数值/布尔/JSONB/时间/bytea 十六进制等类型均可隐式转换）。
func quoteSQLValue(v *string) string {
	if v == nil {
		return "NULL"
	}
	return "'" + strings.ReplaceAll(*v, "'", "''") + "'"
}

func quoteIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

// ExportTable 导出整表为 SQL 文件。
func ExportTable(ctx context.Context, conn driver.Connection, schema, table, outPath string, opt Options, progress Progress) error {
	mode, err := opt.normalizedMode()
	if err != nil {
		return err
	}
	if mode == ExportModeSchema {
		return exportTableSchema(ctx, conn, schema, table, outPath)
	}
	tbl := quoteIdent(schema) + "." + quoteIdent(table)
	var after func(*bufio.Writer) error
	if mode == ExportModeData {
		after = func(w *bufio.Writer) error {
			return writeOwnedSequenceStates(ctx, conn, schema, table, w)
		}
	}
	return exportQueryWithAfter(ctx, conn, "SELECT * FROM "+tbl, tbl, outPath, opt, progress, after)
}

// exportTableSchema 仅写出单表 DDL，不读取表数据。
func exportTableSchema(ctx context.Context, conn driver.Connection, schema, table, outPath string) error {
	if conn.Meta() == nil {
		return &driver.ErrorInfo{Message: "当前连接不支持结构导出", Kind: "other"}
	}
	ddl, err := conn.Meta().DDL(ctx, schema, table)
	if err != nil {
		return err
	}
	if strings.TrimSpace(ddl) == "" {
		return &driver.ErrorInfo{Message: "表结构为空", Kind: "other"}
	}
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()
	w := bufio.NewWriterSize(f, 256*1024)
	if !strings.HasSuffix(ddl, "\n") {
		ddl += "\n"
	}
	if _, err := w.WriteString(ddl); err != nil {
		return err
	}
	return w.Flush()
}

// writeOwnedSequenceStates 为单表数据导出补充所属序列当前值。
func writeOwnedSequenceStates(ctx context.Context, conn driver.Connection, schema, table string, w *bufio.Writer) error {
	res, err := conn.Query(ctx, `
		SELECT n.nspname, s.relname
		FROM pg_class s
		JOIN pg_namespace n ON n.oid = s.relnamespace
		JOIN pg_depend d ON d.objid = s.oid
		                 AND d.classid = 'pg_class'::regclass
		                 AND d.refclassid = 'pg_class'::regclass
		                 AND d.deptype IN ('a','i')
		JOIN pg_class t ON t.oid = d.refobjid
		JOIN pg_namespace tn ON tn.oid = t.relnamespace
		WHERE s.relkind = 'S' AND tn.nspname = $1 AND t.relname = $2
		ORDER BY n.nspname, s.relname`, []any{schema, table}, 1000)
	if err != nil {
		return err
	}
	for _, row := range res.Rows {
		if len(row) < 2 || row[0] == nil || row[1] == nil {
			continue
		}
		q := quoteIdent(*row[0]) + "." + quoteIdent(*row[1])
		state, err := conn.Query(ctx, "SELECT last_value::text, is_called::text FROM "+q, nil, 1)
		if err != nil || len(state.Rows) == 0 || len(state.Rows[0]) < 2 || state.Rows[0][0] == nil {
			continue
		}
		last := *state.Rows[0][0]
		called := ""
		if state.Rows[0][1] != nil {
			called = *state.Rows[0][1]
		}
		if called == "" {
			called = "false"
		}
		fmt.Fprintf(w, "SELECT pg_catalog.setval(%s, %s, %s);\n", quoteLit(q), last, called)
	}
	return nil
}

// ExportQuery 将查询结果导出为 SQL 文件（targetTable 为 INSERT 的目标表名，
// 形如 "schema"."table"，由调用方保证已引用）。
func ExportQuery(ctx context.Context, conn driver.Connection, sql, targetTable, outPath string, opt Options, progress Progress) error {
	return exportQuery(ctx, conn, sql, targetTable, outPath, opt, progress)
}

const exportFetchRows = 10000 // 每次游标 FETCH 的行数

func exportQuery(ctx context.Context, conn driver.Connection, sql, targetTable, outPath string, opt Options, progress Progress) error {
	return exportQueryWithAfter(ctx, conn, sql, targetTable, outPath, opt, progress, nil)
}

func exportQueryWithAfter(ctx context.Context, conn driver.Connection, sql, targetTable, outPath string, opt Options, progress Progress, after func(*bufio.Writer) error) error {
	mode, err := opt.normalizedMode()
	if err != nil {
		return err
	}
	if mode == ExportModeSchema {
		return &driver.ErrorInfo{Message: "查询导出不支持仅结构模式", Kind: "other"}
	}
	if opt.BatchRows <= 0 {
		opt.BatchRows = 100
	}
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()
	w := bufio.NewWriterSize(f, 256*1024)

	if mode == ExportModeBoth && opt.IncludeCreateTable {
		if err := writeCreateTable(ctx, conn, sql, targetTable, w); err != nil {
			return err
		}
	}
	if mode == ExportModeBoth {
		if _, err := w.WriteString("BEGIN;\n"); err != nil {
			return err
		}
	}

	// 专用会话 + 事务 + 游标：流式读取，内存与表大小无关。
	sess, err := conn.Session(ctx)
	if err != nil {
		return err
	}
	defer sess.Close()

	if err := sess.SetAutoCommit(false); err != nil {
		return err
	}
	sql = strings.TrimSuffix(strings.TrimSpace(sql), ";")
	if len(sqlsplit.SplitStatements(sql)) != 1 {
		_ = sess.Rollback(ctx)
		return &driver.ErrorInfo{Message: "导出仅支持单条查询语句", Kind: "other"}
	}
	if _, err := sess.Exec(ctx, "DECLARE pgpilot_export CURSOR FOR "+sql, 1, nil); err != nil {
		_ = sess.Rollback(ctx)
		return err
	}

	total := int64(0)
	for {
		res, err := sess.Exec(ctx,
			fmt.Sprintf("FETCH %d FROM pgpilot_export", exportFetchRows), exportFetchRows, nil)
		if err != nil {
			_ = sess.Rollback(ctx)
			return err
		}
		var stmt *driver.StatementResult
		if len(res.Statements) > 0 {
			stmt = &res.Statements[0]
		}
		if stmt == nil || len(stmt.Rows) == 0 {
			break
		}
		writeInserts(w, targetTable, stmt.Columns, stmt.Rows, opt.BatchRows)
		total += int64(len(stmt.Rows))
		if progress != nil {
			progress("export", total, -1, false, nil)
		}
		if len(stmt.Rows) < exportFetchRows {
			break
		}
		if ctx.Err() != nil {
			_ = sess.Rollback(ctx)
			return ctx.Err()
		}
	}

	if _, err := sess.Exec(ctx, "CLOSE pgpilot_export", 1, nil); err != nil {
		_ = sess.Rollback(ctx)
		return err
	}
	if err := sess.Commit(ctx); err != nil {
		return err
	}
	if mode == ExportModeBoth {
		if _, err := w.WriteString("COMMIT;\n"); err != nil {
			return err
		}
	}
	if after != nil {
		if err := after(w); err != nil {
			return err
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if progress != nil {
		progress("export", total, total, true, nil)
	}
	return nil
}

// writeInserts 按批次写出 INSERT 语句。
func writeInserts(w *bufio.Writer, table string, cols []driver.ColumnDesc, rows [][]*string, batch int) {
	colNames := make([]string, len(cols))
	for i, c := range cols {
		colNames[i] = quoteIdent(c.Name)
	}
	prefix := "INSERT INTO " + table + " (" + strings.Join(colNames, ", ") + ") VALUES\n"

	for start := 0; start < len(rows); start += batch {
		end := start + batch
		if end > len(rows) {
			end = len(rows)
		}
		_, _ = w.WriteString(prefix)
		for i := start; i < end; i++ {
			_, _ = w.WriteString("  (")
			for j, v := range rows[i] {
				if j > 0 {
					_, _ = w.WriteString(", ")
				}
				_, _ = w.WriteString(quoteSQLValue(v))
			}
			_, _ = w.WriteString(")")
			if i < end-1 {
				_, _ = w.WriteString(",")
			}
			_, _ = w.WriteString("\n")
		}
		_, _ = w.WriteString(";\n")
	}
}

// writeCreateTable 优先复用表 DDL；查询导出则按结果列推导。
func writeCreateTable(ctx context.Context, conn driver.Connection, sql, targetTable string, w *bufio.Writer) error {
	if meta := conn.Meta(); meta != nil {
		if sch, tbl, ok := parseSimpleSelectStar(sql); ok {
			if d, err := meta.DDL(ctx, sch, tbl); err == nil && d != "" {
				_, err := fmt.Fprintf(w, "%s\n\n", d)
				return err
			}
		}
	}
	res, err := conn.Query(ctx, "SELECT * FROM ("+strings.TrimSuffix(strings.TrimSpace(sql), ";")+") AS _exp LIMIT 1", nil, 1)
	if err != nil {
		return err
	}
	var defs []string
	for _, c := range res.Columns {
		defs = append(defs, "    "+quoteIdent(c.Name)+" "+c.DataType)
	}
	_, err = fmt.Fprintf(w, "CREATE TABLE %s (\n%s\n);\n\n", targetTable, strings.Join(defs, ",\n"))
	return err
}

// parseSimpleSelectStar 识别 `SELECT * FROM [schema.]table` 形式。
func parseSimpleSelectStar(sql string) (schema, table string, ok bool) {
	stmts := sqlsplit.SplitStatements(sql)
	if len(stmts) != 1 {
		return "", "", false
	}
	text := strings.TrimSpace(stmts[0].Text)
	up := strings.ToUpper(text)
	if !strings.HasPrefix(up, "SELECT") {
		return "", "", false
	}
	rest := strings.TrimSpace(text[len("SELECT"):])
	if !strings.HasPrefix(rest, "*") {
		return "", "", false
	}
	fromIdx := strings.LastIndex(up, " FROM ")
	if fromIdx < 0 {
		return "", "", false
	}
	target := strings.TrimSpace(text[fromIdx+len(" FROM "):])
	target = strings.TrimSuffix(target, ";")
	target = strings.TrimSuffix(target, " ")
	if target == "" || strings.ContainsAny(target, " \t\n(") {
		return "", "", false
	}
	parts := strings.Split(target, ".")
	switch len(parts) {
	case 1:
		return "public", strings.Trim(parts[0], `"`), true
	case 2:
		return strings.Trim(parts[0], `"`), strings.Trim(parts[1], `"`), true
	}
	return "", "", false
}

// ---------------------------------------------------------------------------
// 导入

// ImportMode 导入执行模式。
type ImportMode string

const (
	// ModeSingleTransaction 单事务：失败整体回滚。
	ModeSingleTransaction ImportMode = "single"
	// ModePerStatement 逐语句：失败继续，记录错误。
	ModePerStatement ImportMode = "per"
)

// ImportReport 导入结果报告。
type ImportReport struct {
	Total         int64  `json:"total"`
	Success       int64  `json:"success"`
	Failed        int64  `json:"failed"`
	DurationMs    int64  `json:"durationMs"`
	HasError      bool   `json:"hasError"`
	ErrStmtIdx    int64  `json:"errStmtIdx"` // 首个错误语句序号（1 基）
	ErrLine       int64  `json:"errLine"`    // 文件内行号（1 基）
	ErrMsg        string `json:"errMsg,omitempty"`
	ErrKind       string `json:"errKind,omitempty"`
	ErrSQLSnippet string `json:"errSqlSnippet,omitempty"`
}

// ImportFile 执行 SQL 文件导入。
//
// stream 为文件读取器；逐块读取、增量切分语句、流式执行，
// 不将整个文件载入内存。
func ImportFile(ctx context.Context, conn driver.Connection, r io.Reader, mode ImportMode, progress Progress) (*ImportReport, error) {
	sess, err := conn.Session(ctx)
	if err != nil {
		return nil, err
	}
	defer sess.Close()

	report := &ImportReport{}
	start := time.Now()

	if mode == ModeSingleTransaction {
		if err := sess.SetAutoCommit(false); err != nil {
			return nil, err
		}
		if _, err := sess.Exec(ctx, "BEGIN", 1, nil); err != nil {
			return nil, err
		}
	}

	var buf []byte
	chunk := make([]byte, 256*1024)
	eof := false
	stmtLine := int64(1) // 下一条语句的起始行号（文件内）

	execStatement := func(text string, line int64) bool {
		report.Total++
		stmts := sqlsplit.SplitStatements(text)
		if len(stmts) == 0 {
			return true // 仅注释
		}
		res, err := sess.Exec(ctx, text, 1, nil)
		if err == nil {
			for i := range res.Statements {
				if res.Statements[i].Error != nil {
					err = res.Statements[i].Error
					break
				}
			}
		}
		if err != nil {
			report.Failed++
			if !report.HasError {
				report.HasError = true
				report.ErrStmtIdx = report.Total
				report.ErrLine = line
				report.ErrMsg = err.Error()
				report.ErrKind = errorKind(err)
				snippet := text
				if len(snippet) > 200 {
					snippet = snippet[:200] + "..."
				}
				report.ErrSQLSnippet = snippet
			}
			return false
		}
		report.Success++
		if progress != nil && report.Total%200 == 0 {
			progress("import", report.Total, -1, false, nil)
		}
		return true
	}

	for !eof {
		n, rerr := r.Read(chunk)
		if n > 0 {
			buf = append(buf, chunk[:n]...)
		}
		if rerr == io.EOF {
			eof = true
		} else if rerr != nil {
			return report, rerr
		}

		// 增量切分：执行完整的语句，保留尾部未完成片段。
		stmts := sqlsplit.SplitStatements(string(buf))
		if len(stmts) == 0 {
			if eof {
				break
			}
			buf = nil
			continue
		}
		consumed := 0
		bufStr := string(buf)
		for i, st := range stmts {
			isLast := i == len(stmts)-1
			if !eof && isLast && !st.Semicoloned {
				break // 未完成，等待更多数据
			}
			line := stmtLine + int64(strings.Count(bufStr[:st.Start], "\n"))
			if !execStatement(st.Text, line) && mode == ModeSingleTransaction {
				// 单事务模式：首个错误即回滚退出。
				_ = sess.Rollback(ctx)
				report.DurationMs = time.Since(start).Milliseconds()
				return report, nil
			}
			consumed = st.End + 1 // 越过分号
		}
		if consumed > 0 {
			// 语句行号推进到已消费区域的行数之后。
			stmtLine += int64(strings.Count(bufStr[:consumed], "\n"))
			if consumed >= len(buf) {
				buf = nil
			} else {
				buf = append([]byte(nil), buf[consumed:]...)
			}
		} else if eof {
			break
		}
		if ctx.Err() != nil {
			if mode == ModeSingleTransaction {
				_, _ = sess.Exec(ctx, "ROLLBACK", 1, nil)
			}
			return report, ctx.Err()
		}
	}

	if mode == ModeSingleTransaction {
		if report.HasError {
			_, _ = sess.Exec(ctx, "ROLLBACK", 1, nil)
		} else {
			if _, err := sess.Exec(ctx, "COMMIT", 1, nil); err != nil {
				return report, err
			}
		}
	}
	report.DurationMs = time.Since(start).Milliseconds()
	if progress != nil {
		progress("import", report.Total, report.Total, true, nil)
	}
	return report, nil
}

// errorKind 提取错误分类标签。
func errorKind(err error) string {
	if info, ok := err.(*driver.ErrorInfo); ok {
		return info.Kind
	}
	return "other"
}
