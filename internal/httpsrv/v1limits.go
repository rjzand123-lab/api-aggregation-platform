// 阶段 7 T7.7/T7.8：/v1 并发上限与 TPM 的前置校验（§4.2 第 6/7 步）。
//
// 放在哪：并发在第 6 步、TPM 在第 7 步（v1QuotaGate 内按 §4.2 顺序调用）。
// 并发是「同时能开几个」的门，放在 RPM 之前能把「一个 Key 开 100 个并发」
// 挡在 RPM 计数之前，避免并发洪峰把 RPM 桶也打满、拖垮后续正常请求。

//
// 并发是「占用」：Acquire 成功即计数 +1，必须在请求结束（含流式中断、
// 客户端断开）时释放。三个 preflight 入口（chat / responses / messages）
// 都调 v1QuotaGate，但只有 handleV1 知道请求何时彻底结束——所以 handleV1
// 在入口先预置一个并发状态容器（v1InitConcState）放进 ctx，gate 成功时把

// release 填进去，handleV1 的 defer 统一调用 v1ConcurrencyRelease。
//
// 两个 429 错误码：concurrency_limit_exceeded（第 6 步）与
// tpm_limit_exceeded（第 7 步），与 rpm_limit_exceeded 并列——客户端能
// 分清是哪种限流、下一步该等什么。

package httpsrv

import (
	"context"
	"net/http"
	"time"

	"aiapigo/internal/app"
)

// v1ConcCtxKey ctx 里存放并发占用状态的键
type v1ConcCtxKey struct{}

// v1ConcState 一次请求的并发占用状态（指针，由 handleV1 预置、gate 填、defer 释放）
type v1ConcState struct {
	release func()
	limited bool
}

// v1ConcStateOf 取（没有则建一个）本请求的并发状态容器
func v1ConcStateOf(r *http.Request) *v1ConcState {
	if r == nil {
		return nil
	}
	if h, ok := r.Context().Value(v1ConcCtxKey{}).(*v1ConcState); ok && h != nil {
		return h
	}
	return nil
}

// v1InitConcState 在 handleV1 入口把并发状态容器放进 ctx（返回新请求）
//
// 用指针传入：gate 只改容器里的字段，不需要再 WithContext；handleV1
// 持有的也是同一个指针，defer 里直接调用 v1ConcurrencyRelease(r)。
func v1InitConcState(r *http.Request) *http.Request {
	if r == nil {
		return r
	}
	if v1ConcStateOf(r) != nil {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), v1ConcCtxKey{}, &v1ConcState{}))
}

// v1ConcurrencyGate 并发上限校验（§4.2 第 6 步）：成功则占住名额并登记 release。
//
// 返回非 nil 表示应直接拒绝（429 concurrency_limit_exceeded），且没有占到名额。
// 没有预置容器（比如单测直接调）时自动补一个，保证占用与释放仍成对。
func (s *Server) v1ConcurrencyGate(r *http.Request, c *app.Client) *v1Reject {
	if c == nil || s == nil || s.App == nil || r == nil {
		return nil
	}
	limit := s.App.ConcurrencyLimitOf(c)
	if limit <= 0 {
		return nil // 0 = 不限
	}
	rel, ok := s.App.AcquireKey(c, limit)
	if !ok {
		return &v1Reject{
			Code: 429,
			Type: app.CodeConcurrencyLimit,
			Message: "并发请求数已达上限：本密钥最多同时处理 " + app.Itoa(limit) +
				" 个请求。请等待已有请求结束后重试（流式响应需等流结束才会释放名额）",
		}
	}
	if h := v1ConcStateOf(r); h != nil {
		h.release, h.limited = rel, true
	}
	return nil
}

// v1ConcurrencyRelease 释放本请求占用的并发名额（handleV1 defer 调用；幂等）
//
// 幂等：同一状态重复调用只减一次（app 层 release 本身也幂等，这里再
// 清空字段兜一层）。没占到名额（不限并发 / 被拒）时什么也不做。
func v1ConcurrencyRelease(r *http.Request) {
	h := v1ConcStateOf(r)
	if h == nil || !h.limited || h.release == nil {
		return
	}
	h.release()
	h.release = nil
	h.limited = false
}

// v1TPMGate TPM 上限校验（§4.2 第 7 步，与 RPM 独立）。
//
// 只读判断：当前分钟桶累计 token 已达 tpm_limit → 429 tpm_limit_exceeded。
// 用量累加在回写路径（v1TPMRecordUsage），不在请求前预估——请求进来时
// 还不知道它会产生多少 token。
func (s *Server) v1TPMGate(c *app.Client) *v1Reject {
	if c == nil || s == nil || s.App == nil {
		return nil
	}
	limit := s.App.TPMLimitOf(c)
	if limit <= 0 {
		return nil
	}
	exceeded, wait := s.App.TPMExceeded(c)
	if !exceeded {
		return nil
	}
	return &v1Reject{
		Code: 429,
		Type: app.CodeTPMLimit,
		Message: "本密钥每分钟 token 用量已达上限（" + app.Itoa(limit) + " tokens/分钟），请在 " +
			app.Itoa(wait) + " 秒后重试；如需更高额度请联系管理员调整该密钥的 TPM 上限",
	}
}

// v1TPMRecordUsage 用量回写时累加 TPM（请求结束调用；tokens <= 0 跳过）
//
// startedAt 用**请求开始时刻**（v1RequestStartOf）：流式请求可能跨分钟，
// 用量属于它开始的那一分钟，按结束时刻记会让跨分钟判定失真。
func (s *Server) v1TPMRecordUsage(r *http.Request, c *app.Client, tokens int) {
	if c == nil || s == nil || s.App == nil || tokens <= 0 {
		return
	}
	s.App.TPMAdd(c.KeyID, v1RequestStartOf(r), tokens)
}

// v1ReqStartKey ctx 里存「请求开始时刻」的键
type v1ReqStartKey struct{}

// v1InitReqStart 在 handleV1 入口记下请求开始时刻（TPM 回写用；返回新请求）
func v1InitReqStart(r *http.Request, now time.Time) *http.Request {
	if r == nil || now.IsZero() {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), v1ReqStartKey{}, now))
}

// v1RequestStartOf 取本次请求的开始时刻（没有则当时）
func v1RequestStartOf(r *http.Request) time.Time {
	if r != nil {
		if t, ok := r.Context().Value(v1ReqStartKey{}).(time.Time); ok && !t.IsZero() {
			return t
		}
	}
	return time.Now()
}
