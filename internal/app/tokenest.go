// Token 估算器唯一入口（阶段 5）：文本/工具/多模态统一走这里。
//
// 所有系数（CJK/非 CJK/工具每 token 字符数/每图 token/音频每秒 token）
// 集中来自 token_estimators 表的启用版本；表不存在或 DB/Redis 不可用时
// 回落到本文件的 default 常量，保证行为与旧实现完全一致。
package app

import (
	"encoding/json"
	"log"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// 默认估算系数（default，仅作 DB 缺表/无配置时的兜底）。
//
// CJK 0.6、非 CJK 0.25、工具 4 字符/token 与旧实现逐字一致；
// 多模态常量按「每图 1000 token、音频每秒 32 token、文件每页 1000 token」。
const (
	defaultCJKPerChar      = TokenCJKPerChar
	defaultNonCJKPerChar   = 0.25
	defaultToolCharsPerTok = 4.0
	defaultImageTokens     = 1000
	defaultAudioPerSec     = 32
	defaultFilePerPage     = 1000
)

// 估算器标识与版本
const (
	estIDText = "text/1.0"
	estIDMM   = "mm/1.0"
)

// estParamsTTL 系数表进程内缓存的 TTL（5 分钟）
const estParamsTTL = 5 * time.Minute

// estRedisTTL 系数表在 Redis 里的共享缓存 TTL（秒）
const estRedisTTL = 300

// estParams 估算系数集合
type estParams struct {
	CJKPerChar      float64
	NonCJKPerChar   float64
	ToolCharsPerTok float64
	ImageTokens     int64
	AudioPerSec     int64
	FilePerPage     int64
}

// defaultEstParams 默认系数集合（旧实现口径）
var defaultEstParams = estParams{
	CJKPerChar:      defaultCJKPerChar,
	NonCJKPerChar:   defaultNonCJKPerChar,
	ToolCharsPerTok: defaultToolCharsPerTok,
	ImageTokens:     defaultImageTokens,
	AudioPerSec:     defaultAudioPerSec,
	FilePerPage:     defaultFilePerPage,
}

// estCacheState 系数与校准系数表的进程内缓存
type estCacheState struct {
	params      estParams
	calibration map[string]float64 // model（或 "*"）→ 字符/token
	expires     time.Time
	loaded      bool
}

var (
	estCacheMu    sync.Mutex
	estCache      estCacheState
	estLoadFailed atomic.Bool // 表不存在/DB 不可用只告警一次
)

// EstimateInput 估算输入：消息列表、tools、system
type EstimateInput struct {
	Model    string
	Messages []any
	Tools    any
	System   string
}

// TokenEstimate 一次估算的结果与来源（不伪装成上游计量）
type TokenEstimate struct {
	TextTokens  int
	ImageTokens int64
	AudioTokens int64
	ToolTokens  int
	Overhead    int
	Total       int64
	EstimatorID string
	RatioUsed   float64
	Confidence  string // "calibrated" | "heuristic"
}

// EstimateTokens 唯一的估算入口
//
// 对纯文本 + tools 输入，Total 等于旧 EstTokensMessages(msgs,nil)+EstTokensTools(tools)。
func EstimateTokens(input EstimateInput) TokenEstimate {
	p, _ := estParamsCached()
	ratio := TokenizerRatio(input.Model)

	textTokens := 0
	overhead := 0
	imageTok, audioTok := int64(0), int64(0)
	hasMM := false
	for _, m := range input.Messages {
		mm, ok := m.(map[string]any)
		if !ok {
			continue
		}
		overhead += TokenMsgOverhead
		// 逐条向上取整后再累加：与旧 EstTokensMessages 的取整顺序一致
		textTokens += estMessageTextTokens(mm, ratio)
		img, aud, mmFound := multimodalTokens(mm, p)
		imageTok += img
		audioTok += aud
		if mmFound {
			hasMM = true
		}
	}
	if input.System != "" {
		var t tokCounter
		t.add(input.System)
		textTokens += tokensFromParams(t.chars, t.bytes, ratio, p)
	}
	toolTokens := estToolsWithParams(input.Tools, p)

	est := TokenEstimate{
		TextTokens:  textTokens,
		ImageTokens: imageTok,
		AudioTokens: audioTok,
		ToolTokens:  toolTokens,
		Overhead:    overhead,
		EstimatorID: estIDText,
		Confidence:  "heuristic",
		Total:       int64(textTokens) + imageTok + audioTok + int64(toolTokens) + int64(overhead),
	}
	if hasMM || imageTok > 0 || audioTok > 0 {
		est.EstimatorID = estIDText + "+" + estIDMM
	}
	if ratio != nil && *ratio > 0 {
		est.Confidence = "calibrated"
		est.RatioUsed = *ratio
	}
	return est
}

// estMessageTextTokens 一条消息的内容文本 token（不含结构开销）
func estMessageTextTokens(mm map[string]any, ratio *float64) int {
	p, _ := estParamsCached()
	var t tokCounter
	addMessageText(mm, &t)
	return tokensFromParams(t.chars, t.bytes, ratio, p)
}

// tokensFromParams 与 tokensFrom 同公式，但系数可来自 token_estimators
func tokensFromParams(chars, bytes int, ratio *float64, p estParams) int {
	if chars == 0 {
		return 0
	}
	if ratio != nil && *ratio > 0 {
		return int(math.Ceil(float64(chars) / *ratio))
	}
	cjk := int(math.Max(0, math.Min(float64(chars), float64(bytes-chars)/2)))
	return int(math.Ceil(float64(cjk)*p.CJKPerChar + float64(chars-cjk)*p.NonCJKPerChar))
}

// estToolsWithParams 工具定义 token：JSON 字节数 / 每 token 字符数，向上取整
func estToolsWithParams(tools any, p estParams) int {
	if tools == nil {
		return 0
	}
	b, err := encodeJSON(tools)
	if err != nil {
		return 0
	}
	cpt := p.ToolCharsPerTok
	if cpt <= 0 {
		cpt = defaultToolCharsPerTok
	}
	return int(math.Ceil(float64(len(b)) / cpt))
}

// multimodalTokens 统计一条消息里多模态块（图片/音频/文件）的 token
//
// type：image/image_url/input_image → 每块 ImageTokens；audio/input_audio →
// 每秒 AudioPerSec（duration 缺失按 1 秒）；file/document → 每页 FilePerPage
// （pages 缺失按 1 页）。文件 token 归入 ImageTokens 桶。
func multimodalTokens(mm map[string]any, p estParams) (image, audio int64, found bool) {
	arr, ok := mm["content"].([]any)
	if !ok {
		return 0, 0, false
	}
	for _, part := range arr {
		pm, ok := part.(map[string]any)
		if !ok {
			continue
		}
		typ := strings.ToLower(strings.TrimSpace(strOf(pm, "type")))
		switch typ {
		case "image", "image_url", "input_image":
			image += p.ImageTokens
			found = true
		case "audio", "input_audio":
			secs := float64(1)
			if d, ok := estFloat(pm["duration"]); ok && d > 0 {
				secs = d
			} else if inner, ok := pm["input_audio"].(map[string]any); ok {
				if d, ok := estFloat(inner["duration"]); ok && d > 0 {
					secs = d
				}
			}
			audio += int64(math.Ceil(secs * float64(p.AudioPerSec)))
			found = true
		case "file", "document":
			pages := float64(1)
			if n, ok := estFloat(pm["pages"]); ok && n > 0 {
				pages = n
			}
			image += int64(math.Ceil(pages * float64(p.FilePerPage)))
			found = true
		}
	}
	return image, audio, found
}

// estFloat 宽松数字解析：兼容 int/int64/float64/json.Number/数字字符串
//
// 多模态块来自 JSON 时是 float64，但 Go 侧构造的 map 常写 int（单测/内部转换），
// 只认 float64 会把 pages/duration 当缺失。
func estFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case int32:
		return float64(x), true
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	}
	return toFloat(v)
}

