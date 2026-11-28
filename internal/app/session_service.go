package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/pgpilot/pgpilot/internal/driver"
	"github.com/pgpilot/pgpilot/internal/session"
	"github.com/pgpilot/pgpilot/internal/sqlhistory"
	"github.com/pgpilot/pgpilot/internal/sqlsplit"
)

// SessionService 查询会话服务：标签页 ↔ 会话绑定、执行管线、
// 事务控制、超时覆盖、数据网格浏览与编辑（M-EDITOR / M-GRID 后端）。
type SessionService struct {
	a *App
}

// NewSessionService 创建服务。
func NewSessionService(a *App) *SessionService { return &SessionService{a: a} }

// SessionInfo 会话元信息（绑定标签页）。
type SessionInfo struct {
	ID          string `json:"id"`
	ConnID      string `json:"connId"`
	Database    string `json:"database"`
	ConnName    string `json:"connName"`
	Color       string `json:"color"`
	AutoCommit  bool   `json:"autoCommit"`
	InTx        bool   `json:"inTx"`
	TimeoutSecs int    `json:"timeoutSecs"` // 当前会话级超时（-1 = 继承连接）
}

// CreateSession 为标签页创建会话。
func (s *SessionService) CreateSession(connId, database string) (*SessionInfo, error) {
	key := session.ConnKey{ConnID: connId, Database: database}
	ms, err := s.a.SessMgr.CreateSession(key, "")
	if err != nil {
		return nil, err
	}
	connView, _ := s.a.ConnMgr.Get(connId)
	info := &SessionInfo{
		ID:          ms.ID,
		ConnID:      connId,
		Database:    database,
		ConnName:    connView.Name,
		Color:       connView.Color,
		AutoCommit:  ms.Inner.AutoCommit(),
		InTx:        ms.Inner.InTransaction(),
		TimeoutSecs: -1,
	}
	return info, nil
}

// CloseSession 关闭会话（标签页关闭时）。
func (s *SessionService) CloseSession(id string) error { return s.a.SessMgr.CloseSession(id) }

// GetSession 返回会话信息。
func (s *SessionService) GetSession(id string) (*SessionInfo, error) {
	ms, err := s.a.SessMgr.GetSession(id)
	if err != nil {
		return nil, err
	}
	return s.info(ms), nil
}

func (s *SessionService) info(ms *session.ManagedSession) *SessionInfo {
	connView, _ := s.a.ConnMgr.Get(ms.Key.ConnID)
	return &SessionInfo{
		ID:         ms.ID,
		ConnID:     ms.Key.ConnID,
		Database:   ms.Key.Database,
		ConnName:   connView.Name,
		Color:      connView.Color,
		AutoCommit: ms.Inner.AutoCommit(),
		InTx:       ms.Inner.InTransaction(),
	}
}

// ExecRequest 执行请求。
type ExecRequest struct {
	SessionID string `json:"sessionId"`
	SQL       string `json:"sql"`
	MaxRows   int    `json:"maxRows"` // 0 = 设置默认
	// TimeoutOverrideSecs 标签页超时覆盖（F-E11）；nil = 不改变；0 = 本次不限制。
	TimeoutOverrideSecs *int `json:"timeoutOverrideSecs,omitempty"`
}

// ExecResultSummary 执行汇总。
// Statements 随响应完整返回（结果渲染的可靠来源）；
// pgpilot:statement 事件仅用于长脚本的渐进展示。
type ExecResultSummary struct {
	StatementCount int                      `json:"statementCount"`
	DurationMs     int64                    `json:"durationMs"`
	ErrorCount     int                      `json:"errorCount"`
	Statements     []driver.StatementResult `json:"statements"`
	InTx           bool                     `json:"inTx"`
	AutoCommit     bool                     `json:"autoCommit"`
}

