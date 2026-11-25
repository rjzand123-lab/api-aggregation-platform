// 补齐的 4 个管理端 / 公开路由：
//
//	relay_probe          渠道可达性探测（HEAD，直连优先再走代理，缓存 300s）
//	get_delay_token      一次性令牌（IP 限速 20/分钟，10s TTL）——公开路由
//	trae_cred_parse      解析上传的 storage.json / dGMF 密文 / credential.json
//	trae_models_import   导入 models.json 或 state.vscdb（SQLite）
package httpsrv

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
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
	if route == "prices" && s.selfUseShrink(r) {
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
		apiOK(w, map[string]any{"self_use": s.selfUseShrink(r)})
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
