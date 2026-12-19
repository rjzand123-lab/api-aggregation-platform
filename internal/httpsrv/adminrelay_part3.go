// 本文件由 adminrelay.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"strings"
)

// adminRelayWbProbeEffort wb_probe_effort 路由分支（从 adminRelay 拆出）
// ownerUID 可选：用户端调用时传入当前用户 ID，用于校验 source_id 归属
func (s *Server) adminRelayWbProbeEffort(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	// 先解析 body（relayCredential 会读取请求体，这里必须先取出来，
	// 否则 body 被消费后第二次读不到 model 字段）
	var body map[string]any
	if msg := decodeBodyInto(r, &body); msg != "" {
		apiErr(w, msg, 400)
		return
	}
	model := strings.TrimSpace(strOf(body, "model"))
	if model == "" {
		apiErr(w, "缺少模型名", 400)
		return
	}
	// 凭据来源：内联 credential 或 source_id（与 PHP wb_cred_from_request 一致）
	var plain string
	if c := strings.TrimSpace(strOf(body, "credential")); c != "" {
		plain = c
	} else if sid := appInt(body, "source_id"); sid > 0 {
		// 2026-12-19 审查修复：用户端必须校验源归属，不能凭任意 source_id 解密他人凭据
		if uid := uidOf(ownerUID); uid > 0 {
			if _, ok := s.relaySourceFor(sid, uid); !ok {
				apiErr(w, "渠道不存在或无权操作", 400)
				return
			}
		}
		row, err := s.App.DB.QueryRow(
			"SELECT key_value FROM source_keys WHERE source_id = ? AND enabled = 1 ORDER BY id ASC LIMIT 1", sid)
		if err != nil || row == nil {
			apiErr(w, "该源没有可用的上游凭据", 400)
			return
		}
		plain = s.App.KeyDecrypt(strOf(row, "key_value"))
		if plain == "" {
			apiErr(w, "凭据解密失败（.keys/enc.key 不可用或数据损坏）", 400)
			return
		}
	} else {
		apiErr(w, "缺少凭据：请提供 credential（凭据 JSON）或 source_id（已保存的源）", 400)
		return
	}
	cred := app.WorkBuddyParseCredential(plain)
	if cred == nil {
		apiErr(w, "凭据无法解析，请重新登录或粘贴凭据 JSON", 400)
		return
	}
	res := s.App.WorkBuddyProbeEffort(cred, model)
	apiOK(w, res)
}

// adminRelayTraeProbe trae_probe 路由分支（从 adminRelay 拆出）
func (s *Server) adminRelayTraeProbe(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	plain, keyID, msg := s.relayCredentialWithKey(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	// 走 Resolve：过期凭据先续期再执行（2026-12-11）。后台「查积分/签到/
	// 测试模型」是最常用的人工入口，用 Parse 会让过期账号每次都报错。
	cred := s.App.TraeResolveCredential(plain, keyID)
	if cred == nil {
		apiErr(w, "Trae 凭据不完整：需要 token / gateway / appId", 400)
		return
	}
	if e := app.TraeCredentialError(cred); e != "" {
		apiErr(w, e, 400)
		return
	}
	res := s.App.TraeProbeModels(cred)
	if !res.OK {
		apiErr(w, "获取模型失败："+res.Error, 400)
		return
	}
	apiOK(w, map[string]any{"models": res.Models, "url": res.URL})
}

// adminRelayTraeCredits trae_credits 路由分支（从 adminRelay 拆出）
func (s *Server) adminRelayTraeCredits(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	plain, keyID, msg := s.relayCredentialWithKey(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	// 走 Resolve：过期凭据先续期再执行（2026-12-11）。后台「查积分/签到/
	// 测试模型」是最常用的人工入口，用 Parse 会让过期账号每次都报错。
	cred := s.App.TraeResolveCredential(plain, keyID)
	if cred == nil {
		apiErr(w, "Trae 凭据不完整", 400)
		return
	}
	res := s.App.TraeFetchCredits(cred)
	if !res.OK {
		apiErr(w, "查询积分失败："+res.Error, 400)
		return
	}
	// 字段对齐 PHP api/admin-routes/trae.php 的 trae_credits 返回
	apiOK(w, map[string]any{
		"total":            res.Total,
		"consumed":         res.Consumed,
		"remain":           res.Remain,
		"ratio":            res.Ratio,
		"isCreditsBilling": res.IsCreditsBilling,
		"unlimited":        false,
		"message":          res.Message,
	})
}

// adminRelayTraeCheckin trae_checkin 路由分支（从 adminRelay 拆出）
func (s *Server) adminRelayTraeCheckin(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	plain, keyID, msg := s.relayCredentialWithKey(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	// 走 Resolve：过期凭据先续期再执行（2026-12-11）。后台「查积分/签到/
	// 测试模型」是最常用的人工入口，用 Parse 会让过期账号每次都报错。
	cred := s.App.TraeResolveCredential(plain, keyID)
	if cred == nil {
		apiErr(w, "Trae 凭据不完整", 400)
		return
	}
	res := s.App.TraeCheckin(cred)
	if !res.OK {
		apiErr(w, res.Message, 400)
		return
	}
	apiOK(w, map[string]any{"message": res.Message})
}

// adminRelayTraeRates trae_rates 路由分支（从 adminRelay 拆出）
func (s *Server) adminRelayTraeRates(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	plain, keyID, msg := s.relayCredentialWithKey(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	// 走 Resolve：过期凭据先续期再执行（2026-12-11）。后台「查积分/签到/
	// 测试模型」是最常用的人工入口，用 Parse 会让过期账号每次都报错。
	cred := s.App.TraeResolveCredential(plain, keyID)
	if cred == nil {
		apiErr(w, "Trae 凭据不完整", 400)
		return
	}
	res := s.App.TraeFetchRatesMap(cred, app.TraeCatalogFunctions(cred))
	if len(res.Map) == 0 {
		msg := res.Error
		if msg == "" {
			msg = "倍率注册表没有返回任何模型"
		}
		apiErr(w, msg, 400)
		return
	}
	// 字段对齐 PHP api/admin-routes/trae-billing.php 的 trae_rates
	apiOK(w, map[string]any{
		"count":   len(res.Map),
		"rates":   res.Map,
		"url":     res.URL,
		"message": "已获取 " + app.Itoa(len(res.Map)) + " 个模型的倍率（×0 表示当前免费，越低越便宜）",
	})
}
