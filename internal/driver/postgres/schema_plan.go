package postgres

import (
	"fmt"
	"strings"

	"github.com/pgpilot/pgpilot/internal/driver"
)

func validationf(format string, args ...any) error {
	return &driver.ErrorInfo{Kind: "validation", Message: fmt.Sprintf(format, args...)}
}

func validateIdent(name string) error {
	if name == "" {
		return validationf("标识符不能为空")
	}
	if len([]byte(name)) > 63 {
		return validationf("标识符过长（最多 63 字节）: %s", name)
	}
	if strings.ContainsAny(name, "\x00\n\r") {
		return validationf("标识符包含非法字符: %q", name)
	}
	return nil
}

func validateTypeText(t string) error {
	t = strings.TrimSpace(t)
	if t == "" {
		return validationf("列类型不能为空")
	}
	if len([]byte(t)) > 200 {
		return validationf("列类型过长: %s", t)
	}
	if strings.ContainsAny(t, ";\x00\n\r") || strings.Contains(t, "--") || strings.Contains(t, "/*") || strings.Contains(t, "*/") {
		return validationf("列类型包含非法字符: %s", t)
	}
	return nil
}

func validateExpr(expr string) error {
	if strings.ContainsAny(expr, ";\x00") {
		return validationf("表达式不能包含分号或 NUL: %s", expr)
	}
	return nil
}

func tableSQL(schema, table string) string {
	return quoteIdent(schema) + "." + quoteIdent(table)
}

func quoteIdents(names []string) string {
	parts := make([]string, 0, len(names))
	for _, n := range names {
		parts = append(parts, quoteIdent(n))
	}
	return strings.Join(parts, ", ")
}

func validateNamesUnique(names []string, what string) error {
	seen := map[string]bool{}
	for _, n := range names {
		if err := validateIdent(n); err != nil {
			return err
		}
		if seen[n] {
			return validationf("%s重复: %s", what, n)
		}
		seen[n] = true
	}
	return nil
}

func inList(list []string, target string) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}

