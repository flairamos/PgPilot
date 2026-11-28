package postgres

import (
	"context"
	"encoding/json"

	"github.com/pgpilot/pgpilot/internal/driver"
	"github.com/pgpilot/pgpilot/internal/sqlsplit"
)

// explainPlanMirror 对应 EXPLAIN (FORMAT JSON) 输出结构（字段镜像）。
type explainPlanMirror struct {
	Plan          explainNodeMirror `json:"Plan"`
	PlanningTime  *float64          `json:"Planning Time,omitempty"`
	ExecutionTime *float64          `json:"Execution Time,omitempty"`
	Triggers      []json.RawMessage `json:"Triggers,omitempty"`
}

type explainNodeMirror struct {
	NodeType          string              `json:"Node Type"`
	RelationName      string              `json:"Relation Name,omitempty"`
	Alias             string              `json:"Alias,omitempty"`
	ActualTotalTime   *float64            `json:"Actual Total Time,omitempty"`
	ActualRows        *float64            `json:"Actual Rows,omitempty"`
	ActualLoops       *int64              `json:"Actual Loops,omitempty"`
	PlanRows          *int64              `json:"Plan Rows,omitempty"`
	PlanWidth         *int64              `json:"Plan Width,omitempty"`
	TotalCost         *float64            `json:"Total Cost,omitempty"`
	ActualStartupTime *float64            `json:"Actual Startup Time,omitempty"`
	Filter            string              `json:"Filter,omitempty"`
	IndexCond         string              `json:"Index Cond,omitempty"`
	JoinFilter        string              `json:"Join Filter,omitempty"`
	HashCond          string              `json:"Hash Cond,omitempty"`
	SortKey           []string            `json:"Sort Key,omitempty"`
	SortMethod        string              `json:"Sort Method,omitempty"`
	SharedHitBlocks   *int64              `json:"Shared Hit Blocks,omitempty"`
	SharedReadBlocks  *int64              `json:"Shared Read Blocks,omitempty"`
	Plans             []explainNodeMirror `json:"Plans,omitempty"`
}

// runExplainJSON 对连接池执行 EXPLAIN (ANALYZE, FORMAT JSON)。
func (c *pgConn) Explain(ctx context.Context, sql string, analyze bool) (*driver.ExplainRoot, error) {
	// 拦截脚本式输入：仅允许单条语句。
	if len(sqlsplit.SplitStatements(sql)) > 1 {
		return nil, &driver.ErrorInfo{Message: "EXPLAIN 仅支持单条语句", Kind: "other"}
	}
	prefix := "EXPLAIN (FORMAT JSON"
	if analyze {
		prefix = "EXPLAIN (ANALYZE, FORMAT JSON"
	}
	wrapped := prefix + ") " + sql

	rows, err := c.pool.Query(ctx, wrapped)
	if err != nil {
		return nil, classifyError(err)
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, classifyError(err)
		}
		return nil, &driver.ErrorInfo{Message: "EXPLAIN 未返回结果", Kind: "other"}
	}
	var raw []byte
	if err := rows.Scan(&raw); err != nil {
		return nil, classifyError(err)
	}
	for rows.Next() {
	} // 清空残余行
	rows.Close()

	var arr []explainPlanMirror
	if err := json.Unmarshal(raw, &arr); err != nil {
		return nil, &driver.ErrorInfo{Message: "EXPLAIN 结果解析失败: " + err.Error(), Kind: "other"}
	}
	if len(arr) == 0 {
		return nil, &driver.ErrorInfo{Message: "EXPLAIN 结果为空", Kind: "other"}
	}
	return buildExplainRoot(&arr[0], analyze), nil
}

// buildExplainRoot 将镜像结构转为树并计算派生指标。
func buildExplainRoot(m *explainPlanMirror, analyzed bool) *driver.ExplainRoot {
	root := convertNode(&m.Plan)
	root.RowDeviation = deviation(root)
	r := &driver.ExplainRoot{
		Root:            root,
		Analyzed:        analyzed,
		PlanningTimeMs:  derefF(m.PlanningTime),
		ExecutionTimeMs: derefF(m.ExecutionTime),
	}
	if analyzed {
		r.TotalRootTimeMs = root.ActualTotalTimeMs * float64(maxInt64(root.ActualLoops, 1))
		computeSelfTime(root)
	}
	return r
}

func convertNode(m *explainNodeMirror) *driver.ExplainNode {
	n := &driver.ExplainNode{
		NodeType:            m.NodeType,
		Relation:            m.RelationName,
		Alias:               m.Alias,
		Filter:              m.Filter,
		IndexCond:           m.IndexCond,
		JoinFilter:          m.JoinFilter,
		HashCond:            m.HashCond,
		SortKey:             m.SortKey,
		SortMethod:          m.SortMethod,
		ActualTotalTimeMs:   derefF(m.ActualTotalTime),
		ActualRows:          derefF(m.ActualRows),
		ActualLoops:         derefI(m.ActualLoops),
		PlanRows:            derefI(m.PlanRows),
		PlanWidth:           derefI(m.PlanWidth),
		TotalCost:           derefF(m.TotalCost),
		ActualStartupTimeMs: derefF(m.ActualStartupTime),
		SharedHitBlocks:     derefI(m.SharedHitBlocks),
		SharedReadBlocks:    derefI(m.SharedReadBlocks),
	}
	for i := range m.Plans {
		n.Children = append(n.Children, convertNode(&m.Plans[i]))
	}
	return n
}

// deviation 行数估计 vs 实际的偏差倍率（>1 倍；用于 >10 倍标橙）。
func deviation(n *driver.ExplainNode) float64 {
	if n.PlanRows <= 0 || n.ActualLoops <= 0 {
		return 0
	}
	actualPerLoop := n.ActualRows / float64(n.ActualLoops)
	if actualPerLoop < 1 {
		actualPerLoop = 1
	}
	plan := float64(n.PlanRows)
	if plan < 1 {
		plan = 1
	}
	if actualPerLoop > plan {
		return actualPerLoop / plan
	}
	return plan / actualPerLoop
}

// computeSelfTime 计算节点自身耗时 = 总耗时 − Σ子节点耗时（按 loops 归一）。
func computeSelfTime(n *driver.ExplainNode) {
	var childTime float64
	for _, ch := range n.Children {
		computeSelfTime(ch)
		loops := maxInt64(ch.ActualLoops, 1)
		// 子节点 Actual Total Time 已是单次循环均值，按父节点的循环数放大。
		childTime += ch.ActualTotalTimeMs * float64(loops) / float64(maxInt64(n.ActualLoops, 1))
	}
	self := n.ActualTotalTimeMs - childTime
	if self < 0 {
		self = 0
	}
	n.SelfTimeMs = self
}

func derefF(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

func derefI(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func maxInt64(v int64, min int64) int64 {
	if v < min {
		return min
	}
	return v
}
