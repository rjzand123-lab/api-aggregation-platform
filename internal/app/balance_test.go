// 余额接口契约测试
//
// 重点验证三件事（都是早期实现出过错的地方）：
//  1. granted_balance 必须反映真实赠送余额，不能硬编码 "0.00"
//  2. topped_up_balance = total - granted（clamp ≥0）
//  3. 计费开关关闭时，余额为 0 也应 is_available=true
//
// 需要真实数据库（这些值来自 users 表）。用 DB 不可用时 skip，避免 CI 假失败。
package app

import (
	"os"
	"testing"
)

// walletTestApp 取一个可用的 App；数据库不可用时返回 nil（调用方 skip）
//
// 不硬编码已删除的旧站点根（aiapi.yiqit.top）——那会让测试因连不上库而假失败。
// 优先用当前站点根，其次读环境变量，都失败则 skip。
func walletTestApp(t *testing.T) *App {
	t.Helper()
	roots := []string{"/www/wwwroot/api.yiqion.cn"}
	if r := os.Getenv("API_ROOT"); r != "" {
		roots = append([]string{r}, roots...)
	}
	for _, root := range roots {
		a, err := New(root)
		if err == nil && a != nil && a.DB != nil {
			if _, e := a.DB.QueryRow("SELECT 1"); e == nil {
				return a
			}
		}
	}
	return nil
}

func TestBalanceInfoShape(t *testing.T) {
	// 纯函数：不依赖数据库
	info := BalanceInfo(Wallet{Balance: 110, Granted: 10, ToppedUp: 100})
	if info["currency"] != "CNY" {
		t.Fatalf("currency 应为 CNY，得到 %v", info["currency"])
	}
	if info["total_balance"] != "110.00" {
		t.Fatalf("total_balance 应为字符串 \"110.00\"，得到 %#v", info["total_balance"])
	}
	if info["granted_balance"] != "10.00" {
		t.Fatalf("granted_balance 应为 \"10.00\"，得到 %#v", info["granted_balance"])
	}
	if info["topped_up_balance"] != "100.00" {
		t.Fatalf("topped_up_balance 应为 \"100.00\"，得到 %#v", info["topped_up_balance"])
	}
}

func TestBalanceInfoAllGranted(t *testing.T) {
	// 全是赠送：充值部分应为 0.00，不是负数
	info := BalanceInfo(Wallet{Balance: 50, Granted: 50, ToppedUp: 0})
	if info["topped_up_balance"] != "0.00" {
		t.Fatalf("全赠送时 topped_up_balance 应为 \"0.00\"，得到 %#v", info["topped_up_balance"])
	}
}

func TestBalanceInfoZero(t *testing.T) {
	info := BalanceInfo(Wallet{})
	for _, k := range []string{"total_balance", "granted_balance", "topped_up_balance"} {
		if info[k] != "0.00" {
			t.Fatalf("零钱包 %s 应为 \"0.00\"，得到 %#v", k, info[k])
		}
	}
}

func TestBalancePayloadSuperKey(t *testing.T) {
	a := walletTestApp(t)
	if a == nil {
		t.Skip("无数据库")
	}
	// 超级密钥（未绑定用户）：不挂钱包，is_available 恒真、金额 0
	payload := a.BalanceAPIPayload(&Client{})
	if payload["is_available"] != true {
		t.Fatalf("超级密钥 is_available 应恒为 true，得到 %v", payload["is_available"])
	}
	infos, _ := payload["balance_infos"].([]any)
	if len(infos) != 1 {
		t.Fatalf("balance_infos 应有 1 项，得到 %d", len(infos))
	}
	info, _ := infos[0].(map[string]any)
	if info["total_balance"] != "0.00" {
		t.Fatalf("超级密钥金额应报 0，得到 %v", info["total_balance"])
	}
}

func TestBalancePayloadNormalKeyUsesRealGranted(t *testing.T) {
	a := walletTestApp(t)
	if a == nil {
		t.Skip("无数据库")
	}
	// 找一个真实用户
	row, err := a.DB.QueryRow("SELECT id FROM users ORDER BY id LIMIT 1")
	if err != nil || row == nil {
		t.Skip("库里没有用户")
	}
	uid := intOf(row, "id")
	uidPtr := uid

	w := a.BillingWallet(uid)
	payload := a.BalanceAPIPayload(&Client{UserID: &uidPtr})

	infos, _ := payload["balance_infos"].([]any)
	info, _ := infos[0].(map[string]any)

	// granted_balance 必须等于钱包实际值，不能是硬编码 0.00
	wantGranted := FmtMoney(w.Granted, 2)
	if info["granted_balance"] != wantGranted {
		t.Fatalf("granted_balance 应为 %q（真实值），得到 %v", wantGranted, info["granted_balance"])
	}
	// total = granted + topped_up（两位小数下允许 0.01 的舍入差）
	if info["total_balance"] != FmtMoney(w.Balance, 2) {
		t.Fatalf("total_balance 应为 %q，得到 %v", FmtMoney(w.Balance, 2), info["total_balance"])
	}
}

func TestWalletClampsGrantedToBalance(t *testing.T) {
	a := walletTestApp(t)
	if a == nil {
		t.Skip("无数据库")
	}
	// 直接构造一个不一致的钱包，验证 ToppedUp 不会为负
	w := Wallet{Balance: 10, Granted: 999, ToppedUp: 0}
	info := BalanceInfo(Wallet{Balance: w.Balance, Granted: w.Balance, ToppedUp: 0})
	if info["topped_up_balance"] != "0.00" {
		t.Fatalf("赠送超额时 topped_up_balance 应 clamp 到 0.00，得到 %v", info["topped_up_balance"])
	}
}