// estParamsCached 读系数表（带 5 分钟 TTL 缓存）；缺表/DB nil 回落到默认值
func estParamsCached() (estParams, map[string]float64) {
	estCacheMu.Lock()
	defer estCacheMu.Unlock()
	if estCache.loaded && time.Now().Before(estCache.expires) {
		return estCache.params, estCache.calibration
	}
	p, calib := loadEstParams()
	estCache.params = p
	estCache.calibration = calib
	estCache.expires = time.Now().Add(estParamsTTL)
	estCache.loaded = true
	return p, calib
}

// resetEstCache 清空进程内系数缓存（单测用）
func resetEstCache() {
	estCacheMu.Lock()
	estCache = estCacheState{}
	estCacheMu.Unlock()
}

// loadEstParams 从 token_estimators 读取启用版本参数；失败用默认值
func loadEstParams() (estParams, map[string]float64) {
	p := defaultEstParams
	calib := map[string]float64{}
	a := Get()
	if a == nil {
		return p, calib
	}
	// Redis 共享缓存
	if raw, ok := estRedisGet(a, "tokenest:params"); ok {
		var rp estParams
		if json.Unmarshal([]byte(raw), &rp) == nil {
			rp = mergeEstParams(p, rp)
			var rc map[string]float64
			if raw2, ok2 := estRedisGet(a, "tokenest:calib"); ok2 {
				_ = json.Unmarshal([]byte(raw2), &rc)
			}
			if rc == nil {
				rc = map[string]float64{}
			}
			return rp, rc
		}
	}
	if a.DB == nil {
		return p, calib
	}
	rows, err := a.DB.Query(
		`SELECT estimator_id, kind, params_json, version FROM token_estimators
		  WHERE status = 1 ORDER BY id ASC`)
	if err != nil {
		if estLoadFailed.CompareAndSwap(false, true) {
			log.Printf("token_estimators 读取失败（表未建或 DB 不可用），估算走默认系数: %v", err)
		}
		return p, calib
	}
	for _, row := range rows {
		kind := strings.ToLower(strings.TrimSpace(strOf(row, "kind")))
		id := strings.TrimSpace(strOf(row, "estimator_id"))
		raw := strOf(row, "params_json")
		var m map[string]any
		if raw != "" {
			_ = json.Unmarshal([]byte(raw), &m)
		}
		if m == nil {
			continue
		}
		switch kind {
		case "calibration":
			applyCalibration(id, m, calib)
		default:
			p = parseParamsMap(p, m)
		}
	}
	if a.Redis != nil {
		if b, err := json.Marshal(p); err == nil {
			_ = a.Redis.SetEX("tokenest:params", estRedisTTL, string(b))
		}
		if b, err := json.Marshal(calib); err == nil {
			_ = a.Redis.SetEX("tokenest:calib", estRedisTTL, string(b))
		}
	}
	return p, calib
}

