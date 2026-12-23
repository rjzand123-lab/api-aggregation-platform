// 源探活：测试连接、查余额、获取模型列表、单模型测速。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// ProbeModelItem 结构化模型条目（可带倍率等上游声明）
// 详细决策记录已移入知识库与提交说明。
type ProbeModelItem struct {
	ID         string          `json:"id"`
	Name       string          `json:"name,omitempty"`
	Multiplier *float64        `json:"multiplier,omitempty"`
	Vision     bool            `json:"vision,omitempty"`
	Reasoning  bool            `json:"reasoning,omitempty"`
	Note       string          `json:"note,omitempty"`
	// Providers 可选厂商名（支付宝公开目录等协议声明），供前端按模型选择厂商
	Providers  []string        `json:"providers,omitempty"`
	// 上游促销/档位标记与当前负载（WorkBuddy 等协议带回，前端直接展示）
	Promos    []WorkBuddyPromo `json:"promos,omitempty"`
	BusyLevel string           `json:"busy_level,omitempty"`
}

// ProbeResult 探活结果
type ProbeResult struct {
	OK      bool
	Message string
	Model   string
	MS      int
	Balance string
	Models  []string
	Caps    map[string]ModelCaps
	// Items 结构化模型列表（含倍率等）；为空时前端回落 Models
	Items []ProbeModelItem
	// URL 本次实际请求的目录地址（前端提示里显示"已从 xxx 获取"，便于排错）
	URL string
}

// itemsFromMaps 把各协议目录函数返回的 []map 转成结构化条目
//
// 只搬运上游真实声明，不做任何猜测：没有 multiplier 键就不填倍率，
// 让前端显示「—」而不是编一个值。
func itemsFromMaps(rows []map[string]any) []ProbeModelItem {
	out := make([]ProbeModelItem, 0, len(rows))
	for _, m := range rows {
		id := strings.TrimSpace(strOf(m, "id"))
		if id == "" {
			continue
		}
		it := ProbeModelItem{
			ID:   id,
			Name: strOf(m, "name"),
			Note: strOf(m, "note"),
		}
		if b, ok := m["vision"].(bool); ok {
			it.Vision = b
		}
		if b, ok := m["reasoning"].(bool); ok {
			it.Reasoning = b
		}
		if f, ok := m["multiplier"].(float64); ok {
			v := f
			it.Multiplier = &v
		}
		out = append(out, it)
	}
	return out
}

// probeKey 取该源第一个可用密钥明文
func (a *App) probeKey(src map[string]any) string {
	keys := a.SourceKeysEnabled(intOf(src, "id"))
	if len(keys) > 0 {
		if p := a.KeyDecrypt(strOf(keys[0], "key_value")); p != "" {
			return p
		}
	}
	// 老库回退
	return a.KeyDecrypt(strOf(src, "api_key"))
}

// probeHTTP GET 或 POST（不跟随重定向，防 SSRF 面扩大）
func (a *App) probeHTTP(method, url string, headers []HeaderKV, body []byte, timeout time.Duration) *UpstreamResponse {
	return a.probeHTTPForAccount(method, url, headers, body, timeout, "")
}

// probeHTTPForAccount 同 probeHTTP，但按账号标识走该账号的专属代理出口。
// accountKey 为空或该账号未分配出口时，行为与 probeHTTP 完全一致。
func (a *App) probeHTTPForAccount(method, url string, headers []HeaderKV, body []byte, timeout time.Duration, accountKey string) *UpstreamResponse {
	start := time.Now()
	req, err := http.NewRequest(method, url, strings.NewReader(string(body)))
	if err != nil {
		return &UpstreamResponse{Err: err}
	}
	for _, h := range headers {
		if strings.EqualFold(h.Name, "User-Agent") {
			req.Header.Set("User-Agent", h.Value)
			if h.Value == "" {
				req.Header["User-Agent"] = []string{""}
			}
			continue
		}
		req.Header.Set(h.Name, h.Value)
	}
	client := &http.Client{
		Timeout: timeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	if proxyURL, live := a.accountProxyURL(accountKey); proxyURL != "" && live {
		if c, ok := a.proxyClientForURL(proxyURL, false); ok {
			// 探针类请求要自己的超时，不沿用转发的长总超时
			client = &http.Client{
				Timeout:       timeout,
				Transport:     c.Transport,
				CheckRedirect: c.CheckRedirect,
			}
		}
	}
	resp, err := client.Do(req)
	res := &UpstreamResponse{Duration: time.Since(start)}
	if err != nil {
		res.Err = err
		return res
	}
	defer resp.Body.Close()
	res.HTTP = resp.StatusCode
	res.Header = resp.Header
	res.Location = resp.Header.Get("Location")
	res.RetryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))
	buf := make([]byte, 0, 4096)
	tmp := make([]byte, 4096)
	for {
		n, rerr := resp.Body.Read(tmp)
		if n > 0 {
			buf = append(buf, tmp[:n]...)
			if len(buf) > 4<<20 {
				break
			}
		}
		if rerr != nil {
			break
		}
	}
	res.Body = buf
	return res
}

