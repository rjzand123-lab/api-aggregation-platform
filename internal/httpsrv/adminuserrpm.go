// 后台：用户级「免限速」开关（2026-12-06）。
//
// ## 为什么需要单独一个路由
//
// 限速只由用户等级决定（免费/付费两级）。运营号、内部测试号、贡献者
// 号需要完全不受限，但它们与普通用户同为「付费」等级——把整个付费档
// 改成不限会让所有付费用户一起失去保护。所以需要一个账号级开关。
//
// ## 为什么改完要清密钥缓存
//
// 限速判定读的是 Client.User（鉴权时随密钥一起缓存的 users 行），
// 不清缓存的话标记要等密钥缓存 TTL 到期才生效，管理员会以为没改成功。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
)

// adminUsersUserSetRPMUnlimited user_set_rpm_unlimited 路由分支
//
// body：{"id": 3, "unlimited": 1}
func (s *Server) adminUsersUserSetRPMUnlimited(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	uid := appInt(body, "id")
	if uid <= 0 {
		apiErr(w, "用户 id 无效", 400)
		return
	}
	// 只接受 0/1：其他值一律当 0（关闭）。
	// 方向安全——脏值不会意外给某人开白名单。
	v := 0
	if app.BoolToIntVal(body["unlimited"]) == 1 {
		v = 1
	}
	affected, _, err := s.App.DB.Exec(
		"UPDATE users SET rpm_unlimited = ? WHERE id = ?", v, uid)
	if err != nil {
		apiErr(w, "更新失败", 500)
		return
	}
	if affected == 0 {
		apiErr(w, "用户不存在", 400)
		return
	}
	// 限速判定读的是缓存的 Client.User，必须清掉才即时生效
	s.App.CacheClear("keys")
	apiOK(w, map[string]any{"id": uid, "rpm_unlimited": v})
}
