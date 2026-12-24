// 分层超时配置读取与错误类型测试：默认值、配置覆盖、Trae 夹紧与阶段识别。
package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"time"

	"aiapigo/internal/config"
)

// TestTimeoutKeysMatchRegistry 锁定 app 读取键名与 config 注册表一致。
func TestTimeoutKeysMatchRegistry(t *testing.T) {
	cases := []struct{ key, def string }{
		{TimeoutConnectKey, "10"}, {TimeoutFirstByteKey, "60"},
		{TimeoutStreamIdleKey, "60"}, {TimeoutTotalKey, "600"},
	}
	for _, c := range cases {
		spec, ok := config.SpecOf(c.key)
		if !ok || spec.Kind != "int" || spec.Default != c.def {
			t.Fatalf("配置键 %s 注册不一致：ok=%v spec=%+v", c.key, ok, spec)
		}
	}
}

// setAppTimeoutSec 写进程内 settings 缓存（单测不依赖 DB）。
func setAppTimeoutSec(t *testing.T, a *App, key string, sec int) {
	t.Helper()
	a.l1.set("setting:"+key, strconv.Itoa(sec), time.Minute)
}

func TestUpstreamTimeoutsDefaults(t *testing.T) {
	tk := (&App{}).UpstreamTimeoutsFor(true)
	if tk.Connect != 10*time.Second || tk.FirstByte != 60*time.Second ||
		tk.StreamIdle != 60*time.Second || tk.Total != 600*time.Second {
		t.Fatalf("流式默认超时错误：%+v", tk)
	}
	if non := (&App{}).UpstreamTimeoutsFor(false); non.FirstByte != 120*time.Second ||
		non.Connect != 10*time.Second || non.StreamIdle != 60*time.Second || non.Total != 600*time.Second {
		t.Fatalf("非流式默认超时错误：%+v", non)
	}
}

func TestUpstreamTimeoutsConfig(t *testing.T) {
	a := &App{l1: newTTLCache()}
	setAppTimeoutSec(t, a, TimeoutConnectKey, 25)
	setAppTimeoutSec(t, a, TimeoutFirstByteKey, 90)
	setAppTimeoutSec(t, a, TimeoutStreamIdleKey, 45)
	setAppTimeoutSec(t, a, TimeoutTotalKey, 1200)
	tk := a.UpstreamTimeoutsFor(true)
	if tk.Connect != 25*time.Second || tk.FirstByte != 90*time.Second ||
		tk.StreamIdle != 45*time.Second || tk.Total != 1200*time.Second {
		t.Fatalf("配置超时未生效：%+v", tk)
	}
	if non := a.UpstreamTimeoutsFor(false); non.FirstByte != 120*time.Second {
		t.Fatalf("非流式首字节应取 120s 下限，实际 %s", non.FirstByte)
	}
	setAppTimeoutSec(t, a, TimeoutFirstByteKey, 200)
	if non := a.UpstreamTimeoutsFor(false); non.FirstByte != 200*time.Second {
		t.Fatalf("非流式首字节配置大于 120s 时应生效，实际 %s", non.FirstByte)
	}
}

func TestUpstreamTimeoutsFallback(t *testing.T) {
	a := &App{l1: newTTLCache()}
	setAppTimeoutSec(t, a, TimeoutConnectKey, 999)
	setAppTimeoutSec(t, a, TimeoutFirstByteKey, 0)
	setAppTimeoutSec(t, a, TimeoutStreamIdleKey, 99999)
	setAppTimeoutSec(t, a, TimeoutTotalKey, -5)
	tk := a.UpstreamTimeoutsFor(true)
	if tk.Connect != 10*time.Second || tk.FirstByte != 60*time.Second ||
		tk.StreamIdle != 60*time.Second || tk.Total != 600*time.Second {
		t.Fatalf("越界/非法值应回退默认：%+v", tk)
	}
}

func TestTraeFirstByteClamp(t *testing.T) {
	a := &App{l1: newTTLCache()}
	trae := map[string]any{"protocol": "trae"}
	if got := a.upstreamTimeouts(trae, true).FirstByte; got != 30*time.Second {
		t.Fatalf("Trae 流式默认应夹紧到 30s，实际 %s", got)
	}
	setAppTimeoutSec(t, a, TimeoutFirstByteKey, 90)
	if got := a.upstreamTimeouts(trae, true).FirstByte; got != 30*time.Second {
		t.Fatalf("Trae 流式大于 30s 应夹到 30s，实际 %s", got)
	}
	if got := a.upstreamTimeouts(map[string]any{"protocol": "openai"}, true).FirstByte; got != 90*time.Second {
		t.Fatalf("非 Trae 流式应使用配置 90s，实际 %s", got)
	}
	setAppTimeoutSec(t, a, TimeoutFirstByteKey, 15)
	if got := a.upstreamTimeouts(trae, true).FirstByte; got != 15*time.Second {
		t.Fatalf("Trae 流式配置更短时应取更短值，实际 %s", got)
	}
	if got := a.upstreamTimeouts(trae, false).FirstByte; got != 120*time.Second {
		t.Fatalf("Trae 非流式首字节应取 120s 下限，实际 %s", got)
	}
}

func TestUpstreamTimeoutErrorStage(t *testing.T) {
	connect := &UpstreamTimeoutError{Stage: TimeoutStageConnect, Limit: 10 * time.Second}
	if !isNoResponseTimeout(connect) || TimeoutStageOf(connect) != TimeoutStageConnect {
		t.Fatalf("建连超时应归无响应超时且阶段为 connect：%v", connect)
	}
	if !errors.Is(connect, context.DeadlineExceeded) {
		t.Fatal("未带内层错误时应可识别为 DeadlineExceeded")
	}
	wrapped := fmt.Errorf("dial failed: %w", connect)
	if TimeoutStageOf(wrapped) != TimeoutStageConnect || !isNoResponseTimeout(wrapped) {
		t.Fatalf("包装后的建连超时应可识别：%v", wrapped)
	}
	if isTimeoutFailure(wrapped) {
		t.Fatal("建连超时应按可重试无响应错误处理，不应归 upstream_timeout")
	}
	firstByte := &UpstreamTimeoutError{Stage: TimeoutStageFirstByte, Limit: 60 * time.Second}
	if !isTimeoutFailure(firstByte) {
		t.Fatal("首字节超时应归 upstream_timeout")
	}
	total := &UpstreamTimeoutError{Stage: TimeoutStageTotal, Limit: 600 * time.Second}
	if !isTimeoutFailure(total) {
		t.Fatal("总时长超时应归 upstream_timeout")
	}
	idle := &UpstreamTimeoutError{Stage: TimeoutStageStreamIdle, Limit: 60 * time.Second}
	if Stage := TimeoutStageOf(idle); Stage != TimeoutStageStreamIdle || !idle.Timeout() {
		t.Fatalf("流式空闲超时阶段错误：%s", Stage)
	}
	if isNoResponseTimeout(context.Canceled) {
		t.Fatal("客户端取消不应被判为无响应超时")
	}
}
