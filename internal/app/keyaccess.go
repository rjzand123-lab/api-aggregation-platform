// 阶段 7 T7.4/T7.5/T7.6：API Key 访问控制（IP 白/黑名单、模型权限、源权限）。
// 纯函数判定：输入 client_keys 行（与鉴权 c.Key 同源）、真实 IP、模型名、源 ID，
// 输出拒绝原因码（空串=放行）；不做 I/O，单测可穷举边界。列语义见
// docs/plan/phases/p7-security.md §3.2；真实 IP 只认 ResolveClientIP /
// ResolveIPInfo 的结果，绝不自己解析 X-Forwarded-For；新列默认空/0=不限。
package app

import (
	"encoding/json"
	"strings"
)

// 访问控制拒绝原因码（对外 error.type 直接用这些值，见 httpsrv/errcodes.go）。
const (
	// KeyAccessIPBlocked 命中 IP 黑名单
	KeyAccessIPBlocked = "ip_blocked"
	// KeyAccessIPNotAllowed 未命中非空 IP 白名单
	KeyAccessIPNotAllowed = "ip_not_allowed"
	// KeyAccessModelForbidden 模型不在 allowed_models 内
	KeyAccessModelForbidden = "model_forbidden"
	// KeyAccessSourceForbidden 源不在 allowed_sources 内
	KeyAccessSourceForbidden = "source_forbidden"
)

// keyAccessListSep 列表分隔符集合：逗号、中文逗号、分号、空白（含换行/制表）。
//
// 为什么把空白也当分隔符：前端文本框粘贴出来的列表常带换行与缩进，
// 只按逗号切会把 "a\n b" 当成一个模型名，导致合法模型永远匹配不上。
func keyAccessListSep(r rune) bool {
	return r == ',' || r == '，' || r == ';' || r == '；' ||
		r == ' ' || r == '\t' || r == '\n' || r == '\r'
}

// KeyAccessList 把 client_keys 的列表列解析成去重后的字符串切片。
// 支持两种形态：JSON 数组（["gpt-4o"]）与分隔串（"a, b" / 换行 / 空格）；
// 混写也能解析：先按 JSON 解，失败再按分隔符切；空/非法一律返回 nil（=不限）。
// 去重复用 trae_rates.go 的 uniqueStrings（同包已有，不另写一份）。
func KeyAccessList(raw string) []string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	if strings.HasPrefix(s, "[") {
		var arr []any
		if err := json.Unmarshal([]byte(s), &arr); err == nil {
			out := make([]string, 0, len(arr))
			for _, v := range arr {
				sv, ok := v.(string)
				if !ok {
					// JSON 数组里混进数字（如 [123]）时按整数文本收，不当成非法整条丢
					sv = Itoa(intOfAny(map[string]any{"v": v}, "v"))
				}
				if t := strings.TrimSpace(sv); t != "" {
					out = append(out, t)
				}
			}
			return uniqueStrings(out)
		}
		// JSON 解析失败（如 "[abc" 这种手填脏值）继续走分隔串分支，不放行整条被绕过
	}
	fields := strings.FieldsFunc(s, keyAccessListSep)
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if t := strings.TrimSpace(f); t != "" {
			out = append(out, t)
		}
	}
	return uniqueStrings(out)
}

// KeyAccessIP 判定真实 IP 是否被该 Key 的 IP 访问控制拒绝；放行返回空串。
// 顺序与 §4.2 一致：黑名单优先（命中即拒），再看白名单（空=不限，非空须命中）。
// ip 解析失败时：黑名单不误伤，但白名单非空即拒（确认不了来源 != 在白名单里）。
func KeyAccessIP(key map[string]any, ip string) string {
	if key == nil {
		return ""
	}
	norm := IPNormalize(ip)
	if black := KeyAccessList(strOfKey(key, "ip_blacklist")); len(black) > 0 {
		if ipListMatches(black, norm, ip) {
			return KeyAccessIPBlocked
		}
	}
	white := KeyAccessList(strOfKey(key, "ip_whitelist"))
	if len(white) > 0 && !ipListMatches(white, norm, ip) {
		return KeyAccessIPNotAllowed
	}
	return ""
}

