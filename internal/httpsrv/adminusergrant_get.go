// 管理端「读某用户的额度批次」接口（2026-12-07 从 adminusergrant.go 拆出）。
//
// 拆分依据是职责：那边管「增删改」（每一次都要落后台审计），本文件只管
// 一次只读的读接口（列表 + 前端需要的档位/扣费模式字典）。加完三处审计后
// adminusergrant.go 到了 214 行，超过 200 行目标线，按职责拆而不是删注释。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
	"aiapigo/internal/app/usergrant"
)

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
		"grant":      s.grantView(uid, s.App.UserGrantSet(uid)),
		"batches":    s.grantBatchesView(uid),
		"level":      appInt(user, "level"),
		"level_name": app.LevelName(appInt(user, "level")),
		// 该等级本身的档位掩码：前端据此把「本来就有」的档位置灰，
		// 只让管理员勾选「额外」那几档，避免误以为赠送了更多权限
		"base_mask": app.UserAllowedTierMask(s.App.KeyTierLevelOf(appInt(user, "id"))),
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
