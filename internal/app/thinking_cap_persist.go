// 思考档位的「记忆库」：实测学到的结论落库，带学习时间，过期自动重探。
package app

import (
	"encoding/json"
	"strings"
	"time"
)

// learnedEffortTTL 实测结论的有效期（秒）。
//
// 为什么比 Redis 的 24h 长得多：Redis 过期只是丢缓存，请求路径还能退回
// 库里的长期声明；库里的记录过期才需要真的重新打一次上游。上游升级频率
// 远低于一天一次，7 天既能跟上变化，又不会天天为每个模型白烧一轮探测。
const learnedEffortTTL = 7 * 24 * 3600

// persistEffortJSON 把探测/学习到的结论写入该源该模型的 effort_json。
//
// 只在**结论非空**时写：空集合意味着探测失败或上游不校验，
// 不能拿空值覆盖既有数据（一次网络抖动就把已知能力清空）。
//
// 保留原有的 by_function（Trae 之类 IDE 快照导入的分槽位声明），
// 只覆盖 options 与两个学习标记，避免把导入数据整段冲掉。
func (a *App) persistEffortJSON(sourceID int, model string, cap ThinkCapability) {
	if a.DB == nil || sourceID <= 0 || strings.TrimSpace(model) == "" || len(cap.Efforts) == 0 {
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