// estRedisGet 读 Redis 共享缓存；Redis nil / 不可用返回 false
func estRedisGet(a *App, key string) (string, bool) {
	if a == nil || a.Redis == nil {
		return "", false
	}
	raw, err := a.Redis.Get(key)
	if err != nil || raw == "" {
		return "", false
	}
	return raw, true
}

// mergeEstParams 只接受有效正数，其余保留默认
func mergeEstParams(dest, src estParams) estParams {
	if src.CJKPerChar > 0 {
		dest.CJKPerChar = src.CJKPerChar
	}
	if src.NonCJKPerChar > 0 {
		dest.NonCJKPerChar = src.NonCJKPerChar
	}
	if src.ToolCharsPerTok > 0 {
		dest.ToolCharsPerTok = src.ToolCharsPerTok
	}
	if src.ImageTokens > 0 {
		dest.ImageTokens = src.ImageTokens
	}
	if src.AudioPerSec > 0 {
		dest.AudioPerSec = src.AudioPerSec
	}
	if src.FilePerPage > 0 {
		dest.FilePerPage = src.FilePerPage
	}
	return dest
}

// parseParamsMap 把 params_json 里的系数按别名读进 estParams
//
// 同时支持扁平键（cjk_per_char 等）与嵌套对象（text/mm/tool）。
func parseParamsMap(p estParams, m map[string]any) estParams {
	apply := func(scope map[string]any) {
		if v, ok := floatAny(scope, "cjk_per_char", "cjk", "cjk_factor"); ok {
			p.CJKPerChar = v
		}
		if v, ok := floatAny(scope, "non_cjk_per_char", "non_cjk", "ascii_per_char", "en_per_char"); ok {
			p.NonCJKPerChar = v
		}
		if v, ok := floatAny(scope, "tool_chars_per_token", "chars_per_token", "tool_ratio"); ok {
			p.ToolCharsPerTok = v
		}
		if v, ok := floatAny(scope, "image_tokens", "per_image_tokens", "image"); ok {
			p.ImageTokens = int64(v)
		}
		if v, ok := floatAny(scope, "audio_tokens_per_sec", "audio_per_sec", "audio_per_second"); ok {
			p.AudioPerSec = int64(v)
		}
		if v, ok := floatAny(scope, "file_tokens_per_page", "file_per_page", "per_page_tokens"); ok {
			p.FilePerPage = int64(v)
		}
	}
	apply(m)
	for _, k := range []string{"text", "mm", "tool"} {
		if sub, ok := m[k].(map[string]any); ok {
			apply(sub)
		}
	}
	return mergeEstParams(defaultEstParams, p)
}

