package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgpilot/pgpilot/internal/driver"
)

// pgSchema 是 SchemaEditor 的 PostgreSQL 实现。
type pgSchema struct {
	conn *pgConn
}

// Structure 读取表结构、索引、约束、大小与统计信息。
func (s *pgSchema) Structure(ctx context.Context, schema, table string) (*driver.TableStructure, error) {
	if err := validateIdent(schema); err != nil {
		return nil, err
	}
	if err := validateIdent(table); err != nil {
		return nil, err
	}
	out := &driver.TableStructure{
		Schema:      schema,
		Table:       table,
		Columns:     []driver.ColumnStructure{},
		Indexes:     []driver.IndexInfo{},
		Constraints: []driver.ConstraintInfo{},
	}
	var relkind string
	var rowEstimate, totalBytes, tableBytes, indexBytes, toastBytes int64
	err := s.conn.pool.QueryRow(ctx, `
		SELECT c.relkind::text,
		       pg_get_userbyid(c.relowner),
		       COALESCE(obj_description(c.oid, 'pg_class'), ''),
		       GREATEST(c.reltuples, 0)::bigint,
		       pg_total_relation_size(c.oid),
		       pg_table_size(c.oid),
		       pg_indexes_size(c.oid),
		       CASE WHEN c.reltoastrelid = 0 THEN 0 ELSE pg_relation_size(c.reltoastrelid) END
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND c.relname = $2`, schema, table).
		Scan(&relkind, &out.Owner, &out.Comment, &rowEstimate, &totalBytes, &tableBytes, &indexBytes, &toastBytes)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, &driver.ErrorInfo{Kind: "not_found", Message: fmt.Sprintf("对象不存在: %s.%s", schema, table)}
		}
		return nil, classifyError(err)
	}
	out.Kind = relationKind(relkind)
	out.Editable = relkind == "r" || relkind == "p"
	out.RowEstimate = rowEstimate
	out.TotalBytes = totalBytes
	out.TableBytes = tableBytes
	out.IndexBytes = indexBytes
	out.ToastBytes = toastBytes

	cols, err := s.columns(ctx, schema, table)
	if err != nil {
		return nil, err
	}
	out.Columns = cols
	if idx, err := s.conn.Meta().Indexes(ctx, schema, table); err == nil {
		out.Indexes = idx
	}
	if cons, err := s.conn.Meta().Constraints(ctx, schema, table); err == nil {
		out.Constraints = cons
	}
	out.Stats = s.stats(ctx, schema, table)
	return out, nil
}

