// 额度包入参的解析与校验，从 adminusergrant.go 拆出。
//
// 为什么单独成文件：adminusergrant.go 加完 kind 字段后 275 行，超 240 死线。
// 拆分依据是职责——那个文件管「路由分发 + 增删改」，本文件只管
// 「把前端传来的 JSON 变成一个合法的 Grant」，后者是纯校验逻辑，
// 与 HTTP 写响应之外的任何东西都无关，单独放也更容易逐条对照安全规则。
//
// 安全边界（全部服务端独立校验，不信任前端）：
//   - tier_mask 只接受 0..15（bit0-3 四档），超范围**拒绝**而不是截断
//   - token_limit 不得为负且不超过 1e12，有效期天数钳到 0..3650
//   - kind 只接受 gift/paid，其余一律回落 gift（不提升限速）
package httpsrv

import (
	"net/http"
	"strings"
	"time"

	"aiapigo/internal/app"
	"aiapigo/internal/app/usergrant"
)

// grantTokenLimitMax 单个额度包的 token 上限（1 万亿）
//
// 与商品额度包的 productTokenMax（1000 亿）同一量级：真实套餐比它小两个数量级，
// 设上限只为挡住手滑多打的零与 int64 边界值。
const grantTokenLimitMax int64 = 1_000_000_000_000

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
	// 上限 1e12（1 万亿 token）：与商品额度包 productTokenMax（1000 亿）同一量级，
	// 只挡住「手滑多打几个零」与 int64 边界值——没有上限等于发放无限额度。
	if int64(tokenLimit) > grantTokenLimitMax {
		apiErr(w, "token 额度不能超过 1000000000000", 400)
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

	// 额度包类型：前端不传时按赠送处理（与列默认值 'gift' 一致）。
	//
	// 为什么默认赠送而不是付费：默认付费等于「谁发额度谁就送提速」，
	// 而赠送包的本意正是「给模型权限但不提速」。管理员要给付费包
	// 必须显式选，这是刻意的摩擦——它是钱相关的东西。
	kind := usergrant.NormalizeGrantKind(strOf(body, "kind"))

	return &usergrant.Grant{
		UserID:     uid,
		TierMask:   mask,
		TokenLimit: int64(tokenLimit),
		DeductMode: deductMode,
		Kind:       kind,
		ExpireAt:   expireAt,
	}, true
}
