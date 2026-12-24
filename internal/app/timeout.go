// 上游分层超时配置、错误类型与阶段识别。
package app

import (
	"context"
	"errors"
	"time"

	"aiapigo/internal/config"
)

// 分层超时配置键（settings 表字符串键，注册于 internal/config/registry.go）
const (
	TimeoutConnectKey    = "timeout.connect"
	TimeoutFirstByteKey  = "timeout.first_byte"
	TimeoutStreamIdleKey = "timeout.stream_idle"
	TimeoutTotalKey      = "timeout.total"
)

// 默认值（与 config 注册表一致；键缺失时兜底）
const (
	defaultUpstreamConnectTimeout    = 10 * time.Second
	defaultUpstreamFirstByteTimeout  = 60 * time.Second
	defaultNonStreamFirstByteTimeout = 120 * time.Second
	defaultUpstreamStreamIdleTimeout = 60 * time.Second
	defaultUpstreamTotalTimeout      = 600 * time.Second
	traeShortFirstByteTimeout        = 30 * time.Second
)

// 超时阶段标识
const (
	TimeoutStageConnect    = "connect"
	TimeoutStageFirstByte  = "first_byte"
	TimeoutStageStreamIdle = "stream_idle"
	TimeoutStageTotal      = "total"
)

// UpstreamTimeouts 单次上游请求的四层超时约束。
type UpstreamTimeouts struct {
	Connect    time.Duration
	FirstByte  time.Duration
	StreamIdle time.Duration
	Total      time.Duration
}

// UpstreamTimeoutError 分层超时错误：实现 net.Error 供 isNoResponseTimeout 识别。
type UpstreamTimeoutError struct {
	Stage string
	Limit time.Duration
	Err   error
}

func (e *UpstreamTimeoutError) Error() string {
	label := "超时"
	switch e.Stage {
	case TimeoutStageConnect:
		label = "建连超时"
	case TimeoutStageFirstByte:
		label = "等待首字节超时"
	case TimeoutStageStreamIdle:
		label = "流式空闲超时"
	case TimeoutStageTotal:
		label = "单次请求总时长超时"
	}
	msg := "upstream: " + label + "（" + e.Limit.String() + "）"
	if e.Err != nil && !errors.Is(e.Err, context.Canceled) {
		msg += ": " + e.Err.Error()
	}
	return msg
}

func (e *UpstreamTimeoutError) Timeout() bool   { return true }
func (e *UpstreamTimeoutError) Temporary() bool { return false }

func (e *UpstreamTimeoutError) Unwrap() error {
	if e.Err != nil {
		return e.Err
	}
	return context.DeadlineExceeded
}

// TimeoutStageOf 返回分层超时阶段；非分层超时错误返回空串。
func TimeoutStageOf(err error) string {
	var te *UpstreamTimeoutError
	if errors.As(err, &te) {
		return te.Stage
	}
	return ""
}

// isTimeoutFailure 首字节与总时长超时对外归 upstream_timeout；建连超时仍按可重试无响应错误。
func isTimeoutFailure(err error) bool {
	stage := TimeoutStageOf(err)
	return stage == TimeoutStageFirstByte || stage == TimeoutStageTotal
}

// timeoutDuration 读注册表整数秒配置，缺失时回落兜底默认值。
func (a *App) timeoutDuration(key string, fallback time.Duration) time.Duration {
	spec, ok := config.SpecOf(key)
	if !ok || spec.Kind != "int" {
		return fallback
	}
	n := a.SettingIntBounded(key)
	if n <= 0 {
		return fallback
	}
	return time.Duration(n) * time.Second
}

// UpstreamTimeoutsFor 读当前分层超时；非流式首字节不低于 120 秒。
func (a *App) UpstreamTimeoutsFor(stream bool) UpstreamTimeouts {
	t := UpstreamTimeouts{
		Connect:    a.timeoutDuration(TimeoutConnectKey, defaultUpstreamConnectTimeout),
		FirstByte:  a.timeoutDuration(TimeoutFirstByteKey, defaultUpstreamFirstByteTimeout),
		StreamIdle: a.timeoutDuration(TimeoutStreamIdleKey, defaultUpstreamStreamIdleTimeout),
		Total:      a.timeoutDuration(TimeoutTotalKey, defaultUpstreamTotalTimeout),
	}
	if !stream && t.FirstByte < defaultNonStreamFirstByteTimeout {
		t.FirstByte = defaultNonStreamFirstByteTimeout
	}
	return t
}

// upstreamTimeouts 在 UpstreamTimeoutsFor 基础上夹紧 Trae 流式短首字节策略。
func (a *App) upstreamTimeouts(src map[string]any, stream bool) UpstreamTimeouts {
	t := a.UpstreamTimeoutsFor(stream)
	if useTraeHeaderTimeout(src, stream) && t.FirstByte > traeShortFirstByteTimeout {
		t.FirstByte = traeShortFirstByteTimeout
	}
	return t
}
