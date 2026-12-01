// 数据面选源：auto 随机 / family 族推导 / 裸名兼容 / 档位前缀，四种分支。
//
// 从 chat.go 的 handleChat 抽出（原函数 397 行，超 50 行硬上限）。
// 四个分支的语义差别很大，且都带「失败时给出准确状态码」的要求，
// 集中在这里便于对照 PHP v1/index.php 逐条核对。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// chatSelectSource 选源，返回 (源, 模型名, 会话身份, 是否继续)
//
// 返回 false 表示已写出错误响应，调用方应立即 return。
//
// ★ 会话身份（指纹 + 消息数）在这里用**客户端原始 body** 算出并返回，
// 由调用方一路传给转发层。转发层绝不能用 upBody 重算：upBody 已经过
// 上下文裁剪，裁剪后 messages 与原始请求不同 → 指纹漂移 → 读写不到
// 同一个绑定键（详见 app/failover_bindctx.go 文件头）。
func (s *Server) chatSelectSource(w http.ResponseWriter, r *http.Request, body map[string]any, c *app.Client) (map[string]any, string, app.SessionIdentity, bool) {
	// 会话身份只算一次：选源用它读绑定，转发用它写绑定。
	//
	// 用 r 里的会话头 + 原始 body 计算；sessionHeaders 只取三个白名单头，
	// 不会把 Authorization 之类带进缓存键（见 chat_part5.go）。
	sess := app.SessionIdentityOf(sessionHeaders(r), body)

	// auto 模式才允许同源换模型
	rawModel, _ := body["model"].(string)
	bare, tier := s.App.SplitModelPrefix(rawModel)
	isAuto := bare == "" || strings.EqualFold(bare, "auto")

	if isAuto {
		picked, m, ok := s.chatSelectAuto(w, c)
		if !ok {
			return nil, "", sess, false
		}
		body["model"] = m
		return picked, m, sess, true
	}

	// ★ 会话绑定优先（2026-11-30 整改）
	//
	// 必须在 SelectFamilyModel / chatSelectBare 之前：
	// 那些函数内部会走 SourceCandidates 排序，一旦先排序，
	// 已绑定会话就会随渠道 priority/新增渠道迁移，
	// 违背「同一有效会话保持原渠道+原账号」的产品规则。
	//
	// 绑定命中时不进入任何排序路径。
	if tier == nil {
		if out := s.tryBoundSource(w, r, body, c, sess); out.Handled {
			return nil, "", sess, false
		} else if out.Source != nil {
			body["model"] = out.Model
			return out.Source, out.Model, sess, true
		}
	}

	// family 模式下裸名/族前缀走源推导；其它模式走档位前缀语义
	if tier == nil && s.App.NamingMode() == "family" {
		picked, matched, code, errStr := s.App.SelectFamilyModel(bare, c.KeyType, c.UserID, &c.EffectiveTierMask, c.ExtraOnlyTierMask())
		if code != 0 {
			typ, msg := splitTypMsg(errStr)
			clientAPIError(w, msg, code, typ)
			return nil, "", sess, false
		}
		body["model"] = matched
		return picked, matched, sess, true
	}

	if tier == nil && s.App.ExposeBareModelIDs() {
		picked, model, ok := s.chatSelectBare(w, bare, tier, c)
		if !ok {
			return nil, "", sess, false
		}
		body["model"] = model
		return picked, model, sess, true
	}

	// 带档位前缀时走档位语义
	picked, ok := s.chatSelectTiered(w, bare, tier, c)
	if !ok {
		return nil, "", sess, false
	}
	body["model"] = bare
	return picked, bare, sess, true
}

// chatSelectAuto auto 模式：随机选一个可用源，并在同源内换模型
func (s *Server) chatSelectAuto(w http.ResponseWriter, c *app.Client) (map[string]any, string, bool) {
	picked, m := s.App.PickRandomSource(app.SelectCtx{
		KeyType: c.KeyType, UserID: c.UserID, TierMask: &c.EffectiveTierMask, RelayAllowed: c.RelayAllowed, ExtraTierMask: c.ExtraOnlyTierMask(),
	})
	if picked == nil {
		clientAPIError(w, "没有可用的 API 源（可能全部禁用或已限流）", 503, "no_source_available")
		return nil, "", false
	}
	return picked, m, true
}

// chatSelectTiered 带档位前缀时（如「中等/xxx」）必须把档位作为硬约束传下去，
// 否则无该档位源时会错误地选到别的档位（PHP 会正确返回 503）
func (s *Server) chatSelectTiered(w http.ResponseWriter, bare string, tier *int, c *app.Client) (map[string]any, bool) {
	picked := s.App.PickSource(bare, app.SelectCtx{
		KeyType: c.KeyType, UserID: c.UserID, TierMask: &c.EffectiveTierMask, RelayAllowed: c.RelayAllowed, TierHint: tier, ExtraTierMask: c.ExtraOnlyTierMask(),
	})
	if picked == nil {
		s.chatRejectNoSource(w, bare, c)
		return nil, false
	}
	return picked, true
}

