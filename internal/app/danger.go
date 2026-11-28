package app

import (
	"strings"

	"github.com/pgpilot/pgpilot/internal/sqlsplit"
)

// RiskCheckResult 危险语句检查结果。
type RiskCheckResult struct {
	Safe bool `json:"safe"`
	// Risks 逐条风险描述（仅含命中规则的语句）。
	Risks []RiskItem `json:"risks,omitempty"`
}

// RiskItem 单条风险。
type RiskItem struct {
	StmtIndex int    `json:"stmtIndex"`
	Kind      string `json:"kind"` // update_no_where / delete_no_where / truncate / drop_table / drop_schema / drop_database
	Target    string `json:"target"`
	SQL       string `json:"sql"`
}

// CheckDangerousApp 检查 SQL 文本中的危险语句（服务入口）。
func (s *SessionService) CheckDangerous(sql string) *RiskCheckResult {
	return CheckDangerous(sql)
}

// CheckDangerous 纯函数：词法级危险语句识别。
func CheckDangerous(sql string) *RiskCheckResult {
	res := &RiskCheckResult{Safe: true}
	stmts := sqlsplit.SplitStatements(sql)
	for i, st := range stmts {
		risk := classifyDanger(st.Text)
		if risk != nil {
			res.Safe = false
			res.Risks = append(res.Risks, RiskItem{
				StmtIndex: i, Kind: risk.Kind, Target: risk.Target, SQL: firstLine2(st.Text, 200),
			})
		}
	}
	return res
}

type dangerInfo struct {
	Kind   string
	Target string
}

// classifyDanger 单语句危险判定（词法扫描，非完整解析）。
func classifyDanger(stmt string) *dangerInfo {
	kw := sqlsplit.FirstKeyword(stmt)
	switch kw {
	case "TRUNCATE":
		return &dangerInfo{Kind: "truncate", Target: targetAfter(stmt, "TRUNCATE")}
	case "DROP":
		rest := upperAfter(stmt, "DROP")
		switch {
		case hasWord(rest, "DATABASE"):
			return &dangerInfo{Kind: "drop_database", Target: targetAfter(stmt, "DATABASE")}
		case hasWord(rest, "SCHEMA"):
			return &dangerInfo{Kind: "drop_schema", Target: targetAfter(stmt, "SCHEMA")}
		case hasWord(rest, "TABLE"):
			return &dangerInfo{Kind: "drop_table", Target: targetAfter(stmt, "TABLE")}
		}
	case "UPDATE":
		if !hasTopLevelWhere(stmt) {
			return &dangerInfo{Kind: "update_no_where", Target: targetAfter(stmt, "UPDATE")}
		}
	case "DELETE":
		if !hasTopLevelWhere(stmt) {
			return &dangerInfo{Kind: "delete_no_where", Target: targetAfter(stmt, "FROM")}
		}
	case "WITH":
		// CTE 包裹的数据修改语句：WITH x AS (...) UPDATE/DELETE ...（可能无 WHERE）
		if sub := extractDMLAfterCTE(stmt); sub != "" {
			return classifyDanger(sub)
		}
	}
	return nil
}

// extractDMLAfterCTE 从 WITH 前导语句中提取主 UPDATE/DELETE 部分。
// 仅识别顶层（括号深度 0）的 UPDATE/DELETE 关键字；排除 SELECT ... FOR UPDATE。
func extractDMLAfterCTE(stmt string) string {
	depth := 0
	i := 0
	n := len(stmt)
	for i < n {
		c := stmt[i]
		switch c {
		case '\'':
			i += scanQuoted(stmt[i:])
			continue
		case '"':
			i += scanQuotedIdent(stmt[i:])
		case '$':
			if tagLen := dollarLen(stmt[i:]); tagLen > 0 {
				i += scanDollar(stmt[i:], tagLen)
				continue
			}
		case '(':
			depth++
		case ')':
			depth--
		default:
			if depth > 0 {
				break
			}
			for _, kw := range []string{"UPDATE", "DELETE"} {
				if i+len(kw) <= n && strings.EqualFold(stmt[i:i+len(kw)], kw) {
					before := byte(' ')
					if i > 0 {
						before = stmt[i-1]
					}
					after := byte(' ')
					if i+len(kw) < n {
						after = stmt[i+len(kw)]
					}
					if isIdentByte(before) || isIdentByte(after) {
						continue
					}
					// 排除 SELECT ... FOR UPDATE（前一个词是 FOR）。
					if kw == "UPDATE" {
						prevWord := prevWordBefore(stmt, i)
						if strings.EqualFold(prevWord, "FOR") {
							continue
						}
					}
					return stmt[i:]
				}
			}
		}
		i++
	}
	return ""
}

// prevWordBefore 返回位置 i 之前的最近一个单词（跳过空白）。
func prevWordBefore(s string, i int) string {
	j := i
	for j > 0 && isSpaceByte3(s[j-1]) {
		j--
	}
	k := j
	for k > 0 && isIdentByte(s[k-1]) {
		k--
	}
	if k >= j {
		return ""
	}
	return s[k:j]
}

