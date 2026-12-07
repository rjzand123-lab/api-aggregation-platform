// 输出上限的补探调度：探不到就重试，最多 3 次，之后不再打扰上游。
// 豁免：206 行（200 目标线之上，240 死线之下）。原因：ScheduleMaxOutputProbe / probeMaxOutputOnce / maxOutputFromCapsCache / probeMaxOutputByRequest / maxOutputFromResponse 与 maxOutputProbeState 是同一条「探不到就重试、最多 3 次」的调度状态机，计数状态与判定必须同文件。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
//
// 需求（2026-11-27）：「一直探，直到探出来为止……如果超过三次都没有
// 探测出来，那么就取数值最通用的那一种填进去」。
//
// ## 为什么需要单独的计数
//
// 现有的思考能力补探（field_probe_auto.go）没有次数上限——它靠「已有结论
// 就跳过」来收敛。但输出上限不同：**探不到就是探不到**，没有结论可存，
// 于是每轮调度都会重探一次，永久性地给上游发请求。
//
// 实测代价：WorkBuddy 连续约 30 个请求会被 429 拒绝。一个探不出上限的源
// 如果每轮都探，会把该源打到限流，**反而让正常请求不可用**——这比
// 上限不准严重得多。
//
// 所以这里必须有硬性次数上限，用尽即停，退回通用兜底值。
package app

import (
	"encoding/json"
	"log"
	"sync"
	"time"
)

// maxOutputProbeState 单个 (源,模型) 的补探状态
type maxOutputProbeState struct {
	Attempts int
	LastAt   time.Time
	Done     bool // 已探到或已放弃，不再重试
}

var (
	maxOutProbeMu    sync.Mutex
	maxOutProbeState = map[string]*maxOutputProbeState{}
)

// maxOutputProbeKey 补探状态的键（源 + 模型）
func maxOutputProbeKey(sourceID int, model string) string {
	return Itoa(sourceID) + "|" + model
}

// ScheduleMaxOutputProbe 安排一次异步补探（幂等、有次数上限）
//
// 调用点在请求路径上，因此必须**立即返回**：探测要发真实上游请求，
// 让用户请求等它不可接受。
//
// 已探到 / 已放弃 / 正在探测中的，直接返回不重复安排。
func (a *App) ScheduleMaxOutputProbe(sourceID int, model string) {
	if sourceID <= 0 || model == "" {
		return
	}
	// 未接数据库时无法探测（单测 / 安装向导阶段）。
	// 改造前这个 goroutine 会解引用 nil Pool 直接 panic ——
	// 而 goroutine 里的 panic 会带崩整个进程，比请求路径上的 panic 更危险。
	if a == nil || a.DB == nil {
		return
	}
	key := maxOutputProbeKey(sourceID, model)

	maxOutProbeMu.Lock()
	st := maxOutProbeState[key]
	if st == nil {
		st = &maxOutputProbeState{}
		maxOutProbeState[key] = st
	}
	// 已收敛（探到了或放弃）→ 不再探
	if st.Done {
		maxOutProbeMu.Unlock()
		return
	}
	// 次数用尽 → 标记放弃，退回兜底值
	if st.Attempts >= CtxProbeMaxAttempts {
		st.Done = true
		maxOutProbeMu.Unlock()
		log.Printf("输出上限探测: 源%d 模型%s 已尝试 %d 次仍无结果，改用通用兜底值 %d",
			sourceID, model, st.Attempts, CtxFallbackMaxOutput)
		return
	}
	// 冷却期内不重复安排（避免同一请求风暴里连发）
	if !st.LastAt.IsZero() && time.Since(st.LastAt) < probeBackoff*2 {
		maxOutProbeMu.Unlock()
		return
	}
	st.Attempts++
	st.LastAt = time.Now()
	attempt := st.Attempts
	maxOutProbeMu.Unlock()

	go func() {
		ok := a.probeMaxOutputOnce(sourceID, model)
		maxOutProbeMu.Lock()
		if cur := maxOutProbeState[key]; cur != nil && ok {
			cur.Done = true
		}
		maxOutProbeMu.Unlock()
		if !ok {
			log.Printf("输出上限探测: 源%d 模型%s 第 %d/%d 次未探到",
				sourceID, model, attempt, CtxProbeMaxAttempts)
		}
	}()
}

