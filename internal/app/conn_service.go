package app

import (
	"context"
	"fmt"
	"time"

	"github.com/pgpilot/pgpilot/internal/connmgr"
	"github.com/pgpilot/pgpilot/internal/driver"
	"github.com/pgpilot/pgpilot/internal/session"
)

// ConnectionService 连接管理服务（M-CONN 后端）。
type ConnectionService struct {
	a *App
}

// NewConnectionService 创建服务。
func NewConnectionService(a *App) *ConnectionService { return &ConnectionService{a: a} }

// ConnView 连接配置视图（含凭据标记，不含密码）。
type ConnView = connmgr.ConnConfig

// ConnInput 新建/编辑连接的输入。
type ConnInput struct {
	ID                 string              `json:"id,omitempty"`
	Name               string              `json:"name"`
	Group              string              `json:"group"`
	Color              string              `json:"color"`
	Host               string              `json:"host"`
	Port               int                 `json:"port"`
	Database           string              `json:"database"`
	User               string              `json:"user"`
	Password           string              `json:"password"` // 仅传输用：SavePassword=true 时存入 securestore，不落盘
	SSLMode            string              `json:"sslMode"`
	SSLCert            string              `json:"sslCert"`
	SSLKey             string              `json:"sslKey"`
	SSLRootCert        string              `json:"sslRootCert"`
	SSH                connmgr.SSHConfig   `json:"ssh"`
	SSHCredentials     SSHCredentialsInput `json:"sshCredentials"` // 仅传输用
	PoolSize           int                 `json:"poolSize"`
	ConnectTimeoutSecs int                 `json:"connectTimeoutSecs"`
	QueryTimeoutSecs   int                 `json:"queryTimeoutSecs"`
	SavePassword       bool                `json:"savePassword"`
	Comment            string              `json:"comment"`
}

// SSHCredentialsInput SSH 凭据（仅传输用，不持久化到配置文件）。
type SSHCredentialsInput struct {
	Password   string `json:"password"`
	Passphrase string `json:"passphrase"`
}

// List 返回全部连接配置。
func (s *ConnectionService) List() []ConnView { return s.a.ConnMgr.List() }

// Groups 返回全部分组名。
func (s *ConnectionService) Groups() []string { return s.a.ConnMgr.Groups() }

// Get 按 ID 获取连接配置。
func (s *ConnectionService) Get(id string) (ConnView, error) {
	c, err := s.a.ConnMgr.Get(id)
	if err != nil {
		return ConnView{}, err
	}
	return c, nil
}

// Save 新建或更新连接（含凭据写入）。
func (s *ConnectionService) Save(in ConnInput) (ConnView, error) {
	if !connmgr.ValidateColor(in.Color) {
		return ConnView{}, fmt.Errorf("无效的颜色标记: %s", in.Color)
	}
	c := connmgr.ConnConfig{
		ID: in.ID, Name: in.Name, Group: in.Group, Color: in.Color,
		Host: in.Host, Port: in.Port, Database: in.Database, User: in.User,
		SSLMode: in.SSLMode, SSLCert: in.SSLCert, SSLKey: in.SSLKey, SSLRootCert: in.SSLRootCert,
		SSH: in.SSH, PoolSize: in.PoolSize,
		ConnectTimeoutSecs: in.ConnectTimeoutSecs, QueryTimeoutSecs: in.QueryTimeoutSecs,
		Comment: in.Comment,
	}
	var err error
	if in.ID == "" {
		c, err = s.a.ConnMgr.Create(c)
	} else {
		err = s.a.ConnMgr.Update(c)
	}
	if err != nil {
		return ConnView{}, err
	}
	// 凭据写入（失败不阻塞保存，但报告错误）。
	if in.SavePassword && in.Password != "" {
		if err := s.a.ConnMgr.SetCredential(c.ID, in.Password); err != nil {
			return c, fmt.Errorf("连接已保存，但密码写入凭据管理器失败: %w", err)
		}
	} else if in.SavePassword {
		// 保留已有凭据
	} else if !in.SavePassword && in.ID != "" {
		// 用户取消保存密码：清除已存凭据
		_ = s.a.ConnMgr.ClearCredential(in.ID)
	}
	if in.SSHCredentials.Password != "" {
		_ = s.a.ConnMgr.SetSSHSecret(c.ID, in.SSHCredentials.Password, in.SSHCredentials.Passphrase)
	} else if in.SSHCredentials.Passphrase != "" {
		_ = s.a.ConnMgr.SetSSHSecret(c.ID, "", in.SSHCredentials.Passphrase)
	}
	// 密码变更同步到本会话缓存；取消保存则清掉临时密码。
	if in.SavePassword && in.Password != "" {
		s.a.SetTransientPassword(c.ID, in.Password)
	} else if !in.SavePassword {
		s.a.ClearTransientPassword(c.ID)
	}
	updated, _ := s.a.ConnMgr.Get(c.ID)
	return updated, nil
}

