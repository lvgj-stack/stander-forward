//go:build !unix

package forward

import "net"

// alive 在非 unix 平台不做探测，依赖 poolMaxIdle 轮换。
func alive(net.Conn) bool { return true }
