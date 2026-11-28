package postgres

import (
	"context"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgpilot/pgpilot/internal/driver"
)

// pgConn 是 Connection 的 PostgreSQL 实现。
// pool：元数据查询、取消命令、网格编辑事务等无会话状态操作；
// 会话通过 Session() 创建各自独立的专用连接。
type pgConn struct {
	pool   *pgxpool.Pool
	tunnel *tunnel // 可为 nil
	cfg    driver.ConnConfig

	closed atomic.Bool

	// typeNames 缓存 OID → 类型名（结果集列类型显示用）。
	oidMu    sync.Mutex
	oidNames map[uint32]string
}

// driverID 驱动标识。
const driverID = "postgres"

func init() {
	driver.RegisterDriver(&pgDriver{})
}

// pgDriver 是 Driver 接口的 PostgreSQL 实现。
type pgDriver struct{}

func (d *pgDriver) ID() string { return driverID }

func (d *pgDriver) Open(ctx context.Context, cfg driver.ConnConfig) (driver.Connection, error) {
	if cfg.Port <= 0 {
		cfg.Port = 5432
	}
	if cfg.PoolSize <= 0 {
		cfg.PoolSize = 10
	}
	if cfg.ConnectTimeoutSeconds <= 0 {
		cfg.ConnectTimeoutSeconds = 10
	}
	host, port := cfg.Host, cfg.Port

	// SSH 隧道：PG 连接改指向本地随机端口。
	var tun *tunnel
	if cfg.SSH != nil && cfg.SSH.Enabled {
		var err error
		tun, err = openTunnel(ctx, cfg.SSH, cfg.Host, cfg.Port)
		if err != nil {
			return nil, err
		}
		host = "127.0.0.1"
		if p, err := portFromAddr(tun.addr); err == nil {
			port = p
		}
	}

	dsn := buildDSN(cfg, host, port)
	cfgCtx, cancel := context.WithTimeout(ctx, time.Duration(cfg.ConnectTimeoutSeconds)*time.Second)
	defer cancel()

	poolCfg, err := poolConfig(dsn, cfg)
	if err != nil {
		closeTunnel(tun)
		return nil, &driver.ErrorInfo{Message: "连接配置无效: " + err.Error(), Kind: "other"}
	}
	pool, err := pgxpool.NewWithConfig(cfgCtx, poolCfg)
	if err != nil {
		closeTunnel(tun)
		return nil, classifyError(err)
	}
	// 强制建立至少一条真实连接以验证可达性。
	if err := pool.Ping(cfgCtx); err != nil {
		pool.Close()
		closeTunnel(tun)
		return nil, classifyError(err)
	}

	c := &pgConn{pool: pool, tunnel: tun, cfg: cfg, oidNames: map[uint32]string{}}
	return c, nil
}

func portFromAddr(addr string) (int, error) {
	_, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(portStr)
}

func closeTunnel(t *tunnel) {
	if t != nil {
		_ = t.Close()
	}
}

// buildDSN 组装 pgx 连接串。SSL 参数按模式映射。
func buildDSN(cfg driver.ConnConfig, host string, port int) string {
	sslMode := cfg.SSLMode
	switch sslMode {
	case "disable", "require", "verify-ca", "verify-full", "allow", "prefer":
	default:
		sslMode = "disable"
	}
	q := func(k, v string) string {
		if v == "" {
			return ""
		}
		return k + "=" + escapeDSNValue(v) + " "
	}
	// 空 password 必须省略（空值会破坏 pgx keyword/value 解析）。
	dsn := "host=" + escapeDSNValue(host) + " port=" + strconv.Itoa(port) + " " +
		"user=" + escapeDSNValue(cfg.User) + " "
	if cfg.Password != "" {
		dsn += "password=" + escapeDSNValue(cfg.Password) + " "
	}
	dsn += "dbname=" + escapeDSNValue(cfg.Database) + " sslmode=" + sslMode + " "
	dsn += q("sslcert", cfg.SSLCert) + q("sslkey", cfg.SSLKey) + q("sslrootcert", cfg.SSLRootCert)
	if cfg.ApplicationName != "" {
		dsn += q("application_name", cfg.ApplicationName)
	}
	return dsn
}

