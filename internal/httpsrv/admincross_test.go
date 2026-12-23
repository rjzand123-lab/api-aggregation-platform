// 异常交叉分析的判据测试（2026-12-11）。
//
// 只测「不需要连库」的部分：网段归并表达式的语义、阈值夹取。
//
// 为什么不测那三条 SQL：它们的正确性依赖 MySQL 的 SUBSTRING_INDEX /
// GROUP BY 行为，用 mock 掉数据库等于把被测对象删掉（与 product_test.go
// 的口径一致）。SQL 语义已在开发期用真实库 + 字面量构造验证过：
// 六个地址（2 个同 /24、1 个另一 /24、2 个同 /64、1 个另一 /64）
// 必须归并成 4 段 6 次调用——同段内地址不得各算一段。
package httpsrv

import (
	"strings"
	"testing"
)

// TestCrossSegExprShape 网段表达式必须按 IP 家族分支
//
// 钉住的是「IPv4 取 3 段、IPv6 取 4 组」这个口径。写错的表现是
// 异常名单永远为空（比如把 SUBSTRING_INDEX 的段数写成 4，IPv4 会退化成
// 完整地址，等于每个 IP 都算一个网段——但那样反而名单爆长，也很明显）。
// 真正危险的是写成固定一种分支：IPv6 走 SUBSTRING_INDEX(ip,'.',3)
// 会得到整个 IPv6 地址，同样是「每个地址一段」。
func TestCrossSegExprShape(t *testing.T) {
	expr := crossSegExpr("client_ip")
	// 必须按冒号是否存在分两支
	if !strings.Contains(expr, "INSTR(client_ip, ':') = 0") {
		t.Fatalf("表达式必须按「是否含冒号」区分 IPv4/IPv6：%s", expr)
	}
	// IPv4 取 3 段（等价 /24）
	if !strings.Contains(expr, "SUBSTRING_INDEX(client_ip, '.', 3)") {
		t.Fatalf("IPv4 必须取前 3 段（/24）：%s", expr)
	}
	// IPv6 取 4 组（等价 /64）
	if !strings.Contains(expr, "SUBSTRING_INDEX(client_ip, ':', 4)") {
		t.Fatalf("IPv6 必须取前 4 组（/64）：%s", expr)
	}
}

// TestCrossSegExprColumnName 列名必须可换（线索三用的是 last_login_ip）
func TestCrossSegExprColumnName(t *testing.T) {
	expr := crossSegExpr("last_login_ip")
	if !strings.Contains(expr, "last_login_ip") {
		t.Fatalf("表达式必须使用传入的列名：%s", expr)
	}
	if strings.Contains(expr, "client_ip") {
		t.Fatalf("表达式不得硬编码 client_ip：%s", expr)
	}
}

// TestClampHours 回看小时数的边界
//
// 上限必须存在：这个查询按网段归并窗口内全部日志行，放开上限等于
// 让一个人点一下就对整张表做全表扫描。
func TestClampHours(t *testing.T) {
	cases := []struct{ in, want int }{
		{0, crossWindowHours},   // 没传参数 → 默认
		{-5, crossWindowHours},  // 非法负数 → 默认
		{2, 2},                  // 正常值原样
		{168, 168},              // 上限本身允许
		{100000, 168},           // 超上限 → 夹到 168
	}
	for _, c := range cases {
		if got := clampHours(c.in); got != c.want {
			t.Fatalf("clampHours(%d)=%d，期望 %d", c.in, got, c.want)
		}
	}
}

// TestCrossThresholdsSane 阈值必须是「不会让名单爆长」的量级
//
// 这三个常量是「误报多少」的唯一旋钮。写成 1 会让所有用户上榜，
// 写成 100 则永远为空——两者都等于功能失效，而且都不会报错。
func TestCrossThresholdsSane(t *testing.T) {
	// 网段阈值至少 3：家宽 + 手机流量就是两个网段，这是最常见的正常情况
	if crossMinSegments < 3 {
		t.Fatalf("crossMinSegments=%d 太小：两台设备就会上榜，名单会被正常用户淹没", crossMinSegments)
	}
	if crossMinSegments > 10 {
		t.Fatalf("crossMinSegments=%d 太大：转卖密钥通常也就 3~8 个网段，会永远查不出", crossMinSegments)
	}
	// 批量注册阈值：小区/公司共用出口会自然出现几个，5 是下限
	if crossMinAccounts < 5 {
		t.Fatalf("crossMinAccounts=%d 太小：正常小区共用出口就会上榜", crossMinAccounts)
	}
	// 注册回看窗口必须比调用窗口长：注册是低频动作，2 小时会漏掉分批注册
	if crossRegisterHours <= crossWindowHours {
		t.Fatalf("注册回看窗口(%dh)必须长于调用窗口(%dh)：注册是低频动作",
			crossRegisterHours, crossWindowHours)
	}
}
