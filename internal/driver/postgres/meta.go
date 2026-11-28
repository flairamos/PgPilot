package postgres

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/pgpilot/pgpilot/internal/driver"
)

// pgMeta 实现 MetadataReader。
type pgMeta struct {
	conn *pgConn
}

func (m *pgMeta) Databases(ctx context.Context) ([]string, error) {
	return scanStrings(m.conn.pool.Query(ctx,
		`SELECT datname FROM pg_database WHERE NOT datistemplate ORDER BY datname`))
}

func (m *pgMeta) Schemas(ctx context.Context, database string) ([]string, error) {
	return scanStrings(m.conn.pool.Query(ctx, `
		SELECT nspname FROM pg_namespace
		ORDER BY (nspname = 'public') DESC, nspname`))
}

func (m *pgMeta) Tables(ctx context.Context, schema string) ([]driver.TableInfo, error) {
	rows, err := m.conn.pool.Query(ctx, `
		SELECT c.relname,
		       CASE c.relkind
		           WHEN 'r' THEN 'table'
		           WHEN 'v' THEN 'view'
		           WHEN 'm' THEN 'materialized_view'
		           WHEN 'f' THEN 'foreign_table'
		           WHEN 'p' THEN 'partitioned_table'
		           ELSE 'table' END,
		       COALESCE(obj_description(c.oid), '')
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND c.relkind IN ('r','v','m','f','p')
		ORDER BY c.relname`, schema)
	if err != nil {
		return nil, classifyError(err)
	}
	defer rows.Close()
	var out []driver.TableInfo
	for rows.Next() {
		var t driver.TableInfo
		t.Schema = schema
		if err := rows.Scan(&t.Name, &t.Type, &t.Comment); err != nil {
			return nil, classifyError(err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (m *pgMeta) Columns(ctx context.Context, schema, table string) ([]driver.ColumnInfo, error) {
	rows, err := m.conn.pool.Query(ctx, `
		SELECT a.attname,
		       format_type(a.atttypid, a.atttypmod),
		       NOT a.attnotnull,
		       COALESCE(pg_get_expr(d.adbin, d.adrelid), ''),
		       COALESCE(col_description(a.attrelid, a.attnum), ''),
		       EXISTS (SELECT 1 FROM pg_constraint pk
		               WHERE pk.conrelid = a.attrelid AND pk.contype = 'p'
		                 AND a.attnum = ANY (pk.conkey))
		FROM pg_attribute a
		JOIN pg_class c ON c.oid = a.attrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
		WHERE n.nspname = $1 AND c.relname = $2
		  AND a.attnum > 0 AND NOT a.attisdropped
		ORDER BY a.attnum`, schema, table)
	if err != nil {
		return nil, classifyError(err)
	}
	defer rows.Close()
	var out []driver.ColumnInfo
	for rows.Next() {
		var col driver.ColumnInfo
		if err := rows.Scan(&col.Name, &col.DataType, &col.Nullable, &col.Default, &col.Comment, &col.IsPK); err != nil {
			return nil, classifyError(err)
		}
		out = append(out, col)
	}
	return out, rows.Err()
}

func (m *pgMeta) Indexes(ctx context.Context, schema, table string) ([]driver.IndexInfo, error) {
	rows, err := m.conn.pool.Query(ctx, `
		SELECT i.relname, ix.indisunique, ix.indisprimary,
		       COALESCE(string_agg(a.attname, ',' ORDER BY k.ord), ''),
		       pg_get_indexdef(ix.indexrelid),
		       COALESCE(obj_description(i.oid), '')
		FROM pg_index ix
		JOIN pg_class t ON t.oid = ix.indrelid
		JOIN pg_namespace n ON n.oid = t.relnamespace
		JOIN pg_class i ON i.oid = ix.indexrelid
		JOIN LATERAL unnest(ix.indkey) WITH ORDINALITY AS k(attnum, ord) ON true
		LEFT JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum = k.attnum
		WHERE n.nspname = $1 AND t.relname = $2
		GROUP BY i.relname, ix.indisunique, ix.indisprimary, ix.indexrelid, i.oid
		ORDER BY i.relname`, schema, table)
	if err != nil {
		return nil, classifyError(err)
	}
	defer rows.Close()
	var out []driver.IndexInfo
	for rows.Next() {
		var idx driver.IndexInfo
		var colCSV string
		if err := rows.Scan(&idx.Name, &idx.IsUnique, &idx.IsPrimary, &colCSV, &idx.Definition, &idx.Comment); err != nil {
			return nil, classifyError(err)
		}
		if colCSV != "" {
			idx.Columns = strings.Split(colCSV, ",")
		}
		out = append(out, idx)
	}
	return out, rows.Err()
}

func (m *pgMeta) Constraints(ctx context.Context, schema, table string) ([]driver.ConstraintInfo, error) {
	rows, err := m.conn.pool.Query(ctx, `
		SELECT con.conname, con.contype,
		       COALESCE((SELECT string_agg(a.attname, ',' ORDER BY u.ord)
		                 FROM unnest(con.conkey) WITH ORDINALITY AS u(attnum, ord)
		                 JOIN pg_attribute a ON a.attrelid = con.conrelid AND a.attnum = u.attnum), ''),
		       COALESCE(fn.nspname, ''), COALESCE(fc.relname, ''),
		       COALESCE((SELECT string_agg(fa.attname, ',' ORDER BY fu.ord)
		                 FROM unnest(con.confkey) WITH ORDINALITY AS fu(attnum, ord)
		                 JOIN pg_attribute fa ON fa.attrelid = con.confrelid AND fa.attnum = fu.attnum), ''),
		       pg_get_constraintdef(con.oid),
		       con.condeferrable
		FROM pg_constraint con
		JOIN pg_class t ON t.oid = con.conrelid
		JOIN pg_namespace n ON n.oid = t.relnamespace
		LEFT JOIN pg_class fc ON fc.oid = con.confrelid
		LEFT JOIN pg_namespace fn ON fn.oid = fc.relnamespace
		WHERE n.nspname = $1 AND t.relname = $2
		ORDER BY con.conname`, schema, table)
	if err != nil {
		return nil, classifyError(err)
	}
	defer rows.Close()
	var out []driver.ConstraintInfo
	for rows.Next() {
		var c driver.ConstraintInfo
		var colCSV, fkCSV string
		if err := rows.Scan(&c.Name, &c.Type, &colCSV, &c.ForeignSchema, &c.ForeignTable, &fkCSV, &c.CheckExpr, &c.IsDeferrable); err != nil {
			return nil, classifyError(err)
		}
		if colCSV != "" {
			c.Columns = strings.Split(colCSV, ",")
		}
		if fkCSV != "" {
			c.ForeignColumns = strings.Split(fkCSV, ",")
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (m *pgMeta) Sequences(ctx context.Context, schema string) ([]driver.SequenceInfo, error) {
	rows, err := m.conn.pool.Query(ctx, `
		SELECT s.relname, format_type(sq.seqtypid, NULL), sq.seqstart, sq.seqincrement,
		       COALESCE(obj_description(s.oid), '')
		FROM pg_class s
		JOIN pg_namespace n ON n.oid = s.relnamespace
		JOIN pg_sequence sq ON sq.seqrelid = s.oid
		WHERE n.nspname = $1 AND s.relkind = 'S'
		ORDER BY s.relname`, schema)
	if err != nil {
		return nil, classifyError(err)
	}
	defer rows.Close()
	var out []driver.SequenceInfo
	for rows.Next() {
		var sq driver.SequenceInfo
		sq.Schema = schema
		if err := rows.Scan(&sq.Name, &sq.DataType, &sq.Start, &sq.Increment, &sq.Comment); err != nil {
			return nil, classifyError(err)
		}
		out = append(out, sq)
	}
	return out, rows.Err()
}

func (m *pgMeta) Functions(ctx context.Context, schema string) ([]driver.FunctionInfo, error) {
	rows, err := m.conn.pool.Query(ctx, `
		SELECT p.proname,
		       pg_get_function_identity_arguments(p.oid),
		       COALESCE(pg_get_function_result(p.oid), ''),
		       CASE p.prokind
		           WHEN 'f' THEN 'function'
		           WHEN 'p' THEN 'procedure'
		           WHEN 'a' THEN 'aggregate'
		           WHEN 'w' THEN 'window'
		           ELSE 'function' END,
		       COALESCE(l.lanname, ''),
		       COALESCE(obj_description(p.oid), '')
		FROM pg_proc p
		JOIN pg_namespace n ON n.oid = p.pronamespace
		LEFT JOIN pg_language l ON l.oid = p.prolang
		WHERE n.nspname = $1
		ORDER BY p.proname`, schema)
	if err != nil {
		return nil, classifyError(err)
	}
	defer rows.Close()
	var out []driver.FunctionInfo
	for rows.Next() {
		var f driver.FunctionInfo
		f.Schema = schema
		if err := rows.Scan(&f.Name, &f.Args, &f.Returns, &f.Kind, &f.Language, &f.Comment); err != nil {
			return nil, classifyError(err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (m *pgMeta) Triggers(ctx context.Context, schema, table string) ([]driver.TriggerInfo, error) {
	rows, err := m.conn.pool.Query(ctx, `
		SELECT t.tgname, c.relname, pg_get_triggerdef(t.oid),
		       COALESCE(obj_description(t.oid), '')
		FROM pg_trigger t
		JOIN pg_class c ON c.oid = t.tgrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND c.relname = $2 AND NOT t.tgisinternal
		ORDER BY t.tgname`, schema, table)
	if err != nil {
		return nil, classifyError(err)
	}
	defer rows.Close()
	var out []driver.TriggerInfo
	for rows.Next() {
		var tr driver.TriggerInfo
		if err := rows.Scan(&tr.Name, &tr.Table, &tr.Definition, &tr.Comment); err != nil {
			return nil, classifyError(err)
		}
		tr.Timing, tr.Events, tr.Statement = parseTriggerType(tr.Definition)
		out = append(out, tr)
	}
	return out, rows.Err()
}

func (m *pgMeta) PrimaryKey(ctx context.Context, schema, table string) ([]string, error) {
	rows, err := m.conn.pool.Query(ctx, `
		SELECT a.attname
		FROM pg_constraint con
		JOIN pg_class c ON c.oid = con.conrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN unnest(con.conkey) WITH ORDINALITY AS u(attnum, ord) ON true
		JOIN pg_attribute a ON a.attrelid = con.conrelid AND a.attnum = u.attnum
		WHERE n.nspname = $1 AND c.relname = $2 AND con.contype = 'p'
		ORDER BY u.ord`, schema, table)
	if err != nil {
		return nil, classifyError(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, classifyError(err)
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

func (m *pgMeta) ServerDefaultSchema(ctx context.Context) (string, error) {
	var sp string
	if err := m.conn.pool.QueryRow(ctx, "SHOW search_path").Scan(&sp); err != nil {
		return "", classifyError(err)
	}
	first := strings.Split(sp, ",")[0]
	first = strings.TrimSpace(first)
	first = strings.Trim(first, `"`)
	if first == "$user" {
		var u string
		_ = m.conn.pool.QueryRow(ctx, "SELECT current_user").Scan(&u)
		first = u
	}
	return first, nil
}

// parseTriggerType 从 pg_get_triggerdef 输出提取 TIMING/EVENTS/级别。
func parseTriggerType(def string) (timing, events, level string) {
	up := strings.ToUpper(def)
	switch {
	case strings.Contains(up, " BEFORE "):
		timing = "BEFORE"
	case strings.Contains(up, " AFTER "):
		timing = "AFTER"
	case strings.Contains(up, " INSTEAD OF "):
		timing = "INSTEAD OF"
	}
	for _, ev := range []string{"INSERT", "UPDATE", "DELETE", "TRUNCATE"} {
		if strings.Contains(up, " "+ev) {
			if events != "" {
				events += "/"
			}
			events += ev
		}
	}
	if strings.Contains(up, " FOR EACH STATEMENT") {
		level = "STATEMENT"
	} else {
		level = "ROW"
	}
	return
}

// DDL 反向生成对象 DDL。
func (m *pgMeta) DDL(ctx context.Context, schema, object string) (string, error) {
	// 判定对象类型。
	var relkind string
	var exists bool
	err := m.conn.pool.QueryRow(ctx, `
		SELECT c.relkind, EXISTS (SELECT 1)
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND c.relname = $2`, schema, object).Scan(&relkind, &exists)
	if err != nil && err != pgx.ErrNoRows {
		return "", classifyError(err)
	}
	if exists {
		switch relkind {
		case "r", "p", "f":
			return m.tableDDL(ctx, schema, object, relkind)
		case "v":
			return m.viewDDL(ctx, schema, object, false)
		case "m":
			return m.viewDDL(ctx, schema, object, true)
		case "S":
			return m.sequenceDDL(ctx, schema, object)
		}
	}
	// 函数/过程。
	fn, err := m.findFunction(ctx, schema, object)
	if err != nil {
		return "", err
	}
	if fn != "" {
		return fn, nil
	}
	return "", &driver.ErrorInfo{Message: fmt.Sprintf("对象 %s.%s 不存在或类型不支持", schema, object), Kind: "other"}
}

// tableDDL 生成 CREATE TABLE（含前置枚举类型、序列、约束、索引、注释）。
func (m *pgMeta) tableDDL(ctx context.Context, schema, table, relkind string) (string, error) {
	var b strings.Builder
	tbl := pgx.Identifier{schema, table}.Sanitize()

	// 依赖的枚举类型（保证 DDL 可在新库直接执行）。
	enumRows, err := m.conn.pool.Query(ctx, `
		SELECT sn.nspname, t.typname,
		       string_agg(e.enumlabel, ',' ORDER BY e.enumsortorder)
		FROM pg_type t
		JOIN pg_namespace sn ON sn.oid = t.typnamespace
		JOIN pg_enum e ON e.enumtypid = t.oid
		WHERE t.oid IN (
		    SELECT a.atttypid
		    FROM pg_attribute a
		    JOIN pg_class c ON c.oid = a.attrelid
		    JOIN pg_namespace n ON n.oid = c.relnamespace
		    WHERE n.nspname = $1 AND c.relname = $2 AND a.attnum > 0
		)
		GROUP BY sn.nspname, t.typname`, schema, table)
	if err != nil {
		return "", classifyError(err)
	}
	type enumDef struct{ ns, name, labels string }
	var enums []enumDef
	for enumRows.Next() {
		var e enumDef
		if err := enumRows.Scan(&e.ns, &e.name, &e.labels); err != nil {
			enumRows.Close()
			return "", classifyError(err)
		}
		enums = append(enums, e)
	}
	if err := enumRows.Err(); err != nil {
		return "", classifyError(err)
	}
	enumRows.Close()
	for _, e := range enums {
		labels := make([]string, 0, 8)
		for _, l := range strings.Split(e.labels, ",") {
			labels = append(labels, quoteLiteral(l))
		}
		fmt.Fprintf(&b, "CREATE TYPE %s AS ENUM (%s);\n",
			pgx.Identifier{e.ns, e.name}.Sanitize(), strings.Join(labels, ", "))
	}

	// 表的属主序列（serial 支持）。
	seqRows, err := m.conn.pool.Query(ctx, `
		SELECT sn.nspname, s.relname, format_type(sq.seqtypid, NULL),
		       sq.seqstart, sq.seqincrement, sq.seqmax, sq.seqmin,
		       sq.seqcache, sq.seqcycle, a.attname
		FROM pg_class s
		JOIN pg_namespace sn ON sn.oid = s.relnamespace
		JOIN pg_sequence sq ON sq.seqrelid = s.oid
		JOIN pg_depend d ON d.objid = s.oid AND d.deptype = 'a'
		JOIN pg_attribute a ON a.attrelid = d.refobjid AND a.attnum = d.refobjsubid
		JOIN pg_class t ON t.oid = d.refobjid
		JOIN pg_namespace tn ON tn.oid = t.relnamespace
		WHERE tn.nspname = $1 AND t.relname = $2`, schema, table)
	if err != nil {
		return "", classifyError(err)
	}
	type ownedSeq struct {
		schema, name, typ, col        string
		start, inc, maxv, minv, cache int64
		cycle                         bool
	}
	var seqs []ownedSeq
	for seqRows.Next() {
		var s ownedSeq
		if err := seqRows.Scan(&s.schema, &s.name, &s.typ, &s.start, &s.inc, &s.maxv, &s.minv, &s.cache, &s.cycle, &s.col); err != nil {
			seqRows.Close()
			return "", classifyError(err)
		}
		seqs = append(seqs, s)
	}
	if err := seqRows.Err(); err != nil {
		return "", classifyError(err)
	}
	seqRows.Close()
	for _, s := range seqs {
		fmt.Fprintf(&b, "CREATE SEQUENCE %s AS %s START %d INCREMENT %d",
			pgx.Identifier{s.schema, s.name}.Sanitize(), s.typ, s.start, s.inc)
		if s.minv != 0 {
			fmt.Fprintf(&b, " MINVALUE %d", s.minv)
		}
		if s.maxv != 0 {
			fmt.Fprintf(&b, " MAXVALUE %d", s.maxv)
		}
		if s.cache != 1 {
			fmt.Fprintf(&b, " CACHE %d", s.cache)
		}
		if s.cycle {
			b.WriteString(" CYCLE")
		}
		b.WriteString(";\n")
	}

	// 列定义。
	cols, err := m.Columns(ctx, schema, table)
	if err != nil {
		return "", err
	}
	fmt.Fprintf(&b, "CREATE TABLE %s (\n", tbl)
	var colDefs []string
	for _, col := range cols {
		def := "    " + quoteIdent(col.Name) + " " + col.DataType
		if !col.Nullable {
			def += " NOT NULL"
		}
		if col.Default != "" {
			def += " DEFAULT " + col.Default
		}
		colDefs = append(colDefs, def)
	}

	// 约束（表级）。
	cons, err := m.Constraints(ctx, schema, table)
	if err != nil {
		return "", err
	}
	for _, con := range cons {
		// pg_get_constraintdef 输出不含名字；统一加上 CONSTRAINT 名。
		if con.Type == driver.ConsPK || con.Type == driver.ConsUnique ||
			con.Type == driver.ConsFK || con.Type == driver.ConsCheck ||
			con.Type == driver.ConsExclusion {
			def := strings.TrimPrefix(con.CheckExpr, "CONSTRAINT ")
			colDefs = append(colDefs, "    CONSTRAINT "+quoteIdent(con.Name)+" "+def)
		}
	}
	b.WriteString(strings.Join(colDefs, ",\n"))
	b.WriteString("\n);\n")

	// 序列归属。
	for _, s := range seqs {
		fmt.Fprintf(&b, "ALTER SEQUENCE %s OWNED BY %s;\n",
			pgx.Identifier{s.schema, s.name}.Sanitize(),
			pgx.Identifier{schema, table, s.col}.Sanitize())
	}

	// 独立索引（排除约束自带索引）。
	idxRows, err := m.conn.pool.Query(ctx, `
		SELECT pg_get_indexdef(ix.indexrelid)
		FROM pg_index ix
		JOIN pg_class t ON t.oid = ix.indrelid
		JOIN pg_namespace n ON n.oid = t.relnamespace
		LEFT JOIN pg_constraint cc ON cc.conindid = ix.indexrelid
		WHERE n.nspname = $1 AND t.relname = $2 AND cc.oid IS NULL`, schema, table)
	if err != nil {
		return "", classifyError(err)
	}
	for idxRows.Next() {
		var def string
		if err := idxRows.Scan(&def); err != nil {
			idxRows.Close()
			return "", classifyError(err)
		}
		b.WriteString(def + ";\n")
	}
	if err := idxRows.Err(); err != nil {
		return "", classifyError(err)
	}
	idxRows.Close()

	// 注释。
	var tabComment string
	if err := m.conn.pool.QueryRow(ctx, `
		SELECT COALESCE(obj_description(c.oid), '')
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND c.relname = $2`, schema, table).Scan(&tabComment); err == nil && tabComment != "" {
		fmt.Fprintf(&b, "COMMENT ON TABLE %s IS %s;\n", tbl, quoteLiteral(tabComment))
	}
	for _, col := range cols {
		if col.Comment != "" {
			fmt.Fprintf(&b, "COMMENT ON COLUMN %s.%s IS %s;\n",
				tbl, quoteIdent(col.Name), quoteLiteral(col.Comment))
		}
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

// viewDDL 生成视图/物化视图 DDL。
func (m *pgMeta) viewDDL(ctx context.Context, schema, name string, materialized bool) (string, error) {
	var def string
	q := "SELECT pg_get_viewdef(c.oid, true) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = $1 AND c.relname = $2"
	if err := m.conn.pool.QueryRow(ctx, q, schema, name).Scan(&def); err != nil {
		return "", classifyError(err)
	}
	vw := pgx.Identifier{schema, name}.Sanitize()
	if materialized {
		return fmt.Sprintf("CREATE MATERIALIZED VIEW %s AS\n%s", vw, def), nil
	}
	return fmt.Sprintf("CREATE OR REPLACE VIEW %s AS\n%s", vw, def), nil
}

// sequenceDDL 生成 CREATE SEQUENCE。
func (m *pgMeta) sequenceDDL(ctx context.Context, schema, name string) (string, error) {
	var typ string
	var start, inc, maxv, minv, cache int64
	var cycle bool
	err := m.conn.pool.QueryRow(ctx, `
		SELECT format_type(sq.seqtypid, NULL), sq.seqstart, sq.seqincrement,
		       sq.seqmax, sq.seqmin, sq.seqcache, sq.seqcycle
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_sequence sq ON sq.seqrelid = c.oid
		WHERE n.nspname = $1 AND c.relname = $2`, schema, name).
		Scan(&typ, &start, &inc, &maxv, &minv, &cache, &cycle)
	if err != nil {
		return "", classifyError(err)
	}
	seq := pgx.Identifier{schema, name}.Sanitize()
	s := fmt.Sprintf("CREATE SEQUENCE %s AS %s START %d INCREMENT %d", seq, typ, start, inc)
	if minv != 0 {
		s += fmt.Sprintf(" MINVALUE %d", minv)
	}
	if maxv != 0 {
		s += fmt.Sprintf(" MAXVALUE %d", maxv)
	}
	if cache != 1 {
		s += fmt.Sprintf(" CACHE %d", cache)
	}
	if cycle {
		s += " CYCLE"
	}
	s += ";"
	return s, nil
}

// findFunction 生成 CREATE OR REPLACE FUNCTION/PROCEDURE。
func (m *pgMeta) findFunction(ctx context.Context, schema, name string) (string, error) {
	rows, err := m.conn.pool.Query(ctx, `
		SELECT p.oid, p.prokind
		FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
		WHERE n.nspname = $1 AND p.proname = $2
		ORDER BY p.oid`, schema, name)
	if err != nil {
		return "", classifyError(err)
	}
	type fnRef struct {
		oid  uint32
		kind byte
	}
	var fns []fnRef
	for rows.Next() {
		var f fnRef
		if err := rows.Scan(&f.oid, &f.kind); err != nil {
			rows.Close()
			return "", classifyError(err)
		}
		fns = append(fns, f)
	}
	rows.Close()
	if len(fns) == 0 {
		return "", nil
	}
	var b strings.Builder
	for _, f := range fns {
		if f.kind == 'a' { // 聚合函数无 functiondef
			var def string
			err := m.conn.pool.QueryRow(ctx,
				`SELECT pg_get_functiondef($1::oid)`, f.oid).Scan(&def)
			if err != nil {
				continue
			}
			b.WriteString(ensureSemicolon(def) + "\n\n")
			continue
		}
		var def string
		if err := m.conn.pool.QueryRow(ctx,
			`SELECT pg_get_functiondef($1::oid)`, f.oid).Scan(&def); err != nil {
			continue
		}
		b.WriteString(ensureSemicolon(def) + "\n\n")
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

// scanStrings 扫描单列字符串结果。
func scanStrings(rows pgx.Rows, err error) ([]string, error) {
	if err != nil {
		return nil, classifyError(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, classifyError(err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// quoteLiteral SQL 字符串字面量转义。
func quoteLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// ensureSemicolon pg_get_functiondef 输出不含尾分号，这里补齐。
func ensureSemicolon(s string) string {
	s = strings.TrimRight(s, " \t\n")
	if !strings.HasSuffix(s, ";") {
		s += ";"
	}
	return s
}
