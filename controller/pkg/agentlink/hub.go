package agentlink

import (
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cloudwego/hertz/pkg/common/hlog"
)

// WebSocket 帧类型（RFC 6455，与 gorilla / hertz-contrib 的常量相同）。
const (
	textMessage = 1
	pingMessage = 9
)

// Conn 是 Hub.Serve 用到的连接方法；hertz-contrib/websocket 与 gorilla/websocket 的 *Conn 都满足。
type Conn interface {
	ReadMessage() (int, []byte, error)
	WriteMessage(messageType int, data []byte) error
	WriteControl(messageType int, data []byte, deadline time.Time) error
	SetPongHandler(h func(appData string) error)
	SetReadLimit(limit int64)
	SetWriteDeadline(t time.Time) error
	Close() error
}

// Event 是推给订阅者的节点状态变化。
type Event struct {
	NodeID int64
	Status *Status // nil 表示 agent 已断开
	At     time.Time
}

// Hub 在控制面进程内维护各节点 agent 的连接、最新状态与控制台订阅（单副本控制面，见 spec 0016）。并发安全。
type Hub struct {
	interval    int // 有订阅时让 agent 推送的间隔（秒）
	pingPeriod  time.Duration
	readTimeout time.Duration
	now         func() time.Time

	mu    sync.Mutex
	nodes map[int64]*nodeState
}

func NewHub() *Hub {
	return &Hub{interval: DefaultInterval, pingPeriod: PingPeriod, readTimeout: ReadTimeout, now: time.Now, nodes: map[int64]*nodeState{}}
}

type nodeState struct {
	sess   *session // 当前连接，nil 表示 agent 未连接
	subs   map[*Sub]struct{}
	status *Status // 当前连接最近一次推送
	at     time.Time
}

// session 是 agent 的一条连接。
type session struct {
	nodeID    int64
	closeConn func()
	want      int           // 期望的推送间隔，受 Hub.mu 保护
	kick      chan struct{} // 容量 1：want 变化时通知写协程
	lastSeen  atomic.Int64  // 最近一次收到对端帧的时间（UnixNano）
}

func (s *session) seen(t time.Time) { s.lastSeen.Store(t.UnixNano()) }

// Sub 是一次订阅，C 收到所订阅节点的状态与断开事件。C 缓冲满时丢弃事件（下一次推送会带上最新状态）。
type Sub struct {
	C    <-chan Event
	c    chan Event
	ids  []int64
	hub  *Hub
	once sync.Once
}

// Subscribe 订阅一组节点。某节点的订阅数从 0 变为 1 且 agent 在线时，通知它开始推送。
func (h *Hub) Subscribe(ids []int64) *Sub {
	c := make(chan Event, 64)
	sub := &Sub{C: c, c: c, ids: ids, hub: h}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, id := range ids {
		n := h.state(id)
		n.subs[sub] = struct{}{}
		if len(n.subs) == 1 && n.sess != nil {
			h.setWant(n.sess, h.interval)
		}
	}
	return sub
}

// Close 取消订阅；某节点不再有订阅者时通知 agent 停止推送。可重复调用。
func (s *Sub) Close() {
	s.once.Do(func() {
		h := s.hub
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, id := range s.ids {
			n := h.nodes[id]
			if n == nil {
				continue
			}
			delete(n.subs, s)
			if len(n.subs) == 0 && n.sess != nil {
				h.setWant(n.sess, 0)
			}
			h.gc(id, n)
		}
	})
}

// Latest 返回节点 agent 最近一次推送的状态与时间，以及 agent 当前是否在线（已连接）。
func (h *Hub) Latest(id int64) (st *Status, at time.Time, connected bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := h.nodes[id]
	if n == nil {
		return nil, time.Time{}, false
	}
	return n.status, n.at, n.sess != nil
}

