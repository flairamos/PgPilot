package driver

// ExplainNode 是 EXPLAIN JSON 计划树的节点。
type ExplainNode struct {
	NodeType string `json:"nodeType"`
	// 关系名与别名。
	Relation string `json:"relation,omitempty"`
	Alias    string `json:"alias,omitempty"`
	// 实际执行统计（ANALYZE 时存在）。
	ActualTotalTimeMs   float64 `json:"actualTotalTimeMs,omitempty"`
	ActualRows          float64 `json:"actualRows,omitempty"`
	ActualLoops         int64   `json:"actualLoops,omitempty"`
	PlanRows            int64   `json:"planRows,omitempty"`
	PlanWidth           int64   `json:"planWidth,omitempty"`
	TotalCost           float64 `json:"totalCost,omitempty"`
	ActualStartupTimeMs float64 `json:"actualStartupTimeMs,omitempty"`
	// 其他关键信息。
	Filter           string   `json:"filter,omitempty"`
	IndexCond        string   `json:"indexCond,omitempty"`
	JoinFilter       string   `json:"joinFilter,omitempty"`
	HashCond         string   `json:"hashCond,omitempty"`
	SortKey          []string `json:"sortKey,omitempty"`
	SortMethod       string   `json:"sortMethod,omitempty"`
	SharedHitBlocks  int64    `json:"sharedHitBlocks,omitempty"`
	SharedReadBlocks int64    `json:"sharedReadBlocks,omitempty"`
	// 子树自身耗时（不含子节点），渲染时计算。
	SelfTimeMs float64 `json:"selfTimeMs,omitempty"`
	// 行数偏差倍率（实际/估计），渲染时标橙。
	RowDeviation float64 `json:"rowDeviation,omitempty"`
	// 子节点。
	Children []*ExplainNode `json:"children,omitempty"`
}

// ExplainRoot 一次 EXPLAIN 的完整结果。
type ExplainRoot struct {
	Root            *ExplainNode `json:"root"`
	PlanningTimeMs  float64      `json:"planningTimeMs,omitempty"`
	ExecutionTimeMs float64      `json:"executionTimeMs,omitempty"`
	Analyzed        bool         `json:"analyzed"`
	TotalRootTimeMs float64      `json:"totalRootTimeMs"` // 根节点 ActualTotalTime*Loops，占比分母
}