// ExecSQL 执行 SQL（F-E04/F-R01/F-R02）。
//
// 逐条语句完成后推送事件 pgpilot:statement {sessionId, statement}；
// 方法返回时全部语句已结束。同时写入执行历史（F-E09）。
func (s *SessionService) ExecSQL(req ExecRequest) (*ExecResultSummary, error) {
	ms, err := s.a.SessMgr.GetSession(req.SessionID)
	if err != nil {
		return nil, err
	}
	if req.SQL == "" {
		return &ExecResultSummary{}, nil
	}

	// 标签页超时覆盖：执行前对当前会话 SET（仅会话级生效）。
	if req.TimeoutOverrideSecs != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := ms.Inner.SetStatementTimeout(ctx, *req.TimeoutOverrideSecs); err != nil {
			cancel()
			return nil, err
		}
		cancel()
	}

	maxRows := req.MaxRows
	if maxRows <= 0 {
		maxRows = s.a.GetSettings().MaxRows
	}

	connView, _ := s.a.ConnMgr.Get(ms.Key.ConnID)
	connName := connView.Name

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	start := time.Now()
	res, execErr := ms.Inner.Exec(ctx, req.SQL, maxRows, func(sr driver.StatementResult) {
		// 逐条推送（F-R01 多结果子标签）。
		s.a.emit("pgpilot:statement", StatementEvent{
			SessionID: req.SessionID,
			Statement: sr,
		})
	})
	duration := time.Since(start).Milliseconds()

	// 写执行历史。
	errMsg := ""
	success := true
	if execErr != nil {
		success = false
		errMsg = execErr.Error()
	} else {
		for _, st := range res.Statements {
			if st.Error != nil {
				success = false
				errMsg = st.Error.Message
				break
			}
		}
	}
	_ = s.a.History.Add(sqlhistory.Entry{
		Timestamp: time.Now().UnixMilli(), ConnName: connName, Database: ms.Key.Database,
		SQL: req.SQL, DurationMs: duration, Success: success, ErrorMsg: errMsg,
	})

	if execErr != nil {
		return nil, execErr
	}
	summary := &ExecResultSummary{
		StatementCount: len(res.Statements),
		InTx:           ms.Inner.InTransaction(),
		AutoCommit:     ms.Inner.AutoCommit(),
		DurationMs:     res.TotalDuration,
		Statements:     res.Statements,
	}
	for _, st := range res.Statements {
		if st.Error != nil {
			summary.ErrorCount++
		}
	}
	return summary, nil
}

// StatementEvent 单语句结果事件载荷。
type StatementEvent struct {
	SessionID string                 `json:"sessionId"`
	Statement driver.StatementResult `json:"statement"`
}

// Cancel 取消会话当前执行（F-E05）。
func (s *SessionService) Cancel(id string) error {
	ms, err := s.a.SessMgr.GetSession(id)
	if err != nil {
		return err
	}
	return ms.Inner.Cancel()
}

// SetAutoCommit 切换事务模式（F-E06）。
func (s *SessionService) SetAutoCommit(id string, auto bool) (*SessionInfo, error) {
	ms, err := s.a.SessMgr.GetSession(id)
	if err != nil {
		return nil, err
	}
	if err := ms.Inner.SetAutoCommit(auto); err != nil {
		return nil, err
	}
	return s.info(ms), nil
}

// Commit 提交事务。
func (s *SessionService) Commit(id string) (*SessionInfo, error) {
	ms, err := s.a.SessMgr.GetSession(id)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := ms.Inner.Commit(ctx); err != nil {
		return nil, err
	}
	return s.info(ms), nil
}

// Rollback 回滚事务。
func (s *SessionService) Rollback(id string) (*SessionInfo, error) {
	ms, err := s.a.SessMgr.GetSession(id)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := ms.Inner.Rollback(ctx); err != nil {
		return nil, err
	}
	return s.info(ms), nil
}

// SetTimeout 设置会话级超时（标签页覆盖；seconds=0 不限制）。
func (s *SessionService) SetTimeout(id string, seconds int) error {
	ms, err := s.a.SessMgr.GetSession(id)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return ms.Inner.SetStatementTimeout(ctx, seconds)
}

// ---------------------------------------------------------------------------
// 数据网格（M-GRID 后端）

// GridFilter 网格列筛选条件。
type GridFilter struct {
	Column string `json:"column"`
	Op     string `json:"op"` // eq,ne,gt,lt,ge,le,like,in,isnull,notnull,between
	Value  string `json:"value,omitempty"`
	Value2 string `json:"value2,omitempty"` // between 上界
}

// BrowseRequest 网格浏览请求。
type BrowseRequest struct {
	ConnID   string       `json:"connId"`
	Database string       `json:"database"`
	Schema   string       `json:"schema"`
	Table    string       `json:"table"`
	Filters  []GridFilter `json:"filters,omitempty"`
	Where    string       `json:"where,omitempty"`   // 手写 WHERE 覆盖（F-G02）
	OrderBy  string       `json:"orderBy,omitempty"` // 列名 [ASC|DESC]
	Offset   int64        `json:"offset"`
	Limit    int          `json:"limit"` // 0 = 设置默认
	// Count 是否统计总行数；首页或需要刷新总数时置 true。
	Count bool `json:"count,omitempty"`
}

