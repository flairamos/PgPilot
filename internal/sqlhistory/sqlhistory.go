// Package sqlhistory 负责清理旧版本遗留的执行历史文件。
// 执行历史功能已关闭：不再记录、展示或提供清空入口。
package sqlhistory

import (
	"errors"
	"os"
	"path/filepath"
)

// PurgeLegacyHistory 删除旧版本产生的 history.db 及其 WAL/SHM 文件。
// 文件不存在不是错误。
func PurgeLegacyHistory() error {
	base := os.Getenv("PGPILOT_DATA_DIR")
	if base == "" {
		var err error
		base, err = os.UserConfigDir()
		if err != nil {
			return err
		}
	}
	dir := filepath.Join(base, "PgPilot")
	var firstErr error
	for _, name := range []string{"history.db", "history.db-wal", "history.db-shm", "history.db-journal"} {
		err := os.Remove(filepath.Join(dir, name))
		if err != nil && !errors.Is(err, os.ErrNotExist) && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
