// 补齐的 4 个管理端 / 公开路由：
//
//	relay_probe          渠道可达性探测（HEAD，直连优先再走代理，缓存 300s）
//	get_delay_token      一次性令牌（IP 限速 20/分钟，10s TTL）——公开路由
//	trae_cred_parse      解析上传的 storage.json / dGMF 密文 / credential.json
//	trae_models_import   导入 models.json 或 state.vscdb（SQLite）
package httpsrv

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strings"

	"aiapigo/internal/app"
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
				return nil, "", "文件过大（上限 " + itoa(int(maxBytes>>20)) + "MB）"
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

// handlePublicExtra 公开路由（api/public.php 全部 4 个）
//
// get_delay_token / sources / models / prices —— 前三者前端首页与代理节点页都在用。
// 这条链路此前完全没实现（整块遗漏），不是「未启用协议」问题。
func (s *Server) handlePublicExtra(w http.ResponseWriter, r *http.Request, route string) {
	// 自用模式：价格表属于运营信息，不再对外提供（2026-11-23）
	//
	// 只挡 prices：sources/models 是客户端接入必需的，不能挡。
	if route == "prices" && s.App.SelfUseModeOn() {
		writeJSON(w, 404, map[string]any{"error": "unknown route"})
		return
	}
	switch route {
	case "sources":
		s.publicSources(w)
		return
	case "models":
		s.publicModels(w)
		return
	case "prices":
		s.publicPrices(w)
		return
	case "mode":
		// 站点形态（前端据此隐藏注册/余额/价格入口）
		//
		// 只回一个布尔，不回任何运营细节；关闭时与普通站点无差别。
		// 前端在渲染侧边栏/首页前取一次即可，不参与任何鉴权判断
		//（真正的拦截在服务端路由层，前端隐藏只是不给人看入口）。
		apiOK(w, map[string]any{"self_use": s.App.SelfUseModeOn()})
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

// adminTraeExtra Trae 上传解析相关路由
func (s *Server) adminTraeExtra(w http.ResponseWriter, r *http.Request, route string) {
	switch route {
	case "trae_cred_parse":
		data, _, errMsg := readUploadOrRaw(r, maxCredUpload)
		if errMsg != "" {
			apiErr(w, errMsg, 400)
			return
		}
		res := app.TraeVaultParse(string(data))
		if !res.OK {
			apiErr(w, res.Error, 400)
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
				apiErr(w, parsed.Error, 400)
				return
			}
			models, product = parsed.Models, parsed.Product
			source = "state.vscdb"
		} else {
			parsed := app.TraeParseModelsSnapshot(string(data))
			if !parsed.OK {
				apiErr(w, parsed.Error, 400)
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

// adminRelayProbeExtra relay_probe 与 Trae 上传解析
func (s *Server) adminRelayProbeExtra(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "relay_probe":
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
		// 缓存 300s 供列表页复用
		cache := map[string]any{
			"state": res.State, "http": res.HTTP, "ms": res.MS,
			"checked_at": res.CheckedAt, "via": res.Via,
		}
		if b, err := json.Marshal(cache); err == nil {
			s.App.SettingPut("relay_probe_"+id, string(b))
		}
		apiOK(w, map[string]any{
			"id": id, "state": res.State, "http": res.HTTP,
			"ms": res.MS, "checked_at": res.CheckedAt, "via": res.Via,
		})
	default:
		s.adminTraeExtra(w, r, route)
	}
}

// publicSources 公开源清单（首页用，只含启用且非用户自有源）
func (s *Server) publicSources(w http.ResponseWriter) {
	rows, err := s.App.DB.Query(
		`SELECT id, name, tier, models, vision_models, status FROM api_sources
		 WHERE status = 1 AND user_id IS NULL ORDER BY priority ASC, id ASC`)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": "查询失败"})
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, map[string]any{
			"id":            appInt(r, "id"),
			"name":          strOf(r, "name"),
			"tier":          appInt(r, "tier"),
			"models":        app.JSONStrings(strOf(r, "models")),
			"vision_models": app.JSONStrings(strOf(r, "vision_models")),
			"status":        appInt(r, "status"),
		})
	}
	apiOK(w, map[string]any{"sources": out})
}

// publicModels 公开模型清单（按计费归一后的模型名聚合，列出哪些渠道提供它）
func (s *Server) publicModels(w http.ResponseWriter) {
	rows, err := s.App.DB.Query(
		`SELECT id, name, models FROM api_sources
		 WHERE status = 1 AND user_id IS NULL ORDER BY priority ASC, id ASC`)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": "查询失败"})
		return
	}
	type agg struct {
		Channels []string
		Aliases  []string
	}
	m := map[string]*agg{}
	for _, r := range rows {
		chName := strOf(r, "name")
		for _, raw := range app.JSONStrings(strOf(r, "models")) {
			raw = strings.TrimSpace(raw)
			if raw == "" || raw == "*" {
				continue
			}
			canon := app.BillingModelCanonical(raw)
			if m[canon] == nil {
				m[canon] = &agg{}
			}
			if !containsStr(m[canon].Channels, chName) {
				m[canon].Channels = append(m[canon].Channels, chName)
			}
			if raw != canon && !containsStr(m[canon].Aliases, raw) {
				m[canon].Aliases = append(m[canon].Aliases, raw)
			}
		}
	}
	out := make([]map[string]any, 0, len(m))
	for id, a := range m {
		al := a.Aliases
		if al == nil {
			al = []string{}
		}
		out = append(out, map[string]any{"id": id, "channels": a.Channels, "aliases": al})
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

// publicPrices 公开价目表（只含全站精确模型规则，不含源级价与备注）
func (s *Server) publicPrices(w http.ResponseWriter) {
	rows, err := s.App.DB.Query(
		`SELECT model, input_price, output_price, cached_price,
		        input_price_offpeak, output_price_offpeak, cached_price_offpeak
		   FROM price_rules
		  WHERE enabled = 1 AND source_id IS NULL AND model <> '*'
		  ORDER BY model ASC`)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": "查询失败"})
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		item := map[string]any{
			"model":  strOf(r, "model"),
			"input":  floatOfAny(r["input_price"]),
			"output": floatOfAny(r["output_price"]),
			"cached": floatOfAny(r["cached_price"]),
		}
		// 谷时价：NULL 表示不分峰谷（前端据此显示「空闲同价」）
		for _, pair := range [][2]string{
			{"input_offpeak", "input_price_offpeak"},
			{"output_offpeak", "output_price_offpeak"},
			{"cached_offpeak", "cached_price_offpeak"},
		} {
			if v, ok := r[pair[1]]; ok && v != nil {
				item[pair[0]] = floatOfAny(v)
			} else {
				item[pair[0]] = nil
			}
		}
		out = append(out, item)
	}
	writeJSON(w, 200, map[string]any{
		"ok":   true,
		"data": map[string]any{"prices": out, "unit": "元/每百万token"},
	})
}

// containsStr 切片是否含某字符串
func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// handlePublicAPI api/public.php 入口（无需认证）
func (s *Server) handlePublicAPI(w http.ResponseWriter, r *http.Request) {
	route := r.URL.Query().Get("route")
	s.handlePublicExtra(w, r, route)
}
