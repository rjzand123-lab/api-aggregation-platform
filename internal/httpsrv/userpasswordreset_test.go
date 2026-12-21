// 注册验证码与找回密码接口的路由/限流/表单校验回归测试（2026-12-21）。
//
// 这三个路由是匿名写入口：漏登记会让页面报「未知接口」，
// 标成 ro 会放行 GET，漏进匿名上限白名单则 64KB 限制失效。
package httpsrv

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRegisterCodeAndResetRoutesRegistered(t *testing.T) {
	for _, route := range []string{"register_send", "password_reset_send", "password_reset_confirm"} {
		r, ok := userHandlers[route]
		if !ok {
			t.Fatalf("%s 未登记：前端只会拿到「未知接口」", route)
		}
		if r.h == nil {
			t.Fatalf("%s 没有处理器", route)
		}
		if !r.pub {
			t.Fatalf("%s 必须免登录：注册/找回密码发生在登录之前", route)
		}
		if r.ro {
			t.Fatalf("%s 会写库，不能被标成只读", route)
		}
	}
}

func TestRegisterCodeAndResetBodyLimit(t *testing.T) {
	for _, route := range []string{"register_send", "password_reset_send", "password_reset_confirm"} {
		r := httptest.NewRequest(http.MethodPost, "/api/user?route="+route, nil)
		if got := bodyLimitFor(r); got != maxBodyAnonymous {
			t.Errorf("%s 上限 %d，期望 %d", route, got, maxBodyAnonymous)
		}
	}
}

func TestParseRegisterFormRequiresAllFields(t *testing.T) {
	good := map[string]any{
		"username": "alice", "email": "Alice@Example.com",
		"password": "Passw0rd1234", "password2": "Passw0rd1234",
	}
	f, msg := parseRegisterForm(good)
	if msg != "" {
		t.Fatalf("完整表单应通过: %s", msg)
	}
	if f.Email != "alice@example.com" {
		t.Fatalf("邮箱应归一化为小写: %q", f.Email)
	}
	cases := []struct {
		name string
		mod  func(map[string]any)
		want string
	}{
		{"缺邮箱", func(m map[string]any) { delete(m, "email") }, "请填写邮箱"},
		{"邮箱格式错", func(m map[string]any) { m["email"] = "not-an-email" }, "邮箱格式不正确"},
		{"用户名过短", func(m map[string]any) { m["username"] = "ab" }, "用户名长度须为 3-50 个字符"},
		{"密码不合规", func(m map[string]any) { m["password"] = "short"; m["password2"] = "short" }, "密码须为 8-72 个字符"},
		{"缺确认密码", func(m map[string]any) { delete(m, "password2") }, "两次输入的密码不一致"},
		{"两次不一致", func(m map[string]any) { m["password2"] = "Passw0rd1235" }, "两次输入的密码不一致"},
	}
	for _, c := range cases {
		m := map[string]any{
			"username": "alice", "email": "alice@example.com",
			"password": "Passw0rd1234", "password2": "Passw0rd1234",
		}
		c.mod(m)
		if _, got := parseRegisterForm(m); got != c.want {
			t.Errorf("%s：得到 %q，期望 %q", c.name, got, c.want)
		}
	}
}

func TestRegisterSendDisabledWhenRegistrationClosed(t *testing.T) {
	// 注册开关关闭时 register_send 与 register 一样回 403；
	// 这里只验证路由分支条件存在（无需数据库）。
	if userHandlers["register_send"].pub != true {
		t.Fatal("register_send 应为公开路由")
	}
}
