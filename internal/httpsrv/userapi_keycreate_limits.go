// 用户端建密钥的取值上限与归一（2026-12-09 用户端校验审查 #6）。
//
// 从 userapi_part5.go 拆出：那支已经接近 200 行目标线，而这几条限制是
// 「一个用户能造出多大的破坏面」的判据，单独一处更好审、也好改。
package httpsrv

// maxKeyNameLen 密钥名称长度上限（按字符）
//
// client_keys.name 是 varchar(100)：按字节算 60 个中文字符正好 180 字节，
// 仍在列宽之内（utf8mb4 下 100 字符 = 400 字节，但 60 是产品口径，
// 列表里一列放得下的长度）。收窄到 60 是为了「界面上不会挤成一团」，
// 不是为了卡列宽——列宽只是最后一道防线。
const maxKeyNameLen = 60

// maxKeysPerUser 单用户密钥条数上限
//
// 每把密钥带自己的 rpm / 日限额维度（见 chat_preflight.go），
// 建密钥本身不花钱，不限条数等于把限流拆成任意多份。
// 50 是「正常用户远用不到、脚本刷也刷不出量」的折中。
const maxKeysPerUser = 50

// keyDailyLimitMax 单密钥每日请求上限的天花板
//
// daily_limit 的语义见 chat_preflight.go:26——**0 = 不限**，>0 才拦。
// 所以这里不能把 0 改成别的值，只能挡住「离谱的大数」与负数：
// 负数在 SQL 比较里恒小于任何已用数，会让该密钥**立刻**被判超限，
// 表现为「建完就用不了」且没有任何报错。
const keyDailyLimitMax = 1000000

// clampKeyDailyLimit 把每日请求上限夹到 [0, keyDailyLimitMax]
//
// 0 保持 0（不限），负数归 0 而不是 1：负数几乎只可能是前端传错或
// 有人手工构造请求，归 0 的语义是「不限」——出错方向是放宽而不是
// 让用户建出一把永远用不了的密钥。
func clampKeyDailyLimit(v int) int {
	if v < 0 {
		return 0
	}
	if v > keyDailyLimitMax {
		return keyDailyLimitMax
	}
	return v
}
