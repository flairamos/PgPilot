// Package driver 定义数据库驱动抽象层。
//
// PgPilot 的所有数据库访问都必须经由本包定义的接口进行；
// V1 仅提供 PostgreSQL 实现（internal/driver/postgres），
// 其他包禁止直接 import 任何具体数据库驱动（如 pgx）。
package driver

import "context"

// Driver 是数据库驱动工厂接口。
type Driver interface {
	// ID 返回驱动唯一标识，例如 "postgres"。
	ID() string
	// Open 按配置建立连接（含连接池）。
	Open(ctx context.Context, cfg ConnConfig) (Connection, error)
}

// SSHTunnelConfig 描述 SSH 隧道参数。
type SSHTunnelConfig struct {
	Enabled        bool
	Host           string
	Port           int
	User           string
	Password       string // 与 PrivateKeyPath 二选一
	PrivateKeyPath string
	Passphrase     string // 私钥口令，可为空
}

// ConnConfig 是建立数据库连接所需的全部参数。
type ConnConfig struct {
	Host                  string
	Port                  int
	Database              string
	User                  string
	Password              string // 运行时从 securestore 解出，仅内存传递，不得写日志
	SSLMode               string // disable/require/verify-ca/verify-full
	SSLCert               string
	SSLKey                string
	SSLRootCert           string
	SSH                   *SSHTunnelConfig // 可为 nil
	PoolSize              int
	ConnectTimeoutSeconds int
	// StatementTimeoutSeconds 连接级查询超时；0 表示不限制。
	// 在每个会话建立时执行 SET statement_timeout。
	StatementTimeoutSeconds int
	// ApplicationName 连接标识，便于服务器端排查。
	ApplicationName string
}

// Connection 表示一个已建立的数据库连接（含连接池）。
type Connection interface {
	// Ping 验证连接可用性。
	Ping(ctx context.Context) error
	// Close 关闭连接池及关联资源。
	Close() error
	// Session 创建一个绑定事务状态的工作会话。
	// 每个会话持有独立的专用连接，会话间 SET 变量与事务互不影响。
	Session(ctx context.Context) (Session, error)
	// Query 在池连接上执行无状态参数化查询（网格浏览、聚合统计等）。
	// 不保留会话状态，不支持事务。
	Query(ctx context.Context, sql string, args []any, maxRows int) (*StatementResult, error)
	// ExecUpdate 在池连接上以独立事务执行行编辑批量操作。
	UpdateRows(ctx context.Context, table TableRef, updates []RowUpdate, deletes []RowKey, inserts []RowInsert) (*UpdateRowsReport, error)
	// Explain 执行 EXPLAIN (FORMAT JSON) 并解析为计划树。
	Explain(ctx context.Context, sql string, analyze bool) (*ExplainRoot, error)
	// ServerVersion 返回服务器版本字符串，如 "PostgreSQL 16.4"。
	ServerVersion(ctx context.Context) (string, error)
	// Meta 返回元数据读取器。
	Meta() MetadataReader
	// Schema 返回表结构编辑器。
	Schema() SchemaEditor
	// IsClosed 连接是否已被关闭（如手动断开或网络中断）。
	IsClosed() bool
}

// Session 是绑定事务状态的工作会话（一个标签页对应一个会话）。
type Session interface {
	// Exec 执行一段 SQL（可能包含多条语句），返回逐条结果。
	// maxRows 限制每个 SELECT 结果集读取的最大行数；超过即停止读取，
	// 结果中 Truncated=true。onStatement 在每条语句完成后被回调（可为 nil），
	// 用于前端增量推送结果。
	Exec(ctx context.Context, sql string, maxRows int, onStatement func(StatementResult)) (*ExecResult, error)
	// ExecArgs 执行单条参数化语句（INSERT/UPDATE/DELETE/DDL），返回影响行数。
	// 不切分多语句；事务由调用方通过 BEGIN/COMMIT 或 SetAutoCommit 控制。
	ExecArgs(ctx context.Context, sql string, args []any) (*StatementResult, error)
	// Cancel 请求取消当前正在执行的语句。
	// 实现为 context 取消 + 服务端 pg_cancel_backend(backendPID)。
	Cancel() error
	// SetAutoCommit 切换自动提交模式。
	// 处于未结束的手动事务时切换会被拒绝并返回错误。
	SetAutoCommit(auto bool) error
	// Commit 提交当前手动事务。自动提交模式下返回错误。
	Commit(ctx context.Context) error
	// Rollback 回滚当前手动事务。自动提交模式下返回错误。
	Rollback(ctx context.Context) error
	// InTransaction 是否处于未提交的手动事务中。
	InTransaction() bool
	// AutoCommit 当前自动提交模式。
	AutoCommit() bool
	// SetStatementTimeout 设置会话级查询超时（秒）；0 表示不限制。
	// 仅影响当前会话（SET statement_timeout），不改服务器全局配置。
	SetStatementTimeout(ctx context.Context, seconds int) error
	// Close 关闭会话并释放其专用连接。
	Close() error
}

