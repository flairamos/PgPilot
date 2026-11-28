package csvio

import (
	"bufio"
	"context"
	"encoding/csv"
	"fmt"
	"os"
	"strings"

	"github.com/pgpilot/pgpilot/internal/driver"
	"github.com/pgpilot/pgpilot/internal/sqlsplit"
)

// ExportQuery 将单条查询结果导出为 CSV（流式，游标分块）。
// args 对应 query 中的 $1..$n。
func ExportQuery(
	ctx context.Context,
	conn driver.Connection,
	query string,
	args []any,
	outPath string,
	opt ExportOptions,
	progress Progress,
) (int64, error) {
	if err := opt.normalize(); err != nil {
		return 0, err
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return 0, fmt.Errorf("导出查询为空")
	}
	stmts := sqlsplit.SplitStatements(query)
	if len(stmts) != 1 {
		return 0, fmt.Errorf("CSV 导出仅支持单条查询语句")
	}
	switch sqlsplit.FirstKeyword(stmts[0].Text) {
	case "SELECT", "WITH", "TABLE", "VALUES":
	default:
		return 0, fmt.Errorf("CSV 导出仅支持 SELECT 查询")
	}
	delim, err := delimiterRune(opt.Delimiter)
	if err != nil {
		return 0, err
	}

	// 写临时文件，成功后再改名，避免失败留下半成品或破坏已有文件。
	tmpPath := outPath + ".partial"
	f, err := os.Create(tmpPath)
	if err != nil {
		return 0, err
	}
	success := false
	defer func() {
		if !success {
			_ = os.Remove(tmpPath)
		}
	}()

	bw := bufio.NewWriterSize(f, 256*1024)
	if opt.BOM {
		if _, err := bw.WriteString(utf8BOM); err != nil {
			_ = f.Close()
			return 0, err
		}
	}
	cw := csv.NewWriter(bw)
	cw.Comma = delim

	sess, err := conn.Session(ctx)
	if err != nil {
		_ = f.Close()
		return 0, err
	}
	defer sess.Close()

	rollback := func() {
		_, _ = sess.Exec(context.Background(), "ROLLBACK", 1, nil)
	}
	if err := execSimple(ctx, sess, "BEGIN"); err != nil {
		_ = f.Close()
		return 0, err
	}
	if _, err := sess.ExecArgs(ctx, "DECLARE pgpilot_csv_export CURSOR FOR "+query, args); err != nil {
		rollback()
		_ = f.Close()
		return 0, err
	}

	var total int64
	wroteHeader := false
	for {
		res, err := sess.Exec(ctx,
			fmt.Sprintf("FETCH %d FROM pgpilot_csv_export", exportFetchRows), exportFetchRows, nil)
		if err != nil {
			rollback()
			_ = f.Close()
			return 0, err
		}
		if len(res.Statements) == 0 {
			break
		}
		st := res.Statements[0]
		if st.Error != nil {
			rollback()
			_ = f.Close()
			return 0, st.Error
		}
		// 空表也要输出表头。
		if len(st.Columns) > 0 && !wroteHeader {
			if _, err := writeRows(cw, st.Columns, nil, opt.Header, &wroteHeader, opt); err != nil {
				rollback()
				_ = f.Close()
				return 0, err
			}
		}
		if len(st.Rows) == 0 {
			break
		}
		n, err := writeRows(cw, st.Columns, st.Rows, opt.Header, &wroteHeader, opt)
		if err != nil {
			rollback()
			_ = f.Close()
			return 0, err
		}
		total += int64(n)
		if progress != nil {
			progress("csv-export", total, -1, false, nil)
		}
		if len(st.Rows) < exportFetchRows {
			break
		}
		if err := ctx.Err(); err != nil {
			rollback()
			_ = f.Close()
			return 0, err
		}
	}
	if _, err := sess.Exec(ctx, "CLOSE pgpilot_csv_export", 1, nil); err != nil {
		rollback()
		_ = f.Close()
		return 0, err
	}
	if err := execSimple(ctx, sess, "COMMIT"); err != nil {
		rollback()
		_ = f.Close()
		return 0, err
	}

	cw.Flush()
	if err := cw.Error(); err != nil {
		_ = f.Close()
		return 0, err
	}
	if err := bw.Flush(); err != nil {
		_ = f.Close()
		return 0, err
	}
	if err := f.Close(); err != nil {
		return 0, err
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		return 0, err
	}
	success = true
	if progress != nil {
		progress("csv-export", total, total, true, nil)
	}
	return total, nil
}

// execSimple 执行无参数语句并检查语句级错误。
func execSimple(ctx context.Context, sess driver.Session, sql string) error {
	res, err := sess.Exec(ctx, sql, 1, nil)
	if err != nil {
		return err
	}
	if len(res.Statements) > 0 && res.Statements[0].Error != nil {
		return res.Statements[0].Error
	}
	return nil
}
