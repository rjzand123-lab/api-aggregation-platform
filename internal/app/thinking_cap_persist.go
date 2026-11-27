// 探测到的档位集合落库（model_meta.effort_json）。
//
// 为什么必须落库：原先探测结论只写 Redis（thinkcap:<源>:<模型>，TTL 24h），
// 过期后立刻退回「能力未知」，请求路径就开始原样透传客户端参数——
// 也就是白天探对了、隔天又变傻。effort_json 是长期能力声明，
// EffortUnion（effort.go）与 /v1/models 都从它读，必须持久。
//
// 写入格式对齐 effort.go 的 effortJSONShape：{"options":[...]}，
// 由 effortCanonical 再归一一遍（幂等，存归一名或原生名都能被消费）。
//
// 关联：thinking_cap_cache.go（探测结果缓存，本模块由它调用）、
// modelmeta_write.go（ModelMetaSave 参数化写入）、effort.go（读取方）。
package app

import (
	"encoding/json"
	"strings"
)

// persistEffortJSON 把探测得到的档位集合写入该源该模型的 effort_json。
//
// 只在**探测出非空集合**时写：空集合意味着「探测失败或上游不校验」，
// 此时不能拿空值覆盖既有数据（否则一次网络抖动就把已知能力清空）。
func (a *App) persistEffortJSON(sourceID int, model string, efforts []Effort) {
	if a.DB == nil || sourceID <= 0 || strings.TrimSpace(model) == "" || len(efforts) == 0 {
		return
	}
	opts := make([]string, 0, len(efforts))
	for _, e := range efforts {
		opts = append(opts, string(e))
	}
	raw, err := json.Marshal(map[string]any{"options": opts})
	if err != nil {
		return
	}
	s := string(raw)
	// 失败不影响缓存里的探测结论：本次请求仍按内存/Redis 的值走，
	// 下次补探还会再试一次落库。
	_ = a.ModelMetaSave(sourceID, model, ModelMetaInput{EffortJSON: &s})
}