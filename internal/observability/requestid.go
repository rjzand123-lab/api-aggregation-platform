// 统一 Request ID：入站请求生成/复用 X-Request-Id，经 ctx 传递并在响应头回写。
package observability

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"
)

// HeaderRequestID 请求头名（入站复用 + 响应回写）
const HeaderRequestID = "X-Request-Id"

type reqIDKey struct{}

var reqIDFallbackSeq atomic.Uint64

// NewRequestID 生成 32 位 hex 请求 ID；crypto/rand 失败时回退到时间戳+原子计数
//
// 回退值仍满足 ValidRequestID（仅字母数字），保证「永远是合法 ID」这一契约。
func NewRequestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err == nil {
		return hex.EncodeToString(b[:])
	}
	seq := reqIDFallbackSeq.Add(1)
	return fmt.Sprintf("%x%08x", time.Now().UnixNano(), uint32(seq))
}

// ValidRequestID 校验入站/日志中的请求 ID：长度 8-64，只允许 [A-Za-z0-9._-]
//
// 不做宽松放行：request_id 会落库、进日志与响应头，任何换行/控制/超长值
// 都会变成日志注入或存储放大的入口。
func ValidRequestID(s string) bool {
	if len(s) < 8 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

// WithRequestID 把请求 ID 写入 ctx（空值原样返回，不产生空键）
func WithRequestID(ctx context.Context, id string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, reqIDKey{}, id)
}

// RequestIDFrom 从 ctx 取请求 ID（没有则空串）
func RequestIDFrom(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(reqIDKey{}).(string); ok {
		return v
	}
	return ""
}

// statusRecorder 记录状态码与字节数，用于访问摘要日志
type statusRecorder struct {
	http.ResponseWriter
	status int
}

// WriteHeader 记下最终状态码（首个 Write 之前未调用时默认 200）
func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

// Write 未显式写头时按 200 记
func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

// Unwrap 暴露底层 ResponseWriter，保证 http.ResponseController 等类型断言可用
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// Flush 透传底层 http.Flusher，SSE 流式响应必须保留该能力
func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Hijack 透传底层 http.Hijacker，WebSocket/协议升级场景必须保留该能力
func (s *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := s.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, http.ErrNotSupported
	}
	return h.Hijack()
}

// RequestIDMiddleware 最外层中间件：入站 header 合法则复用否则生成；
// 写 ctx 与响应头；请求结束后打一条访问摘要（只记 Path，不记 query，防敏感值进日志）。
func RequestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(HeaderRequestID)
		if !ValidRequestID(id) {
			id = NewRequestID()
		}
		ctx := WithRequestID(r.Context(), id)
		w.Header().Set(HeaderRequestID, id)
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		r = r.WithContext(ctx)
		defer func() {
			status := rec.status
			if status == 0 {
				status = http.StatusOK
			}
			Log(ctx, "info", "access",
				"method", r.Method,
				"path", r.URL.Path,
				"status", strconv.Itoa(status),
				"duration_ms", strconv.FormatInt(time.Since(start).Milliseconds(), 10))
		}()
		next.ServeHTTP(rec, r)
	})
}
