// 本文件由 adminrelay.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"
)

// adminRelayWbCredits wb_credits 路由分支（从 adminRelay 拆出）
func (s *Server) adminRelayWbCredits(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	// 先解析 body：relayCredential 会消费请求体，之后再读就拿不到 source_id 了
	var body map[string]any
	if msg := decodeBodyInto(r, &body); msg != "" {
		apiErr(w, msg, 400)
		return
	}
	plain := strings.TrimSpace(strOf(body, "credential"))
	sid := appInt(body, "source_id")
	if plain == "" {
		if sid <= 0 {
			apiErr(w, "缺少凭据：请提供 credential（凭据 JSON）或 source_id（已保存的源）", 400)
			return
		}
		// 已保存的源：按 account_key 定位具体账号，否则退回第一把密钥
		keys := s.App.SourceKeysEnabled(sid)
		want := strings.TrimSpace(strOf(body, "account_key"))
		for _, k := range keys {
			p := s.App.KeyDecrypt(strOf(k, "key_value"))
			if p == "" {
				continue
			}
			if want == "" || app.RelayAccountKey("workbuddy", p) == want {
				plain = p
				break
			}
		}
		if plain == "" {
			apiErr(w, "该源没有可用的上游凭据", 400)
			return
		}
	}
	res := s.App.WorkBuddyFetchCredits(plain)
	if !res.OK {
		apiErr(w, "查询积分失败："+res.Error, 400)
		return
	}
	// 返回账号标识与套餐明细，并把结果写进 relay_account_state：
	// 不写库的话，弹窗关掉再打开积分就是空的（前端只改了内存）。
	acctKey := app.RelayAccountKey("workbuddy", plain)
	totalCap := 0.0
	for _, acc := range res.Accounts {
		if v, ok := acc["capacity"].(float64); ok && strOf(acc, "unit") == "credits" {
			totalCap += v
		}
	}
	// source_id 可能没有（弹窗里尚未保存的新源）：有则写库，没有就只返回结果
	if sid > 0 && acctKey != "" {
		fields := map[string]any{
			"protocol":       "workbuddy",
			"credits_at":     time.Now().Unix(),
			"credits_error":  "",
			"credits_remain": res.Total,
		}
		if totalCap > 0 {
			fields["credits_total"] = totalCap
		}
		// 套餐明细一并落库：否则关掉弹窗再打开，「查积分」只剩合计数字
		if len(res.Accounts) > 0 {
			if b, jerr := json.Marshal(res.Accounts); jerr == nil {
				fields["credits_packages"] = string(b)
			}
		}
		if e := s.App.RelayStateUpsert(sid, acctKey, fields); e != nil {
			log.Printf("wb_credits: 保存积分失败 source=%d key=%s: %v", sid, acctKey, e)
		}
	}
	apiOK(w, map[string]any{
		"total":           res.Total,
		"remain":          res.Total,
		"resource_points": res.ResourceTotal,
		"accounts":        res.Accounts,
		// packages 与统一路由（relay_credits_refresh）同名同构，
		// 前端只需认一套字段名，不必按路由分支
		"packages":    res.Accounts,
		"account_key": acctKey,
	})
}

// adminRelayWbCheckin wb_checkin 路由分支（从 adminRelay 拆出）
func (s *Server) adminRelayWbCheckin(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	_, plain, msg := s.relayCredential(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	res := s.App.WorkBuddyCheckin(plain)
	if !res.OK {
		apiErr(w, res.Message, 400)
		return
	}
	apiOK(w, map[string]any{"message": res.Message, "status": res.Status})
}

// adminRelayWbLoginStart wb_login_start 路由分支（从 adminRelay 拆出）
func (s *Server) adminRelayWbLoginStart(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if msg := decodeBodyInto(r, &body); msg != "" {
		apiErr(w, msg, 400)
		return
	}
	region := strOf(body, "region")
	if region != "global" {
		region = "cn"
	}
	data, errMsg := s.App.WorkBuddyLoginStart(region)
	if errMsg != "" {
		apiErr(w, "发起登录失败："+errMsg, 400)
		return
	}
	apiOK(w, data)
}

// adminRelayWbLoginPoll wb_login_poll 路由分支（从 adminRelay 拆出）
func (s *Server) adminRelayWbLoginPoll(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if msg := decodeBodyInto(r, &body); msg != "" {
		apiErr(w, msg, 400)
		return
	}
	state := strings.TrimSpace(strOf(body, "state"))
	if state == "" {
		apiErr(w, "缺少 state", 400)
		return
	}
	region := strOf(body, "region")
	if region != "global" {
		region = "cn"
	}
	res := s.App.WorkBuddyLoginPoll(state, region)
	switch strOf(res, "status") {
	case "ready":
		cred, _ := res["credential"].(*app.WorkBuddyCred)
		if cred == nil {
			apiErr(w, "登录失败：凭据解析异常", 400)
			return
		}
		// 只回传登录必需信息 + 凭据 JSON，不回显 token 片段
		apiOK(w, map[string]any{
			"status":      "ready",
			"nickname":    strOf(res, "nickname"),
			"uid":         cred.UID,
			"domain":      cred.Domain,
			"has_refresh": cred.RefreshToken != "",
			"credential":  app.WorkBuddySerializeCredential(cred),
		})
	case "waiting":
		apiOK(w, map[string]any{"status": "waiting"})
	default:
		apiErr(w, "登录失败："+strOf(res, "error"), 400)
	}
}