// Delete 删除连接。clearSecret 为 true 时同步清除保存的凭据。
// 删除前先断开该连接下的全部数据库，避免残留会话。
func (s *ConnectionService) Delete(id string, clearSecret bool) error {
	_ = s.Disconnect(id)
	return s.a.ConnMgr.Delete(id, clearSecret)
}

// Duplicate 复制连接。
func (s *ConnectionService) Duplicate(id, newName string) (ConnView, error) {
	return s.a.ConnMgr.Duplicate(id, newName)
}

// MoveToGroup 拖拽移动连接到分组。
func (s *ConnectionService) MoveToGroup(id, group string) error {
	return s.a.ConnMgr.MoveToGroup(id, group)
}

// CreateGroup 创建空分组（F-C04 可增删改名）。
func (s *ConnectionService) CreateGroup(name string) error {
	return s.a.ConnMgr.CreateGroup(name)
}

// RenameGroup 重命名分组。
func (s *ConnectionService) RenameGroup(from, to string) error {
	return s.a.ConnMgr.RenameGroup(from, to)
}

// DeleteGroup 删除分组（组内连接移入未分组）。
func (s *ConnectionService) DeleteGroup(name string) error { return s.a.ConnMgr.DeleteGroup(name) }

// Reorder 重排连接顺序。
func (s *ConnectionService) Reorder(ids []string) error { return s.a.ConnMgr.Reorder(ids) }

// TestResult 连接测试结果。
type TestResult struct {
	Success       bool              `json:"success"`
	ServerVersion string            `json:"serverVersion,omitempty"`
	LatencyMs     int64             `json:"latencyMs"`
	Error         *driver.ErrorInfo `json:"error,omitempty"` // 失败原因（分类）
}

// Test 测试连接：建立真实连接后立即关闭。
func (s *ConnectionService) Test(in ConnInput) TestResult {
	cfg, err := s.buildDriverConfig(in, true)
	if err != nil {
		return TestResult{Success: false}
	}
	// 测试时密码缺失则从凭据取；仍无则让服务器提示认证失败。
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(),
		time.Duration(cfg.ConnectTimeoutSeconds+5)*time.Second)
	defer cancel()

	d, err := driver.GetDriver("postgres")
	if err != nil {
		return TestResult{Success: false}
	}
	conn, err := d.Open(ctx, cfg)
	if err != nil {
		einfo := classifyConnError(err)
		return TestResult{Success: false, LatencyMs: time.Since(start).Milliseconds(), Error: einfo}
	}
	version, _ := conn.ServerVersion(ctx)
	_ = conn.Close()
	return TestResult{Success: true, ServerVersion: version, LatencyMs: time.Since(start).Milliseconds()}
}

// DatabaseInfo 数据库条目。
type DatabaseInfo struct {
	Name string `json:"name"`
	Size string `json:"size,omitempty"`
}

// Connect 连接配置指向的实例（使用配置中的默认库；失败时回退 postgres 库），
// 返回数据库列表（F-C06）。
func (s *ConnectionService) Connect(id string) ([]DatabaseInfo, error) {
	return s.connect(id, "")
}

