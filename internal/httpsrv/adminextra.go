// 补齐的 4 个管理端 / 公开路由：
// 详细决策记录已移入知识库与提交说明。
package httpsrv

import (
	"aiapigo/internal/app"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strings"
)

// maxUploadBytes 上传上限（Trae models 导入允许 64MB，凭据解析 8MB）
const (
	maxCredUpload   = 8 << 20
	maxModelsUpload = 64 << 20
)

// readUploadOrRaw 取上传内容：优先 multipart 文件，其次 JSON/表单里的 raw 字段
//
// 对齐 PHP trae_request_raw()：先看是否 multipart，再看 file，最后看 raw。
func readUploadOrRaw(r *http.Request, maxBytes int64) (data []byte, fileName string, errMsg string) {
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/form-data") {
		// 限制总大小，防内存耗尽
		if err := r.ParseMultipartForm(maxBytes); err != nil {
			return nil, "", "文件上传失败或超过大小上限"
		}
		f, hdr, ferr := r.FormFile("file")
		if ferr == nil {
			defer f.Close()
			if hdr.Size > maxBytes {
				return nil, "", "文件过大（上限 " + app.Itoa(int(maxBytes>>20)) + "MB）"
			}
			b, rerr := io.ReadAll(io.LimitReader(f, maxBytes))
			if rerr != nil {
				return nil, "", "读取上传文件失败"
			}
			return b, hdr.Filename, ""
		}
		if raw := r.FormValue("raw"); raw != "" {
			return []byte(raw), "", ""
		}
		return nil, "", "未收到文件或 raw 内容"
	}

	// JSON 体
	body, rerr := io.ReadAll(io.LimitReader(r.Body, maxBytes))
	if rerr != nil {
		return nil, "", "读取请求体失败"
	}
	if len(body) == 0 {
		return nil, "", "请求体为空"
	}
	var m map[string]any
	if json.Unmarshal(body, &m) == nil {
		if raw := strOf(m, "raw"); raw != "" {
			return []byte(raw), "", ""
		}
	}
	return body, "", ""
}

// handlePublicExtra 公开路由（api/public 全部 4 个）
//
// get_delay_token / sources / models / prices —— 前三者前端首页与代理节点页都在用。
// 这条链路此前完全没实现（整块遗漏），不是「未启用协议」问题。
func (s *Server) handlePublicExtra(w http.ResponseWriter, r *http.Request, route string) {
	switch route {
	case "sources":
		s.publicSources(w, r)
		return
	case "models":
		s.publicModels(w, r)
		return
	case "prices":
		// 公开价格表已下线（2026-11-27）。
// 详细决策记录已移入知识库与提交说明。
		writeJSON(w, 404, map[string]any{"error": "route removed", "hint": "请登录后在个人中心查看模型价格"})
		return
	case "mode":
		// 站点形态（前端据此隐藏注册/余额/价格入口）
		//
		// 只回一个布尔，不回任何运营细节；关闭时与普通站点无差别。
		// 前端在渲染侧边栏/首页前取一次即可，不参与任何鉴权判断
		//（真正的拦截在服务端路由层，前端隐藏只是不给人看入口）。
		apiOK(w, map[string]any{"self_use": s.selfUseShrink(r)})
		return
	case "pay_notify":
		// 支付平台回调：平台服务器直接 POST，既无 cookie 也无 CSRF token，
		// 因此只能挂公开入口。真正的安全边界在 app.HandlePayNotify（验签 +
		// 主动查单 + 幂等入账），不在这里。见 httpsrv/paynotify.go。
		s.payNotify(w, r)
		return
	case "get_delay_token":
		// 继续走下方逻辑
	default:
		writeJSON(w, 404, map[string]any{"error": "unknown route"})
		return
	}
	// Redis 不可用时直接 500（该接口本身依赖 Redis 存令牌）
	if err := s.App.Redis.Ping(); err != nil {
		writeJSON(w, 500, map[string]any{"error": "Redis 不可用"})
		return
	}
	ip := app.ResolveClientIP(r.Header, r.RemoteAddr, s.App, nil)
	// 归一掉端口
	if i := strings.LastIndex(ip, ":"); i > 0 && !strings.Contains(ip[i:], "]") {
		ip = ip[:i]
	}
	rateKey := "delay_token_rate_" + ip
	count := 0
	if v, err := s.App.Redis.Get(rateKey); err == nil && v != "" {
		count = app.AtoiSafe(v)
	}
	if count >= 20 {
		writeJSON(w, 429, map[string]any{"error": "请求过于频繁，请 1 分钟后再试"})
		return
	}
	// 原子计数 + TTL（避免两步之间中断留下无 TTL 的键）
	if _, err := s.App.Redis.IncrWithTTL(rateKey, 60); err != nil {
		writeJSON(w, 500, map[string]any{"error": "Redis 不可用"})
		return
	}

	// 16 字节真随机数（128 位熵）
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		writeJSON(w, 500, map[string]any{"error": "令牌生成失败"})
		return
	}
	token := hex.EncodeToString(buf)
	s.App.Redis.SetEX("delay_token_"+token, 10, "unused")
	apiOK(w, map[string]any{"token": token})
}

