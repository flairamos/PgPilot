package app

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/pgpilot/pgpilot/internal/driver"
	"github.com/pgpilot/pgpilot/internal/session"
)

// TreeService 对象浏览器服务（M-TREE 后端）。
type TreeService struct {
	a *App

	mu         sync.Mutex
	completion map[string]completionCacheEntry
}

type completionCacheEntry struct {
	meta *CompletionMeta
	at   time.Time
}

// NewTreeService 创建服务。
func NewTreeService(a *App) *TreeService {
	return &TreeService{a: a, completion: map[string]completionCacheEntry{}}
}

func (s *TreeService) meta(id, database string) (driver.MetadataReader, error) {
	mc, ok := s.a.SessMgr.GetConnection(session.ConnKey{ConnID: id, Database: database})
	if !ok {
		return nil, fmt.Errorf("连接未打开: %s/%s", id, database)
	}
	return mc.Conn.Meta(), nil
}

// Schemas 返回 schema 列表。按设置过滤系统 schema（public 始终在前）。
func (s *TreeService) Schemas(connId, database string) ([]string, error) {
	meta, err := s.meta(connId, database)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	all, err := meta.Schemas(ctx, database)
	if err != nil {
		return nil, err
	}
	if s.a.GetSettings().ShowSystemSchemas {
		return all, nil
	}
	var out []string
	for _, s := range all {
		if isSystemSchema(s) {
			continue
		}
		out = append(out, s)
	}
	return out, nil
}

func isSystemSchema(name string) bool {
	if name == "information_schema" {
		return true
	}
	return len(name) >= 3 && name[:3] == "pg_"
}

// Tables 返回 schema 下的表/视图等对象。
func (s *TreeService) Tables(connId, database, schema string) ([]driver.TableInfo, error) {
	meta, err := s.meta(connId, database)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return meta.Tables(ctx, schema)
}

// Columns 返回表/视图列定义。
func (s *TreeService) Columns(connId, database, schema, table string) ([]driver.ColumnInfo, error) {
	meta, err := s.meta(connId, database)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return meta.Columns(ctx, schema, table)
}

// Indexes 返回索引。
func (s *TreeService) Indexes(connId, database, schema, table string) ([]driver.IndexInfo, error) {
	meta, err := s.meta(connId, database)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return meta.Indexes(ctx, schema, table)
}

// Constraints 返回约束。
func (s *TreeService) Constraints(connId, database, schema, table string) ([]driver.ConstraintInfo, error) {
	meta, err := s.meta(connId, database)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return meta.Constraints(ctx, schema, table)
}

// Sequences 返回序列。
func (s *TreeService) Sequences(connId, database, schema string) ([]driver.SequenceInfo, error) {
	meta, err := s.meta(connId, database)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return meta.Sequences(ctx, schema)
}

// Functions 返回函数/存储过程。
func (s *TreeService) Functions(connId, database, schema string) ([]driver.FunctionInfo, error) {
	meta, err := s.meta(connId, database)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return meta.Functions(ctx, schema)
}

// Triggers 返回触发器。
func (s *TreeService) Triggers(connId, database, schema, table string) ([]driver.TriggerInfo, error) {
	meta, err := s.meta(connId, database)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return meta.Triggers(ctx, schema, table)
}

// DDL 生成对象 DDL。
func (s *TreeService) DDL(connId, database, schema, object string) (string, error) {
	meta, err := s.meta(connId, database)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return meta.DDL(ctx, schema, object)
}

// GenerateSQL 快捷生成 SQL 模板（F-T05）。
func (s *TreeService) GenerateSQL(connId, database, schema, table, kind string) (string, error) {
	meta, err := s.meta(connId, database)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cols, err := meta.Columns(ctx, schema, table)
	if err != nil {
		return "", err
	}
	tbl := fmt.Sprintf("%s.%s", quoteIdentForSQL(schema), quoteIdentForSQL(table))
	var colList, colVals string
	for i, c := range cols {
		if i > 0 {
			colList += ", "
			colVals += ", "
		}
		colList += quoteIdentForSQL(c.Name)
		colVals += "/*" + c.Name + "*/ ?"
	}
	if len(cols) == 0 {
		return "", fmt.Errorf("表 %s 没有可用列", table)
	}
	var pkCols []string
	if pk, err := meta.PrimaryKey(ctx, schema, table); err == nil && len(pk) > 0 {
		for _, p := range pk {
			pkCols = append(pkCols, quoteIdentForSQL(p)+" = ?")
		}
	}
	pkWhere := ""
	if len(pkCols) > 0 {
		pkWhere = joinAnd(pkCols)
	}
	if pkWhere == "" && (kind == "update" || kind == "delete") {
		return "", fmt.Errorf("表 %s 没有主键，无法生成安全的 %s 模板", table, strings.ToUpper(kind))
	}
	switch kind {
	case "select":
		return fmt.Sprintf("SELECT %s\nFROM %s\nWHERE /* 条件 */;\n", colList, tbl), nil
	case "insert":
		return fmt.Sprintf("INSERT INTO %s (%s)\nVALUES (%s);\n", tbl, colList, colVals), nil
	case "update":
		return fmt.Sprintf("UPDATE %s\nSET %s = /* 值 */ ?\nWHERE %s;\n", tbl, quoteIdentForSQL(cols[0].Name), pkWhere), nil
	case "delete":
		return fmt.Sprintf("DELETE FROM %s\nWHERE %s;\n", tbl, pkWhere), nil
	default:
		return "", fmt.Errorf("未知的 SQL 模板类型: %s", kind)
	}
}