// ---- 合并自 probe_part2.go ----

// 本文件由 probe.go 按职责拆分而来（原文件超 200 行硬上限）。

// ProbeSource 测试连接：发一条最简请求确认真能跑通
//
// 注意：不带 max_tokens（推理类模型会拒绝），messages 只有 'hi'，成本可忽略。
func (a *App) ProbeSource(src map[string]any) ProbeResult {
	key := a.probeKey(src)
	if key == "" {
		return ProbeResult{Message: "该源没有可用的上游密钥（请先填写并启用一个 Key）"}
	}
	models := jsonStrings(strOf(src, "models"))
	model := ""
	for _, m := range models {
		if m != "*" && m != "" {
			model = m
			break
		}
	}
	if model == "" {
		return ProbeResult{Message: "该源没有配置模型列表，无法测试"}
	}

	body := map[string]any{
		"model":    SourceMapModel(src, model),
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	}
	up, err := a.BuildRequest(src, key, body, false)
	if err != nil {
		return ProbeResult{Message: err.Error()}
	}
	res := a.ForwardOnce(src, up, false)
	if res.Err != nil {
		return ProbeResult{Message: "请求失败：" + res.Err.Error()}
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		detail := strings.TrimSpace(string(res.Body))
		if len(detail) > 200 {
			detail = detail[:200]
		}
		msg := fmt.Sprintf("上游 HTTP %d", res.HTTP)
		if detail != "" {
			msg += "：" + detail
		}
		if res.HTTP >= 300 && res.HTTP < 400 && res.Location != "" {
			msg += "（上游要求跳转到 " + res.Location + "，请把 base_url 改成最终地址）"
		}
		return ProbeResult{Message: msg}
	}
	return ProbeResult{
		OK:      true,
		Message: "连接正常",
		Model:   model,
		MS:      int(res.Duration.Milliseconds()),
	}
}

// ProbeBalance 查余额（DeepSeek 风格的 /user/balance）
func (a *App) ProbeBalance(src map[string]any) ProbeResult {
	key := a.probeKey(src)
	if key == "" {
		return ProbeResult{Message: "该源没有可用的上游密钥"}
	}
	balanceURL := strings.TrimSpace(strOf(src, "balance_url"))
	if balanceURL == "" {
		return ProbeResult{Message: "该源没有配置余额查询地址"}
	}
	headers := []HeaderKV{
		{"Accept", "application/json"},
		{"Authorization", "Bearer " + key},
	}
	res := a.probeHTTP(http.MethodGet, balanceURL, headers, nil, 20*time.Second)
	if res.Err != nil {
		return ProbeResult{Message: "请求失败：" + res.Err.Error()}
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return ProbeResult{Message: fmt.Sprintf("上游 HTTP %d", res.HTTP)}
	}
	var j struct {
		IsAvailable  bool `json:"is_available"`
		BalanceInfos []struct {
			Currency     string `json:"currency"`
			TotalBalance string `json:"total_balance"`
		} `json:"balance_infos"`
	}
	if err := json.Unmarshal(res.Body, &j); err != nil {
		return ProbeResult{Message: "上游返回的不是预期 JSON"}
	}
	parts := make([]string, 0, len(j.BalanceInfos))
	for _, b := range j.BalanceInfos {
		parts = append(parts, b.TotalBalance+" "+b.Currency)
	}
	bal := strings.Join(parts, " / ")
	if bal == "" {
		bal = "0"
	}
	return ProbeResult{OK: true, Message: "查询成功", Balance: bal}
}

// ---- 合并自 probe_part3.go ----

// 本文件由 probe.go 按职责拆分而来（原文件超 200 行硬上限）。

