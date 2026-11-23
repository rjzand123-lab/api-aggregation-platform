// 管理端「用户额外额度」接口。
//
// 独立成文件而不是塞进 admincore.go：该文件已 1000+ 行，再堆用户额度读写
// 会突破单文件职责边界（file-organization 纪律）。
//
// 路由（都在管理端鉴权后）：
//
//	user_grant_get    读某用户的额外额度（含有效状态、剩余、可用档位）
//	user_grant_save   保存（新建/更新）额外额度
//	user_grant_reset  清零已用量（重新给满）
//	user_grant_del    彻底收回（删行）
//	user_grant_usage  该用户额度消耗明细（哪把密钥花了多少）
//
// 安全边界（全部服务端独立校验，不信任前端）：
//   - user_id 必须是正整数且用户真实存在
//   - tier_mask 只接受 0..15（bit0-3），超范围直接拒绝而不是截断
//   - token_limit / 有效期做范围钳制，防止写入异常值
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

// grantGet 读某用户的额外额度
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
	g := s.App.UserGrant(uid)
	apiOK(w, map[string]any{
		"grant":     s.grantView(uid, g),
		"level":     appInt(user, "level"),
		"level_name": app.LevelName(appInt(user, "level")),
		// 该等级本身的档位掩码：前端据此把「本来就有」的档位置灰，
		// 只让管理员勾选「额外」那几档，避免误以为赠送了更多权限
		"base_mask": app.UserAllowedTierMask(appInt(user, "level")),
		"tier_names": []map[string]any{
			{"v": 0, "name": "免费", "bit": 1},
			{"v": 1, "name": "中等", "bit": 2},
			{"v": 2, "name": "高级", "bit": 4},
			{"v": 3, "name": "付费", "bit": 8},
			// 反代是「渠道类型」而非模型档位，单独标注 bit 值供前端渲染
			{"v": 4, "name": "反代", "bit": 16, "is_relay": true},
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

// grantSave 保存额外额度
func (s *Server) grantSave(w http.ResponseWriter, r *http.Request) {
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

	mask := appInt(body, "tier_mask")
	// 允许 bit0-3（免费/中等/高级/付费）+ bit4（反代）。
	// 超范围**拒绝**而不是截断：截断会把 0b111111 悄悄变成 0b11111，
	// 管理员以为设成功了，实际少了档位。bit5+ 仍属非法。
	if mask < 0 || mask&^app.GrantMaskAll != 0 {
		apiErr(w, "档位掩码包含非法位（只允许 免费/中等/高级/付费/反代）", 400)
		return
	}
	if mask == 0 {
		apiErr(w, "请至少勾选一个档位；若要收回额度请使用「收回」", 400)
		return
	}

	tokenLimit := appInt(body, "token_limit")
	if tokenLimit < 0 {
		apiErr(w, "token 额度不能为负数", 400)
		return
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
			return
		}
	}

	// 保留已有已用量：保存配置不应该把用户已消耗的额度清零
	// （管理员调一下扣费模式就白送一整份额度，那是漏洞）
	var used int64
	if cur := s.App.UserGrant(uid); cur != nil {
		used = cur.TokenUsed
	}

	g := &usergrant.Grant{
		UserID:     uid,
		TierMask:   mask,
		TokenLimit: int64(tokenLimit),
		TokenUsed:  used,
		DeductMode: deductMode,
		ExpireAt:   expireAt,
		Enabled:    true,
	}
	if v, ok := body["enabled"]; ok && v != nil {
		g.Enabled = appInt(body, "enabled") == 1
	}
	if err := s.App.GrantSave(g); err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	apiOK(w, map[string]any{"grant": s.grantView(uid, s.App.UserGrant(uid))})
}

// grantReset 清零已用量（保留档位与总量）
func (s *Server) grantReset(w http.ResponseWriter, r *http.Request) {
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
	if s.App.UserGrant(uid) == nil {
		apiErr(w, "该用户没有额外额度", 404)
		return
	}
	if err := s.App.GrantResetUsed(uid); err != nil {
		apiErr(w, "清零失败", 500)
		return
	}
	apiOK(w, map[string]any{"grant": s.grantView(uid, s.App.UserGrant(uid))})
}

// grantDel 彻底收回额外额度
func (s *Server) grantDel(w http.ResponseWriter, r *http.Request) {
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
	if err := s.App.GrantDelete(uid); err != nil {
		apiErr(w, "收回失败", 500)
		return
	}
	apiOK(w, map[string]any{})
}
