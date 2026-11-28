// Package sqlfmt 内置 SQL 格式化器（F-E08）。
//
// 保守策略：关键字大写、主要子句换行、AND/OR 缩进换行、
// 保持字符串/注释原样。不做完整语义解析。
package sqlfmt

import (
	"strings"
	"unicode"
)

// majorClauses 主子句：换行且不缩进。
var majorClauses = map[string]bool{
	"SELECT": true, "FROM": true, "WHERE": true, "GROUP": true, "HAVING": true,
	"ORDER": true, "LIMIT": true, "OFFSET": true, "VALUES": true, "SET": true,
	"RETURNING": true, "WINDOW": true,
}

// composedClauses 组合子句：前后都换行。
var composedClauses = map[string]bool{
	"UNION": true, "INTERSECT": true, "EXCEPT": true,
}

// joinKeywords JOIN 类关键字：换行。
var joinKeywords = map[string]bool{
	"JOIN": true, "LEFT": false, "RIGHT": false, "INNER": false, "OUTER": false,
	"FULL": false, "CROSS": false, "NATURAL": false,
}

// andOr 需要缩进换行的连接词。
var andOr = map[string]bool{"AND": true, "OR": true}

// keywords 所有关键字（大写化集合，保守覆盖常用集）。
var keywords = map[string]bool{}

func init() {
	for _, w := range []string{
		"SELECT", "FROM", "WHERE", "GROUP", "BY", "HAVING", "ORDER", "LIMIT", "OFFSET",
		"INSERT", "INTO", "VALUES", "UPDATE", "DELETE", "SET", "AND", "OR", "NOT", "NULL",
		"IS", "IN", "BETWEEN", "LIKE", "ILIKE", "EXISTS", "AS", "ON", "USING", "JOIN",
		"LEFT", "RIGHT", "INNER", "OUTER", "FULL", "CROSS", "NATURAL", "UNION", "ALL",
		"INTERSECT", "EXCEPT", "DISTINCT", "CASE", "WHEN", "THEN", "ELSE", "END",
		"CREATE", "TABLE", "VIEW", "INDEX", "DROP", "ALTER", "ADD", "COLUMN", "CONSTRAINT",
		"PRIMARY", "KEY", "FOREIGN", "REFERENCES", "UNIQUE", "CHECK", "DEFAULT", "TRUNCATE",
		"WITH", "RECURSIVE", "RETURNING", "ASC", "DESC", "NULLS", "FIRST", "LAST",
		"BEGIN", "COMMIT", "ROLLBACK", "EXPLAIN", "ANALYZE", "VERBOSE", "FORMAT",
		"FOR", "UPDATE", "SHARE", "NOWAIT", "SKIP", "LOCKED", "OF",
	} {
		keywords[w] = true
	}
}

// Format 格式化 SQL。
func Format(sql string) string {
	toks := tokenize(sql)
	if len(toks) == 0 {
		return sql
	}
	var out strings.Builder
	indent := 0
	justNewline := false
	prev := token{}

	newLine := func(pad int) {
		out.WriteString("\n")
		out.WriteString(strings.Repeat("  ", pad))
		justNewline = true
	}

	for i, t := range toks {
		isKw := t.kind == tokWord && keywords[strings.ToUpper(t.text)]
		prevIsKw := prev.kind == tokWord && keywords[strings.ToUpper(prev.text)]
		text := t.text
		if isKw {
			text = strings.ToUpper(t.text)
		}

		if i > 0 {
			sep := " "
			switch {
			case text == ",", text == ")", text == ";":
				sep = ""
			case text == "(" && prev.kind == tokWord && !prevIsKw:
				sep = "" // 函数调用 COUNT( / f(
			case prev.text == "(" && t.kind == tokWord && !isKw:
				sep = "" // ( 后的普通标识符：(a → "(a"
			case prev.text == "(" && t.kind == tokOp:
				sep = "" // ( 后的运算符：count(*) → "count(*)"
			case prev.text == "(":
				sep = " " // ( 后的关键字等保持同行，不换行
			case isKw && (composedClauses[text] || majorClauses[text] ||
				joinCandidates(text, prev)):
				newLine(indent)
				sep = ""
			case isKw && (text == "AND" || text == "OR" || text == "WHEN" || text == "ELSE"):
				newLine(indent + 1)
				sep = ""
			case prev.kind == tokComma && inFromClause(toks, i):
				newLine(indent)
				sep = ""
			}
			if !justNewline && sep != "" {
				out.WriteString(sep)
			}
		}

		out.WriteString(text)
		justNewline = false

		if text == "(" {
			indent++
		} else if text == ")" && indent > 0 {
			indent--
		}
		prev = t
	}
	return out.String()
}