// chatSelectBare 裸名兼容：先解析别名/目录，再做可用性守卫
func (s *Server) chatSelectBare(w http.ResponseWriter, bare string, tier *int, c *app.Client) (map[string]any, string, bool) {
	res := s.App.ResolveRequest(bare)
	model := res.Model
	if msg, gcode, gtyp := s.App.GuardError(model); gcode != 0 {
		clientAPIError(w, msg, gcode, gtyp)
		return nil, "", false
	}
	picked := s.App.PickSource(model, app.SelectCtx{
		KeyType: c.KeyType, UserID: c.UserID, TierMask: &c.EffectiveTierMask, RelayAllowed: c.RelayAllowed, TierHint: tier, ExtraTierMask: c.ExtraOnlyTierMask(),
	})
	if picked == nil {
		s.chatRejectNoSourceBare(w, model, c)
		return nil, "", false
	}
	return picked, model, true
}

// chatRejectNoSource 选源失败时给出准确状态码与文案
//
// 判定顺序有讲究：先看是不是「档位分类不匹配」（403，客户端能自己修），
// 再看源级冷却 → 密钥级冷却（429，带 Retry-After 让 SDK 正确退避），
// 最后才是笼统的 503。顺序错了会让客户端重试策略失准。
func (s *Server) chatRejectNoSource(w http.ResponseWriter, model string, c *app.Client) {
	if s.App.SourceTierBlocked(model, app.SelectCtx{
		KeyType: c.KeyType, UserID: c.UserID, TierMask: &c.EffectiveTierMask, RelayAllowed: c.RelayAllowed, ExtraTierMask: c.ExtraOnlyTierMask(),
	}) {
		clientAPIError(w, "模型 \""+model+"\" 属于其他分类，你的密钥类型不可调用", 403, "key_type_mismatch")
		return
	}
	// 选源失败：先看是不是可用源都在冷却（源级 → key 级），给出准确状态码
	if wait := s.App.CooldownWaitScan(model, c.KeyType, c.UserID, &c.EffectiveTierMask, false); wait.Seconds > 0 {
		msg, code, retry := s.App.CooldownReject(wait)
		if retry > 0 {
			w.Header().Set("Retry-After", itoa(retry))
		}
		clientAPIError(w, msg, code, cooldownErrType(code))
		return
	}
	// key 级冷却（源级正常但该源所有密钥都在限流冷却）
	if rem := s.App.KeyCooldownWaitScan(model, c.KeyType, c.UserID, &c.EffectiveTierMask); rem > 0 {
		w.Header().Set("Retry-After", itoa(rem))
		clientAPIError(w, "模型服务暂时达到上游限流，约 "+itoa(rem)+" 秒后自动恢复",
			429, "rate_limit_exceeded")
		return
	}
	clientAPIError(w, "模型 \""+model+"\" 没有可用的 API 源（不存在、已禁用或已限流）", 503, "no_source_available")
}

// chatRejectNoSourceBare 裸名分支的选源失败处理
//
// 与档位分支的唯一区别：冷却检查都通过后，裸名走 RejectBareModelName
// （它能给出「模型名不存在 / 拼写建议」这类更精确的文案），
// 而档位分支直接 503（带档位前缀时模型名本身是可信的）。
func (s *Server) chatRejectNoSourceBare(w http.ResponseWriter, model string, c *app.Client) {
	if s.App.SourceTierBlocked(model, app.SelectCtx{
		KeyType: c.KeyType, UserID: c.UserID, TierMask: &c.EffectiveTierMask, RelayAllowed: c.RelayAllowed, ExtraTierMask: c.ExtraOnlyTierMask(),
	}) {
		clientAPIError(w, "模型 \""+model+"\" 属于其他分类，你的密钥类型不可调用", 403, "key_type_mismatch")
		return
	}
	if wait := s.App.CooldownWaitScan(model, c.KeyType, c.UserID, &c.EffectiveTierMask, false); wait.Seconds > 0 {
		msg, code, retry := s.App.CooldownReject(wait)
		if retry > 0 {
			w.Header().Set("Retry-After", itoa(retry))
		}
		clientAPIError(w, msg, code, cooldownErrType(code))
		return
	}
	if rem := s.App.KeyCooldownWaitScan(model, c.KeyType, c.UserID, &c.EffectiveTierMask); rem > 0 {
		w.Header().Set("Retry-After", itoa(rem))
		clientAPIError(w, "模型服务暂时达到上游限流，约 "+itoa(rem)+" 秒后自动恢复",
			429, "rate_limit_exceeded")
		return
	}
	msg, mcode, mtyp := s.App.RejectBareModelName(model, c.KeyType, c.UserID, &c.EffectiveTierMask)
	clientAPIError(w, msg, mcode, mtyp)
}
