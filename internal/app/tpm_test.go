// 阶段 7 T7.8 TPM 单测。
//
// 纯函数部分（键格式、阈值）不依赖 Redis；Redis 行为部分用可注入的
// 最小假实现（redis 池是具体类型 *redisclient.Pool，无法接口化，
// 所以把「可测的判定」放在不碰 Redis 的纯逻辑里，见 TestTPMKeyFormat /

// TestTPMLimitOf 与 TestTPMExceededWithoutRedis）。

package app

import "testing"

// TestTPMKeyFormat 键语义：tpm:key:<id>:<minute>（与 rpm 同构）
func TestTPMKeyFormat(t *testing.T) {
	if got := tpmBucketKey(123, "202601011230"); got != "tpm:key:123:202601011230" {
		t.Fatalf("TPM 键应为 tpm:key:123:202601011230，实际 %q", got)
	}
	// 与 RPM 键前缀不同，互不覆盖
	if got := tpmBucketKey(123, "202601011230"); got == "rpm:key:123:202601011230" {
		t.Fatalf("TPM 键不能与 RPM 键相同")
	}
}

// TestTPMLimitOf 上限来源：client_keys.tpm_limit，0/缺省 = 不限
func TestTPMLimitOf(t *testing.T) {
	cases := []struct {
		name string
		c    *Client
		want int
	}{
		{"nil", nil, 0},
		{"nil key", &Client{KeyID: 1}, 0},
		{"no column", &Client{Key: map[string]any{}}, 0},
		{"zero", &Client{Key: map[string]any{"tpm_limit": float64(0)}}, 0},
		{"positive", &Client{Key: map[string]any{"tpm_limit": float64(5000)}}, 5000},
		{"negative", &Client{Key: map[string]any{"tpm_limit": float64(-1)}}, 0},
		{"int64", &Client{Key: map[string]any{"tpm_limit": int64(100)}}, 100},
		{"string", &Client{Key: map[string]any{"tpm_limit": "200"}}, 200},
	}
	for _, tc := range cases {
		if got := tpmLimitOf(tc.c); got != tc.want {
			t.Errorf("%s: tpmLimitOf()=%d, want %d", tc.name, got, tc.want)
		}
	}
}

// TestTPMExceededWithoutRedis 无 Redis 时一律放行（与 RPM 同一「不误锁全站」策略）
func TestTPMExceededWithoutRedis(t *testing.T) {
	a := &App{}
	c := &Client{KeyID: 1, Key: map[string]any{"tpm_limit": float64(1)}}
	if ex, wait := a.TPMExceeded(c); ex || wait != 0 {
		t.Fatalf("无 Redis 不应判超限: exceeded=%v wait=%d", ex, wait)
	}
	// 空 Client 也不 panic
	if ex, _ := a.TPMExceeded(nil); ex {
		t.Fatalf("nil Client 不应判超限")
	}
	if ex, _ := a.TPMExceeded(&Client{KeyID: 0}); ex {
		t.Fatalf("KeyID=0 不应判超限")
	}
}

// TestTPMExceededNoLimit 上限 0 = 不限：即使有 Redis 也放行
func TestTPMExceededNoLimit(t *testing.T) {
	a := &App{}
	c := &Client{KeyID: 2, Key: map[string]any{"tpm_limit": float64(0)}}
	if ex, _ := a.TPMExceeded(c); ex {
		t.Fatalf("tpm_limit=0 不应判超限")
	}
	// Client.Key 为 nil 同理
	c2 := &Client{KeyID: 3}
	if ex, _ := a.TPMExceeded(c2); ex {
		t.Fatalf("Key 为 nil 时不应判超限")
	}
}

// TestTPMAddNoopWithoutRedis TPMAdd 在无 Redis / 非法入参时安全返回（不 panic）
func TestTPMAddNoopWithoutRedis(t *testing.T) {
	a := &App{}
	a.TPMAdd(1, a.Now(), 100) // 无 Redis
	a.TPMAdd(0, a.Now(), 100) // keyID 0
	a.TPMAdd(1, a.Now(), 0)   // tokens 0
	a.TPMAdd(-1, a.Now(), -5)
}

// TestTPMAndRPMIndependent 两个键前缀互不覆盖：写 TPM 桶不影响 RPM 桶
func TestTPMAndRPMIndependent(t *testing.T) {
	tpm := tpmBucketKey(7, "202601011200")
	rpm := "rpm:key:7:202601011200"
	if tpm == rpm {
		t.Fatalf("TPM 与 RPM 分钟桶键相同（会互相覆盖）")
	}
	if len(tpm) == 0 || len(rpm) == 0 {
		t.Fatalf("键不能为空")
	}
}