// Serve 处理一条已鉴权的 agent 连接，直到连接断开。同一节点的新连接会替换并关闭旧连接。
func (h *Hub) Serve(nodeID int64, conn Conn) {
	s := h.attach(nodeID, func() { _ = conn.Close() })
	defer h.detach(s)
	defer conn.Close()
	hlog.Infof("[agentlink] node %d connected", nodeID)

	conn.SetReadLimit(maxMessage)
	s.seen(h.now())
	// hertz 默认的 netpoll 连接不支持读超时，由写协程按 lastSeen 判活
	conn.SetPongHandler(func(string) error { s.seen(h.now()); return nil })

	stop := make(chan struct{})
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		h.writeLoop(conn, s, stop)
	}()
	var err error
	for {
		var data []byte
		if _, data, err = conn.ReadMessage(); err != nil {
			break
		}
		s.seen(h.now())
		var m Message
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		if m.Type == TypeStatus && m.Status != nil {
			h.onStatus(s, m.Status)
		}
	}
	close(stop)
	<-writerDone
	hlog.Infof("[agentlink] node %d disconnected: %v", nodeID, err)
}

// writeLoop 是连接上唯一的写者：发送最新的期望推送间隔，定时 ping 并检查对端是否存活。
func (h *Hub) writeLoop(conn Conn, s *session, stop <-chan struct{}) {
	t := time.NewTicker(h.pingPeriod)
	defer t.Stop()
	sent := 0 // agent 连上时默认不推送
	for {
		select {
		case <-stop:
			return
		case <-s.kick:
			want := h.wantOf(s)
			if want == sent {
				continue
			}
			b, _ := json.Marshal(Message{Type: TypeWatch, Interval: want})
			_ = conn.SetWriteDeadline(h.now().Add(writeTimeout))
			if err := conn.WriteMessage(textMessage, b); err != nil {
				_ = conn.Close()
				return
			}
			sent = want
		case <-t.C:
			if idle := h.now().Sub(time.Unix(0, s.lastSeen.Load())); idle > h.readTimeout {
				hlog.Warnf("[agentlink] node %d: no frame for %s, closing", s.nodeID, idle.Round(time.Second))
				_ = conn.Close()
				return
			}
			if err := conn.WriteControl(pingMessage, nil, h.now().Add(writeTimeout)); err != nil {
				_ = conn.Close()
				return
			}
		}
	}
}

func (h *Hub) attach(nodeID int64, closeConn func()) *session {
	s := &session{nodeID: nodeID, closeConn: closeConn, kick: make(chan struct{}, 1)}
	h.mu.Lock()
	defer h.mu.Unlock()
	n := h.state(nodeID)
	if old := n.sess; old != nil {
		// 旧连接的 Serve 随后 detach 时发现自己已不是当前连接，不会影响新连接
		hlog.Warnf("[agentlink] node %d: new connection replaces the old one", nodeID)
		old.closeConn()
	}
	n.sess, n.status, n.at = s, nil, time.Time{}
	if len(n.subs) > 0 {
		h.setWant(s, h.interval)
	}
	return s
}

func (h *Hub) detach(s *session) {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := h.nodes[s.nodeID]
	if n == nil || n.sess != s {
		return
	}
	n.sess, n.status, n.at = nil, nil, time.Time{}
	h.broadcast(n, Event{NodeID: s.nodeID, At: h.now()})
	h.gc(s.nodeID, n)
}

func (h *Hub) onStatus(s *session, st *Status) {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := h.nodes[s.nodeID]
	if n == nil || n.sess != s {
		return
	}
	now := h.now()
	n.status, n.at = st, now
	h.broadcast(n, Event{NodeID: s.nodeID, Status: st, At: now})
}

// 以下方法要求持有 h.mu。

func (h *Hub) state(id int64) *nodeState {
	n := h.nodes[id]
	if n == nil {
		n = &nodeState{subs: map[*Sub]struct{}{}}
		h.nodes[id] = n
	}
	return n
}

func (h *Hub) gc(id int64, n *nodeState) {
	if n.sess == nil && len(n.subs) == 0 {
		delete(h.nodes, id)
	}
}

func (h *Hub) broadcast(n *nodeState, ev Event) {
	for sub := range n.subs {
		select {
		case sub.c <- ev:
		default:
		}
	}
}

func (h *Hub) setWant(s *session, v int) {
	if s.want == v {
		return
	}
	s.want = v
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

func (h *Hub) wantOf(s *session) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return s.want
}
