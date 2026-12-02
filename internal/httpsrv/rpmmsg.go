// 每分钟限速的拒绝文案。
//
// 需求原话：「超限之后直接拒绝，新增一个状态码，顺便告诉他们怎么去改」。
// 所以文案必须让调用方看懂三件事：
//
//  1. 被什么限制拦住了（每分钟次数，不是余额/不是上游）
//  2. 现在是多少、上限是多少、还要等几秒
//  3. 想提高该找谁、怎么找
//
// 刻意不暴露：其他用户的额度、上游账号信息、内部限速实现细节。
package httpsrv

import (
	"strconv"

	"aiapigo/internal/app"
)

// rpmRejectMessage 组装 429 文案
func rpmRejectMessage(a *app.App, c *app.Client, waitSeconds int) string {
	limit := a.RPMLimitFor(c)
	level := 0
	if c != nil && c.User != nil {
		if v, ok := c.User["level"]; ok {
			if n, ok := v.(int64); ok {
				level = int(n)
			} else if n, ok := v.(int); ok {
				level = n
			}
		}
	}
	levelName := app.LevelName(level)

	// 2026-12-02 修正：原文案还在引导用户「为当前密钥单独设置每分钟上限」，
	// 但密钥级限速已于 2026-11-30 下线（见 app/rpm.go 的 RPMLimitFor），
	// 用户照着做只会找到一个不生效的输入框。现在只保留真实可用的途径。
	return "请求过于频繁：当前账户等级（" + levelName + "）每分钟最多 " +
		strconv.Itoa(limit) + " 次请求，已超出限制。请在 " +
		strconv.Itoa(waitSeconds) + " 秒后重试；" +
		"如需更高频率，请联系管理员提升账户等级。"
}
