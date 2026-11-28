// Package connmgr 管理连接配置：CRUD、分组、颜色、持久化与 schema 迁移。
//
// 持久化文件：%APPDATA%/PgPilot/connections.json（Linux 开发环境为
// ~/.config/PgPilot/connections.json）。文件中永不保存密码——仅保存
// hasCredential 标记，真实凭据存于 securestore。
package connmgr

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/pgpilot/pgpilot/internal/securestore"
)

// 当前配置 schema 版本。变更结构时递增并补充 migrateStep。
const currentSchemaVersion = 3

var (
	ErrNotFound       = errors.New("connmgr: connection not found")
	ErrDuplicate      = errors.New("connmgr: duplicate connection name")
	ErrDuplicateGroup = errors.New("connmgr: duplicate group name")
)

// SSHConfig SSH 隧道配置。
type SSHConfig struct {
	Enabled        bool   `json:"enabled"`
	Host           string `json:"host"`
	Port           int    `json:"port"`
	User           string `json:"user"`
	AuthType       string `json:"authType"` // password | key
	PrivateKeyPath string `json:"privateKeyPath,omitempty"`
	HasPassword    bool   `json:"hasPassword"`             // 密码已存 securestore
	HasPassphrase  bool   `json:"hasPassphrase,omitempty"` // 私钥口令已存 securestore
}

// ConnConfig 一条连接配置（持久化形态，无密码字段）。
type ConnConfig struct {
	ID                 string    `json:"id"` // uuid
	Name               string    `json:"name"`
	Group              string    `json:"group,omitempty"` // 分组名，空为未分组
	Color              string    `json:"color,omitempty"` // 8 色标记，空为无
	Host               string    `json:"host"`
	Port               int       `json:"port"`
	Database           string    `json:"database"`
	User               string    `json:"user"`
	SSLMode            string    `json:"sslMode"` // disable/require/verify-ca/verify-full
	SSLCert            string    `json:"sslCert,omitempty"`
	SSLKey             string    `json:"sslKey,omitempty"`
	SSLRootCert        string    `json:"sslRootCert,omitempty"`
	SSH                SSHConfig `json:"ssh"`
	PoolSize           int       `json:"poolSize"`           // 默认 10
	ConnectTimeoutSecs int       `json:"connectTimeoutSecs"` // 默认 10
	// QueryTimeoutSecs 连接级 statement_timeout（秒）；0 不限制。
	QueryTimeoutSecs int    `json:"queryTimeoutSecs"`
	SavePassword     bool   `json:"savePassword"`
	HasCredential    bool   `json:"hasCredential"`
	Comment          string `json:"comment,omitempty"`
	SortOrder        int    `json:"sortOrder"`
}

// file 是持久化文件的顶层结构。
type file struct {
	SchemaVersion int          `json:"schemaVersion"`
	Groups        []string     `json:"groups,omitempty"` // 显式分组（可为空分组）
	Connections   []ConnConfig `json:"connections"`
}

// Manager 管理全部连接配置。
type Manager struct {
	mu   sync.RWMutex
	path string
	f    file
}

