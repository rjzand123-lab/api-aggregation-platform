// 按协议分派的凭据完整性校验。
//
// 为什么需要（2026-11-26）：管理端「账号行测试」此前一律套 Trae 的校验规则
// （TraeParseCredential 要求 token / gateway / appId）。于是 workbuddy、
// qoder、kiro、gemini-cli、qwen-code、iflow 这 6 个协议的账号点测试，
// 全部回「Trae 凭据不完整：需要 token / gateway / appId」——
// 报错内容与渠道毫不相干，是「测试按钮千奇百怪」的头号来源。
//
// 本函数只做「凭据能不能解析成该协议需要的字段」这一件事，不构造请求、
// 不发网络。真正的请求构造仍由 BuildRequest 按协议分派（单一来源）。
//
// 关联：internal/app/upstream_part2.go（BuildRequest 的协议分派）、
// internal/httpsrv/adminrelay-trae-test.go（调用方）。
package app

import "strings"

// CredentialError 校验某协议的凭据完整性
//
// 返回空串表示凭据可用；非空为可直接展示给管理员的中文原因。
// 未知协议不做校验（交给 BuildRequest 报它自己的错，避免两处口径不一致）。
func CredentialError(protocol, plain string) string {
	protocol = strings.ToLower(strings.TrimSpace(protocol))
	plain = strings.TrimSpace(plain)
	if plain == "" {
		return "该行还没有填写凭据"
	}

	switch protocol {
	case "trae":
		if TraeParseCredential(plain) == nil {
			return "Trae 凭据不完整：需要 token / gateway / appId（请重新扫码登录或上传 storage.json）"
		}
		if cred := TraeParseCredential(plain); cred != nil {
			if e := TraeCredentialError(cred); e != "" {
				return e
			}
		}

	case "workbuddy":
		if WorkBuddyParseCredential(plain) == nil {
			return "WorkBuddy 凭据不完整：需要 accessToken（可粘贴登录态 JSON）"
		}

	case "qoder":
		cred := QoderParseCredential(plain)
		if cred == nil || strings.TrimSpace(cred.UID) == "" {
			return "Qoder 凭据不完整：需要 token / uid（请重新做 PAT 登录）"
		}

	case "kiro":
		if KiroParseCredential(plain) == nil {
			return "Kiro 凭据不完整：需要 clientId / clientSecret / accessToken / refreshToken（请重新做设备码登录）"
		}

	case "gemini-cli":
		if GeminiParseCredential(plain) == nil {
			return "Gemini CLI 凭据不完整：需要 access_token（请粘贴 oauth_creds.json 内容）"
		}

	case "qwen-code":
		cred := QwenParseCredential(plain)
		if cred == nil || strings.TrimSpace(cred.AccessToken) == "" {
			return "Qwen Code 凭据不完整：需要 accessToken（请重新做设备码登录）"
		}

	case "iflow":
		if IFlowParseCredential(plain) == nil {
			return "iFlow 凭据不可用：请填写有效 API Key"
		}

	case "doubao":
		return DoubaoCredentialError(plain)
	}
	return ""
}
