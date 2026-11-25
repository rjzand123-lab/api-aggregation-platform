// 本文件由 failover.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"context"
	"time"
)

// trySource 尝试一个源直到彻底失败
func (a *App) trySource(
	ctx context.Context,
	src map[string]any,
	body map[string]any,
	stream bool,
	clientModel string,
	keys []map[string]any,
	allowModelSwitch bool,
	retryDeadline time.Time,
	bctx bindCtx,
	lastFail **AttemptResult,
) *FailoverResult {
	*lastFail = nil // 失败结果只反映本源，避免沿用上一个源的错误去标记冷却

	r := a.trySourceKeys(ctx, src, keys, body, stream, clientModel, bctx, lastFail, retryDeadline)
	if r != nil {
		return r
	}

	// 同源换模型：仅 auto 模式
	if allowModelSwitch {
		for _, alt := range sourceOtherModels(src, clientModel) {
			altBody := copyMap(body)
			altBody["model"] = SourceMapModel(src, alt)
			r := a.trySourceKeys(ctx, src, keys, altBody, stream, clientModel, bctx, lastFail, retryDeadline)
			if r != nil {
				r.Switched = true
				r.Model = alt
				return r
			}
		}
	}

	// 密钥级冷却/积分用完导致本轮没真正打上游：不延长源级冷却
	if *lastFail != nil && ((*lastFail).NoContent || (*lastFail).RetryAfter > 0 && (*lastFail).HTTP == 429) {
		// 仅作说明：下面按具体错误决定是否冷却
	}
	if fail := *lastFail; fail != nil && fail.HTTP == 429 && fail.RetryAfter > 0 {
		// 本轮的 429 已在上面被 key 级冷却吸收，这里不额外冷却源
	}

	// 源彻底失败：限流/401/403/5xx 才冷却；400 参数错、http=0 网络错不冷却
	a.cooldownOnFailure(src, *lastFail)
	return nil
}

// tryBackups 多备源遍历
func (a *App) tryBackups(
	ctx context.Context,
	src map[string]any,
	body map[string]any,
	stream bool,
	clientModel string,
	client *Client,
	tierHint *int,
	bctx bindCtx,
	lastFail **AttemptResult,
) *FailoverResult {
	tried := []int{intOf(src, "id")}
	max := a.FailoverMaxSources()

	for len(tried) <= max {
		// 必须把 tierHint 传下去：主源是按「显式档位前缀」选的（如「高级/deepseek-flash」），
		// 切备源时若丢掉档位约束，SourceCandidates 会在**所有**该密钥可达的档位里重排，
		// 于是「请求高级档 → 主源挂了 → 备源落到免费档」这种档位漂移就发生了。
		// 实测：deepseek-flash 请求档位=2，主源 #79(tier=2)，备源切到 #74(tier=0)。
		//
		// 这是越权语义问题：用户用档位前缀表达的意图是「只要这一档」，
		// 跨档切换等于替他换了模型等级（付费档可能更贵、免费档质量更差）。
		// 显式档位前缀的调用本来就该「该档没有可用源就失败」，而不是悄悄降档成功。
		cands := a.SourceCandidates(clientModel, tried, SelectCtx{
			KeyType: client.KeyType, UserID: client.UserID, TierMask: &client.EffectiveTierMask, RelayAllowed: client.RelayAllowed, ExtraTierMask: client.ExtraOnlyTierMask(),
			TierHint: tierHint,
		})
		if len(cands) == 0 {
			break
		}
		next := cands[0]
		tried = append(tried, intOf(next, "id"))

		backupBody := copyMap(body)
		backupBody["model"] = SourceMapModel(next, clientModel)
		keys := a.SourceKeysEnabled(intOf(next, "id"))

		// 备源必须用自己的 SourceID 重算 bindCtx（2026-11-23 修复）：
		//
		// bctx.SourceID 是会话绑定的隔离维度。若直接复用主源的 bctx，备源会
		// 读写**主源**的绑定键 → 把备源的密钥 id 写进主源的绑定里，主源下次
		// 读到一把不属于自己的密钥 id，orderKeysBySession 找不到 → 退回随机
		// 顺序 → 账号漂移。这与「绑定键不含源 id」是同一类污染，只是发生在
		// 换源路径上。
		//
		// 只改 SourceID，指纹与消息数沿用（同一段对话不变）。
		nextBctx := bctx
		nextBctx.SourceID = intOf(next, "id")

		// 备源不等待（retryDeadline 零值）
		r := a.trySource(ctx, next, backupBody, stream, clientModel, keys, false, time.Time{}, nextBctx, lastFail)
		if r != nil {
			a.SourceCooldownClear(intOf(next, "id"))
			r.Switched = true
			if r.Model == "" {
				r.Model = clientModel
			}
			return r
		}
	}
	return nil
}
