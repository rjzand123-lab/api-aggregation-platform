// 模型注册中心 façade：强类型绑定/能力、解析入口、快照写入与配置读取。
package app

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"aiapigo/internal/config"
)

// ---- 绑定与能力类型 ----

// ModelBinding 公共模型 → 上游模型的绑定行（model_alias_bindings）
type ModelBinding struct {
	ID              int64  `json:"id"`
	PublicModel     string `json:"public_model"`
	ProviderID      *int   `json:"provider_id,omitempty"`
	ChannelID       *int   `json:"channel_id,omitempty"`
	UpstreamModel   string `json:"upstream_model"`
	UpstreamModelID *int   `json:"upstream_model_id,omitempty"`
	Priority        int    `json:"priority"`
	Status          int    `json:"status"`
	MigratedFrom    string `json:"migrated_from"`
}

// ReasoningEffort reasoning_effort 键：bool（是否支持）或 string[]（支持的档位）；nil=未知。
type ReasoningEffort struct {
	Enabled *bool
	Levels  []string
}

// MarshalJSON 按「档位数组优先，其次布尔」输出，nil 输出 null。
func (r ReasoningEffort) MarshalJSON() ([]byte, error) {
	if r.Levels != nil {
		return json.Marshal(r.Levels)
	}
	if r.Enabled != nil {
		return json.Marshal(*r.Enabled)
	}
	return []byte("null"), nil
}

// UnmarshalJSON 接受 bool 或 string[]。
func (r *ReasoningEffort) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" {
		return nil
	}
	if s[0] == '[' {
		var levels []string
		if err := json.Unmarshal(b, &levels); err != nil {
			return err
		}
		r.Levels = levels
		r.Enabled = nil
		return nil
	}
	var enabled bool
	if err := json.Unmarshal(b, &enabled); err != nil {
		return err
	}
	r.Enabled = &enabled
	r.Levels = nil
	return nil
}

// ModelCapability 能力键表（§4.3 16 键）；nil 表示未知，不允许用 0 伪装未知。
type ModelCapability struct {
	ContextWindow    *int             `json:"context_window,omitempty"`
	MaxInputTokens   *int             `json:"max_input_tokens,omitempty"`
	MaxOutputTokens  *int             `json:"max_output_tokens,omitempty"`
	Reasoning        *bool            `json:"reasoning,omitempty"`
	ReasoningEffort  *ReasoningEffort `json:"reasoning_effort,omitempty"`
	ThinkingBudget   *bool            `json:"thinking_budget,omitempty"`
	Tools            *bool            `json:"tools,omitempty"`
	Vision           *bool            `json:"vision,omitempty"`
	AudioInput       *bool            `json:"audio_input,omitempty"`
	AudioOutput      *bool            `json:"audio_output,omitempty"`
	Video            *bool            `json:"video,omitempty"`
	JSONMode         *bool            `json:"json_mode,omitempty"`
	StructuredOutput *bool            `json:"structured_output,omitempty"`
	PromptCache      *bool            `json:"prompt_cache,omitempty"`
	Batch            *bool            `json:"batch,omitempty"`
	Streaming        *bool            `json:"streaming,omitempty"`
}

// hasAny 是否至少声明了一个能力键（全未知时视为未命中）。
func (c ModelCapability) hasAny() bool { return len(c.ToMap()) > 0 }

