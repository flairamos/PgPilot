package session

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// DraftTab 是一个标签页的本地草稿（防崩溃丢失）。
type DraftTab struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	ConnID   string `json:"connId,omitempty"`
	Database string `json:"database,omitempty"`
	Content  string `json:"content"`
	Active   bool   `json:"active,omitempty"`
	Order    int    `json:"order"`
}

// DraftFile 草稿文件结构。
type DraftFile struct {
	Version int        `json:"version"`
	Tabs    []DraftTab `json:"tabs"`
}

// draftsPath 计算草稿文件路径。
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

// SaveDrafts 保存标签页草稿。
func SaveDrafts(tabs []DraftTab) error {
	path, err := draftsPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(DraftFile{Version: 1, Tabs: tabs}, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// LoadDrafts 读取标签页草稿；无文件返回空列表。
func LoadDrafts() ([]DraftTab, error) {
	path, err := draftsPath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return []DraftTab{}, nil
		}
		return nil, err
	}
	var f DraftFile
	if err := json.Unmarshal(data, &f); err != nil {
		return []DraftTab{}, nil // 损坏的草稿不阻塞启动
	}
	if f.Tabs == nil {
		f.Tabs = []DraftTab{}
	}
	return f.Tabs, nil
}