func (s *pgSchema) columns(ctx context.Context, schema, table string) ([]driver.ColumnStructure, error) {
	rows, err := s.conn.pool.Query(ctx, `
		SELECT a.attname,
		       format_type(a.atttypid, a.atttypmod),
		       NOT a.attnotnull,
		       COALESCE(pg_get_expr(d.adbin, d.adrelid), ''),
		       COALESCE(col_description(a.attrelid, a.attnum), ''),
		       COALESCE(a.attidentity::text, ''),
		       COALESCE(a.attgenerated::text, ''),
		       COALESCE(NULLIF(co.collname, 'default'), ''),
		       a.attnum,
		       EXISTS (
		         SELECT 1 FROM pg_constraint pk
		         WHERE pk.conrelid = a.attrelid AND pk.contype = 'p' AND a.attnum = ANY (pk.conkey)
		       )
		FROM pg_attribute a
		JOIN pg_class c ON c.oid = a.attrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
		LEFT JOIN pg_collation co ON co.oid = a.attcollation
		WHERE n.nspname = $1 AND c.relname = $2 AND a.attnum > 0 AND NOT a.attisdropped
		ORDER BY a.attnum`, schema, table)
	if err != nil {
		return nil, classifyError(err)
	}
	defer rows.Close()
	out := make([]driver.ColumnStructure, 0, 16)
	for rows.Next() {
		var c driver.ColumnStructure
		if err := rows.Scan(&c.Name, &c.DataType, &c.Nullable, &c.Default, &c.Comment,
			&c.Identity, &c.Generated, &c.Collation, &c.Position, &c.IsPK); err != nil {
			return nil, classifyError(err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, classifyError(err)
	}
	return out, nil
}

func (s *pgSchema) stats(ctx context.Context, schema, table string) driver.TableStats {
	var st driver.TableStats
	_ = s.conn.pool.QueryRow(ctx, `
		SELECT COALESCE(n_live_tup, 0), COALESCE(n_dead_tup, 0),
		       COALESCE(to_char(last_vacuum, 'YYYY-MM-DD HH24:MI'), ''),
		       COALESCE(to_char(last_autovacuum, 'YYYY-MM-DD HH24:MI'), ''),
		       COALESCE(to_char(last_analyze, 'YYYY-MM-DD HH24:MI'), ''),
		       COALESCE(to_char(last_autoanalyze, 'YYYY-MM-DD HH24:MI'), '')
		FROM pg_stat_user_tables
		WHERE schemaname = $1 AND relname = $2`, schema, table).
		Scan(&st.LiveTuples, &st.DeadTuples, &st.LastVacuum, &st.LastAutovacuum, &st.LastAnalyze, &st.LastAutoanalyze)
	return st
}

func relationKind(kind string) string {
	switch kind {
	case "r":
		return "table"
	case "v":
		return "view"
	case "m":
		return "materialized_view"
	case "p":
		return "partitioned_table"
	case "f":
		return "foreign_table"
	default:
		return kind
	}
}

// PreviewChanges 校验并生成 DDL，不执行。
func (s *pgSchema) PreviewChanges(ctx context.Context, req driver.TableChangeRequest) (*driver.TableChangePreview, error) {
	if err := s.validateTypes(ctx, req); err != nil {
		return nil, err
	}
	var current *driver.TableStructure
	if req.NewTable == nil {
		st, err := s.Structure(ctx, req.Schema, req.Table)
		if err != nil {
			return nil, err
		}
		if !st.Editable {
			return nil, &driver.ErrorInfo{Kind: "readonly", Message: "视图/外部表不支持结构编辑"}
		}
		current = st
	}
	return planChanges(current, req)
}

// ApplyChanges 在单事务内执行预览中的 DDL；失败回滚。
func (s *pgSchema) ApplyChanges(ctx context.Context, req driver.TableChangeRequest) (*driver.TableChangeReport, error) {
	preview, err := s.PreviewChanges(ctx, req)
	if err != nil {
		return nil, err
	}
	report := &driver.TableChangeReport{FailedIndex: -1}
	if len(preview.Statements) == 0 {
		return report, nil
	}
	if preview.Destructive && !req.ConfirmDestructive {
		return nil, &driver.ErrorInfo{
			Kind:    "confirm_required",
			Message: "变更包含删除/重写/清空操作，请确认后再执行",
		}
	}

	sess, err := s.conn.Session(ctx)
	if err != nil {
		return nil, classifyError(err)
	}
	defer func() { _ = sess.Close() }()

	run := func(sql string) error {
		res, err := sess.Exec(ctx, sql, 1, nil)
		if err != nil {
			return err
		}
		for i := range res.Statements {
			if res.Statements[i].Error != nil {
				return res.Statements[i].Error
			}
		}
		return nil
	}
	rollback := func() {
		rb, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = sess.Exec(rb, "ROLLBACK", 1, nil)
	}

	start := time.Now()
	if err := run("BEGIN"); err != nil {
		return nil, classifyError(err)
	}
	if err := run("SET LOCAL lock_timeout = '3s'"); err != nil {
		rollback()
		return nil, classifyError(err)
	}
	if err := run("SET LOCAL statement_timeout = '60s'"); err != nil {
		rollback()
		return nil, classifyError(err)
	}

	for i, st := range preview.Statements {
		report.Statements = append(report.Statements, st.SQL)
		if err := run(st.SQL); err != nil {
			rollback()
			report.FailedIndex = i
			report.Error = asErrorInfo(err)
			report.DurationMs = time.Since(start).Milliseconds()
			return report, nil
		}
		report.Executed++
	}
	if err := run("COMMIT"); err != nil {
		rollback()
		report.FailedIndex = len(preview.Statements)
		report.Error = asErrorInfo(err)
		report.DurationMs = time.Since(start).Milliseconds()
		return report, nil
	}
	report.DurationMs = time.Since(start).Milliseconds()
	return report, nil
}

// validateTypes 对所有目标列类型执行 to_regtype 校验；serial 伪类型放行。
func (s *pgSchema) validateTypes(ctx context.Context, req driver.TableChangeRequest) error {
	var types []string
	if req.NewTable != nil {
		for _, c := range req.NewTable.Columns {
			types = append(types, c.Type)
		}
	} else {
		for _, c := range req.Columns {
			if c.Action == "alter" && strings.TrimSpace(c.Type) != "" {
				types = append(types, c.Type)
			}
			if c.Action == "add" {
				types = append(types, c.Type)
			}
		}
	}
	seen := map[string]bool{}
	for _, typ := range types {
		typ = strings.TrimSpace(typ)
		if typ == "" || seen[typ] {
			continue
		}
		seen[typ] = true
		if err := validateTypeText(typ); err != nil {
			return err
		}
		if isSerialType(typ) {
			continue
		}
		var got *string
		err := s.conn.pool.QueryRow(ctx, "SELECT to_regtype($1)::text", typ).Scan(&got)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) || got == nil {
				return &driver.ErrorInfo{Kind: "validation", Message: fmt.Sprintf("未知列类型: %s", typ)}
			}
			// to_regtype 对非法类型返回 NULL，pgx 扫描 NULL 会报错。
			if strings.Contains(err.Error(), "cannot scan NULL") {
				return &driver.ErrorInfo{Kind: "validation", Message: fmt.Sprintf("未知列类型: %s", typ)}
			}
			return classifyError(err)
		}
		if got == nil || *got == "" {
			return &driver.ErrorInfo{Kind: "validation", Message: fmt.Sprintf("未知列类型: %s", typ)}
		}
	}
	return nil
}

func isSerialType(t string) bool {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "serial", "bigserial", "smallserial":
		return true
	}
	return false
}
