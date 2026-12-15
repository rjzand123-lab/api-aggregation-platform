// 本地用户系统纯函数测试（不依赖数据库）。
package app

import "testing"

func TestRandomDigitsLength(t *testing.T) {
	for _, n := range []int{4, 6, 8} {
		got, err := RandomDigits(n)
		if err != nil {
			t.Fatalf("RandomDigits(%d) 出错: %v", n, err)
		}
		if len(got) != n {
			t.Fatalf("RandomDigits(%d) 长度=%d，期望 %d", n, len(got), n)
		}
		for _, ch := range got {
			if ch < '0' || ch > '9' {
				t.Fatalf("RandomDigits(%d)=%q 含非数字字符", n, got)
			}
		}
	}
}

func TestParseSignatureHeader(t *testing.T) {
	ts, nonce, v1, ok := parseSignatureHeader("t=123,nonce=abc,v1=deadbeef")
	if !ok || ts != "123" || nonce != "abc" || v1 != "deadbeef" {
		t.Fatalf("解析结果不对: ts=%q nonce=%q v1=%q ok=%v", ts, nonce, v1, ok)
	}
	if _, _, _, ok := parseSignatureHeader("t=123"); ok {
		t.Fatal("缺少 v1 应判为格式错误")
	}
}

func TestGenAppAPIKey(t *testing.T) {
	prefix, secret, full, err := GenAppAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	if prefix[:3] != "pk_" || secret[:7] != "secret_" {
		t.Fatalf("格式不对: prefix=%q secret=%q", prefix, secret)
	}
	if full != prefix+"."+secret {
		t.Fatalf("完整密钥拼接不对: %q", full)
	}
}

func TestHashTokenStable(t *testing.T) {
	if HashToken("abc") != HashToken("abc") {
		t.Fatal("同一 token 哈希应稳定")
	}
	if HashToken("abc") == HashToken("abd") {
		t.Fatal("不同 token 哈希不应相同")
	}
}
