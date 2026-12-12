// 思考档位的「记忆库」：实测学到的结论落库，永久生效。
package app

import (
	"encoding/json"
	"strings"
	"time"
)

// persistEffortJSON 把探测/学习到的结论写入该源该模型的 effort_json。
// 结论永久生效（学一次就永久记住），记错了由下一次被拒时覆盖。
// 保留原有 by_function（IDE 快照导入的分槽位声明），只覆盖 options 与学习标记。
func (a *App) persistEffortJSON(sourceID int, model string, cap ThinkCapability) {
	if a.DB == nil || sourceID <= 0 || strings.TrimSpace(model) == "" {
		return
	}
	// 「完全不支持思考」也是一种实测结论，必须一起记住：
	// 否则 Redis 24h 一过就又变回「未知」，然后重新探一轮。
	if len(cap.Efforts) == 0 && cap.Form != FormNone {
		return
	}
	shape := effortJSONShape{}
	if mm := a.ModelMetaAll()[sourceID][model]; mm != nil && strings.TrimSpace(mm.EffortJSON) != "" {
		_ = json.Unmarshal([]byte(mm.EffortJSON), &shape)
	}
	shape.Options = make([]any, 0, len(cap.Efforts))
	for _, e := range cap.Efforts {
		shape.Options = append(shape.Options, string(e))
	}
	shape.LearnedAt = time.Now().Unix()
	shape.Unsupported = cap.Form == FormNone && len(cap.Efforts) == 0
	// 只在**实测过**能否关闭时写这个字段：没测过就留空，
	// 否则「没测过」会被误读成「测出来关不掉」，又回到「关了还在思考」。
	if cap.CanDisableKnown {
		v := cap.CanDisable
		shape.CanDisable = &v
	}
	raw, err := json.Marshal(shape)
	if err != nil {
		return
	}
	s := string(raw)
	// 失败不影响缓存里的结论：本次请求仍按内存/Redis 的值走，下次补探还会再试。
	_ = a.ModelMetaSave(sourceID, model, ModelMetaInput{EffortJSON: &s})
}
