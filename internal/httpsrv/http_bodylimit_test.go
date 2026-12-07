// 请求体上限与限速键的回归测试（2026-12-07 审查修复）。
//
// 只测纯函数：这些是「安全边界」的判定逻辑，最容易被后来的一次重构改坏，
// 而改坏之后的表现是「不报错、只是不再生效」——只能靠断言钉住。
package httpsrv

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 入口分档：匿名入口必须用小上限，登录/注册/CSRF 是爆破与内存耗尽的主要面。
func TestBodyLimitFor(t *testing.T) {
	cases := []struct {
		path, route string
		want        int64
	}{
		{"/api/user.php", "login", maxBodyAnonymous},
		{"/api/user.php", "register", maxBodyAnonymous},
		{"/api/user.php", "csrf", maxBodyAnonymous},
		{"/api/user.php", "me", maxBodyDefault},
		{"/api/admin.php", "login", maxBodyAnonymous},
		{"/api/admin.php", "csrf", maxBodyAnonymous},
		{"/api/admin.php", "sources", maxBodyDefault},
		// Trae 上传解析沿用 readUploadOrRaw 自己的上限，不能被 8MB 默认值误伤
		{"/api/admin.php", "trae_models_import", maxModelsUpload},
		{"/api/admin.php", "trae_cred_parse", maxCredUpload},
		{"/install", "", maxBodyAnonymous},
		{"/install/", "", maxBodyAnonymous},
		{"/api/public.php", "sources", maxBodyAnonymous},
		{"/v1/chat/completions", "", maxBodyDefault},
	}
	for _, c := range cases {
		url := c.path
		if c.route != "" {
			url += "?route=" + c.route
		}
		r := httptest.NewRequest(http.MethodPost, url, nil)
		if got := bodyLimitFor(r); got != c.want {
			t.Errorf("%s -> %d, want %d", url, got, c.want)
		}
	}
}

// 超限必须在**读取阶段**失败，并且被识别成 errBodyTooLarge（→ 413），
// 而不是截断后当成「JSON 不合法」（→ 400）。
func TestDecodeJSONBodyMaxTooLarge(t *testing.T) {
	big := `{"a":"` + strings.Repeat("x", 2048) + `"}`
	r := httptest.NewRequest(http.MethodPost, "/api/user.php?route=login", strings.NewReader(big))
	_, err := decodeJSONBodyMax(r, 1024)
	if !errors.Is(err, errBodyTooLarge) {
		t.Fatalf("err = %v, want errBodyTooLarge", err)
	}
	if code := bodyDecodeCode(err); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("code = %d, want 413", code)
	}
	if msg := bodyDecodeMsg(err); msg != "请求体过大" {
		t.Fatalf("msg = %q", msg)
	}
}

// 上限内的正常 JSON 仍要能解出来（不要把上限写成 0 之类让正常请求也失败）。
func TestDecodeJSONBodyMaxOK(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/api/user.php?route=login", strings.NewReader(`{"username":"u"}`))
	m, err := decodeJSONBodyMax(r, maxBodyAnonymous)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if strOf(m, "username") != "u" {
		t.Fatalf("username = %q", strOf(m, "username"))
	}
}

// 非法 JSON 仍然回 400 + 固定文案（不回显 json 包的错误原文）。
func TestBodyDecodeMsgBadJSON(t *testing.T) {
	err := errors.New("invalid character 'x' looking for beginning of value")
	if code := bodyDecodeCode(err); code != http.StatusBadRequest {
		t.Fatalf("code = %d, want 400", code)
	}
	if msg := bodyDecodeMsg(err); strings.Contains(msg, "invalid character") {
		t.Fatalf("文案泄露了解析器原文: %q", msg)
	}
}

// 限速键：15 分钟分桶（不是整点分桶），且长度不能超过 rate_counters.ckey 的 50。
func TestThrottleKeyWindowAndLength(t *testing.T) {
	s := &Server{}
	k := s.throttleKey("user", "1.2.3.4")
	if !strings.HasPrefix(k, "thr:user:1.2.3.4:") {
		t.Fatalf("key = %q", k)
	}
	if got := len(strings.TrimPrefix(k, "thr:user:1.2.3.4:")); got >= 8 {
		t.Fatalf("窗口段 = %d 位，疑似又退回整点分桶", got)
	}
	// 51 字符的 IPv6 超长主体必须被压成定长摘要
	long := strings.Repeat("2", 51)
	if got := len(s.throttleKey("speed_test_ip", long)); got > 50 {
		t.Fatalf("key 长度 = %d，超过 ckey 上限 50", got)
	}
}

var _ = io.Discard
