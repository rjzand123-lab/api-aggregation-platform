// 源探活：测试连接、查余额、获取模型列表、单模型测速。
//
// 对齐 PHP common/probe-source.php + common/probe-models.php。
// 关键经验（来自知识库）：
//   - 「测试连接」请求**不带 max_tokens**：推理类模型与 o1 类上游会拒绝
//     max_tokens=1 并把错误透传到前端「测试失败：HTTP 400」
//   - 成功响应必须带 message 字段，否则前端 App.flash(d.message) 显示空白
//   - 获取模型列表时只能信上游权威字段 input_modalities（含 image 才勾视觉），
//     不按模型名猜测
package app

import (
	"net/http"
	"strings"
	"time"
)

// ProbeModelItem 结构化模型条目（可带倍率等上游声明）
//
// 为什么需要它：ProbeResult.Models 只有 ID 字符串，装不下倍率/显示名/能力，
// 于是后台「获取模型列表（含倍率）」只能显示 ID，倍率列全是「—」——
// 数据在协议目录函数里明明取到了（workbuddy 的 multiplier、trae 的倍率
// 注册表、qoder 的 price_factor），却在归一成 []string 时被丢弃。
//
// 用 omitempty：没有该字段的协议（iflow/gemini-cli 等静态目录）不输出，
// 前端按「没有就不显示」处理，不会出现 ×NaN。
type ProbeModelItem struct {
	ID         string   `json:"id"`
	Name       string   `json:"name,omitempty"`
	Multiplier *float64 `json:"multiplier,omitempty"`
	Vision     bool     `json:"vision,omitempty"`
	Reasoning  bool     `json:"reasoning,omitempty"`
	Note       string   `json:"note,omitempty"`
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