// ConnectWithPassword 使用本次输入的密码连接（不要求保存密码，F-C02）。
// 密码仅保存在本会话内存中，供后续打开数据库复用。
func (s *ConnectionService) ConnectWithPassword(id, password string) ([]DatabaseInfo, error) {
	s.a.SetTransientPassword(id, password)
	return s.connect(id, password)
}

// SavePassword 将密码写入凭据管理器并标记该连接为“保存密码”。
func (s *ConnectionService) SavePassword(id, password string) error {
	c, err := s.a.ConnMgr.Get(id)
	if err != nil {
		return err
	}
	if err := s.a.ConnMgr.SetCredential(id, password); err != nil {
		return err
	}
	c.SavePassword = true
	if err := s.a.ConnMgr.Update(c); err != nil {
		return err
	}
	s.a.SetTransientPassword(id, password)
	return nil
}

func (s *ConnectionService) connect(id, password string) ([]DatabaseInfo, error) {
	cfgView, err := s.a.ConnMgr.Get(id)
	if err != nil {
		return nil, err
	}
	in := inputFromView(cfgView)
	if password != "" {
		in.Password = password
	}
	cfg, err := s.buildDriverConfig(in, false)
	if err != nil {
		return nil, err
	}
	// 连接级超时（F-C11）。
	cfg.StatementTimeoutSeconds = cfgView.QueryTimeoutSecs

	ctx, cancel := context.WithTimeout(context.Background(),
		time.Duration(cfg.ConnectTimeoutSeconds+5)*time.Second)
	defer cancel()

	key := session.ConnKey{ConnID: id, Database: cfg.Database}
	mc, err := s.a.SessMgr.Connect(ctx, key, cfg)
	if err != nil {
		// 默认库不存在：回退 postgres 维护库以展示库列表。
		if isDatabaseNotExist(err) && cfg.Database != "postgres" {
			cfg.Database = "postgres"
			key.Database = "postgres"
			mc, err = s.a.SessMgr.Connect(ctx, key, cfg)
		}
		if err != nil {
			return nil, err
		}
	}
	dbs, err := mc.Conn.Meta().Databases(ctx)
	if err != nil {
		return nil, err
	}
	sizes := map[string]string{}
	if sizeRes, serr := mc.Conn.Query(ctx,
		`SELECT datname, pg_size_pretty(pg_database_size(datname)) FROM pg_database`,
		nil, 1000); serr == nil {
		for _, r := range sizeRes.Rows {
			if len(r) >= 2 && r[0] != nil && r[1] != nil {
				sizes[*r[0]] = *r[1]
			}
		}
	}
	out := make([]DatabaseInfo, 0, len(dbs))
	for _, n := range dbs {
		out = append(out, DatabaseInfo{Name: n, Size: sizes[n]})
	}
	return out, nil
}

// IsOpen 连接是否已打开（任意库）。
func (s *ConnectionService) IsOpen(id string) bool {
	for _, mc := range s.a.SessMgr.ListConnections() {
		if mc.Key.ConnID == id {
			return true
		}
	}
	return false
}

// Disconnect 断开连接的全部数据库连接（F-C07）。
func (s *ConnectionService) Disconnect(id string) error {
	for _, mc := range s.a.SessMgr.ListConnections() {
		if mc.Key.ConnID == id {
			if err := s.a.SessMgr.Disconnect(mc.Key); err != nil {
				return err
			}
		}
	}
	return nil
}

// OpenDatabase 打开连接下的指定数据库（供对象树/编辑器使用）。
func (s *ConnectionService) OpenDatabase(id, database string) error {
	cfgView, err := s.a.ConnMgr.Get(id)
	if err != nil {
		return err
	}
	cfg, err := s.buildDriverConfig(inputFromView(cfgView), false)
	if err != nil {
		return err
	}
	cfg.Database = database
	cfg.StatementTimeoutSeconds = cfgView.QueryTimeoutSecs

	ctx, cancel := context.WithTimeout(context.Background(),
		time.Duration(cfg.ConnectTimeoutSeconds+5)*time.Second)
	defer cancel()
	_, err = s.a.SessMgr.Connect(ctx, session.ConnKey{ConnID: id, Database: database}, cfg)
	return err
}