// planChanges 是纯 DDL 规划器：不访问数据库，便于单元测试。
func planChanges(current *driver.TableStructure, req driver.TableChangeRequest) (*driver.TableChangePreview, error) {
	if req.NewTable != nil {
		return planNewTable(req.Schema, req.NewTable)
	}
	if current == nil {
		return nil, validationf("缺少当前表结构")
	}
	schema := req.Schema
	if schema == "" {
		schema = current.Schema
	}
	table := req.Table
	if table == "" {
		table = current.Table
	}
	if err := validateIdent(schema); err != nil {
		return nil, err
	}
	if err := validateIdent(table); err != nil {
		return nil, err
	}
	tq := tableSQL(schema, table)
	preview := &driver.TableChangePreview{
		Statements: []driver.DDLStatement{},
		Warnings:   []driver.ChangeWarning{},
	}
	warn := func(level, msg string) {
		preview.Warnings = append(preview.Warnings, driver.ChangeWarning{Level: level, Message: msg})
	}
	hasBody := len(req.Columns) > 0 || len(req.Indexes) > 0 || len(req.Constraints) > 0

	if req.DropTable {
		if hasBody || req.Truncate || req.RenameTable != "" {
			return nil, validationf("删除表不能与其他变更同时提交")
		}
		preview.Destructive = true
		preview.Statements = append(preview.Statements, driver.DDLStatement{
			SQL:         "DROP TABLE " + tq,
			Description: "删除表 " + table,
			Destructive: true,
		})
		warn("warn", "将永久删除表及全部数据，且不可恢复")
		return preview, nil
	}
	if req.Truncate {
		if hasBody || req.RenameTable != "" {
			return nil, validationf("清空表不能与其他变更同时提交")
		}
		sql := "TRUNCATE TABLE " + tq
		if req.RestartIdentity {
			sql += " RESTART IDENTITY"
		}
		preview.Destructive = true
		preview.Statements = append(preview.Statements, driver.DDLStatement{
			SQL:         sql,
			Description: "清空表 " + table,
			Destructive: true,
		})
		warn("warn", "将删除表中全部数据，且不可恢复")
		return preview, nil
	}
	if !hasBody && req.RenameTable == "" {
		return nil, validationf("没有可应用的变更")
	}

	cur := make(map[string]*driver.ColumnStructure, len(current.Columns))
	for i := range current.Columns {
		cur[current.Columns[i].Name] = &current.Columns[i]
	}
	targets := make(map[string]bool, len(current.Columns))
	for _, c := range current.Columns {
		targets[c.Name] = true
	}
	touched := map[string]bool{}

	type colPlan struct {
		ch     driver.ColumnChange
		cur    *driver.ColumnStructure
		target string
	}
	var plans []colPlan

	for _, ch := range req.Columns {
		action := strings.ToLower(strings.TrimSpace(ch.Action))
		switch action {
		case "add":
			if err := validateIdent(ch.Name); err != nil {
				return nil, err
			}
			if targets[ch.Name] {
				return nil, validationf("列已存在: %s", ch.Name)
			}
			if strings.TrimSpace(ch.Type) == "" {
				return nil, validationf("新增列必须指定类型: %s", ch.Name)
			}
			if err := validateTypeText(ch.Type); err != nil {
				return nil, err
			}
			if ch.Default != nil && *ch.Default != "" {
				if err := validateExpr(*ch.Default); err != nil {
					return nil, err
				}
			}
			targets[ch.Name] = true
			touched[ch.Name] = true
			plans = append(plans, colPlan{ch: ch, target: ch.Name})
		case "drop":
			orig := ch.Original
			if orig == "" {
				orig = ch.Name
			}
			if err := validateIdent(orig); err != nil {
				return nil, err
			}
			c, ok := cur[orig]
			if !ok {
				return nil, validationf("列不存在: %s", orig)
			}
			if touched[orig] {
				return nil, validationf("同一列存在多个变更: %s", orig)
			}
			delete(targets, orig)
			touched[orig] = true
			plans = append(plans, colPlan{ch: ch, cur: c, target: orig})
		case "alter":
			orig := ch.Original
			if orig == "" {
				orig = ch.Name
			}
			if err := validateIdent(orig); err != nil {
				return nil, err
			}
			c, ok := cur[orig]
			if !ok {
				return nil, validationf("列不存在: %s", orig)
			}
			if touched[orig] {
				return nil, validationf("同一列存在多个变更: %s", orig)
			}
			target := ch.Name
			if target == "" {
				target = orig
			}
			if err := validateIdent(target); err != nil {
				return nil, err
			}
			if target != orig {
				if targets[target] {
					return nil, validationf("目标列名已存在: %s", target)
				}
				delete(targets, orig)
				targets[target] = true
			}
			if ch.Type != "" {
				if err := validateTypeText(ch.Type); err != nil {
					return nil, err
				}
			}
			if ch.Default != nil && *ch.Default != "" {
				if err := validateExpr(*ch.Default); err != nil {
					return nil, err
				}
			}
			if ch.Using != "" {
				if err := validateExpr(ch.Using); err != nil {
					return nil, err
				}
			}
			touched[orig] = true
			plans = append(plans, colPlan{ch: ch, cur: c, target: target})
		default:
			return nil, validationf("未知列操作: %s", ch.Action)
		}
	}

	// 索引/约束校验使用变更后的列集合。
	addedIndexNames := map[string]bool{}
	for _, ix := range req.Indexes {
		action := strings.ToLower(strings.TrimSpace(ix.Action))
		switch action {
		case "add":
			if ix.Name != "" {
				if err := validateIdent(ix.Name); err != nil {
					return nil, err
				}
				if hasIndex(current.Indexes, ix.Name) || addedIndexNames[ix.Name] {
					return nil, validationf("索引已存在: %s", ix.Name)
				}
				addedIndexNames[ix.Name] = true
			}
			if len(ix.Columns) == 0 {
				return nil, validationf("索引必须包含至少一个列")
			}
			if err := validateNamesUnique(ix.Columns, "索引列"); err != nil {
				return nil, err
			}
			for _, c := range ix.Columns {
				if !targets[c] {
					return nil, validationf("索引列不存在: %s", c)
				}
			}
			if err := validateIndexMethod(ix.Method); err != nil {
				return nil, err
			}
			if ix.Where != "" {
				if err := validateExpr(ix.Where); err != nil {
					return nil, err
				}
			}
		case "drop":
			if ix.Name == "" {
				return nil, validationf("删除索引必须指定名称")
			}
			if err := validateIdent(ix.Name); err != nil {
				return nil, err
			}
			if !hasIndex(current.Indexes, ix.Name) {
				return nil, validationf("索引不存在: %s", ix.Name)
			}
		default:
			return nil, validationf("未知索引操作: %s", ix.Action)
		}
	}
	addedConstraintNames := map[string]bool{}
	for _, c := range req.Constraints {
		action := strings.ToLower(strings.TrimSpace(c.Action))
		switch action {
		case "add":
			if err := validateAddConstraint(c, schema, targets); err != nil {
				return nil, err
			}
			if hasConstraint(current.Constraints, c.Name) || addedConstraintNames[c.Name] {
				return nil, validationf("约束已存在: %s", c.Name)
			}
			addedConstraintNames[c.Name] = true
		case "drop":
			if c.Name == "" {
				return nil, validationf("删除约束必须指定名称")
			}
			if err := validateIdent(c.Name); err != nil {
				return nil, err
			}
			if !hasConstraint(current.Constraints, c.Name) {
				return nil, validationf("约束不存在: %s", c.Name)
			}
		default:
			return nil, validationf("未知约束操作: %s", c.Action)
		}
	}

	// 1) 先删索引/约束，避免列变更后 DROP INDEX 失败。
	for _, ix := range req.Indexes {
		if strings.EqualFold(ix.Action, "drop") {
			preview.Statements = append(preview.Statements, driver.DDLStatement{
				SQL:         "DROP INDEX " + quoteIdent(schema) + "." + quoteIdent(ix.Name),
				Description: "删除索引 " + ix.Name,
			})
			warn("info", "删除索引 "+ix.Name)
		}
	}
	for _, c := range req.Constraints {
		if strings.EqualFold(c.Action, "drop") {
			preview.Statements = append(preview.Statements, driver.DDLStatement{
				SQL:         "ALTER TABLE " + tq + " DROP CONSTRAINT " + quoteIdent(c.Name),
				Description: "删除约束 " + c.Name,
			})
			warn("info", "删除约束 "+c.Name)
		}
	}

	// 2) 删除列。
	for _, p := range plans {
		if !strings.EqualFold(p.ch.Action, "drop") {
			continue
		}
		preview.Statements = append(preview.Statements, driver.DDLStatement{
			SQL:         "ALTER TABLE " + tq + " DROP COLUMN " + quoteIdent(p.target),
			Description: "删除列 " + p.target,
			Destructive: true,
		})
		preview.Destructive = true
		warn("warn", "删除列 "+p.target+" 会丢失该列数据")
	}

	// 3) 修改/新增列。
	for _, p := range plans {
		action := strings.ToLower(strings.TrimSpace(p.ch.Action))
		if action == "drop" {
			continue
		}
		if action == "add" {
			def := quoteIdent(p.ch.Name) + " " + strings.TrimSpace(p.ch.Type)
			nullable := true
			if p.ch.Nullable != nil {
				nullable = *p.ch.Nullable
			}
			if !nullable {
				def += " NOT NULL"
			}
			if p.ch.Default != nil && *p.ch.Default != "" {
				def += " DEFAULT " + *p.ch.Default
			}
			if !nullable && (p.ch.Default == nil || *p.ch.Default == "") &&
				(current.RowEstimate > 0 || current.Stats.LiveTuples > 0) {
				warn("warn", "表已有数据，新增 NOT NULL 列且无默认值会失败: "+p.ch.Name)
			}
			preview.Statements = append(preview.Statements, driver.DDLStatement{
				SQL:         "ALTER TABLE " + tq + " ADD COLUMN " + def,
				Description: "新增列 " + p.ch.Name,
			})
			if p.ch.Comment != nil && *p.ch.Comment != "" {
				preview.Statements = append(preview.Statements, driver.DDLStatement{
					SQL:         "COMMENT ON COLUMN " + tq + "." + quoteIdent(p.ch.Name) + " IS " + quoteLiteral(*p.ch.Comment),
					Description: "设置列注释 " + p.ch.Name,
				})
			}
			continue
		}

		// alter
		if p.cur.Generated != "" && (p.ch.Type != "" || p.ch.Default != nil || p.ch.Nullable != nil) {
			return nil, validationf("生成列只能修改名称或注释: %s", p.cur.Name)
		}
		if p.cur.Identity != "" && p.ch.Default != nil {
			return nil, validationf("IDENTITY 列不支持设置默认值: %s", p.cur.Name)
		}

		changed := false
		name := p.cur.Name
		if p.target != p.cur.Name {
			preview.Statements = append(preview.Statements, driver.DDLStatement{
				SQL:         "ALTER TABLE " + tq + " RENAME COLUMN " + quoteIdent(p.cur.Name) + " TO " + quoteIdent(p.target),
				Description: "重命名列 " + p.cur.Name + " → " + p.target,
			})
			name = p.target
			changed = true
		}
		if p.ch.Type != "" && p.ch.Type != p.cur.DataType {
			using := p.ch.Using
			if using == "" {
				using = quoteIdent(name) + "::" + p.ch.Type
			}
			preview.Statements = append(preview.Statements, driver.DDLStatement{
				SQL:         "ALTER TABLE " + tq + " ALTER COLUMN " + quoteIdent(name) + " TYPE " + p.ch.Type + " USING " + using,
				Description: "修改列类型 " + name + " → " + p.ch.Type,
				Destructive: true,
			})
			preview.Destructive = true
			warn("warn", "修改列类型可能重写整表并持有排他锁: "+name)
			changed = true
		}
		if p.ch.Nullable != nil && *p.ch.Nullable != p.cur.Nullable {
			if *p.ch.Nullable {
				preview.Statements = append(preview.Statements, driver.DDLStatement{
					SQL:         "ALTER TABLE " + tq + " ALTER COLUMN " + quoteIdent(name) + " DROP NOT NULL",
					Description: "允许列 " + name + " 为空",
				})
			} else {
				preview.Statements = append(preview.Statements, driver.DDLStatement{
					SQL:         "ALTER TABLE " + tq + " ALTER COLUMN " + quoteIdent(name) + " SET NOT NULL",
					Description: "设置列 " + name + " 非空",
				})
				warn("warn", "若列中已有 NULL，SET NOT NULL 将失败并整体回滚: "+name)
			}
			changed = true
		}
		if p.ch.Default != nil && *p.ch.Default != p.cur.Default {
			if *p.ch.Default == "" {
				preview.Statements = append(preview.Statements, driver.DDLStatement{
					SQL:         "ALTER TABLE " + tq + " ALTER COLUMN " + quoteIdent(name) + " DROP DEFAULT",
					Description: "删除列 " + name + " 默认值",
				})
			} else {
				preview.Statements = append(preview.Statements, driver.DDLStatement{
					SQL:         "ALTER TABLE " + tq + " ALTER COLUMN " + quoteIdent(name) + " SET DEFAULT " + *p.ch.Default,
					Description: "设置列 " + name + " 默认值",
				})
			}
			changed = true
		}
		if p.ch.Comment != nil && *p.ch.Comment != p.cur.Comment {
			commentSQL := "NULL"
			if *p.ch.Comment != "" {
				commentSQL = quoteLiteral(*p.ch.Comment)
			}
			preview.Statements = append(preview.Statements, driver.DDLStatement{
				SQL:         "COMMENT ON COLUMN " + tq + "." + quoteIdent(name) + " IS " + commentSQL,
				Description: "修改列注释 " + name,
			})
			changed = true
		}
		if !changed {
			return nil, validationf("列没有实际变更: %s", p.cur.Name)
		}
	}

	// 4) 新增约束/索引。
	for _, c := range req.Constraints {
		if !strings.EqualFold(c.Action, "add") {
			continue
		}
		sql, err := buildAddConstraint(tq, schema, c)
		if err != nil {
			return nil, err
		}
		preview.Statements = append(preview.Statements, driver.DDLStatement{
			SQL:         sql,
			Description: "新增约束 " + c.Name,
		})
	}
	for _, ix := range req.Indexes {
		if !strings.EqualFold(ix.Action, "add") {
			continue
		}
		sql, err := buildCreateIndex(tq, schema, ix)
		if err != nil {
			return nil, err
		}
		preview.Statements = append(preview.Statements, driver.DDLStatement{
			SQL:         sql,
			Description: "创建索引 " + ix.Name,
		})
		warn("info", "创建索引会在写入时持有锁；大表请避开业务高峰")
	}

	if req.RenameTable != "" {
		if err := validateIdent(req.RenameTable); err != nil {
			return nil, err
		}
		preview.Statements = append(preview.Statements, driver.DDLStatement{
			SQL:         "ALTER TABLE " + tq + " RENAME TO " + quoteIdent(req.RenameTable),
			Description: "重命名表 " + table + " → " + req.RenameTable,
			Destructive: true,
		})
		preview.Destructive = true
		warn("warn", "表重命名会破坏依赖旧名称的查询/脚本")
	}
	return preview, nil
}

