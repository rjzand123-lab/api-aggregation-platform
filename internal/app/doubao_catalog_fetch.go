// 豆包：登录后真拉模型清单（brief_list）。
//
// 上游菜单是真值来源，静态表只是兜底：上游加模型时静态表必然过时。
// 实测 2026-12-13：POST + 仅 {bot_id, language_code} 即可，返回 entry_list 里
// action_bar_key=coco_deep_thinking 的 menu_conf.item_list 才是模型列表。
package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// doubaoBriefTimeout 菜单接口超时（只读、不阻塞转发路径）
const doubaoBriefTimeout = 15 * time.Second

// DoubaoFetchCatalog 拿登录态真拉模型清单
//
// 返回的条目带上游声明的默认档位；拉取失败时返回错误，调用方应回落静态表。
// 2026-12-14 起优先走聊天页 SSR（brief_list 已不再返回模型菜单）。
func (a *App) DoubaoFetchCatalog(cred *DoubaoCredential) ([]DoubaoCatalogItem, string, error) {
	if cred == nil {
		return nil, "", errDoubaoNoCred
	}
	if items, err := a.doubaoFetchCatalogFromPage(cred); err == nil && len(items) > 0 {
		return items, DoubaoChatPageURL, nil
	}
	body, _ := json.Marshal(map[string]any{
		"bot_id":        DoubaoBotID,
		"language_code": "zh",
	})
	res := a.probeHTTP("POST", doubaoBuildBriefURL(cred), doubaoBriefHeaders(cred), body, doubaoBriefTimeout)
	if res.Err != nil {
		return nil, res.Location, res.Err
	}
	if res.HTTP != 200 {
		return nil, "", doubaoBriefHTTPError(res.HTTP, res.Body)
	}
	items, err := doubaoParseCatalog(res.Body)
	if err != nil {
		return nil, "", err
	}
	if len(items) == 0 {
		return nil, "", errDoubaoEmptyCatalog
	}
	return items, DoubaoBriefEndpoint, nil
}

// doubaoBuildBriefURL 菜单地址：身份参数与对话地址同一套
func doubaoBuildBriefURL(cred *DoubaoCredential) string {
	return doubaoBuildQueryURL(DoubaoBriefEndpoint, cred)
}

