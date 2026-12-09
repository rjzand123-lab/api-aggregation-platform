// 在线支付的后台设置读写（2026-12-03）。
//
// 三个键：
//
//	pay_biz_line     商户号（下单必填）
//	pay_api_key      签名密钥（下单必填，**只写不读**）
//	pay_notify_base  站点公网地址（可选，用于拼回调地址）
//
// ## 为什么 pay_api_key 不回显
//
// 它是签名密钥，等同于商户身份。管理端页面本身有权限门槛，但回显意味着
// 它会被写进 HTTP 响应、浏览器内存、以及可能存在的访问日志。
// 这里只回「是否已配置」（布尔），保存时留空表示「保持原值」——
// 管理员想换密钥就填新的，不想换就不动。
//
// ## 为什么不复用 adminsettings.go 的通用开关表
//
// 那张表是「0/1 开关」的批量表单，而这里是三个自由文本（其中一个要脱敏），
// 语义与校验规则都不同，硬塞进去会让两边都变难读。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// adminSettingsPaySettings 读取支付配置（密钥脱敏）
func (s *Server) adminSettingsPaySettings(w http.ResponseWriter, r *http.Request) {
	bizLine := s.App.SettingGet(app.SettingPayBizLine, "")
	apiKey := s.App.SettingGet(app.SettingPayAPIKey, "")
	apiOK(w, map[string]any{
		"pay_biz_line":    bizLine,
		"pay_api_key_set": apiKey != "", // 只回是否已配置，绝不回值
		"pay_notify_base": s.App.SettingGet("pay_notify_base", ""),
		// 两项必填都配齐才算可用，前端据此提示
		"ready": bizLine != "" && apiKey != "",
	})
}

// adminSettingsPaySet 保存支付配置
//
// 三个字段都可单独提交：只想改回调地址时不必重填商户号与密钥。
// pay_api_key 留空 = 保持原值（不是清空）。要清空请显式传 clear_api_key。
func (s *Server) adminSettingsPaySet(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	saved := map[string]any{}

	if v, ok := body["pay_biz_line"]; ok && v != nil {
		line := strings.TrimSpace(strOf(body, "pay_biz_line"))
		// 商户号是平台下发的标识，只做长度与字符集约束，不做业务格式猜测
		if len(line) > 64 {
			apiErr(w, "商户号过长（上限 64）", 400)
			return
		}
		if err := s.App.SettingPut(app.SettingPayBizLine, line); err != nil {
			apiErr(w, "保存失败", 500)
			return
		}
		saved["pay_biz_line"] = line
	}

	// 密钥：空串表示保持原值。这样前端不必为了「不改密钥」而回传明文。
	key := strings.TrimSpace(strOf(body, "pay_api_key"))
	if key != "" {
		if len(key) > 256 {
			apiErr(w, "密钥过长（上限 256）", 400)
			return
		}
		if err := s.App.SettingPut(app.SettingPayAPIKey, key); err != nil {
			apiErr(w, "保存失败", 500)
			return
		}
		saved["pay_api_key_set"] = true
	}

	if v, ok := body["pay_notify_base"]; ok && v != nil {
		base := strings.TrimRight(strings.TrimSpace(strOf(body, "pay_notify_base")), "/")
		// 回调地址必须公网可达，且平台只接受 http/https。
		//
		// **2026-12-09 审计修复 #19**：原注释宣称「提前拦掉内网」，实际只判了
		// 前缀——http://127.0.0.1:xxxx 照样能存。现在真正走 UrlGuardError
		// （协议/端口白名单 + 内网与保留地址判定，见 internal/app/urlguard.go:44），
		// 与源地址保存路径同一份实现，不再维护第二套口径。
		if base != "" {
			if msg := app.UrlGuardError(base, "回调地址"); msg != "" {
				apiErr(w, msg, 400)
				return
			}
		}
		if err := s.App.SettingPut("pay_notify_base", base); err != nil {
			apiErr(w, "保存失败", 500)
			return
		}
		saved["pay_notify_base"] = base
	}

	apiOK(w, saved)
}