func planNewTable(schema string, spec *driver.NewTableSpec) (*driver.TableChangePreview, error) {
	if spec == nil {
		return nil, validationf("缺少新表定义")
	}
	if err := validateIdent(schema); err != nil {
		return nil, err
	}
	if err := validateIdent(spec.Name); err != nil {
		return nil, err
	}
	if len(spec.Columns) == 0 {
		return nil, validationf("新表至少需要一列")
	}
	preview := &driver.TableChangePreview{Statements: []driver.DDLStatement{}, Warnings: []driver.ChangeWarning{}}
	columns := make(map[string]bool, len(spec.Columns))
	defs := make([]string, 0, len(spec.Columns)+1)
	for _, c := range spec.Columns {
		if err := validateIdent(c.Name); err != nil {
			return nil, err
		}
		if columns[c.Name] {
			return nil, validationf("列名重复: %s", c.Name)
		}
		columns[c.Name] = true
		if err := validateTypeText(c.Type); err != nil {
			return nil, err
		}
		def := quoteIdent(c.Name) + " " + strings.TrimSpace(c.Type)
		if !c.Nullable {
			def += " NOT NULL"
		}
		if strings.TrimSpace(c.Default) != "" {
			if err := validateExpr(c.Default); err != nil {
				return nil, err
			}
			def += " DEFAULT " + c.Default
		}
		defs = append(defs, def)
	}
	if len(spec.PrimaryKey) > 0 {
		if err := validateNamesUnique(spec.PrimaryKey, "主键列"); err != nil {
			return nil, err
		}
		for _, c := range spec.PrimaryKey {
			if !columns[c] {
				return nil, validationf("主键列不存在: %s", c)
			}
		}
		defs = append(defs, "CONSTRAINT "+quoteIdent(spec.Name+"_pkey")+" PRIMARY KEY ("+quoteIdents(spec.PrimaryKey)+")")
	}
	tq := tableSQL(schema, spec.Name)
	preview.Statements = append(preview.Statements, driver.DDLStatement{
		SQL:         "CREATE TABLE " + tq + " (\n  " + strings.Join(defs, ",\n  ") + "\n)",
		Description: "创建表 " + spec.Name,
	})
	if spec.Comment != "" {
		preview.Statements = append(preview.Statements, driver.DDLStatement{
			SQL:         "COMMENT ON TABLE " + tq + " IS " + quoteLiteral(spec.Comment),
			Description: "设置表注释",
		})
	}
	for _, c := range spec.Columns {
		if c.Comment != "" {
			preview.Statements = append(preview.Statements, driver.DDLStatement{
				SQL:         "COMMENT ON COLUMN " + tq + "." + quoteIdent(c.Name) + " IS " + quoteLiteral(c.Comment),
				Description: "设置列注释 " + c.Name,
			})
		}
	}
	for _, ix := range spec.Indexes {
		if ix.Action != "" && !strings.EqualFold(ix.Action, "add") {
			return nil, validationf("新表索引只支持 add 操作")
		}
		if err := validateNamesUnique(ix.Columns, "索引列"); err != nil {
			return nil, err
		}
		for _, c := range ix.Columns {
			if !columns[c] {
				return nil, validationf("索引列不存在: %s", c)
			}
		}
		if err := validateIndexMethod(ix.Method); err != nil {
			return nil, err
		}
		if ix.Where != "" {
			if err := validateExpr(ix.Where); err != nil {
				return nil, err
			}
		}
		sql, err := buildCreateIndex(tq, schema, ix)
		if err != nil {
			return nil, err
		}
		preview.Statements = append(preview.Statements, driver.DDLStatement{
			SQL:         sql,
			Description: "创建索引 " + ix.Name,
		})
	}
	return preview, nil
}

