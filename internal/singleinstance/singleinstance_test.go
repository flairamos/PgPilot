package singleinstance

import (
	"net"
	"testing"
	"time"
)

// TestAcquire_PortSquatByForeignProgram 端口被无关程序占用（不响应握手）时：
// 必须照常启动（返回 true）且不得崩溃（旧 bug：nil listener 进 serve 导致 goroutine panic）。
func TestAcquire_PortSquatByForeignProgram(t *testing.T) {
	t.Setenv("PGPILOT_NO_SINGLE_INSTANCE", "")

	// 模拟无关程序：占用默认端口，接受连接但不回复握手。
	squatter, err := net.Listen("tcp", "127.0.0.1:47911")
	if err != nil {
		t.Skipf("cannot occupy 47911 on this machine: %v", err)
	}
	go func() {
		for {
			c, err := squatter.Accept()
			if err != nil {
				return
			}
			go func() {
				// 吞掉请求，永不回复（模拟无关 TCP 服务）。
				buf := make([]byte, 128)
				_, _ = c.Read(buf)
				_ = c.Close()
			}()
		}
	}()
	t.Cleanup(func() { _ = squatter.Close() })

	got := Acquire()
	if !got {
		t.Fatal("foreign squatter must not stop the app from starting")
	}
	// 给 serve goroutine 运行机会：旧实现此时会 nil panic 炸掉整个测试进程。
	time.Sleep(300 * time.Millisecond)
}

// TestAcquire_HandshakeConfirmsExistingInstance 端口被另一个 PgPilot 占用时：
// 握手确认后应返回 false（不启动第二个实例）。
func TestAcquire_HandshakeConfirmsExistingInstance(t *testing.T) {
	t.Setenv("PGPILOT_NO_SINGLE_INSTANCE", "")

	// 手动充当「已有实例」：占用端口并按协议回 ok。
	existing, err := net.Listen("tcp", "127.0.0.1:47911")
	if err != nil {
		t.Skipf("cannot occupy 47911 on this machine: %v", err)
	}
	t.Cleanup(func() { _ = existing.Close() })
	go func() {
		for {
			c, err := existing.Accept()
			if err != nil {
				return
			}
			go func() {
				buf := make([]byte, 128)
				n, _ := c.Read(buf)
				if string(buf[:n]) == "activate\n" {
					_, _ = c.Write([]byte("ok\n"))
				}
				_ = c.Close()
			}()
		}
	}()

	got := Acquire()
	if got {
		t.Fatal("confirmed existing instance must make Acquire return false")
	}
}
