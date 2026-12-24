// 流式响应体超时包装：空闲无数据断流与总时长到点归一为分层超时错误。
package app

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"
)

// stallReader 停滞检测：连续 timeout 内没有读到任何字节则判定空闲超时并断流。
type stallReader struct {
	rc      io.ReadCloser
	timeout time.Duration

	mu    sync.Mutex
	rd    *time.Timer
	fired bool
}

func newStallReader(rc io.ReadCloser, timeout time.Duration) *stallReader {
	return &stallReader{rc: rc, timeout: timeout}
}

// arm 启动/重置停滞定时器（调用前不持锁）
func (s *stallReader) arm() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rd == nil {
		s.rd = time.AfterFunc(s.timeout, s.onStall)
		return
	}
	s.rd.Reset(s.timeout)
}

// onStall 定时器触发：置位 fired 并关闭底层 Body，让阻塞中的 Read 立刻返回。
func (s *stallReader) onStall() {
	s.mu.Lock()
	s.fired = true
	s.mu.Unlock()
	_ = s.rc.Close()
}

func (s *stallReader) Read(p []byte) (int, error) {
	s.arm()
	n, err := s.rc.Read(p)
	s.mu.Lock()
	if s.rd != nil {
		s.rd.Stop()
	}
	fired := s.fired
	s.mu.Unlock()
	if fired && err != nil && err != io.EOF {
		return n, &UpstreamTimeoutError{Stage: TimeoutStageStreamIdle, Limit: s.timeout, Err: err}
	}
	return n, err
}

func (s *stallReader) Close() error {
	s.mu.Lock()
	if s.rd != nil {
		s.rd.Stop()
	}
	s.mu.Unlock()
	return s.rc.Close()
}

// totalTimeoutReader 把总时长到点导致的读错误归一为 total 阶段超时。
type totalTimeoutReader struct {
	rc      io.ReadCloser
	ctx     context.Context
	timeout time.Duration
}

func newTotalTimeoutReader(rc io.ReadCloser, ctx context.Context, timeout time.Duration) *totalTimeoutReader {
	return &totalTimeoutReader{rc: rc, ctx: ctx, timeout: timeout}
}

func (r *totalTimeoutReader) Read(p []byte) (int, error) {
	n, err := r.rc.Read(p)
	if err != nil && err != io.EOF && r.ctx.Err() == context.DeadlineExceeded {
		var te *UpstreamTimeoutError
		if !errors.As(err, &te) {
			err = &UpstreamTimeoutError{Stage: TimeoutStageTotal, Limit: r.timeout, Err: err}
		}
	}
	return n, err
}

func (r *totalTimeoutReader) Close() error { return r.rc.Close() }
