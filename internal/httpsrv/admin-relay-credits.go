// 管理端反代积分路由：积分与套餐明细刷新、积分刷新设置。
//
// 从 adminrelayaccount.go 拆出（原文件超 200 行、原 adminRelayAccount 函数超 50 行硬上限）。
package httpsrv

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"

	"aiapigo/internal/app"
)

// truncate 截断字符串到 n 字节（用于写库前的错误信息收敛）
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// adminRelayCreditsSettings 积分刷新设置
func (s *Server) adminRelayCreditsSettings(w http.ResponseWriter, r *http.Request, body map[string]any) {
	// 积分自动刷新间隔的读写（GET 语义用 POST 也一样，避免多一条路由）
	//
	// options：GitHub 上常见的档位（5/10/20/30/60 分钟）+ 自定义秒数。
	// 后端统一存秒，前端只管展示。
	if len(body) == 0 || strOf(body, "interval") == "" {
		apiOK(w, map[string]any{
			"interval": s.App.RelayCreditsTTLSeconds(),
			"options":  []int{300, 600, 1200, 1800, 3600},
		})
		return
	}
	sec := appInt(body, "interval")
	if sec < 60 || sec > 86400 {
		apiErr(w, "刷新间隔需在 1 分钟到 24 小时之间", 400)
		return
	}
	if err := s.App.SettingPut(app.RelayCreditsIntervalKey, app.Itoa(sec)); err != nil {
		serverErr(w, r, "admin_relay_credits", "保存失败，请稍后重试", err)
		return
	}
	apiOK(w, map[string]any{"interval": s.App.RelayCreditsTTLSeconds()})
}

// adminRelayCreditsRefresh 刷新账号积分与套餐明细
//
// ownerUID：0 = 管理端（可操作全局源）；>0 = 用户端（只能操作自己的源）。
//
// 本函数原先直接 `SELECT * FROM api_sources WHERE id = ?`，**没有任何归属校验**——
// 在只服务管理端时无害，一旦开放给用户端就是水平越权（用户 A 传 B 的 source_id
// 即可让 B 的上游账号被刷新、并读到 B 的积分套餐明细）。
func (s *Server) adminRelayCreditsRefresh(w http.ResponseWriter, r *http.Request, body map[string]any, ownerUID int) {
	sid := appInt(body, "source_id")
	accountKey := strings.TrimSpace(strOf(body, "account_key"))
	if sid <= 0 {
		apiErr(w, "缺少 source_id", 400)
		return
	}
	// 归属校验必须在取协议/凭据之前
	owner, ok := s.relaySourceFor(sid, ownerUID)
	if !ok {
		msg, code := relayErrNotFound()
		apiErr(w, msg, code)
		return
	}
	protocol := owner.Protocol
	if !app.RelayAccountSupported(protocol) {
		apiErr(w, "该渠道暂不支持积分查询（"+protocol+"）", 400)
		return
	}
	// 定位要刷新的那个账号：带 account_key 时按它挑密钥，否则退回第一把。
	//
	// 早期实现「永远取第一个启用密钥」，多账号渠道点第二个账号的「刷新积分」
	// 实际刷的是第一个账号，还把结果写到第二个账号的状态行上（数字张冠李戴）。
	// PHP 侧 relay_account_find 是严格按 account_key 匹配的，这里对齐。
	keys := s.App.SourceKeysEnabled(sid)
	if len(keys) == 0 {
		apiErr(w, "该源没有启用的密钥", 400)
		return
	}
	want := strings.TrimSpace(strOf(body, "account_key"))
	var plain string
	var keyID int
	for _, k := range keys {
		p := s.App.KeyDecrypt(strOf(k, "key_value"))
		if p == "" {
			continue
		}
		if want == "" || app.RelayAccountKey(protocol, p) == want {
			plain, keyID = p, intOfAny(k, "id")
			break
		}
	}
	if plain == "" {
		if want != "" {
			apiErr(w, "账号不存在或该渠道不支持积分查询", 404)
			return
		}
		apiErr(w, "凭据解密失败", 400)
		return
	}
	// 各渠道的额度口径差异全部收敛在 app.RelayAccountCredits（单一来源），
	// 这里不再按协议各写一份 switch —— 那样每新增一个渠道就要改两处，
	// 且 qoder 的「主额度 + 加油包」这类口径根本没法在 HTTP 层重复实现。
	res := s.App.RelayAccountCredits(protocol, plain, keyID)
	var errMsg string
	var remain, total, consumed, ratio any
	if !res.OK {
		errMsg = res.Error
	} else {
		remain = res.Remain
		if res.Total != nil {
			total = *res.Total
		}
		if res.Consumed != nil {
			consumed = *res.Consumed
		}
		if res.Ratio != nil {
			ratio = *res.Ratio
		}
	}
	// 写缓存（失败时只写错误，不覆盖上次成功值）
	fields := map[string]any{
		"credits_at":    time.Now().Unix(),
		"credits_error": truncate(errMsg, 255),
	}
	// 只写拿到的数值：nil 会被拼成 '<nil>'，MySQL 报 1366 整条更新失败
	if errMsg == "" {
		if remain != nil {
			fields["credits_remain"] = remain
		}
		if total != nil {
			fields["credits_total"] = total
		}
		if consumed != nil {
			fields["credits_consumed"] = consumed
		}
		if ratio != nil {
			fields["credits_ratio"] = ratio
		}
		// 套餐明细落库：弹窗关掉再打开时「查积分」仍要能看到套餐，
		// 而不是只剩一个合计数字（WorkBuddy 的套餐是分开记账的）
		if len(res.Packages) > 0 {
			if b, jerr := json.Marshal(res.Packages); jerr == nil {
				fields["credits_packages"] = string(b)
			}
		}
	}
	// account_key 必须是与签到一致的派生标识（RelayAccountKey），
	// 不能用 note（人类可读名如「Trae 主账号8935」）——
	// 那样会往状态表里插一条对不上真实账号的孤儿行，签到历史与积分各存一份。
	if accountKey == "" {
		accountKey = app.RelayAccountKey(protocol, plain)
	}
	if accountKey == "" {
		apiErr(w, "无法识别账号标识", 400)
		return
	}
	// 同时写内存里的 protocol（避免 NOT NULL 列缺失导致写入失败）
	if _, ok := fields["protocol"]; !ok {
		fields["protocol"] = protocol
	}
	if err := s.App.RelayStateUpsert(sid, accountKey, fields); err != nil {
		log.Printf("relay_credits_refresh: 保存积分失败 source=%d key=%s: %v", sid, accountKey, err)
	}
	if errMsg != "" {
		apiErr(w, "刷新积分失败："+errMsg, 400)
		return
	}
	apiOK(w, map[string]any{
		"remain":      remain,
		"total":       total,
		"consumed":    consumed,
		"ratio":       ratio,
		"packages":    res.Packages,
		"account_key": accountKey,
	})
}
