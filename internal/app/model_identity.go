// 模块 B：模型身份保障（记录真实上游模型 + 换源漂移检测）
//
// 对应 PHP common/model-identity-record.php。
//
// 要解决的两个问题：
//  1. 日志里 model 列存的是「源内模型名」，看不出实际打到哪个上游模型。
//     这里补 upstream_model（model_map 映射后的真实名字），事后能回查。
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

// ModelIdentityRecord 记录本次请求的模型身份，并检测短时间换源
//
// body       客户端原始请求体（取 public model）
// clientKeyID 客户端密钥 id
// source     实际使用的源
// model      源内模型名（归一后）
// upstreamModel model_map 映射后真正发给上游的名字
func (a *App) ModelIdentityRecord(q *QualityBag, body, source map[string]any, clientKeyID int, model, upstreamModel string) {
	if !a.QualityLogEnabled() {
		return
	}
	// model 列已存「源内模型名」，这里补上游真实名
	if upstreamModel != "" {
		q.Set(map[string]any{"upstream_model": truncateRunes(upstreamModel, 100)})
	}

	sourceID := intOf(source, "id")
	if sourceID <= 0 {
		return
	}
	publicModel := strings.TrimSpace(strOf(body, "model"))
	if publicModel == "" {
		publicModel = model
	}

	prevSource, ok := a.ModelIdentityRemember(clientKeyID, publicModel, sourceID)
	// 只有「之前记录过且不是同一个源」才算漂移；首次请求不告警
	if !ok || prevSource == sourceID {
		return
	}
	a.ModelIdentityRecordChange(q, "source_drift", prevSource, sourceID)
}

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
