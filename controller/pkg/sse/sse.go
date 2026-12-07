// Package sse 逐条写出 Server-Sent Events（spec 0016）。
package sse

import (
	"encoding/json"
	"io"
	"sync"
)

// Writer 写 SSE 事件，每条写完立即 flush。写失败（通常是客户端已断开）原样返回。并发安全。
type Writer struct {
	mu    sync.Mutex
	w     io.Writer
	flush func() error
}

func New(w io.Writer, flush func() error) *Writer { return &Writer{w: w, flush: flush} }

// Event 写一条事件；data 编码为单行 JSON。name 由调用方给定常量，不能含换行。
func (s *Writer) Event(name string, data any) error {
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	buf := make([]byte, 0, len(name)+len(b)+16) // 每次新分配：chunked writer 在 flush 前会引用这块内存
	buf = append(buf, "event: "...)
	buf = append(buf, name...)
	buf = append(buf, "\ndata: "...)
	buf = append(buf, b...)
	buf = append(buf, "\n\n"...)
	return s.write(buf)
}

// Comment 写一行注释（客户端忽略），用于保活和让响应头尽快到达。
func (s *Writer) Comment(text string) error {
	return s.write([]byte(": " + text + "\n\n"))
}

func (s *Writer) write(b []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.w.Write(b); err != nil {
		return err
	}
	return s.flush()
}
