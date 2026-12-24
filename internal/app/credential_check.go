// 按协议分派的凭据完整性校验；请求构造仍由 BuildRequest 按协议分派。
package app

import "strings"

// credentialChecker 单协议凭据完整性校验函数；返回空串表示可用。
type credentialChecker func(plain string) string

// credentialCheckers 协议 → 凭据校验分派表。键集合由 protocol_single_source_test 锁定
// 与 proto 注册表中参与凭据校验的协议一致，新增协议时两处同步。
var credentialCheckers = map[string]credentialChecker{
	"trae":       checkTraeCredential,
	"workbuddy":  checkWorkBuddyCredential,
	"kiro":       checkKiroCredential,
	"gemini-cli": checkGeminiCredential,
	"qwen-code":  checkQwenCredential,
	"iflow":      checkIFlowCredential,
	"qoder":      checkQoderCredential,
	"doubao":     DoubaoCredentialError,
	"alipay":     AlipayCredentialError,
}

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
	if check, ok := credentialCheckers[protocol]; ok {
		return check(plain)
	}
	return ""
}

func checkTraeCredential(plain string) string {
	if TraeParseCredential(plain) == nil {
		return "Trae 凭据不完整：需要 token / gateway / appId（请重新扫码登录或上传 storage.json）"
	}
	if cred := TraeParseCredential(plain); cred != nil {
		if e := TraeCredentialError(cred); e != "" {
			return e
		}
	}
	return ""
}

func checkWorkBuddyCredential(plain string) string {
	if WorkBuddyParseCredential(plain) == nil {
		return "WorkBuddy 凭据不完整：需要 accessToken（可粘贴登录态 JSON）"
	}
	return ""
}

func checkKiroCredential(plain string) string {
	if KiroParseCredential(plain) == nil {
		return "Kiro 凭据不完整：需要 clientId / clientSecret / accessToken / refreshToken（请重新做设备码登录）"
	}
	return ""
}

func checkGeminiCredential(plain string) string {
	if GeminiParseCredential(plain) == nil {
		return "Gemini CLI 凭据不完整：需要 access_token（请粘贴 oauth_creds.json 内容）"
	}
	return ""
}

func checkQwenCredential(plain string) string {
	cred := QwenParseCredential(plain)
	if cred == nil || strings.TrimSpace(cred.AccessToken) == "" {
		return "Qwen Code 凭据不完整：需要 accessToken（请重新做设备码登录）"
	}
	return ""
}

func checkIFlowCredential(plain string) string {
	if IFlowParseCredential(plain) == nil {
		return "iFlow 凭据不可用：请填写有效 API Key"
	}
	return ""
}

func checkQoderCredential(plain string) string {
	cred := QoderParseCredential(plain)
	if cred == nil || strings.TrimSpace(cred.UID) == "" {
		return "Qoder 凭据不完整：需要 token / uid（请重新做 PAT 登录）"
	}
	return ""
}
