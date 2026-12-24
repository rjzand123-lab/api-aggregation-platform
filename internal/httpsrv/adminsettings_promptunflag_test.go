package httpsrv

import (
	"aiapigo/internal/app"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

type promptUnflagResp struct {
	OK   bool `json:"ok"`
	Data struct {
		Channels []struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Relay   bool   `json:"relay"`
			Enabled bool   `json:"enabled"`
		} `json:"channels"`
	} `json:"data"`
}

func TestAdminPromptUnflagSettings(t *testing.T) {
	s := &Server{App: &app.App{}}
	rec := httptest.NewRecorder()
	s.adminSettingsPromptUnflagSettings(rec, httptest.NewRequest("GET", "/api/admin?route=prompt_unflag_settings", nil))
	if rec.Code != 200 {
		t.Fatalf("状态码 %d，响应 %s", rec.Code, rec.Body.String())
	}
	var resp promptUnflagResp
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if !resp.OK || len(resp.Data.Channels) != 11 {
		t.Fatalf("应返回 11 个渠道，实际 ok=%v len=%d", resp.OK, len(resp.Data.Channels))
	}
	enabled := map[string]bool{}
	for _, c := range resp.Data.Channels {
		if c.Enabled {
			enabled[c.ID] = true
		}
	}
	for _, id := range []string{"workbuddy", "trae", "qoder", "qwen-code", "kiro", "iflow", "doubao", "gemini-cli"} {
		if !enabled[id] {
			t.Fatalf("反代渠道 %s 默认应开启", id)
		}
	}
	if enabled["openai"] || enabled["anthropic"] || enabled["alipay"] {
		t.Fatalf("普通协议默认不应开启，实际 %v", enabled)
	}
}

func TestAdminPromptUnflagSet(t *testing.T) {
	s := &Server{App: &app.App{}}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/", strings.NewReader(`{"channels":["qoder","trae"]}`))
	s.adminSettingsPromptUnflagSet(rec, req)
	if rec.Code != 200 {
		t.Fatalf("保存失败：%d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"qoder"`) {
		t.Fatalf("响应应回写已选渠道，实际 %s", rec.Body.String())
	}

	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest("POST", "/", strings.NewReader(`{"channels":["not-a-channel"]}`))
	s.adminSettingsPromptUnflagSet(rec2, req2)
	if rec2.Code != 400 {
		t.Fatalf("未知渠道应返回 400，实际 %d", rec2.Code)
	}
}
