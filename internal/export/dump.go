package export

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/pgpilot/pgpilot/internal/driver"
)

// DumpObject 标识一个可导出的表/视图对象。
type DumpObject struct {
	Schema string `json:"schema"`
	Name   string `json:"name"`
	Type   string `json:"type"` // table / partitioned_table / view / materialized_view
}

const dumpFetchRows = 10000

type dumpTable struct {
	Schema      string
	Name        string
	Kind        string // r / p
	Persistence string
	PartitionBy string
	Comment     string
}

type dumpColumn struct {
	Name      string
	Type      string
	Nullable  bool
	Identity  string
	Generated string
	Default   string
	Comment   string
}

type dumpSequence struct {
	OID         string
	Schema      string
	Name        string
	Type        string
	Start       string
	Increment   string
	Min         string
	Max         string
	Cache       string
	Cycle       string
	Dep         string // a=owned serial, i=identity
	OwnerSchema string
	OwnerTable  string
	OwnerColumn string
}

type dumpView struct {
	Schema  string
	Name    string
	Kind    string
	Def     string
	Comment string
}

type dump struct {
	ctx      context.Context
	conn     driver.Connection
	w        *bufio.Writer
	opt      Options
	mode     ExportMode
	progress Progress
	whole    bool
	selected map[string]bool

	tables     []dumpTable
	tableByKey map[string]dumpTable
	columns    map[string][]dumpColumn
	sequences  []dumpSequence
	seqByOID   map[string]dumpSequence
	dataRows   int64
}

// ExportDatabase 导出整个数据库为可直接导入的 SQL 文件。
func ExportDatabase(ctx context.Context, conn driver.Connection, outPath string, opt Options, progress Progress) error {
	return exportDump(ctx, conn, outPath, opt, nil, progress)
}

// ExportObjects 导出选中的表/视图。视图只导出定义；表导出结构和数据。
func ExportObjects(ctx context.Context, conn driver.Connection, objects []DumpObject, outPath string, opt Options, progress Progress) error {
	if len(objects) == 0 {
		return &driver.ErrorInfo{Message: "请至少选择一个表或视图", Kind: "other"}
	}
	mode, err := opt.normalizedMode()
	if err != nil {
		return err
	}
	sel := make(map[string]bool, len(objects))
	hasTable := false
	for _, o := range objects {
		if o.Schema == "" || o.Name == "" {
			continue
		}
		sel[dumpKey(o.Schema, o.Name)] = true
		if o.Type == "" || o.Type == "table" || o.Type == "partitioned_table" {
			hasTable = true
		}
	}
	if len(sel) == 0 {
		return &driver.ErrorInfo{Message: "请至少选择一个表或视图", Kind: "other"}
	}
	if mode == ExportModeData && !hasTable {
		return &driver.ErrorInfo{Message: "仅数据导出至少需要选择一个表", Kind: "other"}
	}
	return exportDump(ctx, conn, outPath, opt, sel, progress)
}

func dumpKey(schema, name string) string { return schema + "\x00" + name }

func exportDump(ctx context.Context, conn driver.Connection, outPath string, opt Options, selected map[string]bool, progress Progress) error {
	mode, err := opt.normalizedMode()
	if err != nil {
		return err
	}
	if opt.BatchRows <= 0 {
		opt.BatchRows = 100
	}
	tmp := outPath + ".partial"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		_ = f.Close()
		if !ok {
			_ = os.Remove(tmp)
		}
	}()
	w := bufio.NewWriterSize(f, 256*1024)
	d := &dump{
		ctx: ctx, conn: conn, w: w, opt: opt, mode: mode, progress: progress,
		whole: selected == nil, selected: selected,
		tableByKey: map[string]dumpTable{}, columns: map[string][]dumpColumn{},
		seqByOID: map[string]dumpSequence{},
	}
	d.header()
	steps := []func() error{}
	if mode != ExportModeData {
		steps = append(steps, d.writeSchemas, d.writeExtensions, d.writeTypes)
	}
	// 数据模式也必须加载序列元数据与表列表，但 writeSequences 不输出 DDL。
	steps = append(steps, d.writeSequences)
	if mode != ExportModeData {
		steps = append(steps, d.writeTables, d.writePartitions, d.writeSequenceOwners)
	}
	if mode != ExportModeSchema {
		steps = append(steps, d.writeData, d.writeSequenceStates)
	}
	if mode != ExportModeData {
		steps = append(steps, d.writeFunctions, d.writeConstraints, d.writeIndexes, d.writeViews, d.writeTriggers)
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return err
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	// Windows 不允许 Rename 覆盖已存在的文件；先删除旧文件。
	_ = os.Remove(outPath)
	if err := os.Rename(tmp, outPath); err != nil {
		return err
	}
	ok = true
	if progress != nil {
		progress("export", d.dataRows, d.dataRows, true, nil)
	}
	return nil
}