// CanonicalJSON 固定字段顺序、省略未知键的规范 JSON，用于哈希与落库。
func (c ModelCapability) CanonicalJSON() string {
	b, err := json.Marshal(c)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// CapabilityHash CanonicalJSON 的 sha1 十六进制串（40 字符）。
func (c ModelCapability) CapabilityHash() string {
	sum := sha1.Sum([]byte(c.CanonicalJSON()))
	return hex.EncodeToString(sum[:])
}

// FromMap 由能力 JSON 对象还原；缺失/null 键保持 nil（未知）。
func (c *ModelCapability) FromMap(m map[string]any) {
	if c == nil || m == nil {
		return
	}
	c.ContextWindow = mcCapIntOf(m["context_window"])
	c.MaxInputTokens = mcCapIntOf(m["max_input_tokens"])
	c.MaxOutputTokens = mcCapIntOf(m["max_output_tokens"])
	c.Reasoning = mcCapBoolOf(m["reasoning"])
	c.ReasoningEffort = mcCapEffortOf(m["reasoning_effort"])
	c.ThinkingBudget = mcCapBoolOf(m["thinking_budget"])
	c.Tools = mcCapBoolOf(m["tools"])
	c.Vision = mcCapBoolOf(m["vision"])
	c.AudioInput = mcCapBoolOf(m["audio_input"])
	c.AudioOutput = mcCapBoolOf(m["audio_output"])
	c.Video = mcCapBoolOf(m["video"])
	c.JSONMode = mcCapBoolOf(m["json_mode"])
	c.StructuredOutput = mcCapBoolOf(m["structured_output"])
	c.PromptCache = mcCapBoolOf(m["prompt_cache"])
	c.Batch = mcCapBoolOf(m["batch"])
	c.Streaming = mcCapBoolOf(m["streaming"])
}

// ToMap 只输出已知键（nil 不出现），供对外响应与调试使用。
func (c ModelCapability) ToMap() map[string]any {
	out := map[string]any{}
	putInt := func(k string, v *int) {
		if v != nil {
			out[k] = *v
		}
	}
	putBool := func(k string, v *bool) {
		if v != nil {
			out[k] = *v
		}
	}
	putInt("context_window", c.ContextWindow)
	putInt("max_input_tokens", c.MaxInputTokens)
	putInt("max_output_tokens", c.MaxOutputTokens)
	putBool("reasoning", c.Reasoning)
	if c.ReasoningEffort != nil {
		if c.ReasoningEffort.Levels != nil {
			out["reasoning_effort"] = append([]string(nil), c.ReasoningEffort.Levels...)
		} else if c.ReasoningEffort.Enabled != nil {
			out["reasoning_effort"] = *c.ReasoningEffort.Enabled
		}
	}
	putBool("thinking_budget", c.ThinkingBudget)
	putBool("tools", c.Tools)
	putBool("vision", c.Vision)
	putBool("audio_input", c.AudioInput)
	putBool("audio_output", c.AudioOutput)
	putBool("video", c.Video)
	putBool("json_mode", c.JSONMode)
	putBool("structured_output", c.StructuredOutput)
	putBool("prompt_cache", c.PromptCache)
	putBool("batch", c.Batch)
	putBool("streaming", c.Streaming)
	return out
}

// ---- 能力 JSON 解析辅助 ----

// mcCapFromJSON 解析能力 JSON；空/非法/无任何已知键返回 false。
func mcCapFromJSON(raw string) (ModelCapability, bool) {
	var c ModelCapability
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return c, false
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return c, false
	}
	c.FromMap(m)
	return c, c.hasAny()
}

func mcCapIntOf(v any) *int {
	switch x := v.(type) {
	case int:
		n := x
		return &n
	case int64:
		n := int(x)
		return &n
	case float64:
		n := int(x)
		return &n
	case json.Number:
		if i, err := x.Int64(); err == nil {
			n := int(i)
			return &n
		}
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
			return &n
		}
	}
	return nil
}

func mcCapBoolOf(v any) *bool {
	switch x := v.(type) {
	case bool:
		b := x
		return &b
	case float64:
		b := x != 0
		return &b
	case int:
		b := x != 0
		return &b
	case int64:
		b := x != 0
		return &b
	case string:
		if b, ok := boolOfAny(x); ok {
			return &b
		}
	}
	return nil
}

func mcCapEffortOf(v any) *ReasoningEffort {
	switch x := v.(type) {
	case bool:
		b := x
		return &ReasoningEffort{Enabled: &b}
	case []string:
		levels := mcDedupeStrings(x)
		if len(levels) == 0 {
			return nil
		}
		return &ReasoningEffort{Levels: levels}
	case []any:
		var levels []string
		for _, item := range x {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				levels = append(levels, strings.TrimSpace(s))
			}
		}
		levels = mcDedupeStrings(levels)
		if len(levels) == 0 {
			return nil
		}
		return &ReasoningEffort{Levels: levels}
	}
	return nil
}

func mcDedupeStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// ---- façade 方法 ----

// ResolveUpstreamModel 公共模型 → 该渠道下的上游真实模型（绑定表）。
// public_model 含 "/" 直接不命中；表缺失/DB 不可用返回 (nil,false) 不 panic。
func (a *App) ResolveUpstreamModel(channelID int, publicModel string) (*ModelBinding, bool) {
	pm := strings.TrimSpace(publicModel)
	if a == nil || channelID <= 0 || pm == "" || strings.Contains(pm, "/") {
		return nil, false
	}
	if b, ok := mcPickBinding(a.ChannelModelBindings(channelID), pm); ok {
		return &b, true
	}
	return nil, false
}

