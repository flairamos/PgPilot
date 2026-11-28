package driver

import "context"

// MetadataReader 提供对象浏览器与补全所需的全部元数据查询。
// 所有方法实现必须做标识符参数化（不得字符串拼接进 SQL）。
type MetadataReader interface {
	// Databases 返回非模板数据库列表。
	Databases(ctx context.Context) ([]string, error)
	// Schemas 返回指定数据库中的 schema 列表（public 排最前）。
	// 空字符串表示当前连接的数据库。
	Schemas(ctx context.Context, database string) ([]string, error)
	// Tables 返回 schema 下的表/视图/物化视图/外部表/分区表。
	Tables(ctx context.Context, schema string) ([]TableInfo, error)
	// Columns 返回表或视图的列定义。
	Columns(ctx context.Context, schema, table string) ([]ColumnInfo, error)
	// Indexes 返回表的索引。
	Indexes(ctx context.Context, schema, table string) ([]IndexInfo, error)
	// Constraints 返回表的约束。
	Constraints(ctx context.Context, schema, table string) ([]ConstraintInfo, error)
	// Sequences 返回 schema 下的序列。
	Sequences(ctx context.Context, schema string) ([]SequenceInfo, error)
	// Functions 返回 schema 下的函数/存储过程/聚合。
	Functions(ctx context.Context, schema string) ([]FunctionInfo, error)
	// Triggers 返回表上的触发器。
	Triggers(ctx context.Context, schema, table string) ([]TriggerInfo, error)
	// PrimaryKey 返回表主键列名（按序）。无主键返回空。
	PrimaryKey(ctx context.Context, schema, table string) ([]string, error)
	// DDL 从系统目录反向生成对象 DDL。
	DDL(ctx context.Context, schema, object string) (string, error)
	// ServerDefaultSchema 返回当前 search_path 的第一个 schema。
	ServerDefaultSchema(ctx context.Context) (string, error)
}

// 对象类型常量（TableInfo.Type）。
const (
	ObjTable       = "table"
	ObjView        = "view"
	ObjMatView     = "materialized_view"
	ObjForeign     = "foreign_table"
	ObjPartitioned = "partitioned_table"
)

// TableInfo 描述一张表/视图类对象。
type TableInfo struct {
	Schema  string `json:"schema"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Comment string `json:"comment,omitempty"`
}

// ColumnInfo 描述一列的完整定义。
type ColumnInfo struct {
	Name     string `json:"name"`
	DataType string `json:"dataType"`
	Nullable bool   `json:"nullable"`
	Default  string `json:"default,omitempty"`
	Comment  string `json:"comment,omitempty"`
	IsPK     bool   `json:"isPk,omitempty"`
}

// IndexInfo 描述一个索引。
type IndexInfo struct {
	Name       string   `json:"name"`
	IsUnique   bool     `json:"isUnique"`
	IsPrimary  bool     `json:"isPrimary"`
	Columns    []string `json:"columns"`
	Definition string   `json:"definition"`
	Comment    string   `json:"comment,omitempty"`
}

// 约束类型常量（ConstraintInfo.Type）。
const (
	ConsPK        = "p"
	ConsUnique    = "u"
	ConsFK        = "f"
	ConsCheck     = "c"
	ConsExclusion = "x"
)

// ConstraintInfo 描述一个约束。
type ConstraintInfo struct {
	Name           string   `json:"name"`
	Type           string   `json:"type"` // p/u/f/c/x
	Columns        []string `json:"columns"`
	ForeignSchema  string   `json:"foreignSchema,omitempty"`
	ForeignTable   string   `json:"foreignTable,omitempty"`
	ForeignColumns []string `json:"foreignColumns,omitempty"`
	CheckExpr      string   `json:"checkExpr,omitempty"`
	IsDeferrable   bool     `json:"isDeferrable"`
}

// SequenceInfo 描述一个序列。
type SequenceInfo struct {
	Schema    string `json:"schema"`
	Name      string `json:"name"`
	DataType  string `json:"dataType"`
	Start     int64  `json:"start"`
	Increment int64  `json:"increment"`
	Comment   string `json:"comment,omitempty"`
}

// 函数类别常量（FunctionInfo.Kind）。
const (
	FuncNormal    = "function"
	FuncProcedure = "procedure"
	FuncAggregate = "aggregate"
	FuncWindow    = "window"
)

// FunctionInfo 描述一个函数/存储过程。
type FunctionInfo struct {
	Schema     string `json:"schema"`
	Name       string `json:"name"`
	Args       string `json:"args"` // 形如 (a integer, b text)
	Returns    string `json:"returns,omitempty"`
	Kind       string `json:"kind"`
	Language   string `json:"language,omitempty"`
	Definition string `json:"definition,omitempty"` // CREATE OR REPLACE FUNCTION ...
	Comment    string `json:"comment,omitempty"`
}

// TriggerInfo 描述一个触发器。
type TriggerInfo struct {
	Name       string `json:"name"`
	Table      string `json:"table"`
	Timing     string `json:"timing"`    // BEFORE/AFTER/INSTEAD OF
	Events     string `json:"events"`    // INSERT/UPDATE/DELETE/TRUNCATE
	Statement  string `json:"statement"` // ROW/STATEMENT
	Definition string `json:"definition"`
	Comment    string `json:"comment,omitempty"`
}