// ProbeModels 获取上游模型列表（同时解析能力）
//
// 只信上游权威字段：supported_features（reasoning/tools/json_mode）与
// input_modalities（含 image = 视觉），绝不按模型名猜测。
func (a *App) ProbeModels(src map[string]any) ProbeResult {
	// 反代协议先分派：它们各有专属目录来源，一律去打 /models 会 404
	if res, handled := a.probeRelayModels(src); handled {
		// 统一收口：反代分支无论走哪条路径，只要探测结果带能力字段，
		// 就在这里自动落库（2026-11-24）。
		// 详细决策记录已移入知识库与提交说明。
		a.autoFillFromProbeResult(src, res)
		return res
	}

	key := a.probeKey(src)
	if key == "" {
		return ProbeResult{Message: "该源没有可用的上游密钥"}
	}
	base := strings.TrimRight(strOf(src, "base_url"), "/")
	// 把 /chat/completions 或 /responses 换成 /models
	mURL := base
	for _, suffix := range []string{"/chat/completions", "/responses"} {
		if strings.HasSuffix(mURL, suffix) {
			mURL = strings.TrimSuffix(mURL, suffix)
			break
		}
	}
	if !strings.HasSuffix(mURL, "/models") {
		mURL = strings.TrimRight(mURL, "/") + "/models"
	}

	headers := []HeaderKV{
		{"Accept", "application/json"},
		{"Authorization", "Bearer " + key},
	}
	headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))
	res := a.probeHTTP(http.MethodGet, mURL, headers, nil, 20*time.Second)
	if res.Err != nil {
		return ProbeResult{Message: "请求失败：" + res.Err.Error(), URL: mURL}
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		msg := fmt.Sprintf("上游 HTTP %d", res.HTTP)
		if res.HTTP >= 300 && res.HTTP < 400 && res.Location != "" {
			msg += "（要求跳转到 " + res.Location + "）"
		}
		return ProbeResult{Message: msg, URL: mURL}
	}
	var j struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(res.Body, &j); err != nil {
		return ProbeResult{Message: "响应无 data 数组", URL: mURL}
	}
	models := make([]string, 0, len(j.Data))
	caps := map[string]ModelCaps{}
	for _, m := range j.Data {
		id, _ := m["id"].(string)
		if id == "" {
			continue
		}
		models = append(models, id)
		// 用通用解析器：兼容 OpenRouter 风格 / 聚合器风格 / 顶层布尔三种声明格式
		// （旧实现只认 supported_features + input_modalities 一种，其余全丢）。
		decl := ParseModelDecl(m)
		caps[id] = ModelCaps{
			Reasoning: boolVal(decl.Reasoning),
			Tools:     boolVal(decl.Tools),
			JSONMode:  boolVal(decl.JSONMode),
			Vision:    boolVal(decl.Vision),
			// 长度信息一并带上（2026-11-24）：上游声明了就用于自动填
			// model_meta，省掉管理员手工录入；未声明则为 0，调用方跳过。
			ContextLength:   decl.ContextLength,
			MaxOutputLength: decl.MaxOutputLength,
		}
		// 自动落库上下文窗口 / 最大输出（仅在管理员还没手工配过时）
		//
		// 为什么只写「未配置」的：管理员手工填的值可能来自实测（比如某个
		// 上游声明 128k 但实际只收 32k），不能被声明值覆盖掉。
		if decl.ContextLength > 0 || decl.MaxOutputLength > 0 {
			a.AutoFillModelLength(intOf(src, "id"), id, decl.ContextLength, decl.MaxOutputLength)
		}
		// 声明里若带思考字段形态线索，直接记下来——省掉一次行为探测。
		if cap, ok := ThinkCapabilityFromDecl(decl); ok {
			a.SaveThinkCapability(intOf(src, "id"), id, cap)
		}
	}
	return ProbeResult{OK: true, Models: models, Caps: caps, URL: mURL}
}

// ProbeSpeed 单模型测速（写 model_meta.speed_ms）
func (a *App) ProbeSpeed(src map[string]any, model string) ProbeResult {
	key := a.probeKey(src)
	if key == "" {
		return ProbeResult{Message: "该源没有可用的上游密钥"}
	}
	up, err := a.BuildRequest(src, key, map[string]any{
		"model":      SourceMapModel(src, model),
		"messages":   []any{map[string]any{"role": "user", "content": "hi"}},
		"max_tokens": 16,
	}, false)
	if err != nil {
		return ProbeResult{Message: err.Error()}
	}
	res := a.ForwardOnce(src, up, false)
	if res.Err != nil {
		return ProbeResult{Message: res.Err.Error()}
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return ProbeResult{Message: fmt.Sprintf("上游 HTTP %d", res.HTTP)}
	}
	return ProbeResult{OK: true, MS: int(res.Duration.Milliseconds())}
}

// toStringList 任意值 → []string（字符串或字符串数组都接受）
func toStringList(v any) []string {
	switch x := v.(type) {
	case []string:
		return x
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		if x == "" {
			return nil
		}
		return []string{x}
	}
	return nil
}

// ---- 合并自 probe_part4.go ----

// 本文件由 probe.go 按职责拆分而来（原文件超 200 行硬上限）。

// autoFillFromProbeResult 把探测到的能力字段统一写入 model_meta
//
// 只填 NULL（未配置），不覆盖管理员手工值——手工值常来自实测，
// 比上游声明更可信（上游声明 128k、实际只收 32k 的情况真实存在）。
func (a *App) autoFillFromProbeResult(src map[string]any, res ProbeResult) {
	sid := intOf(src, "id")
	if sid <= 0 || len(res.Caps) == 0 {
		return
	}
	for modelID, cap := range res.Caps {
		if modelID == "" {
			continue
		}
		if cap.ContextLength > 0 || cap.MaxOutputLength > 0 {
			a.AutoFillModelLength(sid, modelID, cap.ContextLength, cap.MaxOutputLength)
		}
		// 无条件调用：vision / reasoning 与 tools 是相互独立的维度。
		// 原来这里是 `if cap.Tools { AutoFillModelFlags(..., true, ...) }`，
		// 后果是「不支持工具调用但支持图片」的模型连 vision 都写不进去，
		// 而且 reasoning 参数当时根本没被使用。函数内部各自判断是否落库。
		a.AutoFillModelFlags(sid, modelID, cap.Tools, cap.Reasoning, cap.Vision)
	}
}
