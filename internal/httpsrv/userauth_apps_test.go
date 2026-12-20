// 头像地址白名单校验与远端密码同步前置条件测试。
package httpsrv

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"aiapigo/internal/app"
)

func TestValidAvatarURL(t *testing.T) {
	good := []string{"https://example.com/a.png", "http://example.com/x.jpg"}
	for _, s := range good {
		if !app.ValidAvatarURL(s) {
			t.Fatalf("应接受 %q", s)
		}
	}
	bad := []string{"", "javascript:alert(1)", "data:image/png;base64,xx", "ftp://x/a.png", "//x/a.png", "https://"}
	for _, s := range bad {
		if app.ValidAvatarURL(s) {
			t.Fatalf("应拒绝 %q", s)
		}
	}
}

func TestSyncRemotePasswordSkipsEmpty(t *testing.T) {
	var s Server
	s.syncRemotePasswordToLocal(map[string]any{"id": 1}, "")
}

func TestPasswordResetConfirmPermission(t *testing.T) {
	if got := authPermissionForPath("POST", "password-reset/confirm"); got != "auth.password_reset" {
		t.Fatalf("重置确认接口权限应为 auth.password_reset，实际 %q", got)
	}
}

func TestUserAuthOKNullReturnsDataNull(t *testing.T) {
	w := httptest.NewRecorder()
	userAuthOKNull(w, "密码重置成功")
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if v, ok := body["data"]; !ok || v != nil {
		t.Fatalf("重置成功响应应显式包含 data:null，实际 %v", body)
	}
}
