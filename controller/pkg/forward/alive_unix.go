//go:build unix

package forward

import (
	"errors"
	"net"
	"syscall"
)

// alive 用非阻塞的 MSG_PEEK 检查预建连接是否仍然可用（不消费数据，耗时微秒级）：
// 读到 EOF 或出错说明对端已关闭；没有数据（EAGAIN）或有待读数据（如 TLS 1.3 的 session ticket）都算存活。
func alive(c net.Conn) bool {
	sc, ok := c.(syscall.Conn)
	if !ok {
		return true
	}
	rc, err := sc.SyscallConn()
	if err != nil {
		return false
	}
	ok = true
	var b [1]byte
	err = rc.Read(func(fd uintptr) bool {
		n, _, rerr := syscall.Recvfrom(int(fd), b[:], syscall.MSG_PEEK|syscall.MSG_DONTWAIT)
		switch {
		case errors.Is(rerr, syscall.EAGAIN) || errors.Is(rerr, syscall.EWOULDBLOCK) || errors.Is(rerr, syscall.EINTR):
			ok = true
		case rerr != nil:
			ok = false
		default:
			ok = n > 0
		}
		return true // 只探测一次，不等待可读
	})
	return err == nil && ok
}
