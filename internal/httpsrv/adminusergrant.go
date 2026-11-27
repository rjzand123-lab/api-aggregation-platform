// 管理端「用户额外额度」接口（多批次版，2026-11-25 改造）。
//
// 独立成文件而不是塞进 admincore.go：该文件已 1000+ 行，再堆用户额度读写
// 会突破单文件职责边界（file-organization 纪律）。
//
// 路由（都在管理端鉴权后）：
//
//	user_grant_get      读某用户的全部额度批次 + 聚合汇总
//	user_grant_add      新增一份额度（追加，不影响已有批次）
//	user_grant_save     修改**指定批次**的配置（需传 batch_id）
//	user_grant_reset    清零已用量（传 batch_id 清零该批；不传清零全部）
//	user_grant_del      收回（传 batch_id 删该批；不传收回全部）
//	user_grant_usage    该用户额度消耗明细（哪把密钥花了多少）
//
// 安全边界（全部服务端独立校验，不信任前端）：
//   - user_id 必须是正整数且用户真实存在
//   - tier_mask 只接受 0..31（bit0-3 四档 + bit4 反代），超范围直接拒绝而不是截断
//   - token_limit / 有效期做范围钳制，防止写入异常值
//   - batch_id 必须属于该用户（防越权改别人的额度）
//   - 自用模式下这些路由随 selfUseHiddenAdminRoutes 一起 404（见 selfuse.go）
package httpsrv

import (
	"net/http"
	"strings"
	"time"
	"aiapigo/internal/app"
	"aiapigo/internal/app/usergrant"
)

// adminUserGrant 用户额外额度管理
func (s *Server) adminUserGrant(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "user_grant_get":
		s.grantGet(w, r)
	case "user_grant_add":
		s.grantAdd(w, r)
	case "user_grant_save":
		s.grantSave(w, r)
	case "user_grant_reset":
		s.grantReset(w, r)
	case "user_grant_del":
		s.grantDel(w, r)
	case "user_grant_usage":
		s.grantUsage(w, r)
	default:
		apiErr(w, "未知路由", 404)
	}
}

// grantGet 读某用户的全部额度批次
func (s *Server) grantGet(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	uid := appInt(body, "id")
	if uid <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	user, err := s.App.UserByID(uid)
	if err != nil || user == nil {
		apiErr(w, "用户不存在或已禁用", 404)
		return
	}
	apiOK(w, map[string]any{
		"grant":     s.grantView(uid, s.App.UserGrantSet(uid)),
		"batches":   s.grantBatchesView(uid),
		"level":     appInt(user, "level"),
		"level_name": app.LevelName(appInt(user, "level")),
		// 该等级本身的档位掩码：前端据此把「本来就有」的档位置灰，
		// 只让管理员勾选「额外」那几档，避免误以为赠送了更多权限
		"base_mask": app.UserAllowedTierMask(appInt(user, "level")),
		"tier_names": []map[string]any{
			{"v": 0, "name": "初级", "bit": 1},
			{"v": 1, "name": "中级", "bit": 2},
			{"v": 2, "name": "高级", "bit": 4},
			// 2026-11-27：源档位只有 0-3 四档，3 就是最高档（原名「专享」错位）。
			{"v": 3, "name": "最高", "bit": 8},
			// 反代渠道等同最高档（权限与倍率都按 bit3 走），这里不再单独给 bit16；
			// 保留 v=4 这一项只为兼容前端「渠道类型」的展示位置，is_relay 标明来源。
			{"v": 4, "name": "最高（反代）", "bit": 8, "is_relay": true},
		},
		"relay_bit": 16,
		"deduct_modes": []map[string]any{
			{"v": int(usergrant.DeductFree), "name": usergrant.DeductModeName(usergrant.DeductFree)},
			{"v": int(usergrant.DeductFull), "name": usergrant.DeductModeName(usergrant.DeductFull)},
			{"v": int(usergrant.DeductHalf), "name": usergrant.DeductModeName(usergrant.DeductHalf)},
		},
		"default_expire_days": usergrant.DefaultExpireDays,
		"default_deduct_mode": int(usergrant.DefaultDeductMode),
	})
}

// grantAdd 新增一份额度（追加，不覆盖已有的任何一份）
//
// 这是需求的核心入口：「上一份还没用完也没过期，我再送一点」
// → 新开一行，旧的剩余量与到期日原样保留，互不影响。
func (s *Server) grantAdd(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	uid := appInt(body, "id")
	if uid <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	if user, err := s.App.UserByID(uid); err != nil || user == nil {
		apiErr(w, "用户不存在或已禁用", 404)
		return
	}

	g, ok := s.parseGrantFields(w, body, uid)
	if !ok {
		return
	}
	g.TokenUsed = 0 // 新批次：已用量从 0 开始（不能继承别的批次的用量）
	g.Enabled = true
	g.Remark = strings.TrimSpace(strOf(body, "remark"))

	if err := s.App.GrantAddBatch(g); err != nil {
		apiErr(w, "新增失败", 500)
		return
	}
	apiOK(w, map[string]any{
		"grant":   s.grantView(uid, s.App.UserGrantSet(uid)),
		"batches": s.grantBatchesView(uid),
	})
}