// ---- 合并自 adminextra_part2.go ----

// 本文件由 adminextra.go 按职责拆分而来（原文件超 200 行硬上限）。

// adminTraeExtra Trae 上传解析相关路由
func (s *Server) adminTraeExtra(w http.ResponseWriter, r *http.Request, route string) {
	s.adminTraeExtraForOwner(w, r, route, 0)
}

// adminTraeExtraForOwner 按角色分档：用户端上传解析失败只给脱敏文案。
func (s *Server) adminTraeExtraForOwner(w http.ResponseWriter, r *http.Request, route string, ownerUID int) {
	switch route {
	case "trae_cred_parse":
		data, _, errMsg := readUploadOrRaw(r, maxCredUpload)
		if errMsg != "" {
			apiErr(w, errMsg, 400)
			return
		}
		res := app.TraeVaultParse(string(data))
		if !res.OK {
			msg := res.Error
			if ownerUID > 0 {
				msg = "解析 Trae 凭据失败，请确认上传的是正确的凭据文件"
			}
			apiErr(w, msg, 400)
			return
		}
		// 凭据 JSON 原样返回给前端保存（不回显 token 片段）
		credJSON, _ := json.Marshal(res.Credential)
		msg := "Trae 凭据已解析，请保存"
		if res.Expired {
			msg = "Trae 凭据已解析，请保存（⚠ token 已过期，需重新登录后重新上传）"
		}
		apiOK(w, map[string]any{
			"credential":  string(credJSON),
			"source":      res.Source,
			"userId":      res.UserID,
			"username":    res.Username,
			"expiredAt":   res.ExpiredAt,
			"expired":     res.Expired,
			"hasDeviceId": res.DeviceID != "",
			"message":     msg,
		})

	case "trae_models_import":
		data, fname, errMsg := readUploadOrRaw(r, maxModelsUpload)
		if errMsg != "" {
			apiErr(w, errMsg, 400)
			return
		}
		// 自动识别：SQLite（state.vscdb）或 models.json
		var models []map[string]any
		var product string
		source := "models.json"
		if app.TraeIsSQLite(data) {
			j, perr := app.TraeVscdbModelMap(data)
			if perr != nil {
				apiErr(w, "这个 state.vscdb 里没有找到模型目录：请确认是 Trae CN 的 User/globalStorage/state.vscdb，且该账号在 IDE 里登录过", 400)
				return
			}
			parsed := app.TraeParseModelMap(j, []string{"solo_agent", "chat_v3", "builder_v3"})
			if !parsed.OK {
				msg := parsed.Error
				if ownerUID > 0 {
					msg = "解析模型文件失败，请确认文件来自 Trae"
				}
				apiErr(w, msg, 400)
				return
			}
			models, product = parsed.Models, parsed.Product
			source = "state.vscdb"
		} else {
			parsed := app.TraeParseModelsSnapshot(string(data))
			if !parsed.OK {
				msg := parsed.Error
				if ownerUID > 0 {
					msg = "解析模型文件失败，请确认文件来自 Trae"
				}
				apiErr(w, msg, 400)
				return
			}
			models, product = parsed.Models, parsed.Product
		}
		effortCount := 0
		for _, m := range models {
			if v, ok := m["reasoning"]; ok && v != nil {
				effortCount++
			}
		}
		apiOK(w, map[string]any{
			"count":        len(models),
			"models":       models,
			"product":      product,
			"effortModels": effortCount,
			"source":       source,
			"file":         fname,
		})
	}
}

var _ = base64.StdEncoding

// adminRelayProbeExtra relay_probe 与 Trae 上传解析（管理端入口）
func (s *Server) adminRelayProbeExtra(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "relay_probe":
		s.relayProbeRun(w, r, 0)
	default:
		s.adminTraeExtra(w, r, route)
	}
}

