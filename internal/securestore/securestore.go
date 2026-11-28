// Package securestore 安全凭据存取。
//
// Windows 上使用 Windows Credential Manager（wincred），
// Target Name 规范：`PgPilot/connection/{uuid}`；
// 非 Windows 平台（仅开发/测试用途）使用本地文件存储，
// 以 AES-GCM 加密落盘，权限 0600。
//
// 密码永不以明文写入任何持久化文件。
package securestore

import (
	"errors"
	"fmt"
)

// 分类错误，便于 UI 呈现。
var (
	// ErrNotFound 目标条目不存在。
	ErrNotFound = errors.New("securestore: credential not found")
	// ErrUnavailable 平台凭据存储不可用（如 Linux 下文件权限错误）。
	ErrUnavailable = errors.New("securestore: storage unavailable")
)

// TargetName 生成存储目标名。规范：PgPilot/connection/{uuid}。
// kind 为空表示连接密码；可为 "passphrase" 等扩展用途。
func TargetName(uuid, kind string) string {
	if kind == "" {
		return fmt.Sprintf("PgPilot/connection/%s", uuid)
	}
	return fmt.Sprintf("PgPilot/connection/%s/%s", uuid, kind)
}

// Save 写入凭据（覆盖已有值）。
func Save(target, secret string) error {
	return platformSave(target, secret)
}

// Load 读取凭据；不存在返回 ErrNotFound。
func Load(target string) (string, error) {
	return platformLoad(target)
}

// Delete 删除凭据；不存在视为成功（幂等）。
func Delete(target string) error {
	return platformDelete(target)
}
