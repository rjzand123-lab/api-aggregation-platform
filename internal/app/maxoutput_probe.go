// 输出上限的补探调度：探不到就重试，最多 3 次，之后不再打扰上游。
// 详细决策记录已移入知识库与提交说明。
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
// 详细决策记录已移入知识库与提交说明。
func (a *App) ScheduleMaxOutputProbe(sourceID int, model string) {
	if sourceID <= 0 || model == "" {
		return
	}
	if !a.AutoProbeEnabled() {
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
		sourceName := ""
		if src := a.LoadSource(sourceID); src != nil {
			sourceName = strOf(src, "name")
		}
		a.RecordProbeLog(ProbeLogEntry{Kind: "max_output", SourceID: sourceID, SourceName: sourceName, Model: model, OK: ok})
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
// 详细决策记录已移入知识库与提交说明。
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
// 详细决策记录已移入知识库与提交说明。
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