// New 创建 Manager 并加载已有配置。
func New() (*Manager, error) {
	base := os.Getenv("PGPILOT_DATA_DIR")
	if base == "" {
		var err error
		base, err = os.UserConfigDir()
		if err != nil {
			return nil, err
		}
	}
	m := &Manager{path: filepath.Join(base, "PgPilot", "connections.json")}
	if err := m.load(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Manager) load() error {
	data, err := os.ReadFile(m.path)
	if err != nil {
		if os.IsNotExist(err) {
			m.f = file{SchemaVersion: currentSchemaVersion, Groups: []string{}, Connections: []ConnConfig{}}
			return nil
		}
		return fmt.Errorf("connmgr: read config: %w", err)
	}
	var f file
	if err := json.Unmarshal(data, &f); err != nil {
		// 损坏的配置文件不覆盖，显式报错让用户处理。
		return fmt.Errorf("connmgr: parse config %s: %w", m.path, err)
	}
	m.f = f
	if err := m.migrate(); err != nil {
		return err
	}
	m.normalize()
	return nil
}

// migrate 按 schemaVersion 逐级升级。
func (m *Manager) migrate() error {
	for m.f.SchemaVersion < currentSchemaVersion {
		switch m.f.SchemaVersion {
		case 0:
			// v0 → v1：初始版本（补默认值）。
			m.f.SchemaVersion = 1
		case 1:
			// v1 → v2：新增连接级查询超时字段，默认 0。
			for i := range m.f.Connections {
				if m.f.Connections[i].QueryTimeoutSecs < 0 {
					m.f.Connections[i].QueryTimeoutSecs = 0
				}
			}
			m.f.SchemaVersion = 2
		case 2:
			// v2 → v3：新增显式分组列表（空分组可存在）。
			set := map[string]struct{}{}
			for _, c := range m.f.Connections {
				if c.Group != "" {
					set[c.Group] = struct{}{}
				}
			}
			for g := range set {
				m.f.Groups = append(m.f.Groups, g)
			}
			sort.Strings(m.f.Groups)
			m.f.SchemaVersion = 3
		default:
			return fmt.Errorf("connmgr: unknown schema version %d", m.f.SchemaVersion)
		}
	}
	if m.f.SchemaVersion > currentSchemaVersion {
		return fmt.Errorf("connmgr: config written by newer app (schema v%d)", m.f.SchemaVersion)
	}
	return nil
}

// normalize 补齐默认值并确保列表非 nil。
func (m *Manager) normalize() {
	if m.f.Connections == nil {
		m.f.Connections = []ConnConfig{}
	}
	if m.f.Groups == nil {
		m.f.Groups = []string{}
	}
	for i := range m.f.Connections {
		c := &m.f.Connections[i]
		if c.Port <= 0 {
			c.Port = 5432
		}
		if c.PoolSize <= 0 {
			c.PoolSize = 10
		}
		if c.ConnectTimeoutSecs <= 0 {
			c.ConnectTimeoutSecs = 10
		}
		if c.QueryTimeoutSecs < 0 {
			c.QueryTimeoutSecs = 0
		}
		if c.SSLMode == "" {
			c.SSLMode = "disable"
		}
		if c.SSH.Port <= 0 {
			c.SSH.Port = 22
		}
	}
}

func (m *Manager) save() error {
	if err := os.MkdirAll(filepath.Dir(m.path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m.f, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.path)
}

// List 返回全部连接（按分组、排序号、名称排序）。
func (m *Manager) List() []ConnConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ConnConfig, len(m.f.Connections))
	copy(out, m.f.Connections)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Group != b.Group {
			return a.Group < b.Group
		}
		if a.SortOrder != b.SortOrder {
			return a.SortOrder < b.SortOrder
		}
		return a.Name < b.Name
	})
	return out
}

// Get 按 ID 获取连接配置。
func (m *Manager) Get(id string) (ConnConfig, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, c := range m.f.Connections {
		if c.ID == id {
			return c, nil
		}
	}
	return ConnConfig{}, ErrNotFound
}

// nameExists 检查重名（调用方需持锁）。
func (m *Manager) nameExists(name, excludeID string) bool {
	for _, c := range m.f.Connections {
		if c.Name == name && c.ID != excludeID {
			return true
		}
	}
	return false
}

// Create 新建连接。密码（可选）与 SSH 口令（可选）由调用方通过 SetCredential 存入。
func (m *Manager) Create(c ConnConfig) (ConnConfig, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c.Name == "" {
		return ConnConfig{}, errors.New("connmgr: name required")
	}
	if m.nameExists(c.Name, "") {
		return ConnConfig{}, ErrDuplicate
	}
	if c.ID == "" {
		c.ID = newUUID()
	}
	c.SortOrder = nextOrderLocked(m.f.Connections)
	m.f.Connections = append(m.f.Connections, c)
	m.normalize()
	if err := m.save(); err != nil {
		return ConnConfig{}, err
	}
	// 返回 normalize 后的存储值（补齐默认端口/池大小等）。
	for _, stored := range m.f.Connections {
		if stored.ID == c.ID {
			return stored, nil
		}
	}
	return c, nil
}

// Update 全量更新连接配置（按 ID 匹配）。
func (m *Manager) Update(c ConnConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	idx := m.indexOfLocked(c.ID)
	if idx < 0 {
		return ErrNotFound
	}
	if c.Name == "" {
		return errors.New("connmgr: name required")
	}
	if m.nameExists(c.Name, c.ID) {
		return ErrDuplicate
	}
	// 凭据标记不由本方法变更（由 SetCredential/ClearCredential 管理）。
	c.HasCredential = m.f.Connections[idx].HasCredential
	c.SavePassword = m.f.Connections[idx].SavePassword
	m.f.Connections[idx] = c
	m.normalize()
	return m.save()
}