func validateAddConstraint(c driver.ConstraintChange, schema string, targets map[string]bool) error {
	if err := validateIdent(c.Name); err != nil {
		return err
	}
	typ := strings.ToLower(strings.TrimSpace(c.Type))
	switch typ {
	case "p", "u":
		if len(c.Columns) == 0 {
			return validationf("主键/唯一约束必须指定列")
		}
		if err := validateNamesUnique(c.Columns, "约束列"); err != nil {
			return err
		}
		for _, col := range c.Columns {
			if !targets[col] {
				return validationf("约束列不存在: %s", col)
			}
		}
	case "f":
		if len(c.Columns) == 0 || c.ForeignTable == "" || len(c.ForeignColumns) == 0 {
			return validationf("外键必须指定本地列、外部表与外部列")
		}
		if len(c.Columns) != len(c.ForeignColumns) {
			return validationf("外键本地列与外部列数量不一致")
		}
		if err := validateNamesUnique(c.Columns, "外键本地列"); err != nil {
			return err
		}
		if err := validateNamesUnique(c.ForeignColumns, "外键外部列"); err != nil {
			return err
		}
		for _, col := range c.Columns {
			if !targets[col] {
				return validationf("外键本地列不存在: %s", col)
			}
		}
		if err := validateIdent(c.ForeignTable); err != nil {
			return err
		}
		fs := c.ForeignSchema
		if fs == "" {
			fs = schema
		}
		if err := validateIdent(fs); err != nil {
			return err
		}
		for _, a := range []string{c.OnDelete, c.OnUpdate} {
			if a == "" {
				continue
			}
			switch strings.ToUpper(strings.TrimSpace(a)) {
			case "NO ACTION", "RESTRICT", "CASCADE", "SET NULL", "SET DEFAULT":
			default:
				return validationf("非法外键动作: %s", a)
			}
		}
	case "c":
		if strings.TrimSpace(c.CheckExpr) == "" {
			return validationf("CHECK 约束必须指定表达式")
		}
		if err := validateExpr(c.CheckExpr); err != nil {
			return err
		}
		if c.Deferrable {
			return validationf("CHECK 约束不支持 DEFERRABLE")
		}
	default:
		return validationf("未知约束类型: %s", c.Type)
	}
	return nil
}