func (d *dump) header() {
	fmt.Fprintf(d.w, "-- PgPilot database export\n")
	switch d.mode {
	case ExportModeSchema:
		fmt.Fprintf(d.w, "-- Mode: schema only (no table data)\n")
	case ExportModeData:
		fmt.Fprintf(d.w, "-- Mode: data only (target schema must already exist)\n")
	}
	fmt.Fprintf(d.w, "-- This file is intended for import through PgPilot or psql.\n")
	fmt.Fprintf(d.w, "SET client_encoding = 'UTF8';\n")
	fmt.Fprintf(d.w, "SET standard_conforming_strings = on;\n")
	fmt.Fprintf(d.w, "SET check_function_bodies = false;\n")
	fmt.Fprintf(d.w, "SET client_min_messages = warning;\n\n")
}

func (d *dump) rows(sql string, args []any, max int) ([][]*string, error) {
	st, err := d.conn.Query(d.ctx, sql, args, max)
	if err != nil {
		return nil, err
	}
	if st == nil {
		return nil, nil
	}
	if st.Error != nil {
		return nil, st.Error
	}
	return st.Rows, nil
}

func rowVal(row []*string, i int) string {
	if i < 0 || i >= len(row) || row[i] == nil {
		return ""
	}
	return *row[i]
}

