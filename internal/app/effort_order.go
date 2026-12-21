// 思考强度档位的工具函数（排序、就近取值）。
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
	case EffortMinimal:
		return 1
	case EffortLow:
		return 2
	case EffortMedium:
		return 3
	case EffortHigh:
		return 4
	case EffortXHigh:
		return 5
	case EffortMax:
		return 6
	}
	return 3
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

// CapabilityFromConfig 从源配置推断能力（探测失败时的降级路径）。
func CapabilityFromConfig(src map[string]any) ThinkCapability {
	if src == nil {
		return ThinkCapability{}
	}
	raw := strings.ToLower(strings.TrimSpace(strOf(src, "thinking_protocol")))
	switch raw {
	case "thinking_object":
		return ThinkCapability{Form: FormThinkingObject, CanDisable: true, CanDisableKnown: true,
			Efforts: []Effort{EffortMinimal, EffortLow, EffortMedium, EffortHigh, EffortXHigh, EffortMax}}
	case "reasoning_effort":
		return ThinkCapability{Form: FormReasoningEffort, CanDisable: true, CanDisableKnown: true,
			Efforts: []Effort{EffortNone, EffortMinimal, EffortLow, EffortMedium, EffortHigh, EffortXHigh, EffortMax}}
	case "enable_thinking":
		return ThinkCapability{Form: FormEnableThinking, CanDisable: true, CanDisableKnown: true}
	case "none", "unsupported":
		return ThinkCapability{Form: FormNone}
	}
	return ThinkCapability{} // 未配置 = 未知
}
