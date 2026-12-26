// 应用接口签名（HMAC-SHA512）与头像地址校验测试。
package app

import (
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"strings"
	"testing"
)

func TestUserAuthSignatureSHA512(t *testing.T) {
	secret, ts, nonce, body := "secret_x", "1700000000", "abc", `{"login":"a@b.com"}`
	want := hmac.New(sha512.New, []byte(secret))
	want.Write([]byte(ts + "." + nonce + "." + body))
	if got := userAuthSignature(secret, ts, nonce, body); got != hex.EncodeToString(want.Sum(nil)) {
		t.Fatalf("POST 签名应为 HMAC-SHA512(ts.nonce.body)，实际 %s", got)
	}
	// 阶段 7 T7.14：GET 不再有无 nonce 分支——空 nonce 也按 ts..body 计入签名串
	// （但调用方会因 NonceValid 失败而拒绝），签名串里必须始终含分隔段。
	emptyWant := hmac.New(sha512.New, []byte(secret))
	emptyWant.Write([]byte(ts + "." + "." + body))
	if got := userAuthSignature(secret, ts, "", body); got != hex.EncodeToString(emptyWant.Sum(nil)) {
		t.Fatalf("空 nonce 签名也应纳入 nonce 段，实际 %s", got)
	}
}

// TestNonceValid 校验 nonce 形态边界：太短/太长/含空白/控制字符一律非法。
func TestNonceValid(t *testing.T) {
	good := []string{"abcdefgh", "0123456789abcdef0123456789abcdef", strings.Repeat("x", NonceMaxLen)}
	for _, n := range good {
		if !NonceValid(n) {
			t.Fatalf("合法 nonce 被判非法：%q", n)
		}
	}
	bad := []string{"", "short", strings.Repeat("x", NonceMaxLen+1), "has space123", "line\nbreak1", "éééééééé"}
	for _, n := range bad {
		if NonceValid(n) {
			t.Fatalf("非法 nonce 被判合法：%q", n)
		}
	}
}

// TestVerifySigTimeAndNonce 时间窗 300s 内通过、超出拒绝；nonce 缺失/非法拒绝。
func TestVerifySigTimeAndNonce(t *testing.T) {
	now := int64(1700000000)
	if msg := verifySigTimeAndNonce("1700000000", "nonce-abc123", now); msg != "" {
		t.Fatalf("窗口内应通过，实际 %q", msg)
	}
	if msg := verifySigTimeAndNonce("1700000000", "nonce-abc123", now+300); msg != "" {
		t.Fatalf("边界 300s 应通过（<=300），实际 %q", msg)
	}
	if msg := verifySigTimeAndNonce("1700000000", "nonce-abc123", now+301); msg == "" {
		t.Fatal("超出 300s 应被拒绝")
	}
	if msg := verifySigTimeAndNonce("1700000000", "nonce-abc123", now-301); msg == "" {
		t.Fatal("未来时间戳超窗也应被拒绝")
	}
	if msg := verifySigTimeAndNonce("abc", "nonce-abc123", now); msg == "" {
		t.Fatal("非数字时间戳应被拒绝")
	}
	if msg := verifySigTimeAndNonce("1700000000", "", now); msg == "" {
		t.Fatal("缺 nonce 应被拒绝")
	}
	if msg := verifySigTimeAndNonce("1700000000", "x", now); msg == "" {
		t.Fatal("过短 nonce 应被拒绝")
	}
}

func TestRemoteAuthSignatureUsesNonceOnlyWhenPresent(t *testing.T) {
	secret, ts, body := "secret_x", "1700000000", "{}"
	want := hmac.New(sha512.New, []byte(secret))
	want.Write([]byte(ts + "." + body))
	if got := remoteAuthSignature(secret, ts, "", body); got != hex.EncodeToString(want.Sum(nil)) {
		t.Fatalf("无 nonce 时签名输入应为 ts.body，实际 %s", got)
	}
}

func TestAvatarExtAndValidURL(t *testing.T) {
	if avatarExt([]byte("\x89PNG\r\n\x1a\nxxxx")) != "png" {
		t.Fatal("PNG 文件头应识别为 png")
	}
	if avatarExt([]byte("RIFF1234WEBP")) != "webp" {
		t.Fatal("WEBP 文件头应识别为 webp")
	}
	if avatarExt([]byte("not-an-image")) != "" {
		t.Fatal("非图片应返回空扩展名")
	}
	if !ValidAvatarURL("https://example.com/a.png") || ValidAvatarURL("javascript:alert(1)") {
		t.Fatal("头像地址只应接受 http/https")
	}
}
