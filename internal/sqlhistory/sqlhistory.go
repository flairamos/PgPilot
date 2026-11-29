// Package sqlhistory 执行历史（SQLite 本地存储）。
//
// 记录：时间、连接名、SQL 文本、耗时、成功/失败。
// 保留最近 5000 条，超出自动清理。
package sqlhistory

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite" // 纯 Go SQLite 驱动
)

// MaxEntries 历史保留上限。
const MaxEntries = 5000

// PreviewBytes 历史列表返回的 SQL 预览字节上限；完整 SQL 通过 Get 按需读取。
const PreviewBytes = 512

// Entry 一条执行历史。
type Entry struct {
	ID         int64  `json:"id"`
	Timestamp  int64  `json:"timestamp"` // Unix 毫秒
	ConnName   string `json:"connName"`
	Database   string `json:"database,omitempty"`
	SQL        string `json:"sql"`
	DurationMs int64  `json:"durationMs"`
	Success    bool   `json:"success"`
	ErrorMsg   string `json:"errorMsg,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
}

// Store 历史存储。
type Store struct {
	mu   sync.Mutex
	db   *sql.DB
	path string
}

// Open 打开（或创建）历史库。
func Open() (*Store, error) {
	base := os.Getenv("PGPILOT_DATA_DIR")
	if base == "" {
		var err error
		base, err = os.UserConfigDir()
		if err != nil {
			return nil, err
		}
	}
	dir := filepath.Join(base, "PgPilot")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "history.db")
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, path: path}
	if err := s.init(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) init() error {
	_, err := s.db.Exec(`
		CREATE TABLE IF NOT EXISTS history (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			ts          INTEGER NOT NULL,
			conn_name   TEXT NOT NULL DEFAULT '',
			database    TEXT NOT NULL DEFAULT '',
			sql_text    TEXT NOT NULL,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			success     INTEGER NOT NULL DEFAULT 0,
			error_msg   TEXT NOT NULL DEFAULT ''
		);
		CREATE INDEX IF NOT EXISTS idx_history_ts ON history(ts);`)
	return err
}

// Add 写入一条记录并裁剪超限历史。
func (s *Store) Add(e Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.Timestamp == 0 {
		e.Timestamp = time.Now().UnixMilli()
	}
	_, err := s.db.Exec(`INSERT INTO history (ts, conn_name, database, sql_text, duration_ms, success, error_msg)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		e.Timestamp, e.ConnName, e.Database, e.SQL, e.DurationMs, boolToInt(e.Success), e.ErrorMsg)
	if err != nil {
		return err
	}
	return s.trim()
}

// trim 清理超出上限的旧记录。
func (s *Store) trim() error {
	var maxID int64
	err := s.db.QueryRow(`SELECT id FROM history ORDER BY id DESC LIMIT 1 OFFSET ?`, MaxEntries-1).Scan(&maxID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // 不足上限
	}
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`DELETE FROM history WHERE id < ?`, maxID)
	return err
}

// List 按时间倒序返回历史（limit<=0 表示 200）。
// SQL 只返回前 PreviewBytes 字节，避免一次加载大量完整脚本；完整内容用 Get。
func (s *Store) List(limit int) ([]Entry, error) {
	if limit <= 0 {
		limit = 200
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT id, ts, conn_name, database,
			substr(sql_text, 1, ?), duration_ms, success, error_msg,
			(length(sql_text) > ?)
		FROM history ORDER BY id DESC LIMIT ?`, PreviewBytes, PreviewBytes, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Entry, 0, limit)
	for rows.Next() {
		var e Entry
		var success, truncated int
		if err := rows.Scan(&e.ID, &e.Timestamp, &e.ConnName, &e.Database, &e.SQL,
			&e.DurationMs, &success, &e.ErrorMsg, &truncated); err != nil {
			return nil, err
		}
		e.Success = success != 0
		e.Truncated = truncated != 0
		out = append(out, e)
	}
	return out, rows.Err()
}

// Get 按 ID 返回一条完整历史。
func (s *Store) Get(id int64) (*Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var e Entry
	var success int
	err := s.db.QueryRow(`SELECT id, ts, conn_name, database, sql_text, duration_ms, success, error_msg
		FROM history WHERE id = ?`, id).
		Scan(&e.ID, &e.Timestamp, &e.ConnName, &e.Database, &e.SQL, &e.DurationMs, &success, &e.ErrorMsg)
	if err != nil {
		return nil, err
	}
	e.Success = success != 0
	return &e, nil
}

// Clear 清空全部历史。
func (s *Store) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM history`)
	return err
}

// Close 关闭存储。
func (s *Store) Close() error { return s.db.Close() }

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
