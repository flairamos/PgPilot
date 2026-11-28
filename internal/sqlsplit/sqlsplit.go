// Package sqlsplit 将 SQL 脚本切分为逐条语句。
//
// 处理规则：
//   - 单引号字符串（含 ” 与 \' 转义）、双引号标识符内的分号不切分
//   - $$...$$ 与 $tag...$tag 美元引号内不切分（tag 支持 $func$ 等命名形式）
//   - -- 行注释与 /* */ 块注释（可嵌套）内不切分；注释随语句保留
//   - 仅注释/空白的片段不产出语句
package sqlsplit

import (
	"strings"
	"unicode"
)

// Statement 是切分出的一条语句。
type Statement struct {
	Text        string // 语句文本（不含结尾分号，含前导注释）
	Start       int    // 在原始输入中的起始字节偏移
	StartLine   int    // 在原始输入中的起始行号（1 基）
	End         int    // 结束字节偏移（不含分号）
	Semicoloned bool   // 是否以分号结尾（PG 允许最后一条省略分号）
}

// SplitStatements 将 SQL 脚本切分为逐条语句。
//
// 处理规则：
//   - 单引号字符串（含 ” 与 \' 转义）、双引号标识符内的分号不切分
//   - $$...$$ 与 $tag...$tag 美元引号内不切分（tag 支持 $func$ 等命名形式）
//   - -- 行注释与 /* */ 块注释（可嵌套）内不切分；注释随语句保留
//   - 仅注释/空白的片段不产出语句
func SplitStatements(input string) []Statement {
	var out []Statement
	n := len(input)
	i := 0
	line := 1

	// take 消费一段字节并累计行数。
	take := func(ln int) {
		line += strings.Count(input[i:i+ln], "\n")
		i += ln
	}

	for i < n {
		start := i
		startLine := line
		hasContent := false

		for i < n {
			c := input[i]
			switch {
			case c == '\'':
				hasContent = true
				take(scanSingleQuoted(input[i:]))
			case c == '"':
				hasContent = true
				take(scanDoubleQuoted(input[i:]))
			case c == '$':
				if tagLen := dollarTagLen(input[i:]); tagLen > 0 {
					hasContent = true
					take(scanDollarQuoted(input[i:]))
				} else {
					hasContent = true
					take(1)
				}
			case c == '-' && i+1 < n && input[i+1] == '-':
				j := strings.IndexByte(input[i:], '\n')
				if j < 0 {
					take(len(input) - i)
				} else {
					take(j + 1)
				}
			case c == '/' && i+1 < n && input[i+1] == '*':
				hasContent = true
				endRel := scanBlockComment(input[i:])
				take(endRel)
			case c == ';':
				if hasContent {
					text := strings.TrimRight(input[start:i], " \t\r\n")
					out = append(out, Statement{
						Text: text, Start: start, StartLine: startLine,
						End: start + len(text), Semicoloned: true,
					})
				}
				take(1)
				for i < n && isSpaceByte(input[i]) {
					take(1)
				}
				goto nextStatement
			case isSpaceByte(c):
				take(1)
			default:
				hasContent = true
				take(1)
			}
		}
		// 输入结束：产出最后一条语句（即使无分号）。
		if hasContent {
			text := strings.TrimRight(input[start:i], " \t\r\n")
			out = append(out, Statement{
				Text: text, Start: start, StartLine: startLine,
				End: start + len(text), Semicoloned: false,
			})
		}
	nextStatement:
	}
	return out
}

func isSpaceByte(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\v' || c == '\f'
}

// scanSingleQuoted 返回相对偏移：跳过单引号字符串（s[0]=='\”）。
func scanSingleQuoted(s string) int {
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
	return len(s) // 未闭合，取到末尾
}

func scanDoubleQuoted(s string) int {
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

// dollarTagLen 判断 s 是否以合法美元引号标签开始（$$ 或 $tag$）。
// 返回标签长度（含两个 $）；非美元引号返回 0。
func dollarTagLen(s string) int {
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
		if i > 63 { // NAMEDATALEN 防御
			return 0
		}
	}
	return 0
}

// scanDollarQuoted 返回相对偏移：跳过 $tag$...$tag$。
func scanDollarQuoted(s string) int {
	tagLen := dollarTagLen(s)
	if tagLen == 0 {
		return 1
	}
	closer := s[:tagLen]
	idx := strings.Index(s[tagLen:], closer)
	if idx < 0 {
		return len(s)
	}
	return tagLen + idx + tagLen
}

// scanBlockComment 返回相对偏移：跳过可嵌套块注释（s 以 /* 开始）。
func scanBlockComment(s string) int {
	depth := 1
	i := 2
	for i < len(s) && depth > 0 {
		if i+1 < len(s) && s[i] == '/' && s[i+1] == '*' {
			depth++
			i += 2
		} else if i+1 < len(s) && s[i] == '*' && s[i+1] == '/' {
			depth--
			i += 2
		} else {
			i++
		}
	}
	return i
}

// FirstKeyword 返回语句首个关键字（大写）。用于类型判定与危险语句识别。
// StatementAt 返回光标字节偏移所在的语句文本。
//
// 规则：光标落在语句正文或结尾分号上返回该语句；落在语句之间的空白时
// 返回其后第一条语句；超出末尾返回最后一条。无有效语句时返回空串。
func StatementAt(input string, cursor int) string {
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(input) {
		cursor = len(input)
	}
	stmts := SplitStatements(input)
	if len(stmts) == 0 {
		return ""
	}
	for _, s := range stmts {
		if cursor >= s.Start && cursor <= s.End+1 {
			return s.Text
		}
	}
	for _, s := range stmts {
		if s.Start > cursor {
			return s.Text
		}
	}
	return stmts[len(stmts)-1].Text
}

func FirstKeyword(stmtText string) string {
	s := strings.TrimLeft(stripLeadingComments(stmtText), " \t\r\n(")
	end := 0
	for end < len(s) {
		c := s[end]
		if unicode.IsLetter(rune(c)) || c == '_' {
			end++
		} else {
			break
		}
	}
	return strings.ToUpper(s[:end])
}

// stripLeadingComments 去掉语句前导空白与注释。
func stripLeadingComments(s string) string {
	i := 0
	for i < len(s) {
		switch {
		case isSpaceByte(s[i]):
			i++
		case s[i] == '-' && i+1 < len(s) && s[i+1] == '-':
			j := strings.IndexByte(s[i:], '\n')
			if j < 0 {
				return s[i:]
			}
			i += j + 1
		case s[i] == '/' && i+1 < len(s) && s[i+1] == '*':
			j := strings.Index(s[i+2:], "*/")
			if j < 0 {
				return s[i:]
			}
			i += j + 4
		default:
			return s[i:]
		}
	}
	return s[i:]
}
