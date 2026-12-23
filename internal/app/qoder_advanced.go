// Qoder 高级参数（2026-12-23）：对齐 dsh-provider-qoder 的可配置项。
// preserveThinking：历史 assistant 的 reasoning_content 是否回放（默认保留=1）。
// queue_max_wait：上游排队时给账号记冷却的秒数上限（默认 600）。
package app

// QoderPreserveThinkingKey 历史思考保留开关（1=保留，默认；0=剥离）
const QoderPreserveThinkingKey = "qoder_preserve_thinking"

// QueueMaxWaitKey 排队冷却上限秒数（0/缺省 = 内置 600）
const QueueMaxWaitKey = "queue_max_wait_sec"

// qoderPreserveThinking 该实例是否保留历史思考（缺省保留）
func (a *App) qoderPreserveThinking() bool {
	return a.SettingInt(QoderPreserveThinkingKey, 1) != 0
}

// qoderStripHistoryThinking 剥离历史 assistant 的 reasoning_content（原地改副本）
func qoderStripHistoryThinking(body map[string]any) map[string]any {
	out := copyMap(body)
	msgs, ok := out["messages"].([]any)
	if !ok {
		return out
	}
	cleaned := make([]any, 0, len(msgs))
	for _, m := range msgs {
		mm, ok := m.(map[string]any)
		if !ok {
			cleaned = append(cleaned, m)
			continue
		}
		if role, _ := mm["role"].(string); role == "assistant" {
			if _, has := mm["reasoning_content"]; has {
				delete(mm, "reasoning_content")
			}
		}
		cleaned = append(cleaned, mm)
	}
	out["messages"] = cleaned
	return out
}

// qoderPrepareBody 按 preserveThinking 设置决定是否剥离历史思考
func (a *App) qoderPrepareBody(body map[string]any) map[string]any {
	if a.qoderPreserveThinking() {
		return body
	}
	return qoderStripHistoryThinking(body)
}

// queueMaxWaitFor 排队冷却上限（设置优先，缺省/非法回落 600）
func (a *App) queueMaxWaitFor() int {
	v := a.SettingInt(QueueMaxWaitKey, queueMaxWait)
	if v < 30 {
		v = 30
	}
	if v > 3600 {
		v = 3600
	}
	return v
}

// QueueRetrySecondsFor 按实例设置计算排队等待秒数（0 或超限时夹到区间）
func (a *App) QueueRetrySecondsFor(sig QueueSignal) int {
	sec := sig.RetryAfter
	if sec <= 0 {
		sec = queueDefaultWait
	}
	if max := a.queueMaxWaitFor(); sec > max {
		sec = max
	}
	return sec
}