// BrowseResult 网格浏览结果。
type BrowseResult struct {
	Columns []driver.ColumnDesc `json:"columns"`
	Rows    [][]*string         `json:"rows"`
	Total   int64               `json:"total"` // 满足条件的总行数（COUNT）；未统计为 -1
	Offset  int64               `json:"offset"`
	// TotalCounted 本次是否执行了 COUNT（false 时 Total 为 -1，前端沿用上次值）。
	TotalCounted bool     `json:"totalCounted"`
	Editable     bool     `json:"editable"`
	PKCols       []string `json:"pkCols,omitempty"`
}

// quoteIdentSQL 标识符引用。
func quoteIdentSQL(s string) string { return `"` + s + `"` }

// BrowseTable 浏览表/视图数据（F-G01/G02）：后端拼装安全 SQL，
// 标识符一律引用，值一律参数化。
func (s *SessionService) BrowseTable(req BrowseRequest) (*BrowseResult, error) {
	mc, ok := s.a.SessMgr.GetConnection(session.ConnKey{ConnID: req.ConnID, Database: req.Database})
	if !ok {
		return nil, fmt.Errorf("连接未打开: %s/%s", req.ConnID, req.Database)
	}
	if req.Limit <= 0 {
		req.Limit = s.a.GetSettings().PageSize
	}
	if req.Limit > 10000 {
		req.Limit = 10000
	}

	meta := mc.Conn.Meta()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// 列类型（参数化 cast 需要类型名）。
	cols, err := meta.Columns(ctx, req.Schema, req.Table)
	if err != nil {
		return nil, err
	}
	typeMap := map[string]string{}
	var colDescs []driver.ColumnDesc
	for _, c := range cols {
		typeMap[c.Name] = c.DataType
		colDescs = append(colDescs, driver.ColumnDesc{
			Name: c.Name, DataType: c.DataType, Nullable: c.Nullable,
			Default: c.Default, Comment: c.Comment,
		})
	}

	// WHERE 拼装。
	whereSQL, args := buildWhere(req, typeMap)
	tbl := quoteIdentSQL(req.Schema) + "." + quoteIdentSQL(req.Table)

	// 总行数：首页或显式要求时统计；翻页复用前端缓存，避免大表每页 COUNT。
	total := int64(-1)
	if req.Offset == 0 || req.Count {
		total = 0
		countSQL := "SELECT count(*) FROM " + tbl
		if whereSQL != "" {
			countSQL += " WHERE " + whereSQL
		}
		cres, err := mc.Conn.Query(ctx, countSQL, args, 1)
		if err != nil {
			return nil, err
		}
		if len(cres.Rows) > 0 && cres.Rows[0][0] != nil {
			fmt.Sscanf(*cres.Rows[0][0], "%d", &total)
		}
	}

	// 主键：既决定可编辑性，也作为未指定排序时的稳定分页顺序。
	pk, _ := meta.PrimaryKey(ctx, req.Schema, req.Table)

	// 数据页。
	orderBy := ""
	if req.OrderBy != "" {
		// 校验排序子句：列名 [ASC|DESC]
		orderSQL, err := sanitizeOrderBy(req.OrderBy, typeMap)
		if err != nil {
			return nil, err
		}
		orderBy = " ORDER BY " + orderSQL
	} else if len(pk) > 0 {
		parts := make([]string, 0, len(pk))
		for _, c := range pk {
			parts = append(parts, quoteIdentSQL(c))
		}
		orderBy = " ORDER BY " + strings.Join(parts, ", ")
	}
	dataSQL := "SELECT * FROM " + tbl + whereClause(whereSQL) + orderBy +
		fmt.Sprintf(" LIMIT %d OFFSET %d", req.Limit, req.Offset)
	res, err := mc.Conn.Query(ctx, dataSQL, args, req.Limit)
	if err != nil {
		return nil, err
	}

	// 编辑能力（F-G03）：主键识别。
	editable := len(pk) > 0
	if req.Schema == "information_schema" || len(req.Schema) >= 3 && req.Schema[:3] == "pg_" {
		editable = false // 系统表只读
	}

	return &BrowseResult{
		Columns: colDescs, Rows: res.Rows, Total: total, TotalCounted: req.Offset == 0 || req.Count,
		Offset: req.Offset, Editable: editable, PKCols: pk,
	}, nil
}

func whereClause(where string) string {
	if where == "" {
		return ""
	}
	return " WHERE " + where
}

