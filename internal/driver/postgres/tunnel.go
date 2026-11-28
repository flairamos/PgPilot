package postgres

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"sync"

	"github.com/pgpilot/pgpilot/internal/driver"
	"golang.org/x/crypto/ssh"
)

// tunnel 是一条 SSH 隧道：本地随机端口 → 远端 (dbHost, dbPort)。
type tunnel struct {
	ln     net.Listener
	client *ssh.Client
	addr   string // 127.0.0.1:port
	wg     sync.WaitGroup
}

// openTunnel 建立隧道。remote 指数据库实际地址。
// ctx 仅约束建连过程；隧道建立后的生命周期由 Close() 管理。
// V1 采用宽松 host key 校验（accept-all），UI 已就此给出提示。
func openTunnel(ctx context.Context, cfg *driver.SSHTunnelConfig, remoteHost string, remotePort int) (*tunnel, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cfg.Port <= 0 {
		cfg.Port = 22
	}
	sshCfg := &ssh.ClientConfig{
		User:            cfg.User,
		Auth:            []ssh.AuthMethod{},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), //nolint:gosec // V1 明确宽松策略
		Timeout:         connTimeout(cfg),
	}
	if cfg.PrivateKeyPath != "" {
		signer, err := loadPrivateKey(cfg.PrivateKeyPath, cfg.Passphrase)
		if err != nil {
			return nil, fmt.Errorf("ssh: load private key: %w", err)
		}
		sshCfg.Auth = append(sshCfg.Auth, ssh.PublicKeys(signer))
	}
	if cfg.Password != "" {
		sshCfg.Auth = append(sshCfg.Auth, ssh.Password(cfg.Password))
		sshCfg.Auth = append(sshCfg.Auth, ssh.KeyboardInteractive(
			func(_ string, _ string, questions []string, _ []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range answers {
					answers[i] = cfg.Password
				}
				return answers, nil
			}))
	}
	if len(sshCfg.Auth) == 0 {
		return nil, fmt.Errorf("ssh: no auth method (password or private key required)")
	}

	client, err := ssh.Dial("tcp", net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)), sshCfg)
	if err != nil {
		return nil, fmt.Errorf("ssh: dial %s:%d: %w", cfg.Host, cfg.Port, err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("ssh: local listen: %w", err)
	}
	t := &tunnel{ln: ln, client: client, addr: ln.Addr().String()}
	remote := net.JoinHostPort(remoteHost, strconv.Itoa(remotePort))

	t.wg.Add(1)
	go func() {
		defer t.wg.Done()
		for {
			local, err := ln.Accept()
			if err != nil {
				return // 隧道已关闭
			}
			t.wg.Add(1)
			go func() {
				defer t.wg.Done()
				t.pump(local, remote)
			}()
		}
	}()
	// 注意：隧道生命周期与建连 ctx 解耦——Open 返回时 ctx 会取消，
	// 此处绝不能监听 ctx.Done 关闭隧道（否则 SSH 连接建立后立即断开）。
	// 隧道由 pgConn.Close 显式关闭。
	return t, nil
}

// pump 建立单条转发并双向拷贝直到任一侧关闭。
func (t *tunnel) pump(local net.Conn, remoteAddr string) {
	remote, err := t.client.Dial("tcp", remoteAddr)
	if err != nil {
		_ = local.Close()
		return
	}
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(remote, local); done <- struct{}{} }()
	go func() { _, _ = io.Copy(local, remote); done <- struct{}{} }()
	<-done
	_ = remote.Close()
	_ = local.Close()
}

// Close 关闭隧道并等待转发协程退出。
func (t *tunnel) Close() error {
	err1 := t.ln.Close()
	err2 := t.client.Close()
	t.wg.Wait()
	if err1 != nil {
		return err1
	}
	return err2
}

func loadPrivateKey(path, passphrase string) (ssh.Signer, error) {
	key, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if passphrase != "" {
		return ssh.ParsePrivateKeyWithPassphrase(key, []byte(passphrase))
	}
	return ssh.ParsePrivateKey(key)
}