// Delete 删除连接；clearSecret 为 true 时同步清除 securestore 中的凭据。
func (m *Manager) Delete(id string, clearSecret bool) error {
	m.mu.Lock()
	idx := m.indexOfLocked(id)
	if idx < 0 {
		m.mu.Unlock()
		return ErrNotFound
	}
	m.f.Connections = append(m.f.Connections[:idx], m.f.Connections[idx+1:]...)
	err := m.save()
	m.mu.Unlock()
	if clearSecret {
		_ = securestore.Delete(securestore.TargetName(id, ""))
		_ = securestore.Delete(securestore.TargetName(id, "ssh"))
		_ = securestore.Delete(securestore.TargetName(id, "passphrase"))
	}
	return err
}

// Duplicate 复制连接（保留全部配置，仅改名称与 ID；凭据同步复制）。
func (m *Manager) Duplicate(id, newName string) (ConnConfig, error) {
	src, err := m.Get(id)
	if err != nil {
		return ConnConfig{}, err
	}
	if newName == "" {
		newName = src.Name + " (副本)"
	}
	src.ID = newUUID()
	src.Name = newName
	created, err := m.Create(src)
	if err != nil {
		return ConnConfig{}, err
	}
	// 同步复制凭据。
	if secret, err := securestore.Load(securestore.TargetName(id, "")); err == nil {
		_ = securestore.Save(securestore.TargetName(created.ID, ""), secret)
	}
	if ssh, err := securestore.Load(securestore.TargetName(id, "ssh")); err == nil {
		_ = securestore.Save(securestore.TargetName(created.ID, "ssh"), ssh)
	}
	if pp, err := securestore.Load(securestore.TargetName(id, "passphrase")); err == nil {
		_ = securestore.Save(securestore.TargetName(created.ID, "passphrase"), pp)
	}
	m.mu.Lock()
	for i := range m.f.Connections {
		if m.f.Connections[i].ID == created.ID {
			m.f.Connections[i].HasCredential = src.HasCredential
			m.f.Connections[i].SavePassword = src.SavePassword
			m.f.Connections[i].SSH.HasPassword = src.SSH.HasPassword
			m.f.Connections[i].SSH.HasPassphrase = src.SSH.HasPassphrase
		}
	}
	err = m.save()
	m.mu.Unlock()
	return created, err
}

// SetCredential 保存/更新连接密码凭据，并更新 hasCredential 标记。
func (m *Manager) SetCredential(id, password string) error {
	if err := securestore.Save(securestore.TargetName(id, ""), password); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.indexOfLocked(id)
	if i < 0 {
		return ErrNotFound
	}
	m.f.Connections[i].HasCredential = true
	m.f.Connections[i].SavePassword = true
	return m.save()
}

// ClearCredential 清除连接密码凭据并复位标记（用户取消「保存密码」时）。
func (m *Manager) ClearCredential(id string) error {
	_ = securestore.Delete(securestore.TargetName(id, ""))
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.indexOfLocked(id)
	if i < 0 {
		return ErrNotFound
	}
	m.f.Connections[i].HasCredential = false
	m.f.Connections[i].SavePassword = false
	return m.save()
}