func buildAddConstraint(tq, schema string, c driver.ConstraintChange) (string, error) {
	typ := strings.ToLower(strings.TrimSpace(c.Type))
	var def string
	switch typ {
	case "p":
		def = "PRIMARY KEY (" + quoteIdents(c.Columns) + ")"
	case "u":
		def = "UNIQUE (" + quoteIdents(c.Columns) + ")"
	case "f":
		fs := c.ForeignSchema
		if fs == "" {
			fs = schema
		}
		def = "FOREIGN KEY (" + quoteIdents(c.Columns) + ") REFERENCES " +
			tableSQL(fs, c.ForeignTable) + " (" + quoteIdents(c.ForeignColumns) + ")"
		if c.OnDelete != "" {
			def += " ON DELETE " + strings.ToUpper(strings.TrimSpace(c.OnDelete))
		}
		if c.OnUpdate != "" {
			def += " ON UPDATE " + strings.ToUpper(strings.TrimSpace(c.OnUpdate))
		}
	case "c":
		def = "CHECK (" + c.CheckExpr + ")"
	default:
		return "", validationf("未知约束类型: %s", c.Type)
	}
	if c.Deferrable {
		def += " DEFERRABLE"
	}
	return "ALTER TABLE " + tq + " ADD CONSTRAINT " + quoteIdent(c.Name) + " " + def, nil
}

