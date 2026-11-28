package driver

import "context"

// SchemaEditor 提供表结构读取、变更预览与应用能力。
// PostgreSQL 实现见 internal/driver/postgres/schema.go。
type SchemaEditor interface {
	// Structure 读取表的完整结构（列/索引/约束/大小/统计）。
	Structure(ctx context.Context, schema, table string) (*TableStructure, error)
	// PreviewChanges 校验变更并生成 DDL 与风险提示（不执行）。
	PreviewChanges(ctx context.Context, req TableChangeRequest) (*TableChangePreview, error)
	// ApplyChanges 在单个事务中执行变更；失败整体回滚。
	// 含破坏性变更且 ConfirmDestructive=false 时返回 Kind="confirm_required" 错误。
	ApplyChanges(ctx context.Context, req TableChangeRequest) (*TableChangeReport, error)
}

// TableStructure 表结构快照。
type TableStructure struct {
	Schema      string            `json:"schema"`
	Table       string            `json:"table"`
	Kind        string            `json:"kind"` // table/view/materialized_view/partitioned_table/foreign_table
	Owner       string            `json:"owner"`
	Comment     string            `json:"comment,omitempty"`
	RowEstimate int64             `json:"rowEstimate"`
	TotalBytes  int64             `json:"totalBytes"`
	TableBytes  int64             `json:"tableBytes"`
	IndexBytes  int64             `json:"indexBytes"`
	ToastBytes  int64             `json:"toastBytes"`
	Columns     []ColumnStructure `json:"columns"`
	Indexes     []IndexInfo       `json:"indexes"`
	Constraints []ConstraintInfo  `json:"constraints"`
	Stats       TableStats        `json:"stats"`
	// Editable 表/分区表可编辑；视图、物化视图、外部表只读。
	Editable bool `json:"editable"`
}

// ColumnStructure 列的完整结构定义。
type ColumnStructure struct {
	Name      string `json:"name"`
	DataType  string `json:"dataType"`
	Nullable  bool   `json:"nullable"`
	Default   string `json:"default,omitempty"`
	Comment   string `json:"comment,omitempty"`
	Identity  string `json:"identity,omitempty"`  // a = ALWAYS, d = BY DEFAULT
	Generated string `json:"generated,omitempty"` // s = STORED
	Collation string `json:"collation,omitempty"`
	Position  int    `json:"position"`
	IsPK      bool   `json:"isPk,omitempty"`
}

// TableStats 表统计信息（pg_stat_user_tables，可能为空）。
type TableStats struct {
	LiveTuples      int64  `json:"liveTuples"`
	DeadTuples      int64  `json:"deadTuples"`
	LastVacuum      string `json:"lastVacuum,omitempty"`
	LastAutovacuum  string `json:"lastAutovacuum,omitempty"`
	LastAnalyze     string `json:"lastAnalyze,omitempty"`
	LastAutoanalyze string `json:"lastAutoanalyze,omitempty"`
}

// NewTableSpec 新建表定义。
type NewTableSpec struct {
	Name       string        `json:"name"`
	Comment    string        `json:"comment,omitempty"`
	Columns    []NewColumn   `json:"columns"`
	PrimaryKey []string      `json:"primaryKey,omitempty"`
	Indexes    []IndexChange `json:"indexes,omitempty"`
}

// NewColumn 新建表的列定义。
type NewColumn struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Nullable bool   `json:"nullable"`
	Default  string `json:"default,omitempty"`
	Comment  string `json:"comment,omitempty"`
}

// ColumnChange 列变更。alter 支持同时改名与修改类型/属性。
type ColumnChange struct {
	Action   string  `json:"action"` // add|alter|drop
	Original string  `json:"original,omitempty"`
	Name     string  `json:"name"`
	Type     string  `json:"type,omitempty"`
	Nullable *bool   `json:"nullable,omitempty"`
	Default  *string `json:"default,omitempty"` // nil=不变，""=DROP DEFAULT
	Comment  *string `json:"comment,omitempty"` // nil=不变，""=删除注释
	Using    string  `json:"using,omitempty"`   // 类型变更的 USING 表达式
}

// IndexChange 索引变更。
type IndexChange struct {
	Action  string   `json:"action"`         // add|drop
	Name    string   `json:"name,omitempty"` // add 可空（由 PG 自动命名）；drop 必填
	Unique  bool     `json:"unique,omitempty"`
	Method  string   `json:"method,omitempty"` // btree/hash/gin/gist/brin/spgist
	Columns []string `json:"columns,omitempty"`
	Where   string   `json:"where,omitempty"`
}

// ConstraintChange 约束变更。
type ConstraintChange struct {
	Action         string   `json:"action"` // add|drop
	Name           string   `json:"name"`
	Type           string   `json:"type,omitempty"` // p/u/f/c
	Columns        []string `json:"columns,omitempty"`
	ForeignSchema  string   `json:"foreignSchema,omitempty"`
	ForeignTable   string   `json:"foreignTable,omitempty"`
	ForeignColumns []string `json:"foreignColumns,omitempty"`
	CheckExpr      string   `json:"checkExpr,omitempty"`
	OnDelete       string   `json:"onDelete,omitempty"`
	OnUpdate       string   `json:"onUpdate,omitempty"`
	Deferrable     bool     `json:"deferrable,omitempty"`
}

// TableChangeRequest 表变更请求。NewTable 非空时仅建表。
type TableChangeRequest struct {
	Schema   string        `json:"schema"`
	Table    string        `json:"table,omitempty"`
	NewTable *NewTableSpec `json:"newTable,omitempty"`

	Columns     []ColumnChange     `json:"columns,omitempty"`
	Indexes     []IndexChange      `json:"indexes,omitempty"`
	Constraints []ConstraintChange `json:"constraints,omitempty"`

	RenameTable     string `json:"renameTable,omitempty"`
	Truncate        bool   `json:"truncate,omitempty"`
	RestartIdentity bool   `json:"restartIdentity,omitempty"`
	DropTable       bool   `json:"dropTable,omitempty"`

	ConfirmDestructive bool `json:"confirmDestructive,omitempty"`
}

// DDLStatement 预览中的单条 DDL。
type DDLStatement struct {
	SQL         string `json:"sql"`
	Description string `json:"description"`
	Destructive bool   `json:"destructive,omitempty"`
}

// ChangeWarning 变更风险提示。
type ChangeWarning struct {
	Level   string `json:"level"` // info/warn
	Message string `json:"message"`
}

// TableChangePreview 变更预览。
type TableChangePreview struct {
	Statements  []DDLStatement  `json:"statements"`
	Warnings    []ChangeWarning `json:"warnings"`
	Destructive bool            `json:"destructive"`
}

// TableChangeReport 变更执行报告。
type TableChangeReport struct {
	Executed    int        `json:"executed"`
	DurationMs  int64      `json:"durationMs"`
	Statements  []string   `json:"statements"`
	FailedIndex int        `json:"failedIndex"` // -1 表示成功
	Error       *ErrorInfo `json:"error,omitempty"`
}

// DatabaseProperties 数据库属性。
type DatabaseProperties struct {
	Name      string `json:"name"`
	Owner     string `json:"owner"`
	Encoding  string `json:"encoding"`
	Collate   string `json:"collate"`
	CType     string `json:"ctype"`
	ConnLimit int    `json:"connLimit"`
	Size      string `json:"size"`
	Comment   string `json:"comment,omitempty"`
}

// TypeInfo 可用的用户类型（枚举/域/复合）。
type TypeInfo struct {
	Schema string `json:"schema"`
	Name   string `json:"name"`
	Kind   string `json:"kind"` // enum/domain/composite
}