// escapeDSNValue 对含空格/单引号/反斜杠的值加引号转义（keyword/value DSN 规则）。
func escapeDSNValue(v string) string {
	need := false
	for _, r := range v {
		if r == ' ' || r == '\'' || r == '\\' {
			need = true
			break
		}
	}
	if !need {
		return v
	}
	quoted := make([]byte, 0, len(v)+2)
	quoted = append(quoted, '\'')
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c == '\'' || c == '\\' {
			quoted = append(quoted, '\\')
		}
		quoted = append(quoted, c)
	}
	quoted = append(quoted, '\'')
	return string(quoted)
}

// poolConfig 构造连接池配置：池大小、超时、simple protocol（保证结果值
// 以服务器文本格式返回，呈现与 psql 一致，且规避二进制解码边界问题）。
// MaxConns 在配置的池大小上增加会话预留（会话独占连接、脱离池管理）。
func poolConfig(dsn string, cfg driver.ConnConfig) (*pgxpool.Config, error) {
	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	poolCfg.MaxConns = int32(cfg.PoolSize) + 16
	poolCfg.MinConns = 0
	poolCfg.MaxConnIdleTime = 5 * time.Minute
	// 会话/查询使用 simple protocol；参数化语句经客户端转义，仍然安全。
	poolCfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	if cfg.ApplicationName != "" {
		poolCfg.ConnConfig.RuntimeParams["application_name"] = cfg.ApplicationName
	}
	return poolCfg, nil
}

// Ping 验证连接可用性。
func (c *pgConn) Ping(ctx context.Context) error {
	if err := c.pool.Ping(ctx); err != nil {
		return classifyError(err)
	}
	return nil
}

func (c *pgConn) Close() error {
	c.closed.Store(true)
	c.pool.Close()
	closeTunnel(c.tunnel)
	c.tunnel = nil
	return nil
}

func (c *pgConn) IsClosed() bool { return c.closed.Load() }

func (c *pgConn) ServerVersion(ctx context.Context) (string, error) {
	var v string
	if err := c.pool.QueryRow(ctx, "SELECT version()").Scan(&v); err != nil {
		return "", classifyError(err)
	}
	return v, nil
}

// Meta 返回元数据读取器。
func (c *pgConn) Meta() driver.MetadataReader { return &pgMeta{conn: c} }

// Schema 返回表结构编辑器。
func (c *pgConn) Schema() driver.SchemaEditor { return &pgSchema{conn: c} }

// typeName 返回 OID 对应的 PG 类型名（带缓存）。
func (c *pgConn) typeName(oid uint32) string {
	c.oidMu.Lock()
	defer c.oidMu.Unlock()
	if n, ok := c.oidNames[oid]; ok {
		return n
	}
	name := "unknown"
	if t, ok := defaultTypeMap.TypeForOID(oid); ok {
		name = t.Name
	}
	c.oidNames[oid] = name
	return name
}

// Session 创建独立工作会话。
func (c *pgConn) Session(ctx context.Context) (driver.Session, error) {
	conn, err := c.pool.Acquire(ctx)
	if err != nil {
		return nil, classifyError(err)
	}
	// 会话需要独占连接（保持事务与会话变量状态），从池中取出后
	// Hijack 使其脱离池管理；会话关闭时直接连接级关闭。
	sconn := conn.Hijack()
	s := &pgSession{
		parent: c,
		conn:   sconn,
	}
	if err := s.init(ctx); err != nil {
		_ = sconn.Close(ctx)
		return nil, err
	}
	return s, nil
}
