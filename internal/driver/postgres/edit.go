package postgres

import (
	"context"
	"fmt"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/pgpilot/pgpilot/internal/driver"
)

// Query 在池连接上执行无状态参数化查询。
func (c *pgConn) Query(ctx context.Context, sql string, args []any, maxRows int) (*driver.StatementResult, error) {
	if maxRows <= 0 {
		maxRows = DefaultMaxRows
	}
	if maxRows > MaxRowsLimit {
		maxRows = MaxRowsLimit
	}
	rows, err := c.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, wrapExecErr(err, sql)
	}
	defer rows.Close()

	sr := &driver.StatementResult{Type: "SELECT", TotalEstimate: -1}
	for _, f := range rows.FieldDescriptions() {
		sr.Columns = append(sr.Columns, driver.ColumnDesc{
			Name:     string(f.Name),
			DataType: c.typeName(f.DataTypeOID),
		})
	}
	for rows.Next() {
		if sr.RowCount >= maxRows {
			sr.Truncated = true
			break
		}
		raw := rows.RawValues()
		row := make([]*string, len(raw))
		for i, v := range raw {
			if v == nil {
				continue
			}
			val := string(v)
			row[i] = &val
		}
		sr.Rows = append(sr.Rows, row)
		sr.RowCount++
	}
	if err := rows.Err(); err != nil {
		return nil, wrapExecErr(err, sql)
	}
	return sr, nil
}

// tableColumns 缓存的列类型信息。
type tableColumn struct {
	Name     string
	TypeName string // 供 ::cast 的类型名（format_type 输出，如 character varying(10)）
}

// loadColumns 读取表列名与类型（无缓存，调用频率低）。
func (c *pgConn) loadColumns(ctx context.Context, schema, table string) ([]tableColumn, error) {
	rows, err := c.pool.Query(ctx, `
		SELECT a.attname, format_type(a.atttypid, a.atttypmod) AS typ
		FROM pg_attribute a
		JOIN pg_class c ON c.oid = a.attrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND c.relname = $2
		  AND a.attnum > 0 AND NOT a.attisdropped
		ORDER BY a.attnum`, schema, table)
	if err != nil {
		return nil, classifyError(err)
	}
	defer rows.Close()
	var cols []tableColumn
	for rows.Next() {
		var col tableColumn
		if err := rows.Scan(&col.Name, &col.TypeName); err != nil {
			return nil, classifyError(err)
		}
		cols = append(cols, col)
	}
	return cols, rows.Err()
}

func (c *pgConn) columnType(cols []tableColumn, name string) string {
	for _, col := range cols {
		if col.Name == name {
			return col.TypeName
		}
	}
	return "text"
}

