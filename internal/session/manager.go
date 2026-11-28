// Package session 管理活动的数据库连接与查询会话（标签页绑定）。
//
// 全局状态由 Go 侧持有：连接池、事务会话都在本包维护；
// 前端只持有 ID 引用。不 import 任何具体数据库驱动。
package session

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/pgpilot/pgpilot/internal/driver"
)

// ConnKey 标识一个已打开的连接（连接配置 × 数据库）。
type ConnKey struct {
	ConnID   string `json:"connId"`
	Database string `json:"database"`
}

// String 键字符串形式。
func (k ConnKey) String() string { return k.ConnID + "/" + k.Database }

// ManagedConnection 一个打开中的连接（含其下全部会话 ID）。
type ManagedConnection struct {
	Key        ConnKey
	Conn       driver.Connection
	Version    string
	CreatedAt  time.Time
	SessionIDs []string
}

// ManagedSession 一个查询会话（对应一个标签页）。
type ManagedSession struct {
	ID         string
	Key        ConnKey
	Inner      driver.Session
	Label      string
	CreatedAt  time.Time
	LastActive time.Time
}

// StatusReporter 连接状态回调（由 app 层桥接为前端事件）。
// status: connecting/open/closed/error
type StatusReporter func(key ConnKey, status, message string)

// Manager 连接与会话注册表。
type Manager struct {
	mu       sync.RWMutex
	conns    map[string]*ManagedConnection // key: ConnKey.String()
	sessions map[string]*ManagedSession
	reporter StatusReporter
	idSeq    int
}

// NewManager 创建管理器。
func NewManager() *Manager {
	return &Manager{
		conns:    map[string]*ManagedConnection{},
		sessions: map[string]*ManagedSession{},
	}
}

// SetStatusReporter 注册状态回调。
func (m *Manager) SetStatusReporter(r StatusReporter) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reporter = r
}

func (m *Manager) report(key ConnKey, status, msg string) {
	if m.reporter != nil {
		go m.reporter(key, status, msg)
	}
}

func (m *Manager) nextID(prefix string) string {
	m.idSeq++
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixNano(), m.idSeq)
}

// Connect 打开（或复用）一个连接。
func (m *Manager) Connect(ctx context.Context, key ConnKey, cfg driver.ConnConfig) (*ManagedConnection, error) {
	ks := key.String()
	m.mu.RLock()
	if mc, ok := m.conns[ks]; ok {
		m.mu.RUnlock()
		return mc, nil // 已打开，直接复用
	}
	m.mu.RUnlock()

	m.report(key, "connecting", "")
	conn, err := openDriver(ctx, cfg)
	if err != nil {
		m.report(key, "error", err.Error())
		return nil, err
	}
	version, _ := conn.ServerVersion(ctx)
	mc := &ManagedConnection{Key: key, Conn: conn, Version: version, CreatedAt: time.Now()}
	m.mu.Lock()
	m.conns[ks] = mc
	m.mu.Unlock()
	m.report(key, "open", version)
	return mc, nil
}

// openDriver 经驱动注册表打开连接（不 import 具体驱动实现）。
func openDriver(ctx context.Context, cfg driver.ConnConfig) (driver.Connection, error) {
	d, err := driver.GetDriver("postgres")
	if err != nil {
		return nil, err
	}
	return d.Open(ctx, cfg)
}

// GetConnection 获取打开的连接。
func (m *Manager) GetConnection(key ConnKey) (*ManagedConnection, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	mc, ok := m.conns[key.String()]
	return mc, ok
}

// ListConnections 返回全部打开连接。
func (m *Manager) ListConnections() []*ManagedConnection {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*ManagedConnection, 0, len(m.conns))
	for _, mc := range m.conns {
		out = append(out, mc)
	}
	return out
}

// Disconnect 断开连接：先关闭其全部会话。
func (m *Manager) Disconnect(key ConnKey) error {
	ks := key.String()
	m.mu.Lock()
	mc, ok := m.conns[ks]
	if !ok {
		m.mu.Unlock()
		return nil
	}
	sids := append([]string(nil), mc.SessionIDs...)
	delete(m.conns, ks)
	m.mu.Unlock()

	for _, sid := range sids {
		if s := m.removeSession(sid); s != nil {
			_ = s.Inner.Close()
		}
	}
	_ = mc.Conn.Close()
	m.report(key, "closed", "")
	return nil
}

// CreateSession 为指定连接创建查询会话。
func (m *Manager) CreateSession(key ConnKey, label string) (*ManagedSession, error) {
	ks := key.String()
	m.mu.RLock()
	mc, ok := m.conns[ks]
	m.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("session: connection %s not open", ks)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	inner, err := mc.Conn.Session(ctx)
	if err != nil {
		return nil, err
	}
	s := &ManagedSession{
		ID:         m.nextID("sess"),
		Key:        key,
		Inner:      inner,
		Label:      label,
		CreatedAt:  time.Now(),
		LastActive: time.Now(),
	}
	m.mu.Lock()
	mc.SessionIDs = append(mc.SessionIDs, s.ID)
	m.sessions[s.ID] = s
	m.mu.Unlock()
	return s, nil
}

// GetSession 获取会话。
func (m *Manager) GetSession(id string) (*ManagedSession, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.sessions[id]
	if !ok {
		return nil, fmt.Errorf("session: %s not found", id)
	}
	return s, nil
}

// CloseSession 关闭单个会话。
func (m *Manager) CloseSession(id string) error {
	s := m.removeSession(id)
	if s == nil {
		return nil
	}
	return s.Inner.Close()
}

func (m *Manager) removeSession(id string) *ManagedSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	if !ok {
		return nil
	}
	delete(m.sessions, id)
	if mc, ok := m.conns[s.Key.String()]; ok {
		for i, sid := range mc.SessionIDs {
			if sid == id {
				mc.SessionIDs = append(mc.SessionIDs[:i], mc.SessionIDs[i+1:]...)
				break
			}
		}
	}
	return s
}

// Shutdown 关闭全部连接（应用退出时）。
func (m *Manager) Shutdown() {
	for _, mc := range m.ListConnections() {
		_ = m.Disconnect(mc.Key)
	}
}
