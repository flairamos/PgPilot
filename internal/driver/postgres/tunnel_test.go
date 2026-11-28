package postgres

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/pgpilot/pgpilot/internal/driver"
	"golang.org/x/crypto/ssh"
)

// startEchoServer 启动一个 TCP 回显服务（模拟隧道目标）。
func startEchoServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}()
		}
	}()
	return ln.Addr().String()
}

// startSSHServer 启动进程内 SSH 服务：密码认证 + direct-tcpip 转发。
func startSSHServer(t *testing.T, remoteTarget string, validUser, validPass string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	cfg := &ssh.ServerConfig{
		PasswordCallback: func(conn ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if conn.User() == validUser && string(password) == validPass {
				return &ssh.Permissions{}, nil
			}
			return nil, fmt.Errorf("auth rejected")
		},
	}
	signer, err := ssh.ParsePrivateKey([]byte(testHostKeyPEM))
	if err != nil {
		t.Fatal(err)
	}
	cfg.AddHostKey(signer)

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go handleSSHConn(conn, cfg, remoteTarget)
		}
	}()
	return ln.Addr().String()
}

func handleSSHConn(conn net.Conn, cfg *ssh.ServerConfig, remoteTarget string) {
	sconn, chans, reqs, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		return
	}
	defer sconn.Close()
	go ssh.DiscardRequests(reqs)
	for newCh := range chans {
		if newCh.ChannelType() != "direct-tcpip" {
			_ = newCh.Reject(ssh.UnknownChannelType, "unsupported")
			continue
		}
		// 解析 direct-tcpip extra data：port(4) host(字符串) port(4) host(字符串)
		d := newCh.ExtraData()
		if len(d) < 8 {
			_ = newCh.Reject(ssh.UnknownChannelType, "bad payload")
			continue
		}
		_ = binary.BigEndian.Uint32(d[0:4]) // 目标端口（已编入 remoteTarget）
		ch, reqs, err := newCh.Accept()
		if err != nil {
			continue
		}
		go ssh.DiscardRequests(reqs)
		remote, err := net.DialTimeout("tcp", remoteTarget, 3*time.Second)
		if err != nil {
			_ = ch.Close()
			continue
		}
		go func() {
			_, _ = io.Copy(remote, ch)
			_ = remote.Close()
		}()
		go func() {
			_, _ = io.Copy(ch, remote)
			_ = ch.Close()
		}()
	}
}

// RFC 4253 示例 host key（仅测试用，RSA 1024）。
const testHostKeyPEM = `-----BEGIN PRIVATE KEY-----
MIICdgIBADANBgkqhkiG9w0BAQEFAASCAmAwggJcAgEAAoGBAJ5ocHM3jkSTUAR+
fZMewA1Duv+XkjC8igDikkztl+w5quYk7HvJWDo7YWl5wRmh7gqoOtI15vkD4R4s
1CUFezwqzqAGrpwNJMuM2TgdhOQUPfdWtkFyJ9freph5IlaNof3t5hNc/OQxj1sB
75udeHbEgqFo/yTMBR9XErMgCCM1AgMBAAECgYAGf0Idd6neJiyiAo4j+p7l7GE/
Gnhkh1chsilN/nC8v6DCz8DjUt7LhKP6L4Q8COg6h6vh81QF4qLZGf2ZhyAGxzV1
K6jq8FbXIaRzvk3uBhYAe2DRkJN+nw4yIUmChA9yoja23m7VUXNu1ZV+TjvoJ2K0
4tl1+Gd3sylKmI3QAQJBAMvtuSxYzgRze02y4nKl5altkq1CbcIaQ/g41vK+TCp8
fTZzKaR62DH5/FdvDxkUj1aDitiYBe9S6V3+DjCmY/kCQQDG2ya/FrM/YV0nMH0G
I+o5qzI+qXOODCFr8OGS/xthb4gtam3NTFs1m3AXzeSLCWQRiJYI8PJ+dsW4/HoX
uVAdAkB3QEisujGfQLi2Mwlg6cpnTYAceWAdxaZBnVt1D/sSTUIbeTS8zmlmsDz0
FCnMDM3VVY74Ic42qVF2eX5qzKJhAkBq07p593DuAJkxf2v6y3p95olEfnW0frHJ
sgsMk/2al3cZps479uQc5VcPgq1fP/lBLhYj0YUECTxpB0Fz0zrFAkEAmFkA3s6e
facgu69o59ybsLNbwXIwBeLjNup16gzzpNauMo/zNzhKFL4SsnOHJh+31ZnqWXpI
UG+wJ0/dWuJQ4Q==
-----END PRIVATE KEY-----`

func TestTunnel_ForwardsAndSurvivesCtxCancel(t *testing.T) {
	echo := startEchoServer(t)
	sshAddr := startSSHServer(t, echo, "tester", "pw123")

	host, portStr, _ := net.SplitHostPort(sshAddr)
	var port int
	_, _ = fmt.Sscanf(portStr, "%d", &port)

	// 建连 ctx 在隧道建立后取消——隧道必须继续工作。
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	tun, err := openTunnel(ctx, &driver.SSHTunnelConfig{
		Host: host, Port: port, User: "tester", Password: "pw123",
	}, host, portOf(echo))
	cancel() // 立即取消建连 ctx
	if err != nil {
		t.Fatalf("openTunnel: %v", err)
	}
	t.Cleanup(func() { _ = tun.Close() })

	// 等待一小段时间，确保旧实现会在此时杀掉隧道（回归验证点）。
	time.Sleep(150 * time.Millisecond)

	conn, err := net.DialTimeout("tcp", tun.addr, 3*time.Second)
	if err != nil {
		t.Fatalf("tunnel closed after ctx cancel (regression): %v", err)
	}
	defer conn.Close()
	payload := "hello-over-ssh"
	_, _ = conn.Write([]byte(payload))
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("echo through tunnel: %v", err)
	}
	if string(buf) != payload {
		t.Fatalf("echo mismatch: %q", string(buf))
	}

	// 二次连接验证 Accept 循环仍活跃。
	conn2, err := net.DialTimeout("tcp", tun.addr, 3*time.Second)
	if err != nil {
		t.Fatalf("second conn: %v", err)
	}
	defer conn2.Close()
	_, _ = conn2.Write([]byte("second"))
	_ = conn2.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf2 := make([]byte, 6)
	if _, err := io.ReadFull(conn2, buf2); err != nil {
		t.Fatalf("second echo: %v", err)
	}
	if string(buf2) != "second" {
		t.Fatalf("second echo mismatch: %q", string(buf2))
	}
}

func TestTunnel_BadAuth(t *testing.T) {
	echo := startEchoServer(t)
	sshAddr := startSSHServer(t, echo, "tester", "pw123")
	host, portStr, _ := net.SplitHostPort(sshAddr)
	var port int
	_, _ = fmt.Sscanf(portStr, "%d", &port)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := openTunnel(ctx, &driver.SSHTunnelConfig{
		Host: host, Port: port, User: "tester", Password: "WRONG",
	}, host, portOf(echo))
	if err == nil {
		t.Fatal("bad auth should fail")
	}
	if !strings.Contains(err.Error(), "ssh") {
		t.Fatalf("error should mention ssh: %v", err)
	}
}

func portOf(addr string) int {
	_, p, _ := net.SplitHostPort(addr)
	var port int
	_, _ = fmt.Sscanf(p, "%d", &port)
	return port
}
