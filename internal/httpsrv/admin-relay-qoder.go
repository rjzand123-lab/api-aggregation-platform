// Qoder 反代渠道的专属管理员路由（protocol=qoder）。
//
// PAT 登录、模型目录、额度、签到、媒体能力、网页授权与高级设置。
// 读库内凭据的路由经 relayCredentialWithKey / relayCredentialForBody 做归属校验；
// 用户端调用按 ownerUID 脱敏失败文案。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// adminRelayProvidersQoderPatLogin qoder_pat_login
func (s *Server) adminRelayProvidersQoderPatLogin(w http.ResponseWriter, r *http.Request) {
	s.adminRelayProvidersQoderPatLoginForOwner(w, r, 0)
}

// adminRelayProvidersQoderPatLoginForOwner PAT 登录（用户端失败只回脱敏文案）
func (s *Server) adminRelayProvidersQoderPatLoginForOwner(w http.ResponseWriter, r *http.Request, ownerUID int) {
	var body map[string]any
	if msg := decodeBodyInto(r, &body); msg != "" {
		apiErr(w, msg, 400)
		return
	}
	pat := strings.TrimSpace(strOf(body, "pat"))
	if pat == "" {
		apiErr(w, "请填写 Qoder PAT（pt- 开头）", 400)
		return
	}
	region := app.NormalizeQoderRegion(strOf(body, "region"))
	res := s.App.QoderExchangePAT(pat, region)
	if !res.OK {
		msg := res.Error
		if ownerUID > 0 {
			msg = "PAT 登录失败，请检查令牌或稍后重试"
		}
		apiErr(w, msg, 400)
		return
	}
	c := res.Credential
	prefix := c.Token + "…"
	if len(c.Token) > 6 {
		prefix = c.Token[:6] + "…"
	}
	apiOK(w, map[string]any{
		"credential":    app.QoderSerializeCredential(c),
		"uid":           c.UID,
		"token_prefix":  prefix,
		"expires_at_ms": c.ExpiresAtMs,
		"has_refresh":   c.RefreshToken != "",
		"message":       "Qoder 凭据已生成，请粘贴到「密钥」框保存",
	})
}