func quoteLit(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func (d *dump) writef(format string, args ...any) { _, _ = fmt.Fprintf(d.w, format, args...) }

func (d *dump) writeSchemas() error {
	rows, err := d.rows(`
		SELECT nspname FROM pg_namespace
		WHERE nspname NOT LIKE 'pg\_%' AND nspname <> 'information_schema'
		ORDER BY nspname`, nil, 10000)
	if err != nil {
		return err
	}
	for _, r := range rows {
		s := rowVal(r, 0)
		if s == "" || s == "public" {
			continue
		}
		d.writef("CREATE SCHEMA IF NOT EXISTS %s;\n", quoteIdent(s))
	}
	d.writef("\n")
	return nil
}

func (d *dump) writeExtensions() error {
	rows, err := d.rows(`SELECT extname FROM pg_extension WHERE extname <> 'plpgsql' ORDER BY extname`, nil, 1000)
	if err != nil {
		return err
	}
	for _, r := range rows {
		name := rowVal(r, 0)
		if name == "" {
			continue
		}
		d.writef("CREATE EXTENSION IF NOT EXISTS %s;\n", quoteIdent(name))
	}
	d.writef("\n")
	return nil
}

func (d *dump) writeTypes() error {
	// 枚举。
	rows, err := d.rows(`
		SELECT n.nspname, t.typname,
		       string_agg(quote_literal(e.enumlabel), ', ' ORDER BY e.enumsortorder)
		FROM pg_type t
		JOIN pg_namespace n ON n.oid = t.typnamespace
		JOIN pg_enum e ON e.enumtypid = t.oid
		WHERE t.typtype = 'e'
		  AND n.nspname NOT LIKE 'pg\_%' AND n.nspname <> 'information_schema'
		  AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_type'::regclass
		                  AND d.objid = t.oid AND d.deptype = 'e')
		GROUP BY n.nspname, t.typname
		ORDER BY n.nspname, t.typname`, nil, 10000)
	if err != nil {
		return err
	}
	for _, r := range rows {
		d.writef("CREATE TYPE %s AS ENUM (%s);\n", quoteIdent(rowVal(r, 0))+"."+quoteIdent(rowVal(r, 1)), rowVal(r, 2))
	}

	// 域。
	rows, err = d.rows(`
		SELECT n.nspname, t.typname, t.oid::text,
		       format_type(t.typbasetype, t.typtypmod),
		       COALESCE(t.typdefault, ''), t.typnotnull::text
		FROM pg_type t
		JOIN pg_namespace n ON n.oid = t.typnamespace
		WHERE t.typtype = 'd'
		  AND n.nspname NOT LIKE 'pg\_%' AND n.nspname <> 'information_schema'
		  AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_type'::regclass
		                  AND d.objid = t.oid AND d.deptype = 'e')
		ORDER BY n.nspname, t.typname`, nil, 10000)
	if err != nil {
		return err
	}
	for _, r := range rows {
		full := quoteIdent(rowVal(r, 0)) + "." + quoteIdent(rowVal(r, 1))
		d.writef("CREATE DOMAIN %s AS %s", full, rowVal(r, 3))
		if rowVal(r, 4) != "" {
			d.writef(" DEFAULT %s", rowVal(r, 4))
		}
		if rowVal(r, 5) == "true" || rowVal(r, 5) == "t" {
			d.writef(" NOT NULL")
		}
		cons, _ := d.rows(`SELECT conname, pg_get_constraintdef(oid)
			FROM pg_constraint WHERE contypid = $1::oid ORDER BY conname`, []any{rowVal(r, 2)}, 1000)
		for _, c := range cons {
			d.writef(" CONSTRAINT %s %s", quoteIdent(rowVal(c, 0)), rowVal(c, 1))
		}
		d.writef(";\n")
	}

	// 用户定义复合类型（排除表的行类型）。
	rows, err = d.rows(`
		SELECT n.nspname, t.typname, a.attname, format_type(a.atttypid, a.atttypmod)
		FROM pg_type t
		JOIN pg_namespace n ON n.oid = t.typnamespace
		JOIN pg_class c ON c.oid = t.typrelid
		JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
		WHERE t.typtype = 'c' AND c.relkind = 'c'
		  AND n.nspname NOT LIKE 'pg\_%' AND n.nspname <> 'information_schema'
		  AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_type'::regclass
		                  AND d.objid = t.oid AND d.deptype = 'e')
		ORDER BY n.nspname, t.typname, a.attnum`, nil, 20000)
	if err != nil {
		return err
	}
	composites := map[string][]string{}
	var order []string
	for _, r := range rows {
		key := quoteIdent(rowVal(r, 0)) + "." + quoteIdent(rowVal(r, 1))
		if _, ok := composites[key]; !ok {
			order = append(order, key)
		}
		composites[key] = append(composites[key], "    "+quoteIdent(rowVal(r, 2))+" "+rowVal(r, 3))
	}
	for _, key := range order {
		d.writef("CREATE TYPE %s AS (\n%s\n);\n", key, strings.Join(composites[key], ",\n"))
	}
	d.writef("\n")
	return nil
}

func (d *dump) loadTables() error {
	if len(d.tableByKey) > 0 {
		return nil
	}
	rows, err := d.rows(`
		SELECT n.nspname, c.relname, c.relkind::text, c.relpersistence::text,
		       COALESCE(pg_get_partkeydef(c.oid), ''), COALESCE(obj_description(c.oid), '')
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind IN ('r','p') AND NOT c.relispartition
		  AND n.nspname NOT LIKE 'pg\_%' AND n.nspname <> 'information_schema'
		  AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_class'::regclass
		                  AND d.objid = c.oid AND d.deptype = 'e')
		ORDER BY n.nspname, c.relname`, nil, 10000)
	if err != nil {
		return err
	}
	for _, r := range rows {
		t := dumpTable{Schema: rowVal(r, 0), Name: rowVal(r, 1), Kind: rowVal(r, 2),
			Persistence: rowVal(r, 3), PartitionBy: rowVal(r, 4), Comment: rowVal(r, 5)}
		d.tables = append(d.tables, t)
		d.tableByKey[dumpKey(t.Schema, t.Name)] = t
	}
	return nil
}

func (d *dump) tableIncluded(t dumpTable) bool {
	if d.whole {
		return true
	}
	return d.selected[dumpKey(t.Schema, t.Name)]
}

func (d *dump) tableColumns(schema, table string) ([]dumpColumn, error) {
	key := dumpKey(schema, table)
	if cols, ok := d.columns[key]; ok {
		return cols, nil
	}
	rows, err := d.rows(`
		SELECT a.attname, format_type(a.atttypid, a.atttypmod), a.attnotnull,
		       a.attidentity::text, a.attgenerated::text,
		       COALESCE(pg_get_expr(ad.adbin, ad.adrelid), ''),
		       COALESCE(col_description(a.attrelid, a.attnum), '')
		FROM pg_attribute a
		JOIN pg_class c ON c.oid = a.attrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		LEFT JOIN pg_attrdef ad ON ad.adrelid = a.attrelid AND ad.adnum = a.attnum
		WHERE n.nspname = $1 AND c.relname = $2
		  AND a.attnum > 0 AND NOT a.attisdropped
		ORDER BY a.attnum`, []any{schema, table}, 10000)
	if err != nil {
		return nil, err
	}
	var out []dumpColumn
	for _, r := range rows {
		out = append(out, dumpColumn{Name: rowVal(r, 0), Type: rowVal(r, 1),
			Nullable: rowVal(r, 2) != "true" && rowVal(r, 2) != "t",
			Identity: rowVal(r, 3), Generated: rowVal(r, 4),
			Default: rowVal(r, 5), Comment: rowVal(r, 6)})
	}
	d.columns[key] = out
	return out, nil
}

func (d *dump) writeTables() error {
	if err := d.loadTables(); err != nil {
		return err
	}
	for _, t := range d.tables {
		if !d.tableIncluded(t) {
			continue
		}
		cols, err := d.tableColumns(t.Schema, t.Name)
		if err != nil {
			return err
		}
		if len(cols) == 0 {
			continue
		}
		unlogged := ""
		if t.Persistence == "u" {
			unlogged = "UNLOGGED "
		}
		d.writef("CREATE %sTABLE %s (\n", unlogged, quoteIdent(t.Schema)+"."+quoteIdent(t.Name))
		defs := make([]string, 0, len(cols))
		for _, c := range cols {
			def := "    " + quoteIdent(c.Name) + " " + c.Type
			switch c.Identity {
			case "a":
				def += " GENERATED ALWAYS AS IDENTITY"
			case "d":
				def += " GENERATED BY DEFAULT AS IDENTITY"
			default:
				if c.Generated == "s" {
					def += " GENERATED ALWAYS AS (" + c.Default + ") STORED"
				} else if c.Default != "" {
					def += " DEFAULT " + c.Default
				}
			}
			if !c.Nullable {
				def += " NOT NULL"
			}
			defs = append(defs, def)
		}
		d.writef("%s\n)", strings.Join(defs, ",\n"))
		if t.PartitionBy != "" {
			d.writef(" PARTITION BY %s", t.PartitionBy)
		}
		d.writef(";\n")
		if t.Comment != "" {
			d.writef("COMMENT ON TABLE %s IS %s;\n", quoteIdent(t.Schema)+"."+quoteIdent(t.Name),
				quoteLit(t.Comment))
		}
		for _, c := range cols {
			if c.Comment != "" {
				d.writef("COMMENT ON COLUMN %s.%s IS %s;\n",
					quoteIdent(t.Schema)+"."+quoteIdent(t.Name), quoteIdent(c.Name), quoteLit(c.Comment))
			}
		}
	}
	d.writef("\n")
	return nil
}

func (d *dump) writePartitions() error {
	rows, err := d.rows(`
		SELECT cn.nspname, cc.relname, pn.nspname, pc.relname,
		       pg_get_expr(cc.relpartbound, cc.oid)
		FROM pg_inherits i
		JOIN pg_class cc ON cc.oid = i.inhrelid
		JOIN pg_namespace cn ON cn.oid = cc.relnamespace
		JOIN pg_class pc ON pc.oid = i.inhparent
		JOIN pg_namespace pn ON pn.oid = pc.relnamespace
		WHERE cc.relispartition
		ORDER BY pn.nspname, pc.relname, cn.nspname, cc.relname`, nil, 20000)
	if err != nil {
		return err
	}
	included := map[string]bool{}
	for _, t := range d.tables {
		if d.tableIncluded(t) {
			included[dumpKey(t.Schema, t.Name)] = true
		}
	}
	added := true
	for added {
		added = false
		for _, r := range rows {
			childKey := dumpKey(rowVal(r, 0), rowVal(r, 1))
			parentKey := dumpKey(rowVal(r, 2), rowVal(r, 3))
			if included[childKey] || !included[parentKey] {
				continue
			}
			d.writef("CREATE TABLE %s PARTITION OF %s %s;\n",
				quoteIdent(rowVal(r, 0))+"."+quoteIdent(rowVal(r, 1)),
				quoteIdent(rowVal(r, 2))+"."+quoteIdent(rowVal(r, 3)), rowVal(r, 4))
			included[childKey] = true
			added = true
		}
	}
	d.writef("\n")
	return nil
}

func (d *dump) writeData() error {
	tables, err := d.dataTables()
	if err != nil {
		return err
	}
	for _, t := range tables {
		if !d.tableIncluded(t) {
			continue
		}
		cols, err := d.tableColumns(t.Schema, t.Name)
		if err != nil {
			return err
		}
		var names, selectCols []string
		override := false
		for _, c := range cols {
			if c.Generated != "" {
				continue
			}
			names = append(names, c.Name)
			selectCols = append(selectCols, quoteIdent(c.Name))
			if c.Identity != "" {
				override = true
			}
		}
		if len(names) == 0 {
			continue
		}
		target := quoteIdent(t.Schema) + "." + quoteIdent(t.Name)
		query := "SELECT " + strings.Join(selectCols, ", ") + " FROM " + target
		if err := d.streamTableData(t, target, names, query, override); err != nil {
			return err
		}
	}
	return nil
}

// dataTables 返回按外键依赖排序的待导出表，父表先于子表。
// 数据模式导入已有结构时外键已存在，顺序错误会导致导入失败。
// 循环依赖无法排序时保留原顺序并继续。
func (d *dump) dataTables() ([]dumpTable, error) {
	var list []dumpTable
	included := map[string]bool{}
	for _, t := range d.tables {
		if !d.tableIncluded(t) {
			continue
		}
		list = append(list, t)
		included[dumpKey(t.Schema, t.Name)] = true
	}
	if d.mode != ExportModeData || len(list) < 2 {
		return list, nil
	}
	rows, err := d.rows(`
		SELECT cn.nspname, cc.relname, pn.nspname, pc.relname
		FROM pg_constraint c
		JOIN pg_class cc ON cc.oid = c.conrelid
		JOIN pg_namespace cn ON cn.oid = cc.relnamespace
		JOIN pg_class pc ON pc.oid = c.confrelid
		JOIN pg_namespace pn ON pn.oid = pc.relnamespace
		WHERE c.contype = 'f'
		ORDER BY cn.nspname, cc.relname, pn.nspname, pc.relname`, nil, 20000)
	if err != nil {
		return nil, err
	}
	deps := map[string][]string{}
	for _, r := range rows {
		child := dumpKey(rowVal(r, 0), rowVal(r, 1))
		parent := dumpKey(rowVal(r, 2), rowVal(r, 3))
		if child == parent || !included[child] || !included[parent] {
			continue
		}
		deps[child] = append(deps[child], parent)
	}
	visited := map[string]bool{}
	visiting := map[string]bool{}
	cycle := false
	byKey := map[string]dumpTable{}
	for _, t := range list {
		byKey[dumpKey(t.Schema, t.Name)] = t
	}
	ordered := make([]dumpTable, 0, len(list))
	var visit func(string)
	visit = func(k string) {
		if visiting[k] {
			cycle = true
			return
		}
		if visited[k] {
			return
		}
		visiting[k] = true
		for _, dep := range deps[k] {
			visit(dep)
		}
		visiting[k] = false
		visited[k] = true
		if t, ok := byKey[k]; ok {
			ordered = append(ordered, t)
		}
	}
	for _, t := range list {
		visit(dumpKey(t.Schema, t.Name))
	}
	if cycle || len(ordered) != len(list) {
		return list, nil
	}
	return ordered, nil
}

func (d *dump) streamTableData(t dumpTable, target string, names []string, query string, override bool) error {
	sess, err := d.conn.Session(d.ctx)
	if err != nil {
		return err
	}
	defer sess.Close()
	if err := sess.SetAutoCommit(false); err != nil {
		return err
	}
	cursor := "pgpilot_dump_cursor"
	if _, err := sess.Exec(d.ctx, "DECLARE "+cursor+" CURSOR FOR "+query, 1, nil); err != nil {
		_ = sess.Rollback(d.ctx)
		return err
	}
	for {
		res, err := sess.Exec(d.ctx, fmt.Sprintf("FETCH %d FROM %s", dumpFetchRows, cursor), dumpFetchRows, nil)
		if err != nil {
			_ = sess.Rollback(d.ctx)
			return err
		}
		var st *driver.StatementResult
		if res != nil && len(res.Statements) > 0 {
			st = &res.Statements[0]
		}
		if st == nil || len(st.Rows) == 0 {
			break
		}
		writeInsertsWith(d.w, target, names, st.Rows, d.opt.BatchRows, override)
		d.dataRows += int64(len(st.Rows))
		if d.progress != nil {
			d.progress("data", d.dataRows, -1, false, nil)
		}
		if len(st.Rows) < dumpFetchRows {
			break
		}
	}
	if _, err := sess.Exec(d.ctx, "CLOSE "+cursor, 1, nil); err != nil {
		_ = sess.Rollback(d.ctx)
		return err
	}
	return sess.Commit(d.ctx)
}

func writeInsertsWith(w *bufio.Writer, table string, names []string, rows [][]*string, batch int, override bool) {
	if batch <= 0 {
		batch = 100
	}
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = quoteIdent(n)
	}
	prefix := "INSERT INTO " + table + " (" + strings.Join(quoted, ", ") + ")"
	if override {
		prefix += " OVERRIDING SYSTEM VALUE"
	}
	prefix += " VALUES\n"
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

func (d *dump) writeSequences() error {
	rows, err := d.rows(`
		SELECT s.oid::text, n.nspname, s.relname, format_type(sq.seqtypid, NULL),
		       sq.seqstart::text, sq.seqincrement::text, sq.seqmin::text, sq.seqmax::text,
		       sq.seqcache::text, sq.seqcycle::text
		FROM pg_class s
		JOIN pg_namespace n ON n.oid = s.relnamespace
		JOIN pg_sequence sq ON sq.seqrelid = s.oid
		WHERE s.relkind = 'S'
		  AND n.nspname NOT LIKE 'pg\_%' AND n.nspname <> 'information_schema'
		ORDER BY n.nspname, s.relname`, nil, 20000)
	if err != nil {
		return err
	}
	for _, r := range rows {
		s := dumpSequence{OID: rowVal(r, 0), Schema: rowVal(r, 1), Name: rowVal(r, 2),
			Type: rowVal(r, 3), Start: rowVal(r, 4), Increment: rowVal(r, 5),
			Min: rowVal(r, 6), Max: rowVal(r, 7), Cache: rowVal(r, 8), Cycle: rowVal(r, 9)}
		d.sequences = append(d.sequences, s)
		d.seqByOID[s.OID] = s
	}
	depRows, err := d.rows(`
		SELECT d.objid::text, d.deptype::text, n.nspname, t.relname, a.attname
		FROM pg_depend d
		JOIN pg_class t ON t.oid = d.refobjid
		JOIN pg_namespace n ON n.oid = t.relnamespace
		JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum = d.refobjsubid
		WHERE d.classid = 'pg_class'::regclass AND d.refclassid = 'pg_class'::regclass
		  AND d.deptype IN ('a','i')`, nil, 20000)
	if err != nil {
		return err
	}
	ownerByOID := map[string]dumpSequence{}
	for _, r := range depRows {
		s := d.seqByOID[rowVal(r, 0)]
		s.Dep = rowVal(r, 1)
		s.OwnerSchema = rowVal(r, 2)
		s.OwnerTable = rowVal(r, 3)
		s.OwnerColumn = rowVal(r, 4)
		ownerByOID[s.OID] = s
	}
	for i := range d.sequences {
		if o, ok := ownerByOID[d.sequences[i].OID]; ok {
			d.sequences[i] = o
		}
	}
	if err := d.loadTables(); err != nil {
		return err
	}
	if d.mode == ExportModeData {
		return nil
	}
	for _, s := range d.sequences {
		if s.Dep == "i" {
			continue // identity sequence 由列自动创建
		}
		if !d.whole && s.OwnerTable != "" {
			if !d.selected[dumpKey(s.OwnerSchema, s.OwnerTable)] {
				continue
			}
		}
		d.writef("CREATE SEQUENCE %s AS %s INCREMENT %s MINVALUE %s MAXVALUE %s START %s",
			quoteIdent(s.Schema)+"."+quoteIdent(s.Name), s.Type, s.Increment, s.Min, s.Max, s.Start)
		if s.Cache != "" && s.Cache != "1" {
			d.writef(" CACHE %s", s.Cache)
		}
		if s.Cycle == "true" || s.Cycle == "t" {
			d.writef(" CYCLE")
		}
		d.writef(";\n")
	}
	d.writef("\n")
	return nil
}

func (d *dump) writeSequenceOwners() error {
	for _, s := range d.sequences {
		if s.Dep != "a" || s.OwnerTable == "" {
			continue
		}
		if !d.whole && !d.selected[dumpKey(s.OwnerSchema, s.OwnerTable)] {
			continue
		}
		d.writef("ALTER SEQUENCE %s OWNED BY %s.%s;\n",
			quoteIdent(s.Schema)+"."+quoteIdent(s.Name),
			quoteIdent(s.OwnerSchema)+"."+quoteIdent(s.OwnerTable), quoteIdent(s.OwnerColumn))
	}
	d.writef("\n")
	return nil
}

func (d *dump) writeSequenceStates() error {
	for _, s := range d.sequences {
		if !d.whole && s.OwnerTable == "" {
			continue
		}
		if !d.whole && !d.selected[dumpKey(s.OwnerSchema, s.OwnerTable)] {
			continue
		}
		rows, err := d.rows("SELECT last_value::text, is_called::text FROM "+quoteIdent(s.Schema)+"."+quoteIdent(s.Name), nil, 1)
		if err != nil || len(rows) == 0 {
			continue
		}
		last, called := rowVal(rows[0], 0), rowVal(rows[0], 1)
		if last == "" {
			continue
		}
		seq := quoteIdent(s.Schema) + "." + quoteIdent(s.Name)
		d.writef("SELECT pg_catalog.setval(%s, %s, %s);\n", quoteLit(seq), last, called)
	}
	d.writef("\n")
	return nil
}

func (d *dump) writeFunctions() error {
	if !d.whole {
		return nil
	}
	rows, err := d.rows(`
		SELECT pg_get_functiondef(p.oid)
		FROM pg_proc p
		JOIN pg_namespace n ON n.oid = p.pronamespace
		WHERE p.prokind IN ('f','p')
		  AND n.nspname NOT LIKE 'pg\_%' AND n.nspname <> 'information_schema'
		  AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_proc'::regclass
		                  AND d.objid = p.oid AND d.deptype = 'e')
		ORDER BY n.nspname, p.proname, p.oid`, nil, 20000)
	if err != nil {
		return err
	}
	for _, r := range rows {
		def := strings.TrimSpace(rowVal(r, 0))
		if def == "" {
			continue
		}
		d.writef("%s\n\n", strings.TrimSuffix(def, ";")+";")
	}
	return nil
}

func (d *dump) writeConstraints() error {
	// 第一遍先加主键/唯一/检查/排他约束，第二遍再加外键，
	// 否则按表名排序时先导出的外键可能引用尚未建立主键的表。
	for pass := 0; pass < 2; pass++ {
		for _, t := range d.tables {
			if !d.tableIncluded(t) {
				continue
			}
			rows, err := d.rows(`
				SELECT c.conname, c.contype::text, pg_get_constraintdef(c.oid),
				       pn.nspname, pc.relname
				FROM pg_constraint c
				JOIN pg_class t ON t.oid = c.conrelid
				JOIN pg_namespace n ON n.oid = t.relnamespace
				LEFT JOIN pg_class pc ON pc.oid = c.confrelid
				LEFT JOIN pg_namespace pn ON pn.oid = pc.relnamespace
				WHERE n.nspname = $1 AND t.relname = $2
				  AND c.contype IN ('p','u','c','f','x') AND c.conislocal
				ORDER BY c.conname`, []any{t.Schema, t.Name}, 10000)
			if err != nil {
				return err
			}
			for _, r := range rows {
				isFK := rowVal(r, 1) == "f"
				if (pass == 0 && isFK) || (pass == 1 && !isFK) {
					continue
				}
				if isFK && !d.whole {
					if !d.selected[dumpKey(rowVal(r, 3), rowVal(r, 4))] {
						continue
					}
				}
				d.writef("ALTER TABLE %s ADD CONSTRAINT %s %s;\n",
					quoteIdent(t.Schema)+"."+quoteIdent(t.Name), quoteIdent(rowVal(r, 0)), rowVal(r, 2))
			}
		}
	}
	d.writef("\n")
	return nil
}

func (d *dump) writeIndexes() error {
	for _, t := range d.tables {
		if !d.tableIncluded(t) {
			continue
		}
		rows, err := d.rows(`
			SELECT pg_get_indexdef(ix.indexrelid)
			FROM pg_index ix
			JOIN pg_class tbl ON tbl.oid = ix.indrelid
			JOIN pg_namespace n ON n.oid = tbl.relnamespace
			LEFT JOIN pg_constraint c ON c.conindid = ix.indexrelid
			WHERE n.nspname = $1 AND tbl.relname = $2 AND c.oid IS NULL
			  AND NOT ix.indisprimary
			ORDER BY ix.indexrelid::regclass::text`, []any{t.Schema, t.Name}, 10000)
		if err != nil {
			return err
		}
		for _, r := range rows {
			def := strings.TrimSpace(rowVal(r, 0))
			if def != "" {
				d.writef("%s;\n", strings.TrimSuffix(def, ";"))
			}
		}
	}
	d.writef("\n")
	return nil
}

func (d *dump) writeViews() error {
	rows, err := d.rows(`
		SELECT n.nspname, c.relname, c.relkind::text, pg_get_viewdef(c.oid, true),
		       COALESCE(obj_description(c.oid), ''), c.oid::text
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind IN ('v','m')
		  AND n.nspname NOT LIKE 'pg\_%' AND n.nspname <> 'information_schema'
		  AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_class'::regclass
		                  AND d.objid = c.oid AND d.deptype = 'e')
		ORDER BY n.nspname, c.relname`, nil, 10000)
	if err != nil {
		return err
	}
	views := map[string]dumpView{}
	oidToKey := map[string]string{}
	for _, r := range rows {
		key := dumpKey(rowVal(r, 0), rowVal(r, 1))
		if !d.whole && !d.selected[key] {
			continue
		}
		views[key] = dumpView{Schema: rowVal(r, 0), Name: rowVal(r, 1), Kind: rowVal(r, 2),
			Def: strings.TrimSpace(rowVal(r, 3)), Comment: rowVal(r, 4)}
		oidToKey[rowVal(r, 5)] = key
	}
	if len(views) == 0 {
		return nil
	}
	// 视图依赖拓扑排序：被引用的视图先创建。
	edges := map[string][]string{}
	depRows, err := d.rows(`
		SELECT v.oid::text, d.refobjid::text
		FROM pg_rewrite rw
		JOIN pg_class v ON v.oid = rw.ev_class
		JOIN pg_depend d ON d.objid = rw.oid AND d.refclassid = 'pg_class'::regclass
		WHERE v.relkind IN ('v','m') AND d.refobjid <> v.oid`, nil, 50000)
	if err == nil {
		for _, r := range depRows {
			from, ok1 := oidToKey[rowVal(r, 0)]
			to, ok2 := oidToKey[rowVal(r, 1)]
			if ok1 && ok2 {
				edges[from] = append(edges[from], to)
			}
		}
	}
	visited := map[string]bool{}
	visiting := map[string]bool{}
	var ordered []string
	var visit func(string)
	visit = func(k string) {
		if visited[k] || visiting[k] {
			return
		}
		visiting[k] = true
		for _, dep := range edges[k] {
			visit(dep)
		}
		visiting[k] = false
		visited[k] = true
		ordered = append(ordered, k)
	}
	keys := make([]string, 0, len(views))
	for k := range views {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		visit(k)
	}
	for _, k := range ordered {
		v := views[k]
		target := quoteIdent(v.Schema) + "." + quoteIdent(v.Name)
		if v.Kind == "m" {
			if d.mode == ExportModeSchema {
				d.writef("CREATE MATERIALIZED VIEW %s AS\n%s\nWITH NO DATA;\n", target, strings.TrimSuffix(v.Def, ";"))
			} else {
				d.writef("CREATE MATERIALIZED VIEW %s AS\n%s\nWITH DATA;\n", target, strings.TrimSuffix(v.Def, ";"))
			}
		} else {
			d.writef("CREATE VIEW %s AS\n%s;\n", target, strings.TrimSuffix(v.Def, ";"))
		}
		if v.Comment != "" {
			d.writef("COMMENT ON %s %s IS %s;\n", map[string]string{"v": "VIEW", "m": "MATERIALIZED VIEW"}[v.Kind], target, quoteLit(v.Comment))
		}
	}
	d.writef("\n")
	return nil
}

func (d *dump) writeTriggers() error {
	if !d.whole {
		return nil
	}
	for _, t := range d.tables {
		if !d.tableIncluded(t) {
			continue
		}
		rows, err := d.rows(`
			SELECT pg_get_triggerdef(tg.oid)
			FROM pg_trigger tg
			JOIN pg_class c ON c.oid = tg.tgrelid
			JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE n.nspname = $1 AND c.relname = $2 AND NOT tg.tgisinternal
			ORDER BY tg.tgname`, []any{t.Schema, t.Name}, 10000)
		if err != nil {
			return err
		}
		for _, r := range rows {
			def := strings.TrimSpace(rowVal(r, 0))
			if def != "" {
				d.writef("%s;\n", strings.TrimSuffix(def, ";"))
			}
		}
	}
	return nil
}
