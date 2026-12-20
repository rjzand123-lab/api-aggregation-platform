// 头像地址白名单校验与远端密码同步前置条件测试。
package httpsrv

import "testing"

func TestValidAvatarURL(t *testing.T) {
	good := []string{"", "https://example.com/a.png", "http://example.com/x.jpg"}
	for _, s := range good {
		if !validAvatarURL(s) {
			t.Fatalf("应接受 %q", s)
		}
	}
	bad := []string{"javascript:alert(1)", "data:image/png;base64,xx", "ftp://x/a.png", "//x/a.png", "https://"}
	for _, s := range bad {
		if validAvatarURL(s) {
			t.Fatalf("应拒绝 %q", s)
		}
	}
}

func TestSyncRemotePasswordSkipsEmpty(t *testing.T) {
	var s Server
	s.syncRemotePasswordToLocal(map[string]any{"id": 1}, "")
}
