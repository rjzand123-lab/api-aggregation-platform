// 反代渠道思考档位实测接入：按协议分派（workbuddy 专用探测，其余明确返回暂未接入，
// 绝不猜以免上游 400）；结果写 ThinkCapability（Redis 24h）与 model_meta.effort_json。
package app

import (
	"strings"
	"time"
)

// relayProbeEfforts 反代源档位实测（按协议分派）
func (a *App) relayProbeEfforts(src map[string]any, model string) ([]Effort, string) {
	proto := strings.ToLower(strings.TrimSpace(strOf(src, "protocol")))
	switch proto {
	case "workbuddy":
		return a.workbuddyEffortsFor(src, model)
	}
	return nil, "反代协议 " + proto + " 暂未接入档位实测"
}

// workbuddyEffortsFor 用 WorkBuddy 专用探测取档位。
//
// 为什么复用 WorkBuddyProbeEffort 而不是通用探测：WorkBuddy 的网关是
// HTTP 200 + 错误信封回失败的（见 workbuddyProbeAccepted），通用探测的
// 「2xx 即成功」会把错误当成功，结论全错。
func (a *App) workbuddyEffortsFor(src map[string]any, model string) ([]Effort, string) {
	plain := a.probeKey(src)
	if plain == "" {
		return nil, "该源没有可用的上游密钥"
	}
	cred := WorkBuddyParseCredential(plain)
	if cred == nil || strings.TrimSpace(cred.AccessToken) == "" {
		return nil, "密钥格式无法解析"
	}
	res := a.WorkBuddyProbeEffort(cred, a.UpstreamModelFor(src, model))
	validation := strOf(res, "validation")
	if validation != "validating" {
		return nil, "档位结论不可用（" + validation + "）：" + strOf(res, "reason")
	}
	var out []Effort
	seen := map[Effort]bool{}
	if list, ok := res["efforts"].([]string); ok {
		for _, raw := range list {
			if e, ok := probeRawCanonical(raw); ok && !seen[e] {
				seen[e] = true
				out = append(out, e)
			}
		}
	}
	if len(out) == 0 {
		return nil, "未测到任何可用档位"
	}
	return out, ""
}

// probeRelaySource 反代源的逐模型档位探测（只探已勾选模型）。
//
// 与通用路径一致的成本纪律：只看 api_sources.models，绝不遍历
// model_meta 的全量目录；每个模型之间留间隔，避免触发账号池风控。
func (a *App) probeRelaySource(src map[string]any) bool {
	models := jsonStrings(strOf(src, "models"))
	okAny := false
	for _, model := range models {
		// 用 Resolve 而不是只看 Redis：结论落在库里能撑 7 天，
		// 只看 Redis 会在 24h 后把「已经知道」误判成「没探过」，白探一轮。
		if a.ResolveThinkCapability(src, model).Known() {
			okAny = true
			continue
		}
		if a.probeOneRelayModel(src, model) {
			okAny = true
		}
		time.Sleep(probeBackoff)
	}
	return okAny
}

// probeOneRelayModel 探单个模型的档位并落库（供补探调度按模型推进）
func (a *App) probeOneRelayModel(src map[string]any, model string) bool {
	sid := intOf(src, "id")
	efforts, _ := a.relayProbeEfforts(src, model)
	if len(efforts) == 0 {
		return false
	}
	// CanDisable 不设：本轮没测「能否关闭」，声称能关会让客户端
	// 误以为关掉了而实际拿到思考结果。要关闭时撞一次 400 再学。
	a.SaveThinkCapability(sid, model, ThinkCapability{
		Form:    FormReasoningEffort,
		Efforts: efforts,
	})
	return true
}