// doubaoBriefHeaders 菜单请求头：比对话少 Content-Type 之外的差异，但身份必须同源
func doubaoBriefHeaders(cred *DoubaoCredential) []HeaderKV {
	h := doubaoHeaders(cred)
	out := make([]HeaderKV, 0, len(h)+1)
	for _, kv := range h {
		if strings.EqualFold(kv.Name, "last-event-id") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// doubaoParseCatalog 解析 entry_list → 模型条目
//
// 只认 coco_deep_thinking 这个 action_bar_key：其余入口是记录/指令，不是模型。
func doubaoParseCatalog(raw []byte) ([]DoubaoCatalogItem, error) {
	var root struct {
		Data struct {
			EntryList []struct {
				Key string `json:"action_bar_key"`
				Conf struct {
					Menu struct {
						Items []map[string]any `json:"item_list"`
					} `json:"menu_conf"`
				} `json:"active_switch_conf"`
			} `json:"entry_list"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, err
	}
	var out []DoubaoCatalogItem
	seen := map[string]bool{}
	for _, e := range root.Data.EntryList {
		if e.Key != "coco_deep_thinking" {
			continue
		}
		for _, it := range e.Conf.Menu.Items {
			key := strings.TrimSpace(strOf(it, "model_item_key"))
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			effort := 0
			if cfg, ok := it["reasoning_effort_config"].(map[string]any); ok {
				effort = intOf(cfg, "default_level")
			}
			out = append(out, DoubaoCatalogItem{
				ID:            key,
				Name:          strings.TrimSpace(strOf(it, "name")),
				TaskMode:      intOf(it, "agent_mode") == DoubaoAgentModeTask,
				DefaultEffort: effort,
				Multiplier:    doubaoTagMultiplier(it["tag_list"]),
			})
		}
	}
	return out, nil
}
var (
	errDoubaoNoCred       = errors.New("豆包凭据不可用，请先填写 Cookie")
	errDoubaoEmptyCatalog = errors.New("上游菜单没有返回任何模型（账号可能未开通或 Cookie 已失效）")
)

// doubaoBriefHTTPError 非 200 的可读原因（区分风控与会话失效）
func doubaoBriefHTTPError(status int, body []byte) error {
	var j map[string]any
	if json.Unmarshal(body, &j) == nil {
		if code := intOf(j, "code"); code != 0 {
			return fmt.Errorf("上游返回 %d（错误码 %d）：%s", status, code, doubaoBriefCodeText(code))
		}
	}
	return fmt.Errorf("上游返回 HTTP %d", status)
}

// doubaoBriefCodeText 已知错误码的可读文案
func doubaoBriefCodeText(code int) string {
	switch code {
	case 710022004:
		return "触发人机验证风控，请到豆包网页完成一次滑块验证"
	case 710012001:
		return "会话已失效，请重新扫码登录并更新 Cookie"
	case 710020202, 710010202:
		return "请求参数不被接受（或会话失效）"
	case 710010702:
		return "活动页要求官方签名，需在豆包电脑版活动页完成"
	}
	return "未知错误"
}
// doubaoTagMultiplier 从 tag_list 里取价格倍率
//
// 上游把倍率放在标签文案里（"0.65x"、"限时优惠 0.01x"、"新上线 0.80x"），
// 没有独立数字字段。取不到就返回 nil（前端显示「—」），绝不编一个值。
func doubaoTagMultiplier(v any) *float64 {
	list, ok := v.([]any)
	if !ok {
		return nil
	}
	for _, raw := range list {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if f, ok := parseDoubaoMultiplier(strOf(m, "text")); ok {
			return &f
		}
	}
	return nil
}

// parseDoubaoMultiplier 从标签文案里解析 "0.65x" 这类倍率
//
// 只认「数字+x」结尾的形态；"小额免费"这类没有数字的返回 false。
func parseDoubaoMultiplier(text string) (float64, bool) {
	text = strings.TrimSpace(text)
	if text == "" || !strings.HasSuffix(text, "x") {
		return 0, false
	}
	body := strings.TrimSpace(strings.TrimSuffix(text, "x"))
	if i := strings.LastIndexAny(body, " \t"); i >= 0 {
		body = body[i+1:]
	}
	f, err := strconv.ParseFloat(body, 64)
	if err != nil || f < 0 {
		return 0, false
	}
	return f, true
}

// DoubaoChatPageURL 聊天页：SSR 内嵌 actionBarBriefList.rawResponse（含模型菜单）
const DoubaoChatPageURL = "https://www.doubao.com/chat/"

// doubaoFetchCatalogFromPage 从聊天页 HTML 里取模型清单
//
// 2026-12-14 实测：brief_list 已不再返回 coco_deep_thinking 菜单，但聊天页 SSR 的
// window._ROUTER_DATA 里仍带着同一份 rawResponse，字段结构与 brief_list 完全一致。
func (a *App) doubaoFetchCatalogFromPage(cred *DoubaoCredential) ([]DoubaoCatalogItem, error) {
	hdr := []HeaderKV{
		{"accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"},
		{"accept-language", "zh-CN,zh;q=0.9"},
		{"user-agent", cred.UserAgent},
		{"cookie", cred.Cookie},
	}
	res := a.probeHTTP("GET", DoubaoChatPageURL, hdr, nil, doubaoBriefTimeout)
	if res.Err != nil {
		return nil, res.Err
	}
	if res.HTTP != 200 {
		return nil, fmt.Errorf("聊天页 HTTP %d", res.HTTP)
	}
	raw, err := doubaoExtractRawResponse(string(res.Body))
	if err != nil {
		return nil, err
	}
	return doubaoParseCatalog(raw)
}

// doubaoExtractRawResponse 从 HTML 里抠出 actionBarBriefList.rawResponse 的 JSON
//
// 按括号配对扫描而不是正则：这段 JSON 有 150KB、含大量转义斜杠与嵌套字符串，
// 正则容易在第一个内层大括号处截断。
func doubaoExtractRawResponse(html string) ([]byte, error) {
	const marker = `"rawResponse":`
	i := strings.Index(html, marker)
	if i < 0 {
		return nil, errors.New("聊天页里没有模型菜单数据（可能未登录或页面改版）")
	}
	j := i + len(marker)
	for j < len(html) && (html[j] == ' ' || html[j] == '\t' || html[j] == '\n' || html[j] == '\r') {
		j++
	}
	if j >= len(html) || html[j] != '{' {
		return nil, errors.New("模型菜单数据格式异常")
	}
	depth := 0
	inStr := false
	esc := false
	for k := j; k < len(html); k++ {
		c := html[k]
		switch {
		case esc:
			esc = false
		case c == '\\':
			esc = true
		case c == '"':
			inStr = !inStr
		case inStr:
		case c == '{':
			depth++
		case c == '}':
			depth--
			if depth == 0 {
				return []byte(html[j : k+1]), nil
			}
		}
	}
	return nil, errors.New("模型菜单数据不完整")
}