// buildWhere 生成 WHERE 子句与参数（值参数化 + 类型 cast）。
func buildWhere(req BrowseRequest, typeMap map[string]string) (string, []any) {
	if req.Where != "" {
		return "(" + req.Where + ")", nil // 手写覆盖：原样使用（高级用户）
	}
	var conds []string
	var args []any
	for _, f := range req.Filters {
		typ := typeMap[f.Column]
		if typ == "" {
			typ = "text"
		}
		col := quoteIdentSQL(f.Column)
		switch f.Op {
		case "isnull":
			conds = append(conds, col+" IS NULL")
		case "notnull":
			conds = append(conds, col+" IS NOT NULL")
		case "in":
			// 值按逗号/换行拆分，全部参数化。
			parts := splitFilterValues(f.Value)
			if len(parts) == 0 {
				continue
			}
			placeholders := ""
			for i, p := range parts {
				if i > 0 {
					placeholders += ", "
				}
				args = append(args, p)
				placeholders += fmt.Sprintf("$%d::%s", len(args), typ)
			}
			conds = append(conds, col+" IN ("+placeholders+")")
		case "between":
			if f.Value == "" || f.Value2 == "" {
				continue
			}
			args = append(args, f.Value)
			lo := fmt.Sprintf("$%d::%s", len(args), typ)
			args = append(args, f.Value2)
			hi := fmt.Sprintf("$%d::%s", len(args), typ)
			conds = append(conds, col+" BETWEEN "+lo+" AND "+hi)
		default:
			if f.Value == "" && f.Op != "eq" {
				continue
			}
			op := map[string]string{
				"eq": "=", "ne": "<>", "gt": ">", "lt": "<", "ge": ">=", "le": "<=",
				"like": "ILIKE",
			}[f.Op]
			if op == "" {
				continue
			}
			args = append(args, f.Value)
			conds = append(conds, fmt.Sprintf("%s %s $%d::%s", col, op, len(args), typ))
		}
	}
	if len(conds) == 0 {
		return "", nil
	}
	where := conds[0]
	for _, c := range conds[1:] {
		where += " AND " + c
	}
	return where, args
}