// CloseDatabase 关闭单个数据库连接。
func (s *ConnectionService) CloseDatabase(id, database string) error {
	return s.a.SessMgr.Disconnect(session.ConnKey{ConnID: id, Database: database})
}

// HasCredential 查询是否已保存密码（编辑对话框判断是否需要询问）。
func (s *ConnectionService) HasCredential(id string) bool {
	_, ok, _ := s.a.ConnMgr.ResolvePassword(id)
	return ok
}

// buildDriverConfig 将输入转换为驱动配置（解析凭据）。
// forTest 为 true 时不强制要求密码（由服务端报认证错误）。
func (s *ConnectionService) buildDriverConfig(in ConnInput, forTest bool) (driver.ConnConfig, error) {
	if in.Host == "" {
		return driver.ConnConfig{}, fmt.Errorf("主机不能为空")
	}
	cfg := driver.ConnConfig{
		Host: in.Host, Port: in.Port, Database: in.Database, User: in.User,
		SSLMode: in.SSLMode, SSLCert: in.SSLCert, SSLKey: in.SSLKey, SSLRootCert: in.SSLRootCert,
		PoolSize: in.PoolSize, ConnectTimeoutSeconds: in.ConnectTimeoutSecs,
		ApplicationName: "PgPilot",
	}
	if cfg.Port <= 0 {
		cfg.Port = 5432
	}
	if cfg.PoolSize <= 0 {
		cfg.PoolSize = 10
	}
	if cfg.ConnectTimeoutSeconds <= 0 {
		cfg.ConnectTimeoutSeconds = 10
	}
	if cfg.SSLMode == "" {
		cfg.SSLMode = "disable"
	}

	// 密码优先级：显式输入（测试/本次连接）→ 本会话临时密码 → 凭据管理器。
	if in.Password != "" {
		cfg.Password = in.Password
	} else if in.ID != "" {
		if pw := s.a.transientPassword(in.ID); pw != "" {
			cfg.Password = pw
		} else if pw, ok, _ := s.a.ConnMgr.ResolvePassword(in.ID); ok {
			cfg.Password = pw
		}
	}

	if in.SSH.Enabled {
		ssh := &driver.SSHTunnelConfig{
			Enabled:        true,
			Host:           in.SSH.Host,
			Port:           in.SSH.Port,
			User:           in.SSH.User,
			PrivateKeyPath: in.SSH.PrivateKeyPath,
		}
		if in.SSHCredentials.Password != "" {
			ssh.Password = in.SSHCredentials.Password
		} else if in.ID != "" {
			secret, passphrase, _ := s.a.ConnMgr.ResolveSSHSecret(in.ID)
			ssh.Password = secret
			ssh.Passphrase = passphrase
		}
		if in.SSHCredentials.Passphrase != "" {
			ssh.Passphrase = in.SSHCredentials.Passphrase
		}
		cfg.SSH = ssh
	}
	return cfg, nil
}

// inputFromView 持久化视图转输入（不含密码，凭据由 ResolvePassword 提供）。
func inputFromView(c connmgr.ConnConfig) ConnInput {
	return ConnInput{
		ID: c.ID, Name: c.Name, Group: c.Group, Color: c.Color,
		Host: c.Host, Port: c.Port, Database: c.Database, User: c.User,
		SSLMode: c.SSLMode, SSLCert: c.SSLCert, SSLKey: c.SSLKey, SSLRootCert: c.SSLRootCert,
		SSH: c.SSH, PoolSize: c.PoolSize,
		ConnectTimeoutSecs: c.ConnectTimeoutSecs, QueryTimeoutSecs: c.QueryTimeoutSecs,
		SavePassword: c.SavePassword, Comment: c.Comment,
	}
}

// classifyConnError 归一化连接错误为分类信息。
func classifyConnError(err error) *driver.ErrorInfo {
	if info, ok := err.(*driver.ErrorInfo); ok {
		return info
	}
	return &driver.ErrorInfo{Message: err.Error(), Kind: "other"}
}

func isDatabaseNotExist(err error) bool {
	if info, ok := err.(*driver.ErrorInfo); ok {
		return info.Code == "3D000"
	}
	return false
}
