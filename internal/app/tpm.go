// 阶段 7 T7.8：API Key 每分钟 token 上限（TPM）。
//
// 与 rpm.go 同构：Redis 分钟桶 + 原子自增，键 tpm:key:<id>:<minute>
// （minute 格式 200601021504，与 rpm 一致），TTL 120 秒（比一分钟窗口多留
// 一分钟，避免边界上刚好过期导致计数提前归零）。与 RPM 独立：两条限流

// 互不替代，任一超限即拒（§4.2 第 7 步）。
//
// 为什么是「先校验、后回写」而不是在请求前预估 token：请求进来时并不知道
// 它会产生多少 token（要等上游返回 usage）。因此 TPM 的语义是「本分钟已
// 累计用量」：请求前读当前分钟桶、已达 tpm_limit 就拒绝（429）；请求后

// 用量回写时把本次 token 累加进当前分钟桶。单次超大请求也能被下一分钟的
// 请求拦住，不需要预估——预估值永远和实际值对不上。
//
// 与 RPM 不互相绕过：超 RPM 的请求已被 v1QuotaGate 拦在上游调用之前，
// 不会产生用量、自然不会累加 TPM；TPM 满了只拒 TPM 维度，RPM 仍按自己的

// 桶走。两者只看自己的桶，没有共享状态，也就无从绕过。

package app

import "time"

// CodeTPMLimit TPM 上限 429 的对外 error.type（§4.2 第 7 步）
const CodeTPMLimit = "tpm_limit_exceeded"

// tpmTTLSeconds TPM 分钟桶的过期时间（秒），与 rpm 的 120 秒口径一致
const tpmTTLSeconds = 120

// tpmIncbyScript INCRBY 并在键首次出现时设置 TTL（与 rpm 的 incrWithTTLScript 同构）
//
// 为什么不用 IncrWithTTL：它只能 +1，而 TPM 一次要加几千 token。
// 为什么 TTL 只设在首次：同一个分钟桶被多次累加时，TTL 不该被反复重置，
// 否则桶会一直续命到请求停止之后很久（浪费内存且掩盖真实窗口）。
const tpmIncbyScript = `
local c = redis.call('INCRBY', KEYS[1], ARGV[1])
if redis.call('TTL', KEYS[1]) < 0 then
  redis.call('EXPIRE', KEYS[1], ARGV[2])
end
return c
`

// tpmBucketKey 该 Key 的 TPM 计数键
//
// 读侧的「当前分钟桶」与写侧的累计键是同一个：tpm:key:<id>:<minute>。
// 用量回写取**请求开始时刻**的分钟号（由 TPMAdd 的调用方传入 startedAt），
// 这样跑了 50 秒的流式请求仍计入它开始的那一分钟。
func tpmBucketKey(keyID int, minute string) string {
	return "tpm:key:" + Itoa(keyID) + ":" + minute
}

// tpmLimitOf 该 Client 的 TPM 上限（client_keys.tpm_limit；0 = 不限）
//
// 与 RPM 不同：TPM 本阶段没有兜底默认值。理由：TPM 要拿实际 token 累加，
// 历史 Key 没有这个字段，凭空给默认值会让存量用户突然被拒。
func tpmLimitOf(c *Client) int {
	if c == nil || c.Key == nil {
		return 0
	}
	if n := intOf(c.Key, "tpm_limit"); n > 0 {
		return n
	}
	return 0
}

// TPMExceeded 检查该 Key 当前分钟是否已超出 TPM 上限。
//
// 返回 (是否超限, 需要等待的秒数)。超限时秒数 > 0（距下一分钟），
// 供上层写 Retry-After 与文案；未超限返回 (false, 0)。
// 无上限（tpm_limit <= 0）或 Redis 不可用时一律放行——与 RPM 同一策略：

// 不因为缓存故障把全站锁死（宁可少限，不可误锁）。

func (a *App) TPMExceeded(c *Client) (exceeded bool, waitSeconds int) {
	if c == nil || c.KeyID <= 0 {
		return false, 0
	}
	limit := tpmLimitOf(c)
	if limit <= 0 {
		return false, 0 // 0 = 不限
	}
	if a.Redis == nil {
		return false, 0 // 无 Redis：放行
	}
	now := a.Now()
	if a.tpmUsed(c.KeyID, now.Format("200601021504")) < limit {
		return false, 0
	}
	return true, secondsToNextMinute(now)
}

// tpmUsed 读某分钟桶的累计 token；缓存故障或还没用量时按 0
func (a *App) tpmUsed(keyID int, minute string) int {
	v, err := a.Redis.Get(tpmBucketKey(keyID, minute))
	if err != nil || v == "" {
		return 0
	}
	return atoiSafe(v)
}

// TPMAdd 把一次请求的 token 用量累加到该 Key 的分钟桶（用量回写时调用）。
//
// 必须传**请求开始时刻**（而不是结束时刻）：一个跑了 50 秒的流式请求，
// 用量属于它开始的那一分钟——按结束时刻记会让「上一分钟的用量」
// 被记进下一分钟的桶，跨分钟边界时 TPM 判定就失真了。

// tokens <= 0（失败请求、0 token 响应）直接返回。
//
// 不检查 tpm_limit：桶记录的是**真实用量**（不是限流开关的附属品），
// 管理员随时把 tpm_limit 打开时，之前的用量本来就该算数。

func (a *App) TPMAdd(keyID int, startedAt time.Time, tokens int) {
	if keyID <= 0 || tokens <= 0 || a.Redis == nil {
		return
	}
	if startedAt.IsZero() {
		startedAt = a.Now()
	}
	key := tpmBucketKey(keyID, startedAt.Format("200601021504"))
	_, _ = a.Redis.Do("EVAL", tpmIncbyScript, 1, a.Redis.Key(key), tokens, tpmTTLSeconds)
}

// TPMTotal 该 Key 某分钟的累计 token（管理端/测试用，只读）
func (a *App) TPMTotal(keyID int, minute string) int {
	if keyID <= 0 || a.Redis == nil {
		return 0
	}
	return a.tpmUsed(keyID, minute)
}

// TPMLimitOf 该 Client 的 TPM 上限（client_keys.tpm_limit；0 = 不限）
//
// 导出给 httpsrv 的 v1TPMGate 写拒绝文案用（与 tpmLimitOf 同一取值，
// 后者是内部判定用）。
func (a *App) TPMLimitOf(c *Client) int { return tpmLimitOf(c) }
