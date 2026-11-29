// 模块 B：模型身份保障（记录真实上游模型 + 换源漂移检测）
//
// 对应 PHP common/model-identity-record.php。
//
// 要解决的两个问题：
//  1. 日志里 model 列存的是「源内模型名」，看不出实际打到哪个上游模型。
//     这里提供 UpstreamModelName，由调用方在**拿到最终源之后**补
//     upstream_model（别名→真名→model_map 映射后的真实名字），事后能回查。
//     不在请求前写：故障切换会换源，提前算会记成另一个源的上游模型名。
//  2. 同一密钥+同一模型短时间内换源，会让用户观察到「同一个模型行为不一致」。
//     这里用 Redis 记录上次走的源，检测漂移并留痕。
//
// 开关 model_identity_guard：
//   - 0（默认）记录 only
//   - 1 记录 + 收紧换模型语义（非 autoMode 一律不允许换模型）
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
	ck := "midn:" + itoa(clientKeyID) + ":" + hex.EncodeToString(sum[:])[:16]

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
		_ = a.Redis.SetEX(ck, ModelIdentityWindow, itoa(sourceID))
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

// UpstreamModelName 按**最终实际使用的源**计算上游模型名
//
// 供请求结束后写日志用：别名 → 源内真名 → model_map → 上游名。
// 与 PrepareUpstreamRequest 用的同一个 SourceMapModel，保证日志与实发一致；
// 差别只在于这里用的是 res.Source（可能已经切过源），而不是初始选源。
func UpstreamModelName(finalSource map[string]any, requestedModel string) string {
	if finalSource == nil {
		return ""
	}
	return SourceMapModel(finalSource, requestedModel)
}

// ModelIdentityRecordChange 记录「模型身份被改变」及其原因
//
// reason 取值：auto_mode_model_switch / source_drift / failover_model_switch
func (a *App) ModelIdentityRecordChange(q *QualityBag, reason string, from, to int) {
	q.Set(map[string]any{
		"model_identity_changed": 1,
		"identity_change_reason": truncateRunes(reason, 64),
	})
}

// ModelIdentityMaySwitch 是否允许「为了成功率而换模型」
//
// 现状：只有 autoMode（客户端没指定模型）允许同源换模型；
// 用户显式指定模型时绝不会偷换。打开 model_identity_guard 后本函数收紧语义：
// 非 autoMode 一律不允许——即「未验证兼容的模型不得自动替换」。
func (a *App) ModelIdentityMaySwitch(autoMode bool) bool {
	if !autoMode {
		return false
	}
	return true
}
