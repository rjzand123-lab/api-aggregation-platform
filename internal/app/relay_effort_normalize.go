// 反代渠道的思考档位「取值归一」。
//
// 为什么反代渠道也要归一：AdaptFields 对反代协议整体跳过语义改写
// （见 field_adapt.go 的 relayProtoPassthrough），这是对的——不能把 OpenAI
// 的字段形态套到私有协议上。但「形态不改」不等于「取值不用管」：
// 客户端发的 reasoning_effort=low，而该源实测只接受 high/xhigh 时，
// 这个 low 会被上游按自己的默认处理，表现为「明明开了思考却明显变傻」。
//
// 所以本模块只做一件事：字段名与结构一律不动，**只把取值替换成该源
// 实测支持的最接近档位**。没有实测数据时原样返回——「能力未知」仍按
// 既有约定透传，不与它抢戏。
//
// 关联：relay_effort_probe.go（产生实测数据）、thinking_render.go（OpenAI 系
// 走完整语义渲染，不需要本模块）、effort_order.go（nearestEffort 就近取值）。
package app

import (
	"encoding/json"
	"strings"
)

// NormalizeRelayEffort 把反代请求里的思考档位取值归一到该源实测支持的档位。
//
// 未发生改动时直接返回原 body（不复制，避免无谓分配）。
func (a *App) NormalizeRelayEffort(body map[string]any, src map[string]any, model string) map[string]any {
	if body == nil || src == nil {
		return body
	}
	// 只处理反代渠道：普通源在 AdaptFields 里已经完整渲染过档位了
	if !relayProtoPassthrough(strOf(src, "protocol")) {
		return body
	}
	raw, ok := body["reasoning_effort"].(string)
	if !ok || strings.TrimSpace(raw) == "" {
		return body
	}
	cap := a.ResolveThinkCapability(src, model)
	if len(cap.Efforts) == 0 {
		return body // 能力未知：原样透传（既有约定，不猜）
	}
	want, ok := probeRawCanonical(raw)
	if !ok {
		return body // 客户端给的值网关不认识，不去动它
	}
	if effortSupported(cap.Efforts, want) {
		return body // 该源本来就支持这一档，一个字节都不改
	}
	got := nearestEffort(cap.Efforts, want)
	nb := copyMap(body)
	nb["reasoning_effort"] = string(got)
	return nb
}

// effortJSONCapability 从 model_meta.effort_json 读档位声明
// （来源：库内探测落库，或 IDE 快照导入如 Trae）。
//
// 为什么请求路径必须读它：Redis 探测缓存只保 24h，过期即丢；
// effort_json 才是长期能力声明。不读它的话探测落库等于白做——
// 库里有数据、请求路径却看不到，仍然原样透传客户端参数。
//
// 走 ModelMetaAll 的内存缓存（5s L1），不在请求路径上加 DB 查询。
func (a *App) effortJSONCapability(sourceID int, model string) (ThinkCapability, bool) {
	mm := a.ModelMetaAll()[sourceID][model]
	if mm == nil || strings.TrimSpace(mm.EffortJSON) == "" {
		return ThinkCapability{}, false
	}
	var d effortJSONShape
	if json.Unmarshal([]byte(mm.EffortJSON), &d) != nil {
		return ThinkCapability{}, false
	}
	native := append([]any{}, d.Options...)
	// by_function 里任一槽位支持思考，就把它的档位并进来（不同槽位支持度可能不同）
	for _, cfg := range d.ByFunction {
		if cfg.SupportThinking && cfg.Options != nil {
			native = append(native, cfg.Options...)
		}
	}
	var efforts []Effort
	seen := map[Effort]bool{}
	for _, n := range native {
		s, ok := n.(string)
		if !ok {
			continue
		}
		if e, ok := probeRawCanonical(s); ok && !seen[e] {
			seen[e] = true
			efforts = append(efforts, e)
		}
	}
	if len(efforts) == 0 {
		return ThinkCapability{}, false
	}
	// 形态按 reasoning_effort 处理：effort_json 描述的就是强度档位语义
	// （thinking_object 的强度另有 budget_tokens 表达，不走这里）。
	return ThinkCapability{Form: FormReasoningEffort, Efforts: efforts}, true
}

// effortJSONCapability 见上方定义（此段为重复插入，已删除）。