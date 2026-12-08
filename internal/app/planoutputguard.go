// 输出防护的「留证」入口（2026-12-07）。
//
// ## 职责
//
// 扣减事务里只做判定与落状态（usergrant/grant_pause.go）；本文件负责
// **让这件事被人看见**：打一行可检索的日志，并为将来的「载荷留档」
// 留一个明确的挂点。
//
// ## 为什么载荷留档现在只留挂点（需求方原话）
//
// 「到时候会给它加上」——他要把那套落盘能力接进来，但接法（存多久、
// 存哪些、按包还是按用户）还没定。现在直接调用落盘会把「写盘策略」这个
// 未定的决定固化在代码里，将来改起来要动扣费链路。
//
// 所以这里只把**该留的证据要素**打全（批次、用户、密钥、模型、输出量、
// 额度、请求日志 id），任何后续方案都能凭这些要素回查或补存。
package app

import (
	"log"

	"aiapigo/internal/app/usergrant"
)

// noteOutputGuard 记录一次「输出越线」事件
//
// 参数 res 是刚完成扣减的结果：只处理**本次刚发生**的暂停/可疑
// （res.PausedBatches / res.SuspiciousBatches），不去查「当前有没有被暂停的包」——
// 后者每次请求都会命中，日志会被刷成噪声，真正的事件反而被埋掉。
func (a *App) noteOutputGuard(c *Client, userID int, res usergrant.ConsumeResult,
	model string, requestLogID int64, tokens Usage) {
	if len(res.PausedBatches) == 0 && len(res.SuspiciousBatches) == 0 {
		return
	}
	keyID := keyIDOf(c)
	for _, id := range res.PausedBatches {
		// 暂停是「用户会被立刻挡住」的事件，必须一眼可搜：前缀固定，
		// 带上全部可回查的要素（没有这些要素，事后只能凭时间猜是哪次调用）。
		log.Printf("[输出防护] 已暂停额度包 batch=%d user=%d key=%d model=%s "+
			"本次输出=%d 输入=%d 缓存命中=%d 请求日志=%d "+
			"原因=输出占本份额度超过 1%%（阈值 0.7%% 标可疑并落盘、1%% 暂停）",
			id, userID, keyID, model, tokens.Completion, tokens.Prompt, tokens.Cached, requestLogID)
	}
	for _, id := range res.SuspiciousBatches {
		if containsInt(res.PausedBatches, id) {
			// 同一批既可疑又暂停：上面那行信息更全，不重复打
			continue
		}
		log.Printf("[输出防护] 标记可疑额度包 batch=%d user=%d key=%d model=%s "+
			"本次输出=%d 请求日志=%d 原因=输出占本份额度超过 0.7%%（仍可继续使用，载荷已落盘）",
			id, userID, keyID, model, tokens.Completion, requestLogID)
	}
	// 载荷留档：需求方 2026-12-08 定稿「0.7% 开始可疑并且自动请求落盘」。
	// 这里按 requestLogID 定位 request_logs 那一行并把它的请求体落盘，
	// 不重新解析请求体（那时请求体早已释放，见本文件头）。
	//
	// 只在「本次刚越线」时调用（上面两个循环的入参就是刚越线的批次），
	// 所以不会每请求都写一次盘：可疑/暂停各只有一次。
	a.dumpGuardPayload(userID, requestLogID)
}

// dumpGuardPayload 把「越线那一次请求」的载荷写到磁盘（2026-12-08 接入）
//
// ## 为什么要从库里回读而不是直接传请求体
//
// noteOutputGuard 在**扣减之后**才被调用，那时请求体早已随请求结束被释放
// （见本文件头）。唯一还留着它的是 request_logs：正常日志路径已经把正文
// 写进 request_body（或已落盘并留了 payload_path）。所以这里按 logID 回读，
// 不重新拼一次——重新拼必然与真实发出去的请求不一致。
//
// ## 为什么复用 PayloadWrite 而不是自己写文件
//
// 落盘目录、权限（0700）、日期分目录、JSON 封装、非法 UTF-8 兜底
// 全在 payload.go 里，那些是**安全边界**（防路径穿越、防权限过宽）。
// 自己写一份等于把这些约束抄第二遍，抄的那份迟早漏一条。
//
// ## 失败只记日志，不影响扣减
//
// 留证是**旁路**：磁盘满了、目录权限错了，都不该让用户这次调用失败。
// 但失败必须留痕——否则「以为存了其实没存」，查证时才发现没有证据。
func (a *App) dumpGuardPayload(userID int, requestLogID int64) {
	if a == nil || a.DB == nil || requestLogID <= 0 {
		return
	}
	body, errBody, existing := a.PayloadDetail(requestLogID)
	// 已经落过盘：不重复写（可疑与暂停可能是同一次调用触发的两条日志）
	if existing != "" {
		log.Printf("[输出防护] 载荷已存在 user=%d 请求日志=%d 路径=%s",
			userID, requestLogID, existing)
		return
	}
	if body == "" && errBody == "" {
		log.Printf("[输出防护] 载荷回读为空 user=%d 请求日志=%d（该行没有留正文）",
			userID, requestLogID)
		return
	}
	res := a.PayloadWrite(&body, &errBody)
	if res.Error != "" || res.Path == "" {
		log.Printf("[输出防护] 载荷落盘失败 user=%d 请求日志=%d 原因=%s",
			userID, requestLogID, res.Error)
		return
	}
	// 回写 payload_path：后台「查看请求」据此直接读文件，与常规日志同一套路径
	if _, _, err := a.DB.Exec(
		"UPDATE request_logs SET payload_path = ? WHERE id = ? AND (payload_path IS NULL OR payload_path = '')",
		res.Path, requestLogID); err != nil {
		log.Printf("[输出防护] 载荷已写但回填路径失败 user=%d 请求日志=%d 路径=%s 原因=%v",
			userID, requestLogID, res.Path, err)
		return
	}
	log.Printf("[输出防护] 载荷已落盘 user=%d 请求日志=%d 路径=%s",
		userID, requestLogID, res.Path)
}

// containsInt 判断切片是否包含某值（本文件内小工具，避免引入额外依赖）
func containsInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
