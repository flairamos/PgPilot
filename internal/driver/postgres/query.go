package postgres

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/pgpilot/pgpilot/internal/driver"
	"github.com/pgpilot/pgpilot/internal/sqlsplit"
)

// MaxRowsLimit 单结果集最大行数上限。
const MaxRowsLimit = 100000

// DefaultMaxRows 默认单结果集行数。
const DefaultMaxRows = 1000

// pgSession 是 Session 的 PostgreSQL 实现：独占连接，绑定事务状态。
type pgSession struct {
	parent *pgConn
	conn   *pgx.Conn

	mu         sync.Mutex // 序列化同一会话内的操作
	autoCommit bool
	tx         pgx.Tx
	backendPID atomic.Uint32 // 原子读取：Cancel 与 Exec 并发

	// cancelRequested 标记最近一次用户取消请求（区分超时与主动取消）。
	cancelRequested bool

	stmtTimeoutSecs int
	closed          bool
}

// init 会话初始化：记录 backend pid、应用连接级 statement_timeout。
func (s *pgSession) init(ctx context.Context) error {
	if err := s.conn.Ping(ctx); err != nil {
		return classifyError(err)
	}
	var pid uint32
	if err := s.conn.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
		return classifyError(err)
	}
	s.backendPID.Store(pid)
	s.autoCommit = true
	if t := s.parent.cfg.StatementTimeoutSeconds; t > 0 {
		if err := s.SetStatementTimeout(ctx, t); err != nil {
			return err
		}
	}
	return nil
}

// Exec 执行 SQL 脚本（可能多条语句），逐条产出结果。
func (s *pgSession) Exec(ctx context.Context, sql string, maxRows int, onStatement func(driver.StatementResult)) (*driver.ExecResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, &driver.ErrorInfo{Message: "会话已关闭", Kind: "other"}
	}
	if maxRows <= 0 {
		maxRows = DefaultMaxRows
	}
	if maxRows > MaxRowsLimit {
		maxRows = MaxRowsLimit
	}

	// 手动事务模式：首条语句前隐式 BEGIN。
	if !s.autoCommit && s.tx == nil {
		tx, err := s.conn.Begin(ctx)
		if err != nil {
			return nil, wrapExecErr(err, "BEGIN")
		}
		s.tx = tx
	}

	stmts := sqlsplit.SplitStatements(sql)
	result := &driver.ExecResult{}
	start := time.Now()
	for idx, stmt := range stmts {
		sr := s.execOne(ctx, idx, stmt, maxRows)
		result.Statements = append(result.Statements, sr)
		if onStatement != nil {
			onStatement(sr)
		}
		if sr.Error != nil {
			break // 出错即中止后续语句
		}
	}
	result.TotalDuration = time.Since(start).Milliseconds()
	return result, nil
}

// execOne 执行单条语句。
func (s *pgSession) execOne(ctx context.Context, idx int, stmt sqlsplit.Statement, maxRows int) driver.StatementResult {
	sr := driver.StatementResult{
		Index:         idx,
		SQL:           stmt.Text,
		Type:          classifyStatement(stmt.Text),
		TotalEstimate: -1,
	}
	start := time.Now()

	rows, err := s.conn.Query(ctx, stmt.Text)
	if err != nil {
		sr.Error = asErrorInfo(wrapExecErrAt(err, stmt))
		sr.DurationMs = time.Since(start).Milliseconds()
		return sr
	}

	fields := rows.FieldDescriptions()
	if len(fields) > 0 {
		for _, f := range fields {
			sr.Columns = append(sr.Columns, driver.ColumnDesc{
				Name:     string(f.Name),
				DataType: s.typeName(f.DataTypeOID),
			})
		}
	}

	truncationRequested := false
	for rows.Next() {
		if len(fields) > 0 && sr.RowCount >= maxRows {
			// 达到上限：请求服务端取消数据流（仅请求一次），
			// 然后继续消费直到查询真正终止（取消生效或自然结束）。
			if !truncationRequested {
				truncationRequested = true
				s.cancelCurrentQuery()
			}
			continue
		}
		raw := rows.RawValues()
		row := make([]*string, len(raw))
		for i, v := range raw {
			if v == nil {
				continue // NULL → nil
			}
			val := string(v)
			row[i] = &val
		}
		sr.Rows = append(sr.Rows, row)
		sr.RowCount++
	}
	err = rows.Err()
	tag := rows.CommandTag()
	rows.Close()
	sr.DurationMs = time.Since(start).Milliseconds()

	switch {
	case err == nil:
		sr.RowsAffected = tag.RowsAffected()
		if truncationRequested {
			sr.Truncated = true
			// 查询在取消生效前自然结束：命令标签携带真实总行数。
			if tag.RowsAffected() > int64(sr.RowCount) {
				sr.TotalEstimate = tag.RowsAffected()
			}
		}
	case truncationRequested && isCancelErr(err):
		// 截断取消成功。
		sr.Truncated = true
		sr.RowCount = len(sr.Rows)
	default:
		sr.Error = asErrorInfo(wrapExecErrAt(err, stmt))
	}
	return sr
}