func validateIndexMethod(method string) error {
	m := strings.ToLower(strings.TrimSpace(method))
	if m == "" {
		return nil
	}
	switch m {
	case "btree", "hash", "gin", "gist", "brin", "spgist":
		return nil
	}
	return validationf("不支持的索引方法: %s", method)
}

func buildCreateIndex(tq, schema string, ix driver.IndexChange) (string, error) {
	if err := validateNamesUnique(ix.Columns, "索引列"); err != nil {
		return "", err
	}
	method := strings.ToLower(strings.TrimSpace(ix.Method))
	if method == "" {
		method = "btree"
	}
	if err := validateIndexMethod(method); err != nil {
		return "", err
	}
	unique := ""
	if ix.Unique {
		unique = "UNIQUE "
	}
	name := ""
	if ix.Name != "" {
		if err := validateIdent(ix.Name); err != nil {
			return "", err
		}
		name = quoteIdent(ix.Name) + " "
	}
	where := ""
	if strings.TrimSpace(ix.Where) != "" {
		if err := validateExpr(ix.Where); err != nil {
			return "", err
		}
		where = " WHERE " + ix.Where
	}
	return "CREATE " + unique + "INDEX " + name + "ON " + tq + " USING " + method +
		" (" + quoteIdents(ix.Columns) + ")" + where, nil
}

func hasIndex(indexes []driver.IndexInfo, name string) bool {
	for _, ix := range indexes {
		if ix.Name == name {
			return true
		}
	}
	return false
}

func hasConstraint(constraints []driver.ConstraintInfo, name string) bool {
	for _, c := range constraints {
		if c.Name == name {
			return true
		}
	}
	return false
}
