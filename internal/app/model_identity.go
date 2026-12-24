// 模块 B：模型身份保障（记录真实上游模型 + 换源漂移检测）；
// 上游模型名在拿到最终源后写日志（避免故障切换记录源不一致）；
// model_identity_guard=0 只记录、=1 收紧非 autoMode 的换模型语义。
package app

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// ModelIdentityWindow 漂移检测窗口（秒）
//
// 窗口内换源才算漂移；超过窗口视为正常调度，不告警。
const ModelIdentityWindow = 600

// ModelIdentityRemember 读写「上次这个密钥+模型走的源」
//
// 返回 (上一次的 source_id, 是否有记录)。
// Redis 不可用时返回 (0,false)（等价「无法判断漂移」，不报错、不阻塞）。
func (a *App) ModelIdentityRemember(clientKeyID int, publicModel string, sourceID int) (int, bool) {
	if a.Redis == nil {
		return 0, false
	}
	sum := sha256.Sum256([]byte(publicModel))
	ck := "midn:" + Itoa(clientKeyID) + ":" + hex.EncodeToString(sum[:])[:16]

	prev, err := a.Redis.Get(ck)
	if err != nil {
		return 0, false // 缓存异常只丢检测能力，绝不影响请求
	}

	// 只在「目标源变化」时写：请求量下避免每请求一次写。
	// 未变化时不续期，窗口自然到期；到期后首次请求重新建立基线。
	prevID := 0
	hasPrev := false
	if prev != "" {
		if n, ok := toIntStrict(prev); ok {
			prevID = n
			hasPrev = true
		}
	}
	if !hasPrev || prevID != sourceID {
		_ = a.Redis.SetEX(ck, ModelIdentityWindow, Itoa(sourceID))
	}
	if !hasPrev {
		return 0, false
	}
	return prevID, true
}

// ModelIdentityDriftCheck 只做「短时间换源」检测，不写 upstream_model
//
// 与 ModelIdentityRecord 的区别：那个在**请求前**用初始选源同时写 upstream_model，
// 一旦发生故障切换就会留下「source_id 与 upstream_model 来自不同源」的矛盾记录。
// 上游模型名必须等请求结束、知道最终源之后再写（见 UpstreamModelName）。
func (a *App) ModelIdentityDriftCheck(q *QualityBag, publicModel string, clientKeyID, sourceID int) {
	// 不再看 quality_log_fields（2026-11-29）：model_identity_changed /
	// identity_change_reason 属于功能驱动字段，由 model_identity_guard 决定是否
	// 有值；再被纯日志开关挡住，会让「开了身份保障却查不到任何换模型记录」。
	if sourceID <= 0 {
		return
	}
	if strings.TrimSpace(publicModel) == "" {
		return
	}
	prevSource, ok := a.ModelIdentityRemember(clientKeyID, publicModel, sourceID)
	if !ok || prevSource == sourceID {
		return
	}
	a.ModelIdentityRecordChange(q, "source_drift", prevSource, sourceID)
}

// UpstreamModelName 取本次尝试解析结果里的上游模型名（供日志回填）。
//
// 身份必须由解析器在拿到最终源后给出（ResolveModelIdentityFor），
// 这里只读结果，不再自行做别名/model_map 二次计算。
func UpstreamModelName(id ModelIdentity) string {
	if id.UpstreamModel == "" && id.SourceModelID == "" {
		return ""
	}
	return id.UpstreamModelNameOf()
}

// ModelIdentityRecordChange 记录「模型身份被改变」及其原因
//
// reason 取值：auto_mode_model_switch / source_drift / failover_model_switch
func (a *App) ModelIdentityRecordChange(q *QualityBag, reason string, from, to int) {
	q.Set(map[string]any{
		"model_identity_changed": 1,
		"identity_change_reason": TruncRunes(reason, 64),
	})
}