// cancelCurrentQuery 通过连接池发起 pg_cancel_backend 取消当前语句。
func (s *pgSession) cancelCurrentQuery() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pid := s.backendPID.Load()
	go func() {
		conn, err := s.parent.pool.Acquire(ctx)
		if err != nil {
			return
		}
		defer conn.Release()
		_, _ = conn.Exec(ctx, "SELECT pg_cancel_backend($1)", pid)
	}()
}

// ExecArgs 执行单条参数化语句（不切分多语句，不返回结果集）。
func (s *pgSession) ExecArgs(ctx context.Context, sql string, args []any) (*driver.StatementResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, &driver.ErrorInfo{Message: "会话已关闭", Kind: "other"}
	}
	start := time.Now()
	ct, err := s.conn.Exec(ctx, sql, args...)
	if err != nil {
		return nil, wrapExecErr(err, sql)
	}
	return &driver.StatementResult{
		Index:        0,
		SQL:          sql,
		Type:         classifyStatement(sql),
		RowsAffected: ct.RowsAffected(),
		DurationMs:   time.Since(start).Milliseconds(),
	}, nil
}

// Cancel 用户主动取消当前执行。
func (s *pgSession) Cancel() error {
	// 注意：不取 s.mu（Exec 持锁运行中，取消必须立即可用）。
	if err := s.cancelBackend(); err != nil {
		return classifyError(err)
	}
	return nil
}

// SetAutoCommit 切换自动提交；处于未结束事务时拒绝。
func (s *pgSession) SetAutoCommit(auto bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// 手动事务未结束时切回自动提交会被阻止（防止误丢事务）。
	if auto && s.tx != nil {
		return &driver.ErrorInfo{Message: "存在未提交事务，请先提交或回滚后再切换", Kind: "transaction"}
	}
	s.autoCommit = auto
	return nil
}

func (s *pgSession) AutoCommit() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.autoCommit
}

func (s *pgSession) InTransaction() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tx != nil
}

// Commit 提交手动事务。
func (s *pgSession) Commit(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tx == nil {
		return &driver.ErrorInfo{Message: "当前没有未提交事务", Kind: "transaction"}
	}
	if err := s.tx.Commit(ctx); err != nil {
		return wrapExecErr(err, "COMMIT")
	}
	s.tx = nil
	return nil
}

// Rollback 回滚手动事务。
func (s *pgSession) Rollback(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tx == nil {
		return &driver.ErrorInfo{Message: "当前没有未提交事务", Kind: "transaction"}
	}
	if err := s.tx.Rollback(ctx); err != nil {
		return wrapExecErr(err, "ROLLBACK")
	}
	s.tx = nil
	return nil
}

// SetStatementTimeout 会话级查询超时（秒），0 表示不限制。
func (s *pgSession) SetStatementTimeout(ctx context.Context, seconds int) error {
	if seconds < 0 {
		seconds = 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// 整数拼接无注入风险。
	sql := fmt.Sprintf("SET statement_timeout = '%ds'", seconds)
	if _, err := s.conn.Exec(ctx, sql); err != nil {
		return wrapExecErr(err, sql)
	}
	s.stmtTimeoutSecs = seconds
	return nil
}

// Close 关闭会话（未提交事务自动回滚）。
// 若语句正在执行：先请求服务端取消，再在后台等待执行结束并关闭连接，
// 本调用立即返回（避免标签页关闭被长查询阻塞）。
func (s *pgSession) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	inTx := s.tx != nil
	if inTx {
		_ = s.tx.Rollback(context.Background())
		s.tx = nil
	}
	s.mu.Unlock()

	// 长查询执行中：先取消，使 mu 尽快释放。
	go func() {
		if !inTx {
			_ = s.cancelBackend()
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.conn.Close(ctx)
	}()
	return nil
}

// cancelBackend 通过连接池请求取消当前会话语句。
func (s *pgSession) cancelBackend() error {
	pid := s.backendPID.Load()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := s.parent.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	_, err = conn.Exec(ctx, "SELECT pg_cancel_backend($1)", pid)
	return err
}

// typeName 查询 OID 对应的类型名（带缓存）。
func (s *pgSession) typeName(oid uint32) string {
	return s.parent.typeName(oid)
}

// isCancelErr 判断是否为取消类错误（57014）。
func isCancelErr(err error) bool {
	var pgErr *pgconn.PgError
	if ok := asPgError(err, &pgErr); ok {
		return pgErr.Code == "57014"
	}
	return false
}

func asPgError(err error, target **pgconn.PgError) bool {
	if e, ok := err.(*pgconn.PgError); ok {
		*target = e
		return true
	}
	return false
}

func asErrorInfo(err error) *driver.ErrorInfo {
	if info, ok := err.(*driver.ErrorInfo); ok {
		return info
	}
	return &driver.ErrorInfo{Message: err.Error(), Kind: "other"}
}

// classifyStatement 判定语句类型标签。
func classifyStatement(stmtText string) string {
	switch sqlsplit.FirstKeyword(stmtText) {
	case "SELECT", "WITH", "TABLE", "VALUES", "SHOW":
		return "SELECT"
	case "INSERT", "UPDATE", "DELETE", "MERGE":
		return "DML"
	case "CREATE", "ALTER", "DROP", "COMMENT", "GRANT", "REVOKE":
		return "DDL"
	default:
		return "OTHER"
	}
}

var defaultTypeMap = pgtype.NewMap()
