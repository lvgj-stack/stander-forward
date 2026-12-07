package gost

// 只注册 stander 实际用到的 gost 组件，按需引入以控制二进制体积。
// 需要新的协议时在这里补充对应包即可（参考 github.com/go-gost/gost 的 cmd/gost/register.go）。
import (
	// handler: tcp / udp 端口转发、relay 隧道服务端
	_ "github.com/go-gost/x/handler/forward/local"
	_ "github.com/go-gost/x/handler/relay"

	// listener
	_ "github.com/go-gost/x/listener/tcp"
	_ "github.com/go-gost/x/listener/tls"
	_ "github.com/go-gost/x/listener/udp"

	// connector: relay 隧道客户端；http 是转发节点未指定 connector 时的默认值
	_ "github.com/go-gost/x/connector/http"
	_ "github.com/go-gost/x/connector/relay"

	// dialer: tcp 是默认值，tls 用于 relay+tls 链路
	_ "github.com/go-gost/x/dialer/tcp"
	_ "github.com/go-gost/x/dialer/tls"
)