// joinCandidates LEFT/RIGHT/INNER/OUTER/FULL/CROSS + JOIN 换行。
func joinCandidates(text string, prev token) bool {
	switch text {
	case "JOIN":
		return true
	case "LEFT", "RIGHT", "FULL", "INNER", "OUTER", "CROSS", "NATURAL":
		return !keywords[prev.text]
	}
	return false
}

// inFromClause 判断 toks[i]（位于逗号后）是否处于 FROM 子句多表列表。
func inFromClause(toks []token, i int) bool {
	for j := i - 1; j >= 0 && j > i-50; j-- {
		t := toks[j]
		if t.kind == tokWord {
			w := strings.ToUpper(t.text)
			if w == "FROM" {
				return true
			}
			if majorClauses[w] || w == "WHERE" || w == "JOIN" {
				return false
			}
		}
	}
	return false
}

type tokKind int

const (
	tokWord tokKind = iota
	tokString
	tokNumber
	tokOp
	tokComma
	tokComment
)

type token struct {
	text string
	kind tokKind
}

// tokenize 词法切分：字符串/标识符/注释原样保留。
func tokenize(sql string) []token {
	var out []token
	i := 0
	n := len(sql)
	for i < n {
		c := sql[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			i++
		case c == '-' && i+1 < n && sql[i+1] == '-':
			j := strings.IndexByte(sql[i:], '\n')
			if j < 0 {
				j = n - i
			}
			out = append(out, token{text: sql[i : i+j], kind: tokComment})
			i += j
		case c == '/' && i+1 < n && sql[i+1] == '*':
			j := strings.Index(sql[i+2:], "*/")
			end := n
			if j >= 0 {
				end = i + 2 + j + 2
			}
			out = append(out, token{text: sql[i:end], kind: tokComment})
			i = end
		case c == '\'':
			j := scanString(sql[i:])
			out = append(out, token{text: sql[i : i+j], kind: tokString})
			i += j
		case c == '"':
			j := scanQuotedIdentF(sql[i:])
			out = append(out, token{text: sql[i : i+j], kind: tokWord})
			i += j
		case c == '$' && dollarLenF(sql[i:]) > 0:
			tagLen := dollarLenF(sql[i:])
			j := scanDollarF(sql[i:], tagLen)
			out = append(out, token{text: sql[i : i+j], kind: tokString})
			i += j
		case c >= '0' && c <= '9':
			j := i
			for j < n && (unicode.IsDigit(rune(sql[j])) || sql[j] == '.' ||
				(j > i && (sql[j] == 'e' || sql[j] == 'E'))) {
				j++
			}
			out = append(out, token{text: sql[i:j], kind: tokNumber})
			i = j
		case unicode.IsLetter(rune(c)) || c == '_':
			j := i
			for j < n && (unicode.IsLetter(rune(sql[j])) || unicode.IsDigit(rune(sql[j])) || sql[j] == '_') {
				j++
			}
			out = append(out, token{text: sql[i:j], kind: tokWord})
			i = j
		case c == ',':
			out = append(out, token{text: ",", kind: tokComma})
			i++
		case c == ';':
			out = append(out, token{text: ";", kind: tokOp})
			i++
		default:
			j := i
			for j < n && strings.ContainsRune("+-*/<>=!%~&|^", rune(sql[j])) {
				j++
			}
			if j == i {
				j = i + 1
			}
			out = append(out, token{text: sql[i:j], kind: tokOp})
			i = j
		}
	}
	return out
}

func scanString(s string) int {
	i := 1
	for i < len(s) {
		switch s[i] {
		case '\\':
			i += 2
		case '\'':
			if i+1 < len(s) && s[i+1] == '\'' {
				i += 2
			} else {
				return i + 1
			}
		default:
			i++
		}
	}
	return len(s)
}

func scanQuotedIdentF(s string) int {
	i := 1
	for i < len(s) {
		if s[i] == '"' {
			if i+1 < len(s) && s[i+1] == '"' {
				i += 2
			} else {
				return i + 1
			}
		} else {
			i++
		}
	}
	return len(s)
}

func dollarLenF(s string) int {
	if len(s) < 2 || s[0] != '$' {
		return 0
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if c == '$' {
			return i + 1
		}
		if !(unicode.IsLetter(rune(c)) || c == '_' || (i > 1 && c >= '0' && c <= '9')) {
			return 0
		}
	}
	return 0
}

func scanDollarF(s string, tagLen int) int {
	closer := s[:tagLen]
	idx := strings.Index(s[tagLen:], closer)
	if idx < 0 {
		return len(s)
	}
	return tagLen + idx + tagLen
}
