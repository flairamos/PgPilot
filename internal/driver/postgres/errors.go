package postgres

import (
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/pgpilot/pgpilot/internal/driver"
	"github.com/pgpilot/pgpilot/internal/sqlsplit"
)

// connTimeout 返回 SSH 连接超时配置。
func connTimeout(cfg *driver.SSHTunnelConfig) time.Duration {
	return 10 * time.Second
}

// classifyError 将底层错误映射为分类后的 driver.ErrorInfo。
func classifyError(err error) error {
	if err == nil {
		return nil
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		info := &driver.ErrorInfo{
			Message:  pgErr.Message,
			Code:     pgErr.Code,
			Position: int(pgErr.Position),
			Detail:   pgErr.Detail,
			Hint:     pgErr.Hint,
		}
		if info.Message == "" {
			info.Message = pgErr.Error()
		}
		info.Kind = kindFromPgError(pgErr)
		return info
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "connection refused"),
		strings.Contains(msg, "no such host"),
		strings.Contains(msg, "i/o timeout"),
		strings.Contains(msg, "connection reset"),
		strings.Contains(msg, "broken pipe"):
		return &driver.ErrorInfo{Message: friendlyNet(msg), Kind: "network"}
	case strings.Contains(msg, "SSL"), strings.Contains(msg, "TLS"), strings.Contains(msg, "ssl"):
		return &driver.ErrorInfo{Message: "SSL 连接失败（检查 SSL 模式与证书配置）\n" + msg, Kind: "ssl"}
	}
	return &driver.ErrorInfo{Message: msg, Kind: "other"}
}

func friendlyNet(msg string) string {
	switch {
	case strings.Contains(msg, "connection refused"):
		return "无法连接：目标端口拒绝连接（服务未启动或地址/端口错误）\n" + msg
	case strings.Contains(msg, "no such host"):
		return "无法连接：主机名无法解析\n" + msg
	case strings.Contains(msg, "timeout"):
		return "连接超时\n" + msg
	default:
		return "网络错误：" + msg
	}
}

// kindFromPgError 按 SQLSTATE 与消息归类错误。
func kindFromPgError(e *pgconn.PgError) string {
	code := e.Code
	switch {
	case code == "57014":
		// statement_timeout 与用户取消都返回 57014，按消息区分。
		if strings.Contains(e.Message, "statement timeout") {
			return "timeout"
		}
		return "canceled"
	case code == "53300", code == "54000":
		return "server"
	case strings.HasPrefix(code, "28"): // 认证失败
		return "auth"
	case strings.HasPrefix(code, "23"): // 完整性约束
		return "constraint"
	case strings.HasPrefix(code, "42"): // 语法/权限/对象不存在
		if code == "42501" {
			return "permission"
		}
		return "syntax"
	case strings.HasPrefix(code, "08"): // 连接异常
		return "network"
	case strings.HasPrefix(code, "22"): // 数据异常
		return "data"
	case strings.HasPrefix(code, "40"): // 事务回滚
		return "transaction"
	}
	if stringsContainsAny(e.Message, "password authentication", "Peer authentication", "authentication failed") {
		return "auth"
	}
	if stringsContainsAny(e.Message, "SSL", "TLS") {
		return "ssl"
	}
	return "other"
}

// addLine 将错误位置换算为语句内行号并写回 info。
func addLine(info *driver.ErrorInfo, stmtText string) {
	if info == nil || info.Position <= 0 {
		return
	}
	pos := info.Position
	if pos > len(stmtText) {
		pos = len(stmtText)
	}
	line := 1 + strings.Count(stmtText[:pos], "\n")
	info.Line = line
}

// wrapExecErrAt 组装带行号的错误（换算为原始脚本内绝对行号）。
func wrapExecErrAt(err error, stmt sqlsplit.Statement) error {
	info := classifyError(err)
	var einfo *driver.ErrorInfo
	if errors.As(info, &einfo) {
		addLine(einfo, stmt.Text)
		if einfo.Line > 0 && stmt.StartLine > 0 {
			einfo.Line += stmt.StartLine - 1
		}
		return einfo
	}
	return info
}

// wrapExecErr 组装带行号的错误。
func wrapExecErr(err error, stmtText string) error {
	info := classifyError(err)
	var einfo *driver.ErrorInfo
	if errors.As(info, &einfo) {
		addLine(einfo, stmtText)
		return einfo
	}
	return info
}

// stringsContainsAny 依次检查子串。
func stringsContainsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}
