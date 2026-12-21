// 思考档位的「记忆库」：实测学到的结论落库，永久生效。
package app

import (
	"encoding/json"
	"log"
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
	opts := make([]any, 0, len(cap.Efforts))
	for _, e := range cap.Efforts {
		opts = append(opts, string(e))
	}
	if cap.CanDisableKnown && cap.CanDisable && !effortSupported(cap.Efforts, EffortNone) {
		opts = append([]any{string(EffortNone)}, opts...)
	}
	unsupported := cap.Form == FormNone && len(cap.Efforts) == 0
	// 结论没变就不写库：写一次要清一次 model_meta 全量缓存，
	// 反复写等于反复把缓存清空、把压力推回数据库。
	// 比对刻意不看 learned_at——时间每次都在变，比它等于永远「有变化」。
	if shape.LearnedAt > 0 && sameEffortOptions(shape.Options, opts) &&
		shape.Unsupported == unsupported && boolPtrEqual(shape.CanDisable, cap) {
		return
	}
	shape.Options = opts
	shape.LearnedAt = time.Now().Unix()
	shape.Unsupported = unsupported
	// 只在**实测过**能否关闭时写这个字段：没测过就留空，
	// 否则「没测过」会被误读成「测出来关不掉」。
	if cap.CanDisableKnown {
		v := cap.CanDisable
		shape.CanDisable = &v
	}
	raw, err := json.Marshal(shape)
	if err != nil {
		return
	}
	s := string(raw)
	// 写库失败不影响本次请求（内存/Redis 里已有结论），但必须留痕：
	// 没有这条日志，故障表现就是「明明学过却天天重探」，很难查。
	if err := a.ModelMetaSave(sourceID, model, ModelMetaInput{EffortJSON: &s}); err != nil {
		log.Printf("思考档位结论落库失败（源 %d 模型 %s）：%v", sourceID, model, err)
	}
}

// sameEffortOptions 两组档位声明是否等价（顺序无关）
func sameEffortOptions(old, next []any) bool {
	if len(old) != len(next) {
		return false
	}
	seen := make(map[string]int, len(old))
	for _, v := range old {
		if s, ok := v.(string); ok {
			seen[s]++
		}
	}
	for _, v := range next {
		s, ok := v.(string)
		if !ok || seen[s] == 0 {
			return false
		}
		seen[s]--
	}
	return true
}

// boolPtrEqual 现有 can_disable 是否已经等于本次要写的值
func boolPtrEqual(cur *bool, cap ThinkCapability) bool {
	if !cap.CanDisableKnown {
		return true // 本次不写这个字段，不算变化
	}
	return cur != nil && *cur == cap.CanDisable
}