// relayProbeRun relay_probe 本体，双端共用（ownerUID 语义同 relayAccountDispatch）
// 详细决策记录已移入知识库与提交说明。
func (s *Server) relayProbeRun(w http.ResponseWriter, r *http.Request, ownerUID int) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	id := strOf(body, "id")
	if id == "" {
		apiErr(w, "缺少渠道 id", 400)
		return
	}
	// 查该渠道的 default_url
	var defaultURL string
	for _, p := range relayProtocols {
		if p.ID == id {
			defaultURL = p.DefaultURL
			break
		}
	}
	if defaultURL == "" {
		apiErr(w, "未知渠道", 400)
		return
	}
	res := s.App.RelayProbeHost(defaultURL)
	// 只有管理端才落全局设置：用户端探测只是「帮我看一眼通不通」，
	// 不该改写后台的渠道探测状态。
	if ownerUID == 0 {
		// 缓存 300s 供列表页复用
		cache := map[string]any{
			"state": res.State, "http": res.HTTP, "ms": res.MS,
			"checked_at": res.CheckedAt, "via": res.Via,
		}
		if b, err := json.Marshal(cache); err == nil {
			s.App.SettingPut("relay_probe_"+id, string(b))
		}
	}
	apiOK(w, map[string]any{
		"id": id, "state": res.State, "http": res.HTTP,
		"ms": res.MS, "checked_at": res.CheckedAt, "via": res.Via,
	})
}

// publicSources 公开源清单（首页/价格页用，只含启用且非用户自有源）
// 详细决策记录已移入知识库与提交说明。
func (s *Server) publicSources(w http.ResponseWriter, r *http.Request) {
	rows, err := s.App.DB.Query(
		`SELECT id, tier FROM api_sources
		 WHERE status = 1 AND user_id IS NULL ORDER BY priority ASC, id ASC`)
	if err != nil {
		// 固定文案：驱动原文（库名/列名/账号）只进日志，不进匿名响应
		logErr("public_sources", r, "查询公开源清单失败", err)
		writeJSON(w, 500, map[string]any{"error": "查询失败"})
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, map[string]any{
			"id":   appInt(r, "id"),
			"tier": appInt(r, "tier"),
		})
	}
	apiOK(w, map[string]any{"sources": out})
}

// ---- 合并自 adminextra_part3.go ----

// 本文件由 adminextra.go 按职责拆分而来（原文件超 200 行硬上限）。

// publicModels 公开模型清单（按计费归一后的模型名聚合）
// 详细决策记录已移入知识库与提交说明。
func (s *Server) publicModels(w http.ResponseWriter, r *http.Request) {
	rows, err := s.App.DB.Query(
		`SELECT id, models FROM api_sources
		 WHERE status = 1 AND user_id IS NULL ORDER BY priority ASC, id ASC`)
	if err != nil {
		// 固定文案：驱动原文只进日志，不进匿名响应
		logErr("public_models", r, "查询公开模型清单失败", err)
		writeJSON(w, 500, map[string]any{"error": "查询失败"})
		return
	}
	// 每归一模型 → 提供它的不同源 id 集合（用 id 去重，不是用名字：
	// 两个渠道同名时用名字会少算一路冗余）
	counts := map[string]map[int]struct{}{}
	for _, row := range rows {
		sid := appInt(row, "id")
		for _, raw := range app.JSONStrings(strOf(row, "models")) {
			raw = strings.TrimSpace(raw)
			if raw == "" || raw == "*" {
				continue
			}
			canon := app.BillingModelCanonical(raw)
			if counts[canon] == nil {
				counts[canon] = map[int]struct{}{}
			}
			counts[canon][sid] = struct{}{}
		}
	}
	out := make([]map[string]any, 0, len(counts))
	for id, set := range counts {
		out = append(out, map[string]any{"id": id, "count": len(set)})
	}
	// DeepSeek 排前面，其余按字典序
	sort.Slice(out, func(i, j int) bool {
		ai := strings.HasPrefix(strings.ToLower(out[i]["id"].(string)), "deepseek")
		bj := strings.HasPrefix(strings.ToLower(out[j]["id"].(string)), "deepseek")
		if ai != bj {
			return ai
		}
		return out[i]["id"].(string) < out[j]["id"].(string)
	})
	apiOK(w, map[string]any{"models": out})
}

// handlePublicAPI api/public 入口（无需认证）
func (s *Server) handlePublicAPI(w http.ResponseWriter, r *http.Request) {
	route := r.URL.Query().Get("route")
	s.handlePublicExtra(w, r, route)
}
