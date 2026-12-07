// 本文件由 adminrelayproviders.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"log"
	"net/http"
	"strings"
)

// adminRelayProvidersGeminicliCredsCheck geminicli_creds_check 路由分支（从 adminRelayProviders 拆出）
func (s *Server) adminRelayProvidersGeminicliCredsCheck(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	plain, keyID, msg := s.relayCredentialWithKey(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	c := app.GeminiParseCredential(plain)
	if c == nil {
		apiOK(w, map[string]any{
			"ok": false, "project": "", "expires_in": 0,
			"error": "凭据不是合法的 oauth_creds.json：需含 access_token 或 refresh_token",
		})
		return
	}
	res := s.App.GeminiRefreshToken(c)
	if !res.OK || res.Credential == nil {
		apiOK(w, map[string]any{
			"ok": false, "project": "", "expires_in": 0,
			"error":         res.Error,
			"upstream_http": res.HTTP,
			"upstream_body": app.TruncRunes(res.Body, 1200),
		})
		return
	}
	fresh := res.Credential
	s.App.GeminiPersistCredential(fresh, keyID)
	proj := s.App.GeminiLoadCodeAssist(fresh)
	expiresIn := 0
	if remain := (fresh.ExpiresAtMs - app.NowMs()) / 1000; remain > 0 {
		expiresIn = int(remain)
	}
	if !proj.OK {
		apiOK(w, map[string]any{
			"ok": false, "project": "", "expires_in": expiresIn,
			"error":         proj.Error,
			"token_prefix":  app.GeminiTokenPrefix(fresh.AccessToken),
			"upstream_http": proj.HTTP,
			"upstream_body": app.TruncRunes(proj.Body, 1200),
		})
		return
	}
	apiOK(w, map[string]any{
		"ok":           true,
		"project":      proj.Project,
		"expires_in":   expiresIn,
		"error":        "",
		"token_prefix": app.GeminiTokenPrefix(fresh.AccessToken),
		"has_refresh":  fresh.RefreshToken != "",
		"message":      "凭据可用：已成功续期并发现项目号，直接保存即可（首次转发会自动回写项目号）",
	})
}

// adminRelayProvidersGeminicliProbe geminicli_probe 路由分支（从 adminRelayProviders 拆出）
func (s *Server) adminRelayProvidersGeminicliProbe(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	plain, keyID, msg := s.relayCredentialWithKey(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	res := s.App.GeminiProbeModels(map[string]any{}, plain, keyID)
	if !res.OK {
		apiErr(w, res.Error, 400)
		return
	}
	apiOK(w, map[string]any{
		"ok":      true,
		"count":   res.Count,
		"models":  res.Models,
		"source":  "static",
		"message": "Gemini CLI 目录为静态列表（Code Assist 无公开模型接口），已用凭据完成连通性校验",
	})
}

// adminRelayProvidersIflowProbe iflow_probe 路由分支（从 adminRelayProviders 拆出）
func (s *Server) adminRelayProvidersIflowProbe(w http.ResponseWriter, r *http.Request) {
	// iFlow 无 OAuth，凭据就是裸 Key；没有凭据时用渠道专属文案（与 PHP 一致），
	// 不要落到通用的「请提供 credential / source_id」提示。
	body, berr := decodeJSONBody(r)
	if berr != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	plain := strings.TrimSpace(strOf(body, "credential"))
	if plain == "" {
		plain = strings.TrimSpace(firstOf(body, "api_key", "apiKey"))
	}
	if plain == "" {
		apiErr(w, "缺少 iFlow API Key：请先在「密钥」框填写控制台签发的 Key", 400)
		return
	}
	cred := app.IFlowParseCredential(plain)
	if cred == nil {
		apiErr(w, "iFlow API Key 格式不正确：请填写裸 Key，或粘贴 {\"apiKey\":\"...\"} JSON", 400)
		return
	}
	res := s.App.IFlowRemoteModels(cred.APIKey, false)
	if !res.OK {
		// 失败日志只用前 4 位 + 长度，绝不打印明文
		log.Printf("iflow_probe failed key=%s err=%s", app.IFlowMaskKey(cred.APIKey), res.Error)
		apiErr(w, res.Error, 400)
		return
	}
	// apiOK 统一加顶层 ok，这里只放业务数据
	apiOK(w, map[string]any{
		"count": res.Count, "models": res.Models, "source": res.Source,
	})
}

// adminRelayProvidersKiroDeviceStart kiro_device_start 路由分支（从 adminRelayProviders 拆出）
func (s *Server) adminRelayProvidersKiroDeviceStart(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if msg := decodeBodyInto(r, &body); msg != "" {
		apiErr(w, msg, 400)
		return
	}
	// use_proxy 开关：设备码暂存通过 settings 表，无需代理开关（对齐 PHP 默认不传该参数）
	data, errMsg := s.App.KiroDeviceStart()
	if errMsg != "" {
		apiErr(w, errMsg, 400)
		return
	}
	apiOK(w, data)
}