// adminRelayProvidersQoderProbe qoder_probe：拉模型目录
func (s *Server) adminRelayProvidersQoderProbe(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	plain, keyID, msg := s.relayCredentialWithKey(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	res := s.App.QoderProbeModels(map[string]any{}, plain, keyID)
	if !res.OK {
		apiErr(w, relayProbeUserMsg(ownerUID, res.Error), 400)
		return
	}
	apiOK(w, map[string]any{"count": res.Count, "models": res.Models})
}

// adminRelayProvidersQoderCredits qoder_credits：额度（主额度 + 加油包合并账）
func (s *Server) adminRelayProvidersQoderCredits(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	plain, keyID, msg := s.relayCredentialWithKey(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	res := s.App.QoderFetchCredits(plain, keyID)
	if !res.OK {
		apiErr(w, relayProbeUserMsg(ownerUID, "查询额度失败："+res.Error), 400)
		return
	}
	apiOK(w, map[string]any{
		"remain":   res.Remain,
		"total":    res.Total,
		"consumed": res.Consumed,
		"ratio":    res.Ratio,
		"message":  res.Message,
	})
}

// adminRelayProvidersQoderCheckin qoder_checkin：每日活动领取
func (s *Server) adminRelayProvidersQoderCheckin(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	plain, keyID, msg := s.relayCredentialWithKey(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	res := s.App.QoderClaimCampaign(plain, keyID)
	switch res.State {
	case "success", "claimed", "already", "unsupported":
		apiOK(w, map[string]any{"state": res.State, "message": relayProbeUserMsg(ownerUID, res.Message)})
	default:
		apiErr(w, relayProbeUserMsg(ownerUID, res.Message), 400)
	}
}

// adminRelayQoderSettings relay_qoder_settings：历史思考保留 + 排队等待上限
func (s *Server) adminRelayQoderSettings(w http.ResponseWriter, r *http.Request, body map[string]any) {
	if len(body) == 0 {
		apiOK(w, map[string]any{
			"preserve_thinking": s.App.SettingInt(app.QoderPreserveThinkingKey, 1) != 0,
			"queue_max_wait":    s.App.SettingInt(app.QoderQueueMaxWaitKey, 600),
		})
		return
	}
	if v, ok := body["preserve_thinking"]; ok {
		flag := 0
		if b, ok := v.(bool); ok && b {
			flag = 1
		}
		if err := s.App.SettingPut(app.QoderPreserveThinkingKey, app.Itoa(flag)); err != nil {
			serverErr(w, r, "relay_qoder_settings", "保存失败，请稍后重试", err)
			return
		}
	}
	if v, ok := body["queue_max_wait"]; ok {
		sec := appInt(map[string]any{"v": v}, "v")
		if sec < 30 || sec > 3600 {
			apiErr(w, "排队等待上限需在 30 到 3600 秒之间", 400)
			return
		}
		if err := s.App.SettingPut(app.QoderQueueMaxWaitKey, app.Itoa(sec)); err != nil {
			serverErr(w, r, "relay_qoder_settings", "保存失败，请稍后重试", err)
			return
		}
	}
	apiOK(w, map[string]any{
		"preserve_thinking": s.App.SettingInt(app.QoderPreserveThinkingKey, 1) != 0,
		"queue_max_wait":    s.App.SettingInt(app.QoderQueueMaxWaitKey, 600),
	})
}

// adminRelayQoderOAuth qoder_oauth_begin / qoder_oauth_poll
func (s *Server) adminRelayQoderOAuth(w http.ResponseWriter, r *http.Request, route string) {
	s.adminRelayQoderOAuthForOwner(w, r, route, 0)
}

// adminRelayQoderOAuthForOwner 按角色分档：用户端只给脱敏失败文案
func (s *Server) adminRelayQoderOAuthForOwner(w http.ResponseWriter, r *http.Request, route string, ownerUID int) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	if route == "qoder_oauth_begin" {
		region := app.NormalizeQoderRegion(strOf(body, "region"))
		url, state, err := s.App.QoderOAuthBegin(region)
		if err != nil {
			msg := err.Error()
			if ownerUID > 0 {
				msg = "发起授权失败，请稍后重试"
			}
			apiErr(w, msg, 400)
			return
		}
		apiOK(w, map[string]any{"url": url, "state": state, "expires_in": 600})
		return
	}
	cred, pending, msg := s.App.QoderOAuthPoll(strings.TrimSpace(strOf(body, "state")))
	if msg != "" {
		if ownerUID > 0 {
			msg = "授权失败，请重新发起"
		}
		apiErr(w, msg, 400)
		return
	}
	if pending || cred == nil {
		apiOK(w, map[string]any{"pending": true})
		return
	}
	apiOK(w, map[string]any{
		"pending":       false,
		"credential":    app.QoderSerializeCredential(cred),
		"uid":           cred.UID,
		"expires_at_ms": cred.ExpiresAtMs,
		"has_refresh":   cred.RefreshToken != "",
		"message":       "Qoder 网页授权成功，请粘贴到「密钥」框保存",
	})
}

// adminRelayQoderWebSearch qoder_web_search
func (s *Server) adminRelayQoderWebSearch(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	s.qoderMediaRoute(w, r, ownerUID, func(plain string, body map[string]any) (any, string) {
		items, errMsg := s.App.QoderWebSearch(plain, strOf(body, "query"))
		return map[string]any{"results": items}, errMsg
	})
}

// adminRelayQoderImageSearch qoder_image_search
func (s *Server) adminRelayQoderImageSearch(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	s.qoderMediaRoute(w, r, ownerUID, func(plain string, body map[string]any) (any, string) {
		items, errMsg := s.App.QoderSearchImages(plain, strOf(body, "query"))
		return map[string]any{"results": items}, errMsg
	})
}

// adminRelayQoderDrawImage qoder_draw_image
func (s *Server) adminRelayQoderDrawImage(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	s.qoderMediaRoute(w, r, ownerUID, func(plain string, body map[string]any) (any, string) {
		url, errMsg := s.App.QoderGenerateImage(plain, strOf(body, "prompt"), strOf(body, "size"))
		return map[string]any{"url": url}, errMsg
	})
}

// adminRelayQoderVideoSubmit qoder_video_submit
func (s *Server) adminRelayQoderVideoSubmit(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	s.qoderMediaRoute(w, r, ownerUID, func(plain string, body map[string]any) (any, string) {
		doc, errMsg := s.App.QoderSubmitVideo(plain, strOf(body, "prompt"), strOf(body, "size"), float64(firstInt(body, "seconds")))
		return doc, errMsg
	})
}

// adminRelayQoderVideoPoll qoder_video_poll
func (s *Server) adminRelayQoderVideoPoll(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	s.qoderMediaRoute(w, r, ownerUID, func(plain string, body map[string]any) (any, string) {
		doc, errMsg := s.App.QoderPollVideo(plain, strOf(body, "task_id"))
		return doc, errMsg
	})
}

// qoderMediaRoute 媒体能力的公共壳：取凭据（含归属校验）→ 调业务 → 回包
func (s *Server) qoderMediaRoute(w http.ResponseWriter, r *http.Request, ownerUID []int, call func(plain string, body map[string]any) (any, string)) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	plain, _, msg := s.relayCredentialForBody(body, uidOf(ownerUID))
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	out, errMsg := call(plain, body)
	if errMsg != "" {
		apiErr(w, relayProbeUserMsg(ownerUID, errMsg), 400)
		return
	}
	apiOK(w, out)
}

// firstInt 取 map 的第一个有效整型字段（媒体路由用）
func firstInt(m map[string]any, keys ...string) int {
	for _, k := range keys {
		if m == nil {
			continue
		}
		switch v := m[k].(type) {
		case float64:
			return int(v)
		case int:
			return v
		case string:
			return app.AtoiSafe(v)
		}
	}
	return 0
}
