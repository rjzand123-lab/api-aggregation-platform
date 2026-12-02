// 每分钟限速的「生效上限」决策（纯函数，便于单测）。
//
// 从 rpm.go 拆出（rpm.go 已 172 行，再加决策逻辑会破 200 行目标线）。
//
// ## 为什么按「维度」而不是按「等级」取上限
//
// 2026-12-02 修正前的缺陷：IP 维度与账号维度共用同一个等级阈值。
//
//	初级用户 A（limit=10）与 B（limit=10）同一出口 IP
//	→ A 打 5 次、B 打 5 次 → IP 桶到 10 → 两人一起被拒
//
// 也就是「同一网吧/同一公司出口的两个初级用户，合计只能跑一个人的量」。
// 反过来，高级用户（limit=40）与初级用户同 IP 时，IP 桶被抬到 40，
// 初级用户靠 IP 白嫖到 4 倍额度 —— 限速形同虚设。
//
// 所以两个维度必须各自独立：
//
//	账号维度（rpm:key:<keyID>）→ 用该密钥所属用户的等级阈值
//	IP   维度（rpm:ip:<ip>）   → 用**IP 独立阈值**（不分等级）
//
// ## IP 维度为什么不分等级
//
// IP 是「出口」不是「身份」：一个 IP 后面可能是 1 个人也可能是 50 个人，
// 拿等级去套它没有意义。它要回答的问题只有一个——「这个出口整体打了多少」，
// 所以阈值取全站一个常量，默认远高于单账号阈值（见 rpmIPDefault）。
package app

// SettingRPMIPPrefix 每分钟限速的 IP 维度阈值 settings 键
//
// 与 SettingRPMLevelPrefix（rpm_level_0..3）并列，管理员可在后台单独调。
const SettingRPMIPPrefix = "rpm_ip_limit"

// rpmIPDefault IP 维度默认每分钟上限
//
// 取 120 的依据：
//   - 必须**明显高于**最高等级的单账号阈值，否则一个正常的高级用户
//     自己就能把 IP 桶打满，导致同出口的第二个人无法使用（误伤）；
//   - 又要能挡住「一个 IP 开几十把密钥刷量」——120/分已经远超正常人类
//     聊天频率，脚本刷量会立刻撞墙。
//
// 高级等级默认值是 40，最高等级默认不限（-1）；若 IP 维度也取 -1，
// 等于 IP 维度彻底失效，免费层可被单 IP 无限刷。所以 IP 维度**不跟随**
// 最高等级的「不限」，它有自己的常量。
const rpmIPDefault = 120

// RPMIPLimit IP 维度的每分钟上限（-1 = 不限）
//
// 后台可改（settings.rpm_ip_limit）。配置非法（0 或 < -1）时回落默认值
// 而不是放行：IP 维度是免费层防刷的最后一道闸，配错宁可按默认值限。
func (a *App) RPMIPLimit() int {
	if a.DB == nil || a.l1 == nil {
		return rpmIPDefault
	}
	v := a.SettingInt(SettingRPMIPPrefix, rpmIPDefault)
	if v == 0 || v < -1 {
		return rpmIPDefault
	}
	return v
}

// rpmDimension 一个限速维度的判定结果（仅用于测试与文案，不参与计数）
type rpmDimension struct {
	// Key 计数键（不含分钟号，分钟号由调用方拼接）
	Key string
	// Limit 该维度的每分钟上限（-1 = 不限）
	Limit int
}

// rpmDimensions 组装本次请求要检查的维度列表
//
// 返回值顺序即检查顺序：账号维度在前（它更严格、更贴近用户身份），
// IP 维度在后。空 Key 的维度**不出现**在结果里（例如取不到真实 IP 时
// 没有 IP 维度），调用方不必再判空。
//
// 超级密钥（c.User == nil）的等级按 0 处理：它没有绑定用户，
// 拿不到等级就按最严格处理，宁可限得严也不让无主密钥白嫖。
func (a *App) rpmDimensions(c *Client, clientIP string) []rpmDimension {
	if c == nil {
		return nil
	}
	out := make([]rpmDimension, 0, 2)
	out = append(out, rpmDimension{
		Key:   "rpm:key:" + itoa(c.KeyID),
		Limit: a.RPMLimitFor(c),
	})
	if clientIP != "" {
		out = append(out, rpmDimension{
			Key:   "rpm:ip:" + clientIP,
			Limit: a.RPMIPLimit(),
		})
	}
	return out
}
