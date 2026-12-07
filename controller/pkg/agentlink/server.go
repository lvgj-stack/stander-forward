package agentlink

import (
	"context"
	"net/http"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/common/hlog"
	"github.com/cloudwego/hertz/pkg/route"
	hws "github.com/hertz-contrib/websocket"

	"github.com/Mr-LvGJ/stander/pkg/common"
)

// PrepareEngine 设置 Hertz 引擎以支持 agent WebSocket：
//   - NoHijackConnPool：hertz-contrib/websocket 的要求；
//   - KeepHijackedConns：否则劫持连接的 Close() 是空操作（要等处理函数返回才关闭），
//     Hub 无法从写协程关闭假死 / 被替换的连接。连接由 Hub.Serve 负责关闭。
func PrepareEngine(e *route.Engine) {
	e.NoHijackConnPool = true
	e.KeepHijackedConns = true
}

// LookupFunc 按节点 key 查节点 ID；节点不存在时返回 ok == false。
type LookupFunc func(ctx context.Context, key string) (id int64, ok bool, err error)

var upgrader = hws.HertzUpgrader{ReadBufferSize: 4096, WriteBufferSize: 4096}

// Handler 返回 GET Path 的处理函数：按 X-Key 找到节点后升级为 WebSocket，交给 h.Serve。
// Hertz 引擎必须先经 PrepareEngine 设置。
func Handler(h *Hub, lookup LookupFunc) app.HandlerFunc {
	return func(ctx context.Context, c *app.RequestContext) {
		key := string(c.GetHeader(common.KeyHeader))
		if key == "" {
			c.AbortWithStatusJSON(http.StatusForbidden, map[string]any{"Error": "request forbidden"})
			return
		}
		id, ok, err := lookup(ctx, key)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusInternalServerError, map[string]any{"Error": err.Error()})
			return
		}
		if !ok {
			c.AbortWithStatusJSON(http.StatusForbidden, map[string]any{"Error": "request forbidden"})
			return
		}
		if err := upgrader.Upgrade(c, func(conn *hws.Conn) { h.Serve(id, conn) }); err != nil {
			hlog.Warnf("[agentlink] node %d: upgrade failed: %v", id, err)
		}
	}
}
