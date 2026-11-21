package app

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"testing"
)

// TestAnthropicConvertAgainstPHP 用 PHP 的 chat_request_to_anthropic 逐字段对拍
func TestAnthropicConvertAgainstPHP(t *testing.T) {
	chat := map[string]any{
		"model": "claude-test",
		"messages": []any{
			map[string]any{"role": "system", "content": "你是助手"},
			map[string]any{"role": "user", "content": "你好"},
			map[string]any{"role": "assistant", "content": nil, "tool_calls": []any{
				map[string]any{"id": "call_1", "type": "function",
					"function": map[string]any{"name": "get_weather", "arguments": `{"city":"北京"}`}},
			}},
			map[string]any{"role": "tool", "tool_call_id": "call_1", "content": "晴"},
		},
		"temperature": 0.7,
		"max_tokens":  1024,
		"tools": []any{
			map[string]any{"type": "function", "function": map[string]any{
				"name": "get_weather", "description": "查天气",
				"parameters": map[string]any{"type": "object", "properties": map[string]any{"city": map[string]any{"type": "string"}}},
			}},
		},
	}
	raw, _ := json.Marshal(chat)
	code := phpAnthropicBoot + fmt.Sprintf(`$chat = json_decode('%s', true); echo json_encode(chat_request_to_anthropic($chat), JSON_UNESCAPED_UNICODE);`, escapeSingle(string(raw)))
	out, err := exec.Command("php", "-r", code).CombinedOutput()
	if err != nil {
		t.Fatalf("php: %v\n%s", err, out)
	}
	var want map[string]any
	if err := json.Unmarshal([]byte(lastLine(string(out))), &want); err != nil {
		t.Fatalf("php json: %v\n%s", err, out)
	}
	got := ChatRequestToAnthropic(chat)
	gb, _ := json.Marshal(got)
	wb, _ := json.Marshal(want)
	t.Logf("go  = %s", gb)
	t.Logf("php = %s", wb)
	if string(gb) != string(wb) {
		t.Fatalf("anthropic conversion mismatch:\n go=%s\nphp=%s", gb, wb)
	}
}

const phpAnthropicBoot = `require '/www/wwwroot/aiapi.yiqit.top/common/bootstrap.php'; require '/www/wwwroot/aiapi.yiqit.top/common/anthropic-upstream.php'; `

func escapeSingle(s string) string {
	out := ""
	for _, c := range s {
		if c == '\'' || c == '\\' {
			out += "\\" + string(c)
		} else {
			out += string(c)
		}
	}
	return out
}

// TestBuildRequestOpenAI 验证 openai 协议请求组装
func TestBuildRequestOpenAI(t *testing.T) {
	a := testApp(t)
	src := map[string]any{"base_url": "https://api.example.com/v1/chat/completions", "protocol": "openai"}
	up, err := a.BuildRequest(src, "sk-test", map[string]any{
		"model":    "gpt-test",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if up.URL != "https://api.example.com/v1/chat/completions" {
		t.Errorf("url = %s", up.URL)
	}
	if got := up.header("Authorization"); got != "Bearer sk-test" {
		t.Errorf("auth = %q", got)
	}
	var body map[string]any
	if err := json.Unmarshal(up.Payload, &body); err != nil {
		t.Fatalf("payload not json: %v", err)
	}
	if body["stream"] != true {
		t.Errorf("stream not set")
	}
	t.Logf("payload = %s", up.Payload)
}

// TestEncodeJSONNeverEmpty 非法 UTF-8 绝不能静默发空 body（知识库事故）
func TestEncodeJSONNeverEmpty(t *testing.T) {
	// 合法但含非法 UTF-8 的字符串
	bad := map[string]any{"messages": []any{map[string]any{"role": "user", "content": string([]byte{0xff, 0xfe})}}}
	b, err := encodeJSON(bad)
	if err != nil {
		t.Logf("正确拒绝非法 UTF-8: %v", err)
		return
	}
	if len(b) == 0 {
		t.Fatal("empty body produced — 绝不允许")
	}
	t.Logf("编码结果 %d 字节", len(b))
}
