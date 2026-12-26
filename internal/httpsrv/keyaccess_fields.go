// 阶段 7 T7.4：API Key 访问控制字段的入参解析与落库辅助。
// 只处理 6 个访问控制列（ip_whitelist / ip_blacklist / allowed_models /
// allowed_sources / max_concurrent / tpm_limit）；偏好类开关在 keyfields.go。
// 列表统一走 app.KeyAccessList（同口径），落库前规范化为「去重、逗号分隔」；
// 上限字段必须是非负整数，脏值直接拒绝。
package httpsrv

import (
	"strings"

	"aiapigo/internal/app"
)

// keyAccessLimits 一个 Key 的访问控制字段值（解析后的规范形态）
type keyAccessLimits struct {
	IPWhitelist    string
	IPBlacklist    string
	AllowedModels  string
	AllowedSources string
	MaxConcurrent  int
	TPMLimit       int
}

// parseKeyAccessLimits 解析创建/更新请求里的访问控制字段。
// 返回 (值, 是否非法)。合法但未提交的字段返回零值（空/0 = 不限），由调用方
// 决定「未传保持原值」还是「按零值写入」。列表只做规范化（分隔符/去重/裁剪），
// 不校验 IP/CIDR 语法——判定层按「不命中」处理，不该因一个手误让保存失败。
func parseKeyAccessLimits(body map[string]any) (keyAccessLimits, bool) {
	var v keyAccessLimits
	if raw, ok := body["ip_whitelist"]; ok && raw != nil {
		v.IPWhitelist = normalizeKeyAccessList(strOf(body, "ip_whitelist"))
	}
	if raw, ok := body["ip_blacklist"]; ok && raw != nil {
		v.IPBlacklist = normalizeKeyAccessList(strOf(body, "ip_blacklist"))
	}
	if raw, ok := body["allowed_models"]; ok && raw != nil {
		v.AllowedModels = normalizeKeyAccessList(strOf(body, "allowed_models"))
	}
	if raw, ok := body["allowed_sources"]; ok && raw != nil {
		v.AllowedSources = normalizeKeyAccessList(strOf(body, "allowed_sources"))
	}
	if raw, ok := body["max_concurrent"]; ok && raw != nil {
		n, valid := parseNonNegLimit(raw)
		if !valid {
			return v, false
		}
		v.MaxConcurrent = n
	}
	if raw, ok := body["tpm_limit"]; ok && raw != nil {
		n, valid := parseNonNegLimit(raw)
		if !valid {
			return v, false
		}
		v.TPMLimit = n
	}
	return v, true
}

// normalizeKeyAccessList 把列表入参收敛成「逗号分隔的规范串」。
//
// 入参可能是 JSON 数组（前端多选框直接提交数组）或字符串（文本框提交
// "a\nb"）——两种都交给 app.KeyAccessList 统一解析，再以逗号拼回。
// 空列表返回空串（= 该维度不限），保证后端判定看到的空值只有一种形态。
func normalizeKeyAccessList(raw string) string {
	items := app.KeyAccessList(raw)
	if len(items) == 0 {
		return ""
	}
	return strings.Join(items, ",")
}

// parseNonNegLimit 解析 0=不限 的正整数上限（max_concurrent / tpm_limit）。
//
// 负数、非数字一律非法：这两个字段直接决定「拒绝还是放行」，脏值不能
// 静默变成 0（那等于把用户显式设的上限悄悄取消掉）。
func parseNonNegLimit(raw any) (int, bool) {
	var n int
	switch x := raw.(type) {
	case int:
		n = x
	case int64:
		n = int(x)
	case float64:
		if x != float64(int(x)) {
			return 0, false
		}
		n = int(x)
	case string:
		// 只接受纯数字串：atoiSafe 把 "abc" 也当 0（= 不限），那样脏值会
		// 静默变成「取消上限」，所以这里先校验字符集，非法即报错。
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, true // 空串 = 不限
		}
		if !isDigitsOnly(s) {
			return 0, false
		}
		n = atoiSafe(s)
	default:
		return 0, false
	}
	if n < 0 {
		return 0, false
	}
	return n, true
}

// isDigitsOnly 是否只含 ASCII 数字
func isDigitsOnly(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// keyAccessColumns 访问控制 6 列的 INSERT 列名与占位符（建密钥用）。
//
// 与 INSERT 语句里的 VALUES 顺序一一对应；抽成常量是为了避免两处
// 手写顺序漂移（列与参数错位会静默写进相邻列）。
const keyAccessColumns = "ip_whitelist, ip_blacklist, allowed_models, allowed_sources, max_concurrent, tpm_limit"

// keyAccessInsertArgs 建密钥时的 6 个访问控制参数（顺序与 keyAccessColumns 一致）
func keyAccessInsertArgs(a keyAccessLimits) []any {
	return []any{a.IPWhitelist, a.IPBlacklist, a.AllowedModels, a.AllowedSources, a.MaxConcurrent, a.TPMLimit}
}

// keyAccessUpdateSet 更新密钥时的 SET 片段与参数（顺序固定）
func keyAccessUpdateSet(a keyAccessLimits) (string, []any) {
	cols := []string{"ip_whitelist", "ip_blacklist", "allowed_models", "allowed_sources", "max_concurrent", "tpm_limit"}
	parts := make([]string, 0, len(cols))
	for _, c := range cols {
		parts = append(parts, c+" = ?")
	}
	return strings.Join(parts, ", "), keyAccessInsertArgs(a)
}

// keyAccessRow 从 client_keys 行读访问控制字段（列表/后台回显用）
func keyAccessRow(row map[string]any) keyAccessLimits {
	return keyAccessLimits{
		IPWhitelist:    strOf(row, "ip_whitelist"),
		IPBlacklist:    strOf(row, "ip_blacklist"),
		AllowedModels:  strOf(row, "allowed_models"),
		AllowedSources: strOf(row, "allowed_sources"),
		MaxConcurrent:  appInt(row, "max_concurrent"),
		TPMLimit:       appInt(row, "tpm_limit"),
	}
}

// keyAccessPayload 后台/用户端回显用的字段集合（空值也回，前端好渲染）
func keyAccessPayload(row map[string]any) map[string]any {
	v := keyAccessRow(row)
	return map[string]any{
		"ip_whitelist":    v.IPWhitelist,
		"ip_blacklist":    v.IPBlacklist,
		"allowed_models":  v.AllowedModels,
		"allowed_sources": v.AllowedSources,
		"max_concurrent":  v.MaxConcurrent,
		"tpm_limit":       v.TPMLimit,
	}
}

// mergeKeyAccessFields 把 6 个访问控制列合并进「密钥列表的一行」响应。
//
// 列表接口的既有字段映射是显式白名单（逐字段手写），新增列必须显式合并：
// 放在 keyaccess_fields.go 里统一做，避免用户端/管理端两份列表各写一份
// 键名（写错一个键前端就渲染不出来）。
func mergeKeyAccessFields(dst map[string]any, row map[string]any) {
	if dst == nil {
		return
	}
	for k, v := range keyAccessPayload(row) {
		dst[k] = v
	}
}
