package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/pgpilot/pgpilot/internal/driver"
	"github.com/pgpilot/pgpilot/internal/sqlsplit"
)

// PageQueryRequest 按页执行单条 SELECT（结果分页，不一次载入全部行）。
type PageQueryRequest struct {
	SessionID string `json:"sessionId"`
	SQL       string `json:"sql"`
	Offset    int64  `json:"offset"`
	Limit     int    `json:"limit"`
}

// PageQueryResult 单页查询结果。
type PageQueryResult struct {
	Columns    []driver.ColumnDesc `json:"columns"`
	Rows       [][]*string         `json:"rows"`
	Offset     int64               `json:"offset"`
	HasMore    bool                `json:"hasMore"`
	DurationMs int64               `json:"durationMs"`
	SQL        string              `json:"sql"`
}

// QueryPage 在标签页会话中执行单条 SELECT 的一页。
//
// 包装为 SELECT * FROM (<sql>) AS pgpilot_page LIMIT n+1 OFFSET m，
// 用 n+1 判断是否还有下一页。只允许单条 SELECT；每次翻页会重新执行查询，
// 因此无 ORDER BY 时顺序不保证稳定（UI 会提示用户加 ORDER BY）。
func (s *SessionService) QueryPage(req PageQueryRequest) (*PageQueryResult, error) {
	ms, err := s.a.SessMgr.GetSession(req.SessionID)
	if err != nil {
		return nil, err
	}
	if req.Offset < 0 {
		return nil, fmt.Errorf("offset 不能为负数")
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 200
	}
	if limit > 1000 {
		limit = 1000
	}
	stmts := sqlsplit.SplitStatements(req.SQL)
	if len(stmts) != 1 {
		return nil, fmt.Errorf("分页查询仅支持单条 SELECT")
	}
	stmt := strings.TrimSpace(strings.TrimRight(stmts[0].Text, "; \t\r\n"))
	if stmt == "" || sqlsplit.FirstKeyword(stmt) != "SELECT" {
		return nil, fmt.Errorf("分页查询仅支持单条 SELECT")
	}
	wrapped := fmt.Sprintf("SELECT * FROM (\n%s\n) AS pgpilot_page LIMIT %d OFFSET %d", stmt, limit+1, req.Offset)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	res, err := ms.Inner.Exec(ctx, wrapped, limit+1, nil)
	if err != nil {
		return nil, err
	}
	if len(res.Statements) == 0 {
		return nil, fmt.Errorf("查询没有返回结果")
	}
	sr := res.Statements[0]
	if sr.Error != nil {
		return nil, sr.Error
	}
	out := &PageQueryResult{
		Columns:    sr.Columns,
		Rows:       sr.Rows,
		Offset:     req.Offset,
		DurationMs: sr.DurationMs,
		SQL:        stmt,
	}
	if len(out.Rows) > limit {
		out.Rows = out.Rows[:limit]
		out.HasMore = true
	}
	return out, nil
}