// splitFilterValues 拆分 IN 值列表。
func splitFilterValues(s string) []string {
	var out []string
	for _, p := range splitByAny(s, ",\n") {
		p = trimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func splitByAny(s, seps string) []string {
	var out []string
	cur := ""
	for _, r := range s {
		if containsRune(seps, r) {
			out = append(out, cur)
			cur = ""
		} else {
			cur += string(r)
		}
	}
	out = append(out, cur)
	return out
}

func containsRune(s string, r rune) bool {
	for _, sr := range s {
		if sr == r {
			return true
		}
	}
	return false
}

func trimSpace(s string) string {
	start, end := 0, len(s)
	for start < end && isSpaceByte2(s[start]) {
		start++
	}
	for end > start && isSpaceByte2(s[end-1]) {
		end--
	}
	return s[start:end]
}

func isSpaceByte2(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n'
}

// sanitizeOrderBy 校验 ORDER BY 子句（防注入）：列名 [ASC|DESC]，多列逗号分隔。
func sanitizeOrderBy(orderBy string, typeMap map[string]string) (string, error) {
	if orderBy == "" {
		return "", nil
	}
	parts := splitByAny(orderBy, ",")
	var out []string
	for _, p := range parts {
		p = trimSpace(p)
		if p == "" {
			continue
		}
		fields := splitByAny(p, " \t")
		col := trimSpace(fields[0])
		col = trimBoth(col, `"`)
		if _, ok := typeMap[col]; !ok {
			return "", fmt.Errorf("排序列不存在: %s", col)
		}
		dir := ""
		if len(fields) > 1 {
			d := upperName(trimSpace(fields[1]))
			if d == "ASC" || d == "DESC" {
				dir = " " + d
			} else {
				return "", fmt.Errorf("排序方向不合法: %s", fields[1])
			}
		}
		out = append(out, quoteIdentSQL(col)+dir)
	}
	if len(out) == 0 {
		return "", fmt.Errorf("排序条件为空")
	}
	joined := out[0]
	for _, o := range out[1:] {
		joined += ", " + o
	}
	return joined, nil
}

func trimBoth(s, cut string) string {
	for len(s) > 0 && hasPrefix(s, cut) {
		s = s[len(cut):]
	}
	for len(s) > 0 && hasSuffix(s, cut) {
		s = s[:len(s)-len(cut)]
	}
	return s
}

func hasPrefix(s, p string) bool { return len(s) >= len(p) && s[:len(p)] == p }
func hasSuffix(s, p string) bool { return len(s) >= len(p) && s[len(s)-len(p):] == p }

// GridUpdateRequest 网格编辑提交请求（F-G06）。
type GridUpdateRequest struct {
	ConnID   string             `json:"connId"`
	Database string             `json:"database"`
	Schema   string             `json:"schema"`
	Table    string             `json:"table"`
	Updates  []driver.RowUpdate `json:"updates,omitempty"`
	Deletes  []driver.RowKey    `json:"deletes,omitempty"`
	Inserts  []driver.RowInsert `json:"inserts,omitempty"`
}

// UpdateRows 提交网格编辑（事务包裹，失败回滚）。
func (s *SessionService) UpdateRows(req GridUpdateRequest) (*driver.UpdateRowsReport, error) {
	mc, ok := s.a.SessMgr.GetConnection(session.ConnKey{ConnID: req.ConnID, Database: req.Database})
	if !ok {
		return nil, fmt.Errorf("连接未打开")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	return mc.Conn.UpdateRows(ctx, driver.TableRef{Schema: req.Schema, Table: req.Table},
		req.Updates, req.Deletes, req.Inserts)
}

// ValueDistribution 值分布统计（F-R07）。
type ValueCount struct {
	Value string `json:"value"`
	Count int64  `json:"count"`
}

// Distribute 对列按频次聚合 Top 20。
func (s *SessionService) Distribute(connId, database, schema, table, column string, filters []GridFilter, where string) ([]ValueCount, error) {
	mc, ok := s.a.SessMgr.GetConnection(session.ConnKey{ConnID: connId, Database: database})
	if !ok {
		return nil, fmt.Errorf("连接未打开")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	meta := mc.Conn.Meta()
	cols, err := meta.Columns(ctx, schema, table)
	if err != nil {
		return nil, err
	}
	typeMap := map[string]string{}
	for _, c := range cols {
		typeMap[c.Name] = c.DataType
	}
	req := BrowseRequest{Schema: schema, Table: table, Filters: filters, Where: where}
	whereSQL, args := buildWhere(req, typeMap)
	tbl := quoteIdentSQL(schema) + "." + quoteIdentSQL(table)
	sql := "SELECT " + quoteIdentSQL(column) + " AS v, count(*) AS n FROM " + tbl +
		whereClause(whereSQL) + " GROUP BY v ORDER BY n DESC LIMIT 20"
	res, err := mc.Conn.Query(ctx, sql, args, 20)
	if err != nil {
		return nil, err
	}
	out := make([]ValueCount, 0, len(res.Rows))
	for _, r := range res.Rows {
		vc := ValueCount{}
		if r[0] != nil {
			vc.Value = *r[0]
		}
		if r[1] != nil {
			fmt.Sscanf(*r[1], "%d", &vc.Count)
		}
		out = append(out, vc)
	}
	return out, nil
}

// ExplainRequest EXPLAIN 请求。
type ExplainRequest struct {
	ConnID   string `json:"connId"`
	Database string `json:"database"`
	SQL      string `json:"sql"`
	Analyze  bool   `json:"analyze"`
}

// StatementAt 返回光标偏移所在语句（供“执行当前语句”/“执行计划”使用）。
func (s *SessionService) StatementAt(sql string, cursorOffset int) string {
	return sqlsplit.StatementAt(sql, cursorOffset)
}

// validateExplainSQL 校验 EXPLAIN 输入：必须是非空单条语句。
func validateExplainSQL(sql string) error {
	if strings.TrimSpace(sql) == "" {
		return &driver.ErrorInfo{Message: "执行计划需要一条 SQL 语句", Kind: "syntax"}
	}
	if len(sqlsplit.SplitStatements(sql)) != 1 {
		return &driver.ErrorInfo{Message: "执行计划仅支持单条语句，请选中一条语句后再试", Kind: "syntax"}
	}
	return nil
}

// Explain 执行计划（F-R06）。池连接执行 EXPLAIN (FORMAT JSON)。
func (s *SessionService) Explain(req ExplainRequest) (*driver.ExplainRoot, error) {
	if err := validateExplainSQL(req.SQL); err != nil {
		return nil, err
	}
	mc, ok := s.a.SessMgr.GetConnection(session.ConnKey{ConnID: req.ConnID, Database: req.Database})
	if !ok {
		return nil, fmt.Errorf("连接未打开")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	return mc.Conn.Explain(ctx, req.SQL, req.Analyze)
}