func isSpaceByte3(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n'
}

// splitStatementsTop 切分语句（复用语句切分器）。
func splitStatementsTop(sql string) []sqlsplit.Statement {
	return sqlsplit.SplitStatements(sql)
}

// firstKeywordTop 语句首个关键字。
func firstKeywordTop(stmt string) string {
	return sqlsplit.FirstKeyword(stmt)
}

// upperAfter 返回关键字 keyword 之后的内容（大写，词法粗取）。
func upperAfter(stmt, keyword string) string {
	up := strings.ToUpper(stmt)
	idx := strings.Index(up, keyword)
	if idx < 0 {
		return ""
	}
	return strings.TrimSpace(up[idx+len(keyword):])
}

// hasWord 判断文本中是否包含独立单词 word。
func hasWord(text, word string) bool {
	fields := strings.FieldsFunc(text, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_')
	})
	for _, f := range fields {
		if strings.EqualFold(f, word) {
			return true
		}
	}
	return false
}

// targetAfter 提取关键字之后的对象名（到语句末尾或下一关键字），供确认框显示。
func targetAfter(stmt, keyword string) string {
	up := strings.ToUpper(stmt)
	idx := strings.Index(up, keyword)
	if idx < 0 {
		return ""
	}
	rest := strings.TrimSpace(stmt[idx+len(keyword):])
	// 截断到下一个顶级关键字。
	stopWords := []string{"FROM", "SET", "WHERE", "CASCADE", "RESTRICT", "CONCURRENTLY", "OWNED", "USING"}
	end := len(rest)
	for _, sw := range stopWords {
		if i := indexWord(rest, sw); i > 0 && i < end {
			end = i
		}
	}
	t := strings.TrimSpace(rest[:end])
	t = strings.TrimSuffix(t, ";")
	if len(t) > 80 {
		t = t[:80] + "…"
	}
	return t
}

// indexWord 查找独立单词位置。
func indexWord(s, word string) int {
	up := strings.ToUpper(s)
	for i := 0; i+len(word) <= len(up); i++ {
		if up[i:i+len(word)] != word {
			continue
		}
		before := byte(' ')
		if i > 0 {
			before = up[i-1]
		}
		after := byte(' ')
		if i+len(word) < len(up) {
			after = up[i+len(word)]
		}
		if !isIdentByte(before) && !isIdentByte(after) {
			return i
		}
	}
	return -1
}

func isIdentByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '"'
}

// hasTopLevelWhere 判断 UPDATE/DELETE 语句是否包含顶层 WHERE（不含子查询内）。
// 粗粒度词法检查：跟踪括号深度与引号，深度为 0 时出现 WHERE 即视为有。
func hasTopLevelWhere(stmt string) bool {
	depth := 0
	i := 0
	n := len(stmt)
	for i < n {
		c := stmt[i]
		switch c {
		case '\'':
			i += scanQuoted(stmt[i:])
			continue
		case '"':
			i += scanQuotedIdent(stmt[i:])
		case '$':
			if tagLen := dollarLen(stmt[i:]); tagLen > 0 {
				i += scanDollar(stmt[i:], tagLen)
				continue
			}
		case '(':
			depth++
		case ')':
			depth--
		default:
			if depth == 0 && i+5 <= n && strings.EqualFold(stmt[i:i+5], "WHERE") {
				before := byte(' ')
				if i > 0 {
					before = stmt[i-1]
				}
				after := byte(' ')
				if i+5 < n {
					after = stmt[i+5]
				}
				if !isIdentByte(before) && !isIdentByte(after) {
					return true
				}
			}
		}
		i++
	}
	return false
}

func scanQuoted(s string) int {
	// s[0]=='\''
	i := 1
	for i < len(s) {
		switch s[i] {
		case '\\':
			i += 2
			continue
		case '\'':
			if i+1 < len(s) && s[i+1] == '\'' {
				i += 2
				continue
			}
			return i + 1
		}
		i++
	}
	return len(s)
}

func scanQuotedIdent(s string) int {
	i := 1
	for i < len(s) {
		if s[i] == '"' {
			if i+1 < len(s) && s[i+1] == '"' {
				i += 2
				continue
			}
			return i + 1
		}
		i++
	}
	return len(s)
}

func dollarLen(s string) int {
	if len(s) < 2 || s[0] != '$' {
		return 0
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if c == '$' {
			return i + 1
		}
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || (i > 1 && c >= '0' && c <= '9')) {
			return 0
		}
		if i > 63 {
			return 0
		}
	}
	return 0
}

func scanDollar(s string, tagLen int) int {
	closer := s[:tagLen]
	idx := strings.Index(s[tagLen:], closer)
	if idx < 0 {
		return len(s)
	}
	return tagLen + idx + tagLen
}

func firstLine2(s string, max int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > max {
		s = s[:max] + "…"
	}
	return s
}
