// 账号层限额字段（weight/并发/RPM/TPM/有效期）的读取与 §4.5 语义校验。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"strings"
	"time"
)

// AccountLimits source_keys 行的账号限额与状态字段。
// 指针字段 nil 表示数据库 NULL（未知/不限），绝不转成 0 伪装。
type AccountLimits struct {
	Weight         int
	MaxConcurrency *int
	RPMLimit       *int
	TPMLimit       *int
	ExpiresAt      *string
	StatusReason   string
	LastErrorAt    string
	LastErrorCode  string
}

// AccountLimitsFromRow 从 source_keys 行读出限额字段（NULL 保持 nil）。
// weight 列缺失（未迁移库）时按列默认值 100 处理，不能落成 0=不参与加权。
func AccountLimitsFromRow(row map[string]any) AccountLimits {
	out := AccountLimits{Weight: 100}
	if row == nil {
		return out
	}
	if v, ok := row["weight"]; ok && v != nil {
		out.Weight = intOf(row, "weight")
	}
	out.MaxConcurrency = IntPtrOf(row, "max_concurrency")
	out.RPMLimit = IntPtrOf(row, "rpm_limit")
	out.TPMLimit = IntPtrOf(row, "tpm_limit")
	out.ExpiresAt = nonEmptyStrPtr(strOf(row, "expires_at"))
	out.StatusReason = strOf(row, "status_reason")
	out.LastErrorAt = strOf(row, "last_error_at")
	out.LastErrorCode = strOf(row, "last_error_code")
	return out
}

// NormalizeAccountLimits 按 §4.5 校验并归一账号限额；返回错误文案或空串。
//   - max_concurrency：NULL=不限；0 非法（提示改用禁用）；负数非法；正数合法
//   - rpm_limit/tpm_limit：NULL=不限；0 归一 NULL；负数非法；正数合法
//   - expires_at：空=永不过期；"0"/全零/过去时间非法；正数格式化为 datetime 串
//   - weight：0=不参与加权合法；负数非法
func NormalizeAccountLimits(in AccountLimits) (AccountLimits, string) {
	out := in
	if in.Weight < 0 {
		return out, "权重不能为负数"
	}
	if in.MaxConcurrency != nil {
		switch v := *in.MaxConcurrency; {
		case v == 0:
			return out, "最大并发不能为 0；如需禁止使用请改用禁用（disabled）"
		case v < 0:
			return out, "最大并发不能为负数"
		}
	}
	if in.RPMLimit != nil {
		if *in.RPMLimit < 0 {
			return out, "每分钟请求上限不能为负数"
		}
		if *in.RPMLimit == 0 {
			out.RPMLimit = nil
		}
	}
	if in.TPMLimit != nil {
		if *in.TPMLimit < 0 {
			return out, "每分钟 token 上限不能为负数"
		}
		if *in.TPMLimit == 0 {
			out.TPMLimit = nil
		}
	}
	exp, msg := normalizeAccountExpiresAt(in.ExpiresAt)
	if msg != "" {
		return out, msg
	}
	out.ExpiresAt = exp
	return out, ""
}

// SourceAccountLimits 读某密钥行的账号限额（NULL 保持 nil）。
func (a *App) SourceAccountLimits(keyRow map[string]any) AccountLimits {
	return AccountLimitsFromRow(keyRow)
}

// normalizeKeyInputLimits 把密钥入参的限额字段按 §4.5 归一。
func normalizeKeyInputLimits(k SourceKeyInput) (AccountLimits, string) {
	return NormalizeAccountLimits(AccountLimits{
		Weight:         k.Weight,
		MaxConcurrency: k.MaxConcurrency,
		RPMLimit:       k.RPMLimit,
		TPMLimit:       k.TPMLimit,
		ExpiresAt:      k.ExpiresAt,
	})
}

// validateSourceKeyLimits 保存前拦截非法限额（返回错误文案或空串，不落库）。
// 空明文行会被保存流程跳过，不校验其限额，避免空行误拦住整次保存。
func validateSourceKeyLimits(keys []SourceKeyInput) string {
	for _, k := range keys {
		if strings.TrimSpace(k.Value) == "" {
			continue
		}
		if _, msg := normalizeKeyInputLimits(k); msg != "" {
			return msg
		}
	}
	return ""
}

// tableColumnSet 一次查某表全部列名（小写）；查不到返回空集（未迁移库降级用）。
func (a *App) tableColumnSet(table string) map[string]bool {
	out := map[string]bool{}
	if a == nil || a.DB == nil {
		return out
	}
	rows, err := a.DB.Query(
		"SELECT column_name FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = ?", table)
	if err != nil {
		return out
	}
	for _, r := range rows {
		out[strings.ToLower(strOf(r, "column_name"))] = true
	}
	return out
}

// nonEmptyStrPtr 空串视为未设置（NULL 语义）。
func nonEmptyStrPtr(s string) *string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return &s
}

// normalizeAccountExpiresAt 校验并归一有效期：nil/空串→NULL；"0"/过去时间拒绝。
func normalizeAccountExpiresAt(p *string) (*string, string) {
	if p == nil {
		return nil, ""
	}
	raw := strings.TrimSpace(*p)
	if raw == "" {
		return nil, ""
	}
	if raw == "0" || strings.HasPrefix(raw, "0000-00-00") {
		return nil, "有效期不能为 0（立即过期），如需停用请使用禁用"
	}
	t, ok := parseExpiresAtTime(raw)
	if !ok {
		return nil, "有效期格式错误，应为 YYYY-MM-DD HH:MM:SS"
	}
	if !t.After(time.Now()) {
		return nil, "有效期不能早于当前时间"
	}
	s := t.In(time.Local).Format("2006-01-02 15:04:05")
	return &s, ""
}

// parseExpiresAtTime 解析常见时间文本（datetime / ISO / 日期），失败返回 false。
func parseExpiresAtTime(raw string) (time.Time, bool) {
	layouts := []string{"2006-01-02 15:04:05", "2006-01-02T15:04:05", time.RFC3339, "2006-01-02"}
	for _, l := range layouts {
		if t, err := time.ParseInLocation(l, raw, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