func joinAnd(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += " AND "
		}
		out += p
	}
	return out
}

func quoteIdentForSQL(s string) string {
	return `"` + s + `"`
}

// NewDatabaseInput 新建数据库参数（F-T09）。
type NewDatabaseInput struct {
	Name     string `json:"name"`
	Owner    string `json:"owner,omitempty"`
	Encoding string `json:"encoding,omitempty"` // 可选，如 UTF8
}

// CreateDatabase 新建数据库（对连接的维护连接执行）。
func (s *TreeService) CreateDatabase(connId string, in NewDatabaseInput) error {
	if !validIdentifier(in.Name) {
		return fmt.Errorf("数据库名称不合法（仅允许字母、数字、下划线，且不能以数字开头）")
	}
	// 用该连接已打开的任意库执行（CREATE DATABASE 不能在事务内）。
	mc := s.anyOpenConnection(connId)
	if mc == nil {
		return fmt.Errorf("请先连接后再创建数据库")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	sql := fmt.Sprintf("CREATE DATABASE %s", quoteIdentForSQL(in.Name))
	if in.Owner != "" {
		sql += " OWNER " + quoteIdentForSQL(in.Owner)
	}
	if in.Encoding != "" {
		sql += " ENCODING " + sqlLiteral(in.Encoding)
	}
	if _, err := mc.Conn.Query(ctx, sql, nil, 0); err != nil {
		return err // PG 原始错误透传
	}
	return nil
}

// ListRoles 返回角色列表（新建库/Schema 的属主下拉）。
func (s *TreeService) ListRoles(connId, database string) ([]string, error) {
	mc, ok := s.a.SessMgr.GetConnection(session.ConnKey{ConnID: connId, Database: database})
	if !ok {
		return nil, fmt.Errorf("连接未打开")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := mc.Conn.Query(ctx, "SELECT rolname FROM pg_roles ORDER BY rolname", nil, 1000)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range res.Rows {
		if r[0] != nil {
			out = append(out, *r[0])
		}
	}
	return out, nil
}

// NewSchemaInput 新建 Schema 参数（F-T10）。
type NewSchemaInput struct {
	Database string `json:"database"`
	Name     string `json:"name"`
	Owner    string `json:"owner,omitempty"`
}

// CreateSchema 在指定数据库中新建 Schema。
func (s *TreeService) CreateSchema(connId string, in NewSchemaInput) error {
	if !validIdentifier(in.Name) {
		return fmt.Errorf("schema 名称不合法（仅允许字母、数字、下划线，且不能以数字开头）")
	}
	mc, ok := s.a.SessMgr.GetConnection(session.ConnKey{ConnID: connId, Database: in.Database})
	if !ok {
		return fmt.Errorf("请先打开数据库 %s", in.Database)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	sql := fmt.Sprintf("CREATE SCHEMA %s", quoteIdentForSQL(in.Name))
	if in.Owner != "" {
		sql += " AUTHORIZATION " + quoteIdentForSQL(in.Owner)
	}
	if _, err := mc.Conn.Query(ctx, sql, nil, 0); err != nil {
		return err // PG 原始错误透传
	}
	return nil
}

// CompletionColumn 补全用列定义。
type CompletionColumn struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// CompletionTable 补全用表。
type CompletionTable struct {
	Schema  string             `json:"schema"`
	Name    string             `json:"name"`
	Type    string             `json:"type"`
	Columns []CompletionColumn `json:"columns"`
}

// CompletionMeta 编辑器补全元数据（一次查询返回，缓存 5 分钟）。
type CompletionMeta struct {
	Tables    []CompletionTable `json:"tables"`
	Truncated bool              `json:"truncated"`
}

const completionCacheTTL = 5 * time.Minute
const completionRowLimit = 50000

// CompletionMeta 返回补全元数据：schema/表/列一次取回，避免逐表 IPC。
func (s *TreeService) CompletionMeta(connId, database string) (*CompletionMeta, error) {
	key := connId + "/" + database
	s.mu.Lock()
	if e, ok := s.completion[key]; ok && time.Since(e.at) < completionCacheTTL {
		s.mu.Unlock()
		return e.meta, nil
	}
	s.mu.Unlock()

	mc, ok := s.a.SessMgr.GetConnection(session.ConnKey{ConnID: connId, Database: database})
	if !ok {
		return nil, fmt.Errorf("连接未打开")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := mc.Conn.Query(ctx, `
		SELECT n.nspname, c.relname,
		       CASE c.relkind WHEN 'r' THEN 'table' WHEN 'v' THEN 'view'
		            WHEN 'm' THEN 'materialized_view' WHEN 'p' THEN 'partitioned_table'
		            WHEN 'f' THEN 'foreign_table' ELSE 'table' END AS ty,
		       a.attname, format_type(a.atttypid, a.atttypmod)
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_attribute a ON a.attrelid = c.oid
		WHERE c.relkind IN ('r','v','m','p','f')
		  AND a.attnum > 0 AND NOT a.attisdropped
		  AND ($1 = true OR (n.nspname NOT LIKE 'pg\_%' AND n.nspname <> 'information_schema'))
		ORDER BY n.nspname, c.relname, a.attnum
		LIMIT 50001`, []any{s.a.GetSettings().ShowSystemSchemas}, completionRowLimit+1)
	if err != nil {
		return nil, err
	}
	meta := &CompletionMeta{}
	curIdx := -1
	for _, r := range res.Rows {
		if len(r) < 5 || r[0] == nil || r[1] == nil || r[2] == nil || r[3] == nil {
			continue
		}
		schema, table, typ, col := *r[0], *r[1], *r[2], *r[3]
		if curIdx < 0 || meta.Tables[curIdx].Schema != schema || meta.Tables[curIdx].Name != table {
			meta.Tables = append(meta.Tables, CompletionTable{Schema: schema, Name: table, Type: typ})
			curIdx = len(meta.Tables) - 1
		}
		colType := ""
		if r[4] != nil {
			colType = *r[4]
		}
		meta.Tables[curIdx].Columns = append(meta.Tables[curIdx].Columns, CompletionColumn{Name: col, Type: colType})
	}
	if res.Truncated || len(res.Rows) > completionRowLimit {
		meta.Truncated = true
	}

	s.mu.Lock()
	s.completion[key] = completionCacheEntry{meta: meta, at: time.Now()}
	s.mu.Unlock()
	return meta, nil
}

// RefreshCompletion 使补全缓存失效（DDL 执行后调用）。
func (s *TreeService) RefreshCompletion(connId, database string) {
	s.mu.Lock()
	delete(s.completion, connId+"/"+database)
	s.mu.Unlock()
}

// SearchObjects 全局对象搜索（F-A03）：服务器端 ILIKE 匹配表/视图/函数。
type SearchObject struct {
	Type   string `json:"type"` // table/view/matview/sequence/function
	Schema string `json:"schema"`
	Name   string `json:"name"`
}

// Search 在指定数据库中搜索对象名。
func (s *TreeService) Search(connId, database, pattern string) ([]SearchObject, error) {
	mc, ok := s.a.SessMgr.GetConnection(session.ConnKey{ConnID: connId, Database: database})
	if !ok {
		return nil, fmt.Errorf("连接未打开")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	like := "%" + escapeLike(pattern) + "%"
	res, err := mc.Conn.Query(ctx, `
		(SELECT c.relname AS name, n.nspname AS schema,
		        CASE c.relkind WHEN 'r' THEN 'table' WHEN 'v' THEN 'view'
		            WHEN 'm' THEN 'matview' WHEN 'S' THEN 'sequence'
		            ELSE 'table' END AS type
		 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		 WHERE c.relname ILIKE $2
		   AND c.relkind IN ('r','v','m','S')
		   AND ($1 = true OR (n.nspname NOT LIKE 'pg\_%' AND n.nspname <> 'information_schema')))
		UNION ALL
		(SELECT p.proname, n.nspname, 'function'
		 FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
		 WHERE p.proname ILIKE $2
		   AND ($1 = true OR (n.nspname NOT LIKE 'pg\_%' AND n.nspname <> 'information_schema')))
		ORDER BY type, schema, name
		LIMIT 100`, []any{s.a.GetSettings().ShowSystemSchemas, like}, 100)
	if err != nil {
		return nil, err
	}
	out := make([]SearchObject, 0, len(res.Rows))
	for _, r := range res.Rows {
		if r[0] == nil || r[1] == nil || r[2] == nil {
			continue
		}
		out = append(out, SearchObject{Name: *r[0], Schema: *r[1], Type: *r[2]})
	}
	return out, nil
}

func escapeLike(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "%", "\\%")
	return strings.ReplaceAll(s, "_", "\\_")
}

func sqlLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// validIdentifier 标识符合法性（前端亦有校验，此处服务端兜底）。
func validIdentifier(name string) bool {
	if name == "" || len(name) > 63 {
		return false
	}
	for i, r := range name {
		if r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			continue
		}
		if i > 0 && r >= '0' && r <= '9' {
			continue
		}
		return false
	}
	// 保留字兜底（常见）。
	switch upperName(name) {
	case "SELECT", "FROM", "WHERE", "TABLE", "DATABASE", "SCHEMA", "USER", "ORDER", "GROUP", "PUBLIC":
		return false
	}
	return true
}

func upperName(s string) string {
	out := []rune(s)
	for i, r := range out {
		if r >= 'a' && r <= 'z' {
			out[i] = r - 32
		}
	}
	return string(out)
}

func (s *TreeService) anyOpenConnection(connId string) *session.ManagedConnection {
	for _, mc := range s.a.SessMgr.ListConnections() {
		if mc.Key.ConnID == connId {
			return mc
		}
	}
	return nil
}
