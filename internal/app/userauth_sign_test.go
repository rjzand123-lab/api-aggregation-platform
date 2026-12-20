// 应用接口签名（HMAC-SHA512）与头像地址校验测试。
package app

import (
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"testing"
)

func TestUserAuthSignatureSHA512(t *testing.T) {
	secret, ts, nonce, body := "secret_x", "1700000000", "abc", `{"login":"a@b.com"}`
	want := hmac.New(sha512.New, []byte(secret))
	want.Write([]byte(ts + "." + nonce + "." + body))
	if got := userAuthSignature(secret, ts, nonce, body); got != hex.EncodeToString(want.Sum(nil)) {
		t.Fatalf("POST 签名应为 HMAC-SHA512(ts.nonce.body)，实际 %s", got)
	}
	getWant := hmac.New(sha512.New, []byte(secret))
	getWant.Write([]byte(ts + "." + body))
	if got := userAuthSignature(secret, ts, "", body); got != hex.EncodeToString(getWant.Sum(nil)) {
		t.Fatalf("无 nonce 签名应为 HMAC-SHA512(ts.body)，实际 %s", got)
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