// SetSSHSecret 保存 SSH 密码或私钥口令。
func (m *Manager) SetSSHSecret(id, secret, passphrase string) error {
	if secret != "" {
		if err := securestore.Save(securestore.TargetName(id, "ssh"), secret); err != nil {
			return err
		}
	}
	if passphrase != "" {
		if err := securestore.Save(securestore.TargetName(id, "passphrase"), passphrase); err != nil {
			return err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.indexOfLocked(id)
	if i < 0 {
		return ErrNotFound
	}
	if secret != "" {
		m.f.Connections[i].SSH.HasPassword = true
	}
	if passphrase != "" {
		m.f.Connections[i].SSH.HasPassphrase = true
	}
	return m.save()
}

// ResolvePassword 取出连接密码；不存在返回空串与 false。
func (m *Manager) ResolvePassword(id string) (string, bool, error) {
	s, err := securestore.Load(securestore.TargetName(id, ""))
	if err != nil {
		if err == securestore.ErrNotFound {
			return "", false, nil
		}
		return "", false, err
	}
	return s, true, nil
}

// ResolveSSHSecret 取出 SSH 密码与私钥口令。
func (m *Manager) ResolveSSHSecret(id string) (secret, passphrase string, err error) {
	secret, _ = securestore.Load(securestore.TargetName(id, "ssh"))
	passphrase, _ = securestore.Load(securestore.TargetName(id, "passphrase"))
	return secret, passphrase, nil
}

// MoveToGroup 将连接移动到分组（toGroup 为空表示未分组）。
func (m *Manager) MoveToGroup(id, toGroup string) error {
	if strings.TrimSpace(toGroup) == ungroupedLabel {
		toGroup = ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.indexOfLocked(id)
	if i < 0 {
		return ErrNotFound
	}
	m.f.Connections[i].Group = toGroup
	return m.save()
}

// Groups 返回全部分组名（排序）。
// Groups 返回分组列表 = 显式创建的分组 ∪ 连接引用的分组（排序）。
func (m *Manager) Groups() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	set := map[string]struct{}{}
	for _, g := range m.f.Groups {
		if g != "" {
			set[g] = struct{}{}
		}
	}
	for _, c := range m.f.Connections {
		if c.Group != "" {
			set[c.Group] = struct{}{}
		}
	}
	out := make([]string, 0, len(set))
	for g := range set {
		out = append(out, g)
	}
	sort.Strings(out)
	return out
}

// CreateGroup 创建空分组；重名报 ErrDuplicate。
func (m *Manager) CreateGroup(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("connmgr: group name required")
	}
	if name == ungroupedLabel {
		return errors.New("connmgr: reserved group name")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, g := range m.f.Groups {
		if g == name {
			return ErrDuplicateGroup
		}
	}
	for _, c := range m.f.Connections {
		if c.Group == name {
			return ErrDuplicateGroup
		}
	}
	m.f.Groups = append(m.f.Groups, name)
	sort.Strings(m.f.Groups)
	return m.save()
}

// ungroupedLabel 前端「未分组」的显示文案（保留名，不可作为分组创建）。
const ungroupedLabel = "未分组"

// RenameGroup 重命名分组。
// RenameGroup 重命名分组：显式列表与组内连接引用同步更新。
func (m *Manager) RenameGroup(from, to string) error {
	from = strings.TrimSpace(from)
	to = strings.TrimSpace(to)
	if from == "" || to == "" {
		return errors.New("connmgr: group name required")
	}
	if to == ungroupedLabel {
		return errors.New("connmgr: reserved group name")
	}
	if from == to {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	// 新名不可与既有分组冲突（显式列表或连接引用，排除 from 自身）。
	for _, g := range m.f.Groups {
		if g == to && g != from {
			return ErrDuplicateGroup
		}
	}
	for _, c := range m.f.Connections {
		if c.Group == to && c.Group != from {
			return ErrDuplicateGroup
		}
	}
	// 1) 改显式列表中的条目。
	inList := false
	for i := range m.f.Groups {
		if m.f.Groups[i] == from {
			m.f.Groups[i] = to
			inList = true
			break
		}
	}
	// 2) 改连接引用。
	for i := range m.f.Connections {
		if m.f.Connections[i].Group == from {
			m.f.Connections[i].Group = to
		}
	}
	// 3) from 仅是连接派生组（不在显式列表）时，确保 to 进入显式列表。
	if !inList {
		exists := false
		for _, g := range m.f.Groups {
			if g == to {
				exists = true
				break
			}
		}
		if !exists {
			m.f.Groups = append(m.f.Groups, to)
			sort.Strings(m.f.Groups)
		}
	}
	return m.save()
}

// DeleteGroup 删除分组（组内连接移入未分组）。
func (m *Manager) DeleteGroup(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.f.Groups {
		if m.f.Groups[i] == name {
			m.f.Groups = append(m.f.Groups[:i], m.f.Groups[i+1:]...)
			break
		}
	}
	for i := range m.f.Connections {
		if m.f.Connections[i].Group == name {
			m.f.Connections[i].Group = ""
		}
	}
	return m.save()
}

// Reorder 设置连接排序（按传入 ID 顺序）。
func (m *Manager) Reorder(ids []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for order, id := range ids {
		for i := range m.f.Connections {
			if m.f.Connections[i].ID == id {
				m.f.Connections[i].SortOrder = order
			}
		}
	}
	return m.save()
}

func (m *Manager) indexOfLocked(id string) int {
	for i := range m.f.Connections {
		if m.f.Connections[i].ID == id {
			return i
		}
	}
	return -1
}

func nextOrderLocked(conns []ConnConfig) int {
	max := -1
	for _, c := range conns {
		if c.SortOrder > max {
			max = c.SortOrder
		}
	}
	return max + 1
}

// ValidateColor 校验颜色标记取值。
func ValidateColor(c string) bool {
	if c == "" {
		return true
	}
	for _, v := range []string{"red", "orange", "yellow", "green", "cyan", "blue", "purple", "gray"} {
		if c == v {
			return true
		}
	}
	return false
}
