// Package session 草稿文件清理。
// 自动恢复标签页草稿功能已关闭：应用启动时删除旧 drafts.json。
package session

import (
	"errors"
	"os"
	"path/filepath"
)

func draftsPath() (string, error) {
	base := os.Getenv("PGPILOT_DATA_DIR")
	if base == "" {
		var err error
		base, err = os.UserConfigDir()
		if err != nil {
			return "", err
		}
	}
	return filepath.Join(base, "PgPilot", "drafts.json"), nil
}

// PurgeDrafts 删除旧版本遗留的标签页草稿文件。文件不存在不是错误。
func PurgeDrafts() error {
	path, err := draftsPath()
	if err != nil {
		return err
	}
	var firstErr error
	for _, p := range []string{path, path + ".tmp"} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