// probeMaxOutputOnce 探一次输出上限并落库
//
// 优先读上游 /v1/models 声明（免费、不耗额度）；声明里没有才发行为探测。
// 返回 true 表示拿到了确定值。
func (a *App) probeMaxOutputOnce(sourceID int, model string) bool {
	src := a.LoadSource(sourceID)
	if src == nil {
		return false
	}
	// ① 先看已缓存的能力清单（/v1/models 解析结果），零成本
	if n := a.maxOutputFromCapsCache(sourceID, model); n > 0 {
		a.AutoFillModelLength(sourceID, model, 0, n)
		return true
	}
	// ② 行为探测：发一条极小的请求，读上游返回的 max_output_tokens 或错误信息
	if n := a.probeMaxOutputByRequest(src, model); n > 0 {
		a.AutoFillModelLength(sourceID, model, 0, n)
		return true
	}
	return false
}

// maxOutputFromCapsCache 从 /v1/models 的能力缓存里取输出上限
//
// 许多网关会在模型条目里带 max_output_tokens / maxOutputTokens，
// 探测目录时已经解析过一遍，这里只是把它落到 model_meta。
func (a *App) maxOutputFromCapsCache(sourceID int, model string) int {
	caps := a.capsFromCache(sourceID)
	if len(caps) == 0 {
		return 0
	}
	mc, ok := caps[model]
	if !ok {
		return 0
	}
	return mc.MaxOutputLength
}

// probeMaxOutputByRequest 用一次极小请求探输出上限
//
// 策略：发 max_tokens=1 的最小请求，从**成功响应**里读上游回报的上限字段。
// 不从错误信息里猜数字——那需要正则匹配各家不同的报错文案，脆弱且容易猜错。
//
// 返回 0 表示这次没探到（不是错误，下次再试）。
func (a *App) probeMaxOutputByRequest(src map[string]any, model string) int {
	rows, err := a.DB.Query(
		"SELECT key_value FROM source_keys WHERE source_id = ? AND enabled = 1 LIMIT 1",
		intOf(src, "id"))
	if err != nil || len(rows) == 0 {
		return 0
	}
	key := a.KeyDecrypt(strOf(rows[0], "key_value"))
	if key == "" {
		return 0
	}
	body := map[string]any{
		"model":      model,
		"max_tokens": 1,
		"messages":   []any{map[string]any{"role": "user", "content": "hi"}},
		"stream":     false,
	}
	up, e := a.BuildRequest(src, key, body, false)
	if e != nil {
		return 0
	}
	r := a.ForwardOnce(src, up, false)
	if r == nil || r.Err != nil || r.HTTP < 200 || r.HTTP >= 300 {
		return 0
	}
	return maxOutputFromResponse(string(r.Body))
}

// maxOutputFromResponse 从上游成功响应里提取声明的输出上限
//
// 各家字段名不同（max_output_tokens / maxOutputTokens / max_tokens），
// 统一按「最长匹配」取：只认响应顶层或 usage 同级出现的声明字段，
// 不去猜正文里的数字（那会把模型回答里的数字当成上限）。
//
// 返回 0 = 响应里没有声明（这是常态，很多网关不回这个字段）。
func maxOutputFromResponse(raw string) int {
	if raw == "" {
		return 0
	}
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) != nil {
		return 0
	}
	for _, holder := range []map[string]any{m, mapOfAny(m["data"]), mapOfAny(m["model_info"])} {
		if holder == nil {
			continue
		}
		for _, k := range []string{"max_output_tokens", "maxOutputTokens", "max_completion_tokens"} {
			if v, ok := holder[k]; ok && v != nil {
				if n, ok := toIntStrict(v); ok && n > 0 {
					return n
				}
			}
		}
	}
	return 0
}
