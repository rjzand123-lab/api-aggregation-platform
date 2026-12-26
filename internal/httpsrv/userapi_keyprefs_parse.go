// 密钥「字段兼容」参数的统一解析。
//
// 新建密钥（key_create）与建后修改（key_compat_set）必须使用同一套校验，
// 否则同一个值在两个入口会得到不同结果。这里只做解析与 JSON 序列化，
// 不碰数据库、不做归属校验。
package httpsrv

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

// parseCompatPrefs 规范化并校验字段兼容参数。
//
// 返回的 payload 可直接用于落库与 apiOK；errMsg 非空表示入参不合法。
// mode 支持历史别名（见 validCompatMode），但新写入的值统一转小写。
func parseCompatPrefs(mode string, rawFields any) (map[string]any, string) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if !validCompatMode(mode) {
		return nil, "mode 取值必须是 passthrough / convert_only / ensure"
	}
	fields := map[string]string{}
	if raw, ok := rawFields.(map[string]any); ok {
		for k, v := range raw {
			sv, _ := v.(string)
			sv = strings.ToLower(strings.TrimSpace(sv))
			if sv == "" {
				continue
			}
			if !validCompatMode(sv) {
				return nil, "字段 " + k + " 的策略取值必须是 passthrough / convert_only / ensure"
			}
			fields[strings.ToLower(strings.TrimSpace(k))] = sv
		}
	}
	return map[string]any{"mode": mode, "fields": fields}, ""
}

// compatPrefsJSON 把解析后的兼容配置序列化为 client_keys.compat_json 的存储格式。
func compatPrefsJSON(payload map[string]any) string {
	raw, _ := json.Marshal(payload)
	return string(raw)
}

// createCompatPrefs 读取创建表单里的 compat 对象；没传时用默认策略。
//
// 表单结构：{"compat":{"mode":"ensure","fields":{"thinking":"drop"}}}。
// 缺省 convert_only 与网关默认行为一致（仅转换，转不了原样发送）。
func createCompatPrefs(body map[string]any) (map[string]any, string) {
	mode := "convert_only"
	var rawFields any
	if raw, exists := body["compat"]; exists && raw != nil {
		obj, ok := raw.(map[string]any)
		if !ok {
			return nil, "字段兼容参数格式不正确"
		}
		if m := strings.TrimSpace(strOf(obj, "mode")); m != "" {
			mode = m
		}
		rawFields = obj["fields"]
	}
	return parseCompatPrefs(mode, rawFields)
}

// parseQuotaLimit 校验消费封顶金额；false 表示负数等非法值。
func parseQuotaLimit(v any) (float64, bool) {
	// 不能直接用 floatOfAny：它只认 float64/int64，且解析字符串时会丢掉
	// 负号（"-1" → 1）。封顶金额是钱，负数必须被拦住，因此这里单独严格处理。
	var limit float64
	switch x := v.(type) {
	case int:
		limit = float64(x)
	case int64:
		limit = float64(x)
	case float64:
		limit = x
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil {
			limit = f
		} else {
			// 兼容带货币符号等历史输入（如 "￥12.5"），保留原有宽松度。
			limit = floatOfAny(x)
		}
	default:
		limit = floatOfAny(v)
	}
	if math.IsNaN(limit) || math.IsInf(limit, 0) || limit < 0 {
		return 0, false
	}
	return limit, true
}

// createKeyPrefs 创建密钥时一次写入的常用偏好。
type createKeyPrefs struct {
	quota      float64
	compatJSON string
	trim       int
	dsh        int
	autoGen    int
}

// parseCreateKeyPrefs 从创建请求里提取并校验常用偏好。
//
// 缺省值与老行为一致：封顶 0、字段兼容 convert_only、
// 超长处置未表态（-1，判定层按不允许裁剪）、dsh 跟随全局（-1）。
func parseCreateKeyPrefs(body map[string]any) (createKeyPrefs, string) {
	p := createKeyPrefs{trim: -1, dsh: -1, autoGen: 0}
	if v, ok := body["quota_limit"]; ok {
		limit, valid := parseQuotaLimit(v)
		if !valid {
			return p, "封顶金额不能为负"
		}
		p.quota = limit
	}
	compat, compatErr := createCompatPrefs(body)
	if compatErr != "" {
		return p, compatErr
	}
	p.compatJSON = compatPrefsJSON(compat)
	p.trim = keyTrimAccept(body)
	p.dsh = keyDSHSessionAccept(body)
	p.autoGen = keyAutoGenSessionID(body)
	return p, ""
}
