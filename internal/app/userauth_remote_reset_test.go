// 远端找回密码请求形状与平台故障判定测试（不连外网）。
package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRemoteAuthSendResetRequest(t *testing.T) {
	var gotPath, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		_, _ = w.Write([]byte(`{"ok":true,"message":"如果该邮箱已注册，重置邮件已发送"}`))
	}))
	defer srv.Close()
	msg, err := remoteAuthSendReset(srv.URL, "pk_test", "demo_secret", "a@example.com", "", srv.Client())
	if err != nil || msg != "" {
		t.Fatalf("成功响应应无错误: msg=%q err=%v", msg, err)
	}
	if gotPath != "/api/v1/auth/password-reset" {
		t.Fatalf("路径不对: %s", gotPath)
	}
	var body map[string]string
	if err := json.Unmarshal([]byte(gotBody), &body); err != nil {
		t.Fatalf("请求体不是对象: %s", gotBody)
	}
	if body["email"] != "a@example.com" {
		t.Fatalf("请求字段不对: %v", body)
	}
}

func TestRemoteAuthConfirmResetRequest(t *testing.T) {
	var gotPath, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		_, _ = w.Write([]byte(`{"ok":true,"data":null,"message":"密码重置成功"}`))
	}))
	defer srv.Close()
	msg, err := remoteAuthConfirmReset(srv.URL, "pk_test", "demo_secret", "a@example.com", "123456", "Passw0rd1234", "", srv.Client())
	if err != nil || msg != "" {
		t.Fatalf("成功响应应无错误: msg=%q err=%v", msg, err)
	}
	if gotPath != "/api/v1/auth/password-reset/confirm" {
		t.Fatalf("路径不对: %s", gotPath)
	}
	var body map[string]string
	if err := json.Unmarshal([]byte(gotBody), &body); err != nil {
		t.Fatalf("请求体不是对象: %s", gotBody)
	}
	if body["email"] != "a@example.com" || body["code"] != "123456" || body["password"] != "Passw0rd1234" {
		t.Fatalf("请求字段不对: %v", body)
	}
}

func TestRemoteAuthConfirmResetReturnsBusinessMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ok":false,"error":"验证码错误或已过期"}`))
	}))
	defer srv.Close()
	msg, err := remoteAuthConfirmReset(srv.URL, "pk", "sec", "a@example.com", "000000", "Passw0rd1234", "", srv.Client())
	if err != nil || msg != "验证码错误或已过期" {
		t.Fatalf("平台业务错误应原样返回: msg=%q err=%v", msg, err)
	}
}

func TestRemoteAuthPlatformFault(t *testing.T) {
	faults := []string{"API Key 无效", "签名验证失败", "服务器内部错误", "平台暂时不可用", "系统繁忙"}
	for _, msg := range faults {
		if !RemoteAuthPlatformFault(msg) {
			t.Errorf("应识别为平台故障: %q", msg)
		}
	}
	business := []string{"", "该邮箱已注册", "验证码错误或已过期", "密码至少12位", "验证码发送过于频繁"}
	for _, msg := range business {
		if RemoteAuthPlatformFault(msg) {
			t.Errorf("业务错误不应触发回落: %q", msg)
		}
	}
}
