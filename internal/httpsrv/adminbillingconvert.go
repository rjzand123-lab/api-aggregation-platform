// 管理端「赠送额 ↔ 充值额 互转」路由（route=balance_convert，2026-11-27 新增）
//
// 从 adminbilling.go 拆出：该文件已接近 200 行硬上限，转换是独立业务单元。
//
// 契约（与 static/js/admin-user-billing-convert.js 一一对应）：
//
//	入参 {uid, direction, amount, expire_days, remark}
//	  direction   grant_to_topup | topup_to_grant
//	  amount      0 = 全部可转金额（前端默认填满），>0 = 部分转换
//	  expire_days 仅 topup_to_grant 需要（>0）
//	出参 {amount, direction, balance, granted, topped_up, grant_before, topup_before}
//
// 权限：管理端路由（adminRoutes 白名单 + 管理端会话），无需额外判定。
package httpsrv

import (
	"aiapigo/internal/app"
	"errors"
	"net/http"
	"strings"
)

// adminBalanceConvert 赠送额 ↔ 充值额 互转
func (s *Server) adminBalanceConvert(w http.ResponseWriter, r *http.Request, sess *session) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	// 与 balance_adjust 同口径：前端传 uid，兼容其它调用方传 user_id
	uid := appInt(body, "user_id")
	if uid <= 0 {
		uid = appInt(body, "uid")
	}
	if uid <= 0 {
		apiErr(w, "参数错误：缺少用户 ID", 400)
		return
	}

	direction := strings.ToLower(strings.TrimSpace(strOf(body, "direction")))
	amount := floatOfAny(body["amount"])
	if amount < 0 {
		apiErr(w, "参数错误：金额不能为负", 400)
		return
	}
	expireDays := appInt(body, "expire_days")
	remark := strings.TrimSpace(strOf(body, "remark"))
	// 备注限长（流水 remark 列 200 字符），截断而非报错——备注不是关键字段
	if len(remark) > 100 {
		remark = remark[:100]
	}

	res, cerr := s.App.BalanceConvert(uid, direction, amount, expireDays, remark, sess.Name)
	if cerr != nil {
		apiErr(w, convertErrText(cerr), 400)
		return
	}
	apiOK(w, map[string]any{
		"amount":       res.Amount,
		"direction":    res.Direction,
		"balance":      res.Balance,
		"granted":      res.Granted,
		"topped_up":    res.ToppedUp,
		"grant_before": res.GrantBefore,
		"topup_before": res.TopupBefore,
		"expire_days":  res.ExpireDays,
	})
}

// convertErrText 转换错误 → 中文提示（错误收敛：不向前端暴露内部措辞）
func convertErrText(err error) string {
	switch {
	case errors.Is(err, app.ErrConvertNoUser):
		return "用户不存在"
	case errors.Is(err, app.ErrConvertDirection):
		return "未知的转换方向"
	case errors.Is(err, app.ErrConvertAmount):
		return "转换金额必须大于 0"
	case errors.Is(err, app.ErrConvertGrantShort):
		return "可用赠送余额不足（只算未过期的部分）"
	case errors.Is(err, app.ErrConvertTopupShort):
		return "可用充值余额不足"
	case errors.Is(err, app.ErrConvertExpireDays):
		return "充值转赠送必须指定有效期天数"
	case errors.Is(err, app.ErrConvertSameNothing):
		return "没有可转换的金额"
	default:
		return "转换失败，请稍后重试"
	}
}