// TableRef 标识一个可编辑的表对象。
type TableRef struct {
	Schema string
	Table  string
}

// RowKey 标识被更新/删除的一行（主键列 → 值）。
type RowKey struct {
	Values map[string]any // 列名 → 原始值
}

// RowUpdate 描述一次单元格修改。
type RowUpdate struct {
	Key    RowKey // 行定位（主键值）
	Column string // 被修改的列
	Value  any    // 新值（nil 表示 NULL）
}

// RowInsert 描述一行新增数据。
type RowInsert struct {
	Values map[string]any // 列名 → 值（nil 表示 NULL）
}

// UpdateRowsReport 是批量行编辑的结果报告。
type UpdateRowsReport struct {
	Inserted int `json:"inserted"`
	Updated  int `json:"updated"`
	Deleted  int `json:"deleted"`
	// FailedIndex 首个失败操作在其所属切片内的下标；无失败为 -1。
	FailedIndex int `json:"failedIndex"`
	// FailedOp 失败操作类别：insert/update/delete；无失败为空。
	FailedOp string `json:"failedOp"`
	// FailedError 失败的服务端错误；无失败为 nil。
	FailedError *ErrorInfo `json:"failedError,omitempty"`
}

// ColumnDesc 描述结果集或表的一列。
type ColumnDesc struct {
	Name     string `json:"name"`
	DataType string `json:"dataType"` // PG 类型名，如 text、int4、jsonb
	Nullable bool   `json:"nullable"`
	Default  string `json:"default,omitempty"`
	Comment  string `json:"comment,omitempty"`
}

// StatementResult 是单条语句的执行结果。
type StatementResult struct {
	Index        int          `json:"index"`
	SQL          string       `json:"sql"`
	Type         string       `json:"type"` // SELECT/DML/DDL/UTIL/OTHER
	Columns      []ColumnDesc `json:"columns"`
	Rows         [][]*string  `json:"rows"`         // 值以字符串形式呈现；nil 即 NULL
	RowCount     int          `json:"rowCount"`     // 实际返回的行数
	RowsAffected int64        `json:"rowsAffected"` // DML 影响行数
	DurationMs   int64        `json:"durationMs"`
	Truncated    bool         `json:"truncated"` // 达到 maxRows 截断
	// TotalEstimate 截断时的总行数估计值；未知为 -1。
	TotalEstimate int64      `json:"totalEstimate"`
	Error         *ErrorInfo `json:"error,omitempty"`
}

// ExecResult 是一次执行的汇总。
type ExecResult struct {
	Statements    []StatementResult `json:"statements"`
	TotalDuration int64             `json:"totalDurationMs"`
}

// ErrorInfo 是分类后的数据库错误。
type ErrorInfo struct {
	Message  string `json:"message"`
	Code     string `json:"code,omitempty"`     // SQLSTATE
	Position int    `json:"position,omitempty"` // 出错字符位置（1 基）
	Line     int    `json:"line,omitempty"`     // 换算为语句内行号（1 基）
	Detail   string `json:"detail,omitempty"`
	Hint     string `json:"hint,omitempty"`
	// Kind 错误分类：timeout/auth/network/ssl/constraint/syntax/other。
	Kind string `json:"kind"`
}

// Error 使 ErrorInfo 可作为 error 值传递。
func (e *ErrorInfo) Error() string { return e.Message }