// UpdateRows 将网格编辑提交为一组参数化语句，独立事务内执行。
// 任一语句失败则整体回滚，报告中定位首个失败操作。
func (c *pgConn) UpdateRows(ctx context.Context, table driver.TableRef, updates []driver.RowUpdate, deletes []driver.RowKey, inserts []driver.RowInsert) (*driver.UpdateRowsReport, error) {
	tbl := pgx.Identifier{table.Schema, table.Table}.Sanitize()

	cols, err := c.loadColumns(ctx, table.Schema, table.Table)
	if err != nil {
		return nil, err
	}
	if cols == nil {
		return nil, &driver.ErrorInfo{Message: fmt.Sprintf("表 %s.%s 不存在", table.Schema, table.Table), Kind: "other"}
	}

	// 主键列。
	pk, err := c.Meta().PrimaryKey(ctx, table.Schema, table.Table)
	if err != nil {
		return nil, err
	}
	if len(pk) == 0 {
		return nil, &driver.ErrorInfo{Message: "目标表没有主键，无法编辑", Kind: "other"}
	}
	pkTypes := make(map[string]string, len(pk))
	for _, p := range pk {
		pkTypes[p] = c.columnType(cols, p)
	}

	report := &driver.UpdateRowsReport{FailedIndex: -1}
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return nil, classifyError(err)
	}
	rollback := true
	defer func() {
		if rollback {
			_ = tx.Rollback(ctx)
		}
	}()

	fail := func(op string, idx int, err error) *driver.UpdateRowsReport {
		einfo := classifyError(err)
		var info *driver.ErrorInfo
		if e, ok := einfo.(*driver.ErrorInfo); ok {
			info = e
		} else {
			info = &driver.ErrorInfo{Message: err.Error(), Kind: "other"}
		}
		return &driver.UpdateRowsReport{
			FailedIndex: idx, FailedOp: op, FailedError: info,
		}
	}

	// 删除行。
	for i, key := range deletes {
		where, args, err := buildKeyWhere(key, pkTypes, 0)
		if err != nil {
			return fail("delete", i, err), nil
		}
		sql := "DELETE FROM " + tbl + " WHERE " + where
		ct, err := tx.Exec(ctx, sql, args...)
		if err != nil {
			return fail("delete", i, err), nil
		}
		report.Deleted += int(ct.RowsAffected())
	}

	// 更新行。
	for i, upd := range updates {
		typ := c.columnType(cols, upd.Column)
		set := pgx.Identifier{upd.Column}.Sanitize() + " = $1::" + typ
		// SET 已占用 $1：WHERE 从 $2 开始。
		where, kargs, err := buildKeyWhere(upd.Key, pkTypes, 1)
		if err != nil {
			return fail("update", i, err), nil
		}
		args := []any{upd.Value}
		args = append(args, kargs...)
		sql := "UPDATE " + tbl + " SET " + set + " WHERE " + where
		ct, err := tx.Exec(ctx, sql, args...)
		if err != nil {
			return fail("update", i, err), nil
		}
		report.Updated += int(ct.RowsAffected())
	}

	// 插入行。
	for i, ins := range inserts {
		var names, casts string
		var args []any
		first := true
		for col, val := range ins.Values {
			typ := c.columnType(cols, col)
			if !first {
				names += ", "
				casts += ", "
			}
			names += pgx.Identifier{col}.Sanitize()
			casts += fmt.Sprintf("$%d::%s", len(args)+1, typ)
			args = append(args, val)
			first = false
		}
		if first {
			continue // 空行跳过
		}
		sql := "INSERT INTO " + tbl + " (" + names + ") VALUES (" + casts + ")"
		ct, err := tx.Exec(ctx, sql, args...)
		if err != nil {
			return fail("insert", i, err), nil
		}
		report.Inserted += int(ct.RowsAffected())
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, classifyError(err)
	}
	rollback = false
	return report, nil
}

// buildKeyWhere 构造 "pk = $n::type AND ..." 子句（列顺序按主键定义序）。
// offset 为占位符起始偏移（0 基）；用于 UPDATE 中 SET 子句已占用 $1 的场景。
func buildKeyWhere(key driver.RowKey, pkTypes map[string]string, offset int) (string, []any, error) {
	var conds []string
	var args []any
	// 按列名排序遍历：保证生成的 SQL 与占位符顺序确定（可复现、可测试）。
	pkCols := make([]string, 0, len(pkTypes))
	for col := range pkTypes {
		pkCols = append(pkCols, col)
	}
	sort.Strings(pkCols)
	for _, col := range pkCols {
		typ := pkTypes[col]
		val, ok := key.Values[col]
		if !ok {
			return "", nil, fmt.Errorf("行定位缺少主键列 %s 的值", col)
		}
		args = append(args, val)
		conds = append(conds, fmt.Sprintf("%s = $%d::%s", quoteIdent(col), len(args)+offset, typ))
	}
	// 多主键按列名字符串序拼接不影响语义。
	where := conds[0]
	for _, c := range conds[1:] {
		where += " AND " + c
	}
	return where, args, nil
}

// quoteIdent 标识符安全引用。
func quoteIdent(s string) string {
	return pgx.Identifier{s}.Sanitize()
}

// UpdateRowsVia 测试辅助：直接执行给定 SQL（仅测试用）。
func (c *pgConn) UpdateRowsVia(ctx context.Context, schema, table, sql string, args []any) (int64, error) {
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	ct, err := tx.Exec(ctx, sql, args...)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return ct.RowsAffected(), nil
}