// grantSave 修改**指定批次**的配置
//
// 必须传 batch_id：改造后一个用户有多份，不指定改哪一份就是歧义操作。
// 若确实只想改「唯一那一份」，前端会带上它的 id。
func (s *Server) grantSave(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	uid := appInt(body, "id")
	batchID := appInt(body, "batch_id")
	if uid <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	if user, err := s.App.UserByID(uid); err != nil || user == nil {
		apiErr(w, "用户不存在或已禁用", 404)
		return
	}
	if batchID <= 0 {
		apiErr(w, "缺少 batch_id：改造后一个用户可有多份额度，必须指定改哪一份", 400)
		return
	}
	// 越权防护：该批次必须属于这个用户
	cur := s.findBatch(uid, batchID)
	if cur == nil {
		apiErr(w, "该批次不存在或不属于该用户", 404)
		return
	}

	g, ok := s.parseGrantFields(w, body, uid)
	if !ok {
		return
	}
	g.ID = batchID
	// 保留已有已用量：保存配置不应该把用户已消耗的额度清零
	// （管理员调一下扣费模式就白送一整份额度，那是漏洞）
	g.TokenUsed = cur.TokenUsed
	g.Enabled = true
	g.Remark = strings.TrimSpace(strOf(body, "remark"))
	if g.Remark == "" {
		g.Remark = cur.Remark // 没传备注就保留原备注，避免保存一次就丢
	}
	if v, ok := body["enabled"]; ok && v != nil {
		g.Enabled = appInt(body, "enabled") == 1
	}

	if err := s.App.GrantUpdateBatch(g); err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	apiOK(w, map[string]any{
		"grant":   s.grantView(uid, s.App.UserGrantSet(uid)),
		"batches": s.grantBatchesView(uid),
	})
}

// parseGrantFields 解析并校验档位/额度/扣费/有效期（add 与 save 共用）
//
// 校验失败时已写好错误响应并返回 ok=false，调用方直接 return。
func (s *Server) parseGrantFields(w http.ResponseWriter, body map[string]any, uid int) (*usergrant.Grant, bool) {
	mask := appInt(body, "tier_mask")
	// 允许 bit0-3（免费/中等/高级/付费）+ bit4（反代）。
	// 超范围**拒绝**而不是截断：截断会把 0b111111 悄悄变成 0b11111，
	// 管理员以为设成功了，实际少了档位。bit5+ 仍属非法。
	if mask < 0 || mask&^app.GrantMaskAll != 0 {
		apiErr(w, "档位掩码包含非法位（只允许 免费/中等/高级/付费/反代）", 400)
		return nil, false
	}
	if mask == 0 {
		apiErr(w, "请至少勾选一个档位", 400)
		return nil, false
	}

	tokenLimit := appInt(body, "token_limit")
	if tokenLimit < 0 {
		apiErr(w, "token 额度不能为负数", 400)
		return nil, false
	}

	deductMode := usergrant.NormalizeDeductMode(appInt(body, "deduct_mode"))

	// 有效期：前端传 expire_days（天数，0=永不过期），后端换算成绝对时间。
	// 也接受直接传 expire_at（便于脚本精确指定），两者都不传则默认 7 天。
	expireAt := strings.TrimSpace(strOf(body, "expire_at"))
	if expireAt == "" {
		days := usergrant.DefaultExpireDays
		if v, ok := body["expire_days"]; ok && v != nil {
			days = appInt(body, "expire_days")
		}
		if days < 0 {
			days = 0
		}
		// 上限 10 年：防止误填超大天数写出溢出/无意义日期
		if days > 3650 {
			days = 3650
		}
		if days > 0 {
			expireAt = s.App.Now().AddDate(0, 0, days).Format("2006-01-02 15:04:05")
		}
	} else if _, err := time.ParseInLocation("2006-01-02 15:04:05", expireAt, s.App.Now().Location()); err != nil {
		// 也接受纯日期（前端 date 控件可能只给 YYYY-MM-DD）
		if _, err2 := time.ParseInLocation("2006-01-02", expireAt, s.App.Now().Location()); err2 != nil {
			apiErr(w, "到期时间格式必须是 YYYY-MM-DD 或 YYYY-MM-DD HH:MM:SS", 400)
			return nil, false
		}
	}

	return &usergrant.Grant{
		UserID:     uid,
		TierMask:   mask,
		TokenLimit: int64(tokenLimit),
		DeductMode: deductMode,
		ExpireAt:   expireAt,
	}, true
}

// findBatch 在用户的批次里找指定 id（找不到返回 nil）
func (s *Server) findBatch(uid, batchID int) *usergrant.Grant {
	for _, g := range s.App.UserGrantSet(uid).Grants {
		if g != nil && g.ID == batchID {
			return g
		}
	}
	return nil
}