// floatAny 从 map 里按候选键取正浮点数
func floatAny(m map[string]any, keys ...string) (float64, bool) {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			if f, ok := estFloat(v); ok && f > 0 {
				return f, true
			}
		}
	}
	return 0, false
}

// applyCalibration 解析 kind=calibration 的 params_json
//
// 支持 {"ratio": x}（通配 "*"）与 {"model_ratios": {model: x}}；
// 记录 estimator_id / version 若等于模型名，也作为该模型的比例。
func applyCalibration(id string, m map[string]any, calib map[string]float64) {
	if mr, ok := m["model_ratios"].(map[string]any); ok {
		for k, v := range mr {
			if f, ok := estFloat(v); ok && f > 0 {
				calib[k] = f
			}
		}
	}
	if r, ok := estFloat(m["ratio"]); ok && r > 0 {
		key := "*"
		if mod := strings.TrimSpace(strOf(m, "model")); mod != "" {
			key = mod
		} else if id != "" && id != "calibration" && id != estIDText {
			key = id
		}
		calib[key] = r
	}
}

// TokenizerRatio 某模型的校准系数（字符/token）；没有返回 nil
func TokenizerRatio(model string) *float64 {
	_, calib := estParamsCached()
	if m := strings.TrimSpace(model); m != "" {
		if r, ok := calib[m]; ok && r > 0 {
			rr := r
			return &rr
		}
	}
	if r, ok := calib["*"]; ok && r > 0 {
		rr := r
		return &rr
	}
	return nil
}

// RecordEstimate 把估算值写入 request_logs.est_*（不写真实 prompt_tokens）
//
// reqLogID<=0 或 DB nil 时静默返回；SQL 失败只告警一次，不 panic。
func (a *App) RecordEstimate(reqLogID int64, est TokenEstimate) {
	if a == nil || a.DB == nil || reqLogID <= 0 {
		return
	}
	if _, _, err := a.DB.Exec(
		`UPDATE request_logs SET est_prompt_tokens = ?, est_estimator_id = ? WHERE id = ?`,
		int(est.Total), est.EstimatorID, reqLogID); err != nil {
		if estLogFailed.CompareAndSwap(false, true) {
			log.Printf("request_logs 估算列写入失败（列未建或 DB 不可用，不影响请求）: %v", err)
		}
	}
}

// estLogFailed 估算列写入失败只告警一次，避免刷屏
var estLogFailed atomic.Bool
