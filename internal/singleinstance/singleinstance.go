// Package singleinstance 单实例保证（F-A05）。
//
// 实现：本地 TCP 端口充当互斥与激活通道。
// 首个实例监听 127.0.0.1:47911；后续实例向该端口发送 "activate" 后退出，
// 首个实例收到请求时将窗口置于前台。
package singleinstance

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

// defaultPort 单实例通道端口。
const defaultPort = 47911

// activateHandler 激活回调（由 main 注入）。
var activateHandler func()

// SetActivateHandler 注入激活回调。
func SetActivateHandler(f func()) { activateHandler = f }

// Acquire 尝试成为单实例。
// 返回 (已获得实例权)。若已有实例在运行，会先发送激活请求再返回 false。
func Acquire() bool {
	if os.Getenv("PGPILOT_NO_SINGLE_INSTANCE") == "1" {
		return true // 测试豁免
	}
	ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(defaultPort))
	if err != nil {
		// 端口不可用：仅当确认为 PgPilot 实例应答时才退出。
		if confirmed, _ := notifyActivate(); confirmed {
			return false
		}
		// 端口被系统保留/无关程序占用：换随机端口尽力保持单实例监听，
		// 绝不允许带着空 listener 继续（会导致 goroutine 空指针崩溃/闪退）。
		fallback, lerr := net.Listen("tcp", "127.0.0.1:0")
		if lerr != nil {
			// 连随机端口都失败：放弃单实例能力，照常运行。
			return true
		}
		ln = fallback
	}
	go serve(ln)
	return true
}

// serve 接收激活请求并回执确认。
func serve(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer conn.Close()
			_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			msg, _ := bufio.NewReader(conn).ReadString('\n')
			if strings.TrimSpace(msg) == "activate" {
				_, _ = conn.Write([]byte("ok\n"))
				if activateHandler != nil {
					activateHandler()
				}
			}
		}()
	}
}

// notifyActivate 通知既有实例激活自身窗口。
// confirmed=true 表示确认为 PgPilot 实例应答。
func notifyActivate() (confirmed bool, err error) {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", defaultPort), 2*time.Second)
	if err != nil {
		return false, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err = conn.Write([]byte("activate\n")); err != nil {
		return false, err
	}
	reply, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(reply) == "ok", nil
}
