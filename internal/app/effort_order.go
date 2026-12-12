// 思考强度档位的工具函数（排序、就近取值）
//
// 为什么单独成文件：这些是纯函数，与「按源渲染字段」的调度逻辑无关；
// 放在 thinking_render.go 里会让那个文件既管流程又管数学计算，职责混杂。
//
// 档位从低到高的语义顺序（none < low < medium < high < xhigh）与
// OpenAI 的 reasoning_effort 一致，也与本站 /v1/models 对外暴露的档位对齐。
package app

import "strings"

// effortSupported 该档位是否在支持列表里
func effortSupported(list []Effort, e Effort) bool {
	for _, x := range list {
		if x == e {
			return true
		}
	}
	return false
}

// effortOrder 档位从低到高的排序值，用于「最接近档位」计算
func effortOrder(e Effort) int {
	switch e {
	case EffortNone:
		return 0
	case EffortLow:
		return 1
	case EffortMedium:
		return 2
	case EffortHigh:
		return 3
	case EffortXHigh:
		return 4
	}
	return 2
}

// nearestEffort 在支持列表里取与目标最接近的档位
func nearestEffort(list []Effort, want Effort) Effort {
	if len(list) == 0 {
		return want
	}
	target := effortOrder(want)
	best := list[0]
	bestDiff := absInt(effortOrder(best) - target)
	for _, e := range list[1:] {
		d := absInt(effortOrder(e) - target)
		if d < bestDiff {
			best, bestDiff = e, d
		}
	}
	return best
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// CapabilityFromConfig 从源配置推断能力（探测失败时的降级路径）
//
// 后台可给源配 thinking_protocol（存 api_sources.extra_headers 旁边太脏，
// 这里优先读 settings 之外的新列；没有配置时返回零值=未知）。
//
// form 为空时按源 protocol 猜一个最可能的（仅启发式，标注为未知更诚实）。
func CapabilityFromConfig(src map[string]any) ThinkCapability {
	if src == nil {
		return ThinkCapability{}
	}
	raw := strings.ToLower(strings.TrimSpace(strOf(src, "thinking_protocol")))
	switch raw {
	case "thinking_object":
		return ThinkCapability{Form: FormThinkingObject, CanDisable: true, CanDisableKnown: true,
			Efforts: []Effort{EffortLow, EffortMedium, EffortHigh}}
	case "reasoning_effort":
		return ThinkCapability{Form: FormReasoningEffort, CanDisable: true, CanDisableKnown: true,
			Efforts: []Effort{EffortNone, EffortLow, EffortMedium, EffortHigh}}
	case "enable_thinking":
		return ThinkCapability{Form: FormEnableThinking, CanDisable: true, CanDisableKnown: true}
	case "none", "unsupported":
		return ThinkCapability{Form: FormNone}
	}
	return ThinkCapability{} // 未配置 = 未知
}