// mcPickBinding 纯函数：在已按 priority、id 升序的绑定列表中取第一条匹配公共模型（大小写不敏感）。
func mcPickBinding(list []ModelBinding, publicModel string) (ModelBinding, bool) {
	pm := strings.TrimSpace(publicModel)
	if pm == "" || strings.Contains(pm, "/") {
		return ModelBinding{}, false
	}
	for _, b := range list {
		if b.Status == 0 {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(b.PublicModel), pm) {
			return b, true
		}
	}
	return ModelBinding{}, false
}

// ChannelModelBindings 渠道可用绑定（渠道专属 + 供应商范围），按 priority、id 升序。
func (a *App) ChannelModelBindings(channelID int) []ModelBinding {
	if a == nil || channelID <= 0 {
		return nil
	}
	if cached, ok := mcCacheGetBindings(a, channelID); ok {
		return cached
	}
	if a.DB == nil {
		return nil
	}
	list, err := mcLoadChannelBindings(a, channelID)
	if err != nil {
		return nil
	}
	mcCacheSetBindings(a, channelID, list)
	return list
}

// EffectiveCapability 取「渠道 × 上游模型」能力：快照 > 能力定义 > model_meta 探测值。
func (a *App) EffectiveCapability(channelID int, upstreamModel string) (*ModelCapability, bool) {
	um := strings.TrimSpace(upstreamModel)
	if a == nil || channelID <= 0 || um == "" {
		return nil, false
	}
	if entry, ok := mcCacheGetCap(a, channelID, um); ok {
		if !entry.Found || entry.Cap == nil {
			return nil, false
		}
		c := *entry.Cap
		return &c, true
	}
	if a.DB == nil {
		return nil, false
	}
	hadErr := false
	if cap, ok, err := mcLoadLatestSnapshotCap(a, channelID, um); err != nil {
		hadErr = true
	} else if ok {
		mcCacheSetCap(a, channelID, um, capCacheEntry{Found: true, Cap: cap})
		return cap, true
	}
	if cap, ok, err := mcLoadUpstreamDefinitionCap(a, um); err != nil {
		hadErr = true
	} else if ok {
		mcCacheSetCap(a, channelID, um, capCacheEntry{Found: true, Cap: cap})
		return cap, true
	}
	if cap, ok, err := mcLoadModelMetaCap(a, channelID, um); err != nil {
		hadErr = true
	} else if ok {
		mcCacheSetCap(a, channelID, um, capCacheEntry{Found: true, Cap: cap})
		return cap, true
	}
	if !hadErr {
		mcCacheSetCap(a, channelID, um, capCacheEntry{Found: false})
	}
	return nil, false
}

// SnapshotCapability 写入能力快照（同渠道+上游模型+能力哈希复用已有 id）。
// model_center_snapshot_write 关闭时返回 (0,nil) 表示跳过写入。
func (a *App) SnapshotCapability(channelID int, upstreamModel string, cap ModelCapability, from string) (int64, error) {
	um := strings.TrimSpace(upstreamModel)
	if a == nil || a.DB == nil {
		return 0, errors.New("数据库不可用")
	}
	if channelID <= 0 || um == "" {
		return 0, errors.New("渠道与上游模型不能为空")
	}
	if !a.ModelCenterSnapshotWrite() {
		return 0, nil
	}
	from = strings.TrimSpace(from)
	if from == "" {
		from = "manual"
	}
	hash := cap.CapabilityHash()
	if id, ok, err := mcFindSnapshotByHash(a, channelID, um, hash); err != nil {
		return 0, err
	} else if ok {
		return id, nil
	}
	id, err := mcInsertSnapshot(a, channelID, um, cap.CanonicalJSON(), hash, from)
	if err != nil {
		if id2, ok, e2 := mcFindSnapshotByHash(a, channelID, um, hash); e2 == nil && ok {
			return id2, nil
		}
		return 0, err
	}
	mcInvalidateCap(a, channelID, um)
	return id, nil
}

// ---- 配置读取 ----

// ModelBindingsSource 绑定来源开关：new|legacy|both，非法值回退 both。
func (a *App) ModelBindingsSource() string {
	raw := ""
	if a != nil {
		raw = strings.ToLower(strings.TrimSpace(a.SettingGet("model_bindings_source", "")))
	}
	switch raw {
	case "new", "legacy", "both":
		return raw
	}
	if spec, ok := config.SpecOf("model_bindings_source"); ok && spec.Default != "" {
		return spec.Default
	}
	return "both"
}

// ModelCenterSnapshotWrite 是否写能力快照（默认 true）。
func (a *App) ModelCenterSnapshotWrite() bool {
	if a == nil {
		return true
	}
	return a.SettingBool("model_center_snapshot_write")
}