// ipListMatches 列表里是否有任一项命中 ip（支持单 IP 与 CIDR，IPv4/IPv6 通用）。
//
// 单 IP 走 IPInCIDR（它对无 "/" 的项做规范化后相等比较）；
// 规范化失败时退回原始串比较，避免带端口的脏值让黑名单失效。
func ipListMatches(list []string, norm, raw string) bool {
	if norm == "" {
		return false
	}
	for _, item := range list {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if IPInCIDR(norm, item) {
			return true
		}
		if !strings.Contains(item, "/") && item == raw {
			return true
		}
	}
	return false
}

// KeyAccessModel 判定该 Key 是否允许调用 model；允许返回空串。
// allowed_models 空 → 回退 key_tiers 既有语义（交给选源层的 key_type_mismatch）；
// 非空 → 严格按列表，不在列表内一律 model_forbidden（先于选源，零上游调用）。
// 匹配同时认原始模型名与去档位前缀的裸名（前端常只存裸名，请求可能带前缀）。
func KeyAccessModel(key map[string]any, model string) string {
	if key == nil {
		return ""
	}
	allow := KeyAccessList(strOfKey(key, "allowed_models"))
	if len(allow) == 0 {
		return "" // 回退 key_tiers（既有逻辑，不在本层重复判）
	}
	m := strings.TrimSpace(model)
	if m == "" {
		return "" // 目前没有模型名（如 /v1/models 列表），不误伤
	}
	for _, item := range allow {
		if item == "*" || item == m {
			return ""
		}
	}
	if i := strings.Index(m, "/"); i > 0 {
		bare := strings.TrimSpace(m[i+1:])
		for _, item := range allow {
			if item == bare {
				return ""
			}
		}
	}
	return KeyAccessModelForbidden
}

// KeyAccessSource 判定该 Key 是否允许使用源 srcID；允许返回空串。
//
// allowed_sources 空 = 不限；非空时 srcID 必须在列表里。列表项是
// api_sources.id 的十进制串（也容忍带 "source_" 前缀的历史写法）。
func KeyAccessSource(key map[string]any, srcID int) string {
	if key == nil {
		return ""
	}
	allow := KeyAccessList(strOfKey(key, "allowed_sources"))
	if len(allow) == 0 {
		return ""
	}
	if srcID <= 0 {
		return KeyAccessSourceForbidden // 源 ID 未知时保守拒绝（白名单存在）
	}
	want := Itoa(srcID)
	for _, item := range allow {
		if item == "*" || item == want || item == "source_"+want {
			return ""
		}
	}
	return KeyAccessSourceForbidden
}

// KeyAccessSourceAllowedID 供选源层使用的布尔包装：该源是否在 allowed_sources 内。
//
// 用布尔而不是错误码：selector 的候选过滤只需要「留/丢」，
// 拒绝文案由 httpsrv 统一写（与本文件的 KeyAccessSource 同一判定）。
func KeyAccessSourceAllowedID(key map[string]any, srcID int) bool {
	return KeyAccessSource(key, srcID) == ""
}

// KeyAccessCheck 一次请求的访问控制总判定（顺序固定：IP 黑 → IP 白 → 模型 → 源）。
//
// 只在「请求进入上游之前」调用；返回空串表示四项都通过。
// 并发上限（max_concurrent）与 TPM（tpm_limit）不在此函数：它们各自要
// 原子计数，由 concurrency.go / tpm.go 负责，见 §4.2 的第 6、7 步。
func KeyAccessCheck(key map[string]any, ip, model string) string {
	if r := KeyAccessIP(key, ip); r != "" {
		return r
	}
	if r := KeyAccessModel(key, model); r != "" {
		return r
	}
	return ""
}

// strOfKey 读 client_keys 行里的字符串列（nil/非字符串按空串处理）。
//
// 与 httpsrv.strOf 同义但留在 app 包内：判定层不能反向依赖 httpsrv。
func strOfKey(key map[string]any, k string) string {
	if key == nil {
		return ""
	}
	if s, ok := key[k].(string); ok {
		return s
	}
	return ""
}
