package console

import (
	"context"
	"errors"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/common/hlog"
	"github.com/cloudwego/hertz/pkg/protocol/http1/resp"

	"github.com/Mr-LvGJ/stander/pkg/sse"
)

// StreamFunc 处理一条 SSE 流，直到 ctx 结束、写失败或自行结束。c 中已写入登录身份（service 用 callerOf(c) 读取）。
// 返回的非 context 错误会作为 error 事件发给前端。
type StreamFunc = func(ctx context.Context, c *app.RequestContext, w *sse.Writer) error

// streamMaxDuration 是一条流的最长时长：到期后结束，前端重连时重新校验令牌与可见范围。
const streamMaxDuration = 10 * time.Minute

// stream 执行 GET /stream/{name}（spec 0016）。未知流名称返回普通的 {code, message}（不是 event-stream），前端据此判定失败。
func (s *Console) stream(ctx context.Context, c *app.RequestContext) {
	name := c.Param("name")
	fn := s.streams[name]
	if fn == nil {
		fail(c, codeFailed, "stream not found: "+name)
		return
	}
	setCaller(c)

	c.Response.Header.Set("Content-Type", "text/event-stream")
	c.Response.Header.Set("Cache-Control", "no-cache")
	c.Response.Header.Set("X-Accel-Buffering", "no") // 让前面的 nginx 不缓冲
	// 不能用 c.Write：它会吞掉写错误，客户端断开后就无从得知
	c.Response.HijackWriter(resp.NewChunkedBodyWriter(&c.Response, c.GetWriter()))
	hw := c.Response.GetHijackWriter()
	w := sse.New(hw, hw.Flush)
	if err := w.Comment("ok"); err != nil { // 让响应头立即到达客户端
		return
	}

	ctx, cancel := context.WithTimeout(ctx, streamMaxDuration)
	defer cancel()
	err := fn(ctx, c, w)
	if err == nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return
	}
	hlog.Debugf("[console] stream %s ended: %v", name, err)
	_ = w.Event("error", map[string]string{"message": err.Error()})
}
