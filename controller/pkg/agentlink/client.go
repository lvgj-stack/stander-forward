package agentlink

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/cloudwego/hertz/pkg/common/hlog"
	"github.com/gorilla/websocket"

	"github.com/Mr-LvGJ/stander/pkg/common"
)

// ErrUnsupported 表示控制面（或它前面的网关）不提供 agent WebSocket：握手返回 403 / 404 / 405。
var ErrUnsupported = errors.New("controller does not support agent websocket")

// Client 是 agent 侧的常驻连接：断线重连，按控制面的 watch 定时推送 Sample() 的结果。
type Client struct {
	URL    string        // 由 URL(controllerAddr) 得到
	Key    string        // 节点 key
	Sample func() Status // 采集一次实时状态（首次可能耗时约 1 秒）

	minBackoff, maxBackoff time.Duration // 普通失败的退避区间
	unsupportedBackoff     time.Duration // 控制面不支持时的重试间隔
	stableAfter            time.Duration // 连接维持超过该时长后，退避重置为 minBackoff
	readTimeout            time.Duration // 收不到任何帧（含 ping）多久后重连
	intervalUnit           time.Duration // watch.Interval 的单位，测试可调小
	dialer                 *websocket.Dialer
}

func (c *Client) defaults() {
	set := func(p *time.Duration, v time.Duration) {
		if *p == 0 {
			*p = v
		}
	}
	set(&c.minBackoff, 2*time.Second)
	set(&c.maxBackoff, time.Minute)
	set(&c.unsupportedBackoff, 5*time.Minute)
	set(&c.stableAfter, time.Minute)
	set(&c.readTimeout, ReadTimeout)
	set(&c.intervalUnit, time.Second)
	if c.dialer == nil {
		c.dialer = &websocket.Dialer{Proxy: http.ProxyFromEnvironment, HandshakeTimeout: 10 * time.Second}
	}
}

// Run 保持与控制面的连接直到 ctx 结束。
func (c *Client) Run(ctx context.Context) {
	c.defaults()
	backoff, unsupported := c.minBackoff, false
	for {
		start := time.Now()
		err := c.session(ctx)
		if ctx.Err() != nil {
			return
		}
		var wait time.Duration
		if errors.Is(err, ErrUnsupported) {
			if !unsupported { // 只在状态变化时记一次，避免每 5 分钟刷日志
				hlog.Infof("[agentlink] %v, live status disabled, retry every %s", err, c.unsupportedBackoff)
			}
			unsupported, wait = true, c.unsupportedBackoff
		} else {
			unsupported = false
			if time.Since(start) > c.stableAfter {
				backoff = c.minBackoff
			}
			wait = backoff
			backoff = min(backoff*2, c.maxBackoff)
			hlog.Warnf("[agentlink] connection to controller lost: %v, retry in %s", err, wait)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// session 建立一条连接并处理到断开为止。
func (c *Client) session(ctx context.Context) error {
	header := http.Header{}
	header.Set(common.KeyHeader, c.Key)
	conn, resp, err := c.dialer.DialContext(ctx, c.URL, header)
	if err != nil {
		if resp != nil {
			switch resp.StatusCode {
			case http.StatusForbidden, http.StatusNotFound, http.StatusMethodNotAllowed:
				return fmt.Errorf("%w: http %d", ErrUnsupported, resp.StatusCode)
			}
			return fmt.Errorf("dial %s: %w (http %d)", c.URL, err, resp.StatusCode)
		}
		return fmt.Errorf("dial %s: %w", c.URL, err)
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	hlog.Infof("[agentlink] connected to %s", c.URL)

	conn.SetReadLimit(maxMessage)
	extend := func() { _ = conn.SetReadDeadline(time.Now().Add(c.readTimeout)) }
	extend()
	conn.SetPingHandler(func(data string) error {
		extend()
		err := conn.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(writeTimeout))
		var ne net.Error
		if errors.Is(err, websocket.ErrCloseSent) || (errors.As(err, &ne) && ne.Timeout()) {
			return nil
		}
		return err
	})

	intervals := make(chan int, 1)
	done := make(chan struct{})
	pushDone := make(chan struct{})
	go func() {
		defer close(pushDone)
		c.pushLoop(conn, intervals, done)
	}()
	defer func() {
		close(done)
		<-pushDone
	}()
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		extend()
		var m Message
		if json.Unmarshal(data, &m) != nil || m.Type != TypeWatch {
			continue // 未知消息忽略
		}
		select { // 只保留最新的间隔（本协程是唯一的发送方）
		case <-intervals:
		default:
		}
		intervals <- clampInterval(m.Interval)
	}
}

// pushLoop 是连接上唯一的数据写者：收到间隔后立即推送一次，之后按间隔定时推送；间隔为 0 时停止。
func (c *Client) pushLoop(conn *websocket.Conn, intervals <-chan int, done <-chan struct{}) {
	var t *time.Ticker
	var tick <-chan time.Time
	stopTicker := func() {
		if t != nil {
			t.Stop()
			t, tick = nil, nil
		}
	}
	defer stopTicker()
	for {
		select {
		case <-done:
			return
		case n := <-intervals:
			stopTicker()
			if n == 0 {
				continue
			}
			t = time.NewTicker(time.Duration(n) * c.intervalUnit)
			tick = t.C
		case <-tick:
		}
		if tick == nil {
			continue
		}
		if err := c.push(conn); err != nil {
			_ = conn.Close() // 让读循环退出并重连
			return
		}
	}
}

func (c *Client) push(conn *websocket.Conn) error {
	st := c.Sample()
	b, err := json.Marshal(Message{Type: TypeStatus, Status: &st})
	if err != nil {
		return err
	}
	_ = conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	return conn.WriteMessage(websocket.TextMessage, b)
}
