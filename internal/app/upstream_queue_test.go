// 上游排队信号的回归测试：Qoder 10605 / RESOURCE_LIMIT 取码与等待秒数。
//
// 这里的样本全部来自 request_logs 124499/124500 的真实原文（三层字符串信封）。
package app

import (
	"testing"
)

// qoderQueueBody 线上原文（外层 403，内层 10605 排队）
const qoderQueueBody = `{"code":"403","message":"{\"code\":\"10605\",\"message\":\"{\\\"isQueued\\\":true,\\\"modelKey\\\":\\\"dfmodel\\\",\\\"queueCount\\\":0,\\\"queueType\\\":\\\"p2\\\",\\\"retryAfterSeconds\\\":30,\\\"serviceAvailable\\\":false,\\\"subCode\\\":\\\"RESOURCE_LIMIT\\\",\\\"waitTime\\\":30}\",\"subCode\":\"RESOURCE_LIMIT\"}"}`

func TestUpstreamCodeOfPrefersNestedBusinessCode(t *testing.T) {
	if got := UpstreamCodeOf([]byte(qoderQueueBody)); got != "10605" {
		t.Fatalf("取码应为内层业务码 10605，实际 %q", got)
	}
}

func TestUpstreamCodeFromStreamReason(t *testing.T) {
	// 流内错误帧被包成「Qoder 上游 403：{...}」的文案，取码不能取到 403。
	reason := "Qoder 上游 403：" + qoderQueueBody
	if got := UpstreamCodeOf([]byte(reason)); got != "10605" {
		t.Fatalf("文案取码应为 10605，实际 %q", got)
	}
}

func TestNormalizeQueueCode(t *testing.T) {
	if got := NormalizeUpstreamCode("10605"); got != CodeUpstreamQueue {
		t.Fatalf("10605 应归一为 %s，实际 %q", CodeUpstreamQueue, got)
	}
}

func TestUpstreamQueueSignal(t *testing.T) {
	sig := UpstreamQueueSignal([]byte(qoderQueueBody))
	if !sig.Queued {
		t.Fatal("应识别为排队")
	}
	if sig.RetryAfter != 30 {
		t.Fatalf("等待秒数应为 30，实际 %d", sig.RetryAfter)
	}
	if got := QueueRetrySeconds(sig); got != 30 {
		t.Fatalf("QueueRetrySeconds 应为 30，实际 %d", got)
	}
}

func TestUpstreamQueueSignalFromReasonText(t *testing.T) {
	sig := UpstreamQueueSignal([]byte("Qoder 上游 403：" + qoderQueueBody))
	if !sig.Queued || sig.RetryAfter != 30 {
		t.Fatalf("文案里也要能识别排队与秒数，实际 %+v", sig)
	}
}

func TestUpstreamQueueSignalDefaults(t *testing.T) {
	// 只说排队、没给秒数：默认 30 秒，不能让调用方拿到 0（0 会被当「不冷却」）
	sig := UpstreamQueueSignal([]byte(`{"code":"10605","message":"isQueued"}`))
	if !sig.Queued {
		t.Fatal("仅凭业务码也应识别为排队")
	}
	if got := QueueRetrySeconds(sig); got != queueDefaultWait {
		t.Fatalf("未给秒数应回落 %d，实际 %d", queueDefaultWait, got)
	}
}

func TestUpstreamQueueSignalIgnoresOtherErrors(t *testing.T) {
	cases := []string{
		`{"error":{"code":"context_length_exceeded","message":"too long"}}`,
		`{"code":4008,"message":"配额用尽"}`,
		`{"code":4026,"message":"上下文超限"}`,
		`{"error":{"message":"invalid api key"}}`,
		"",
	}
	for _, c := range cases {
		if sig := UpstreamQueueSignal([]byte(c)); sig.Queued {
			t.Fatalf("非排队文本被误判：%s", c)
		}
	}
}

func TestUpstreamCodeOfUnchangedForKnownCodes(t *testing.T) {
	cases := map[string]string{
		`{"code":4026,"message":"ctx"}`: "4026",
		`{"error":{"code":4008}}`:      "4008",
		`{"status":"434"}`:             "434",
	}
	for body, want := range cases {
		if got := UpstreamCodeOf([]byte(body)); got != want {
			t.Fatalf("body %s 取码应为 %s，实际 %q", body, want, got)
		}
	}
}
