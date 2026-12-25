// 模型能力清单（reasoning / tools / json_mode / vision），与 PHP 共享
// Redis `caps:<sid>`（TTL 300s）+ 临时文件双层缓存；缓存缺失时回退
// model_meta 的 vision 兜底，不主动打上游。
package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// ModelCaps 单个模型的能力
type ModelCaps struct {
	Reasoning bool `json:"reasoning"`
	Tools     bool `json:"tools"`
	JSONMode  bool `json:"json_mode"`
	Vision    bool `json:"vision"`
	// ContextLength / MaxOutputLength 上游在 /models 里声明的长度信息；
	// 0 = 未声明（不能当成窗口为 0，写入时跳过）。
	ContextLength   int `json:"context_length,omitempty"`
	MaxOutputLength int `json:"max_output_length,omitempty"`

	// ---- 阶段 5 统一思考能力（与 model_capabilities 对应）----
	// 全部 omitempty：不改变既有 caps:<sid> 缓存序列化与探测结果。
	SupportsThinking bool     `json:"supports_thinking,omitempty"`
	CanDisable       bool     `json:"can_disable,omitempty"`
	Protocol         string   `json:"protocol,omitempty"`
	Efforts          []string `json:"efforts,omitempty"`
	MaxOutputTokens  int      `json:"max_output_tokens,omitempty"`
	ContextWindow    int      `json:"context_window,omitempty"`
	Known            bool     `json:"known,omitempty"`
}

// capsFromCache 读某源的能力缓存（Redis 优先，其次临时文件；与 PHP _probe_read_cache 一致）
func (a *App) capsFromCache(sourceID int) map[string]ModelCaps {
	key := "caps:" + Itoa(sourceID)
	if raw, err := a.Redis.Get(key); err == nil && raw != "" {
		var m map[string]ModelCaps
		if json.Unmarshal([]byte(raw), &m) == nil {
			return m
		}
	}
	file := filepath.Join(os.TempDir(), "aiapi_caps_"+Itoa(sourceID)+".json")
	fi, err := os.Stat(file)
	if err != nil {
		return nil
	}
	if time.Since(fi.ModTime()) >= 300*time.Second {
		return nil
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var m map[string]ModelCaps
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return m
}

// SourceCaps 某源的能力清单；缓存未命中时主动探测上游并写回双层缓存
// （旧实现只读不写，Go 独立运行时 capabilities 只剩 vision 一个键）。
func (a *App) SourceCaps(sourceID int) map[string]ModelCaps {
	if v, ok := a.l1.get("caps:" + Itoa(sourceID)); ok {
		if m, ok := v.(map[string]ModelCaps); ok {
			return m
		}
	}
	m := a.capsFromCache(sourceID)
	if m != nil {
		// 注意：缓存缺失（nil）绝不写入 L1。否则一次「缓存恰好过期」的读取
		// 会把「无能力信息」钉死 30 秒，而 PHP 侧读取时可能已刷新出数据，
		// 两边表现不一致（实测过：Go 11 个模型 vs PHP 17 个）。
		a.l1.set("caps:"+Itoa(sourceID), m, 30*time.Second)
		return m
	}

	// 缓存缺失：探测上游并写回（与 PHP 行为一致，这是 Go 独立运行的关键）
	m = a.probeAndCacheCaps(sourceID)
	if m != nil {
		a.l1.set("caps:"+Itoa(sourceID), m, 30*time.Second)
	}
	return m
}

// capsWriteCache 写回双层缓存（对齐 PHP _probe_write_cache）
//
// 临时文件 + Redis 都写，与 PHP 共享同一份缓存，保证两边读到相同数据。
// Redis 不可用时只写临时文件（PHP 也是 try/catch 不阻断）。
func (a *App) capsWriteCache(sourceID int, caps map[string]ModelCaps) {
	key := "caps:" + Itoa(sourceID)
	if raw, err := json.Marshal(caps); err == nil {
		file := filepath.Join(os.TempDir(), "aiapi_caps_"+Itoa(sourceID)+".json")
		if werr := os.WriteFile(file, raw, 0644); werr != nil {
			// 不阻断：缓存写失败只影响本次，下次仍会尝试
			return
		}
		if serr := a.Redis.SetEX(key, capsCacheTTL, string(raw)); serr == nil {
			return
		}
		// Redis 不可用：只保留临时文件，PHP 侧读临时文件也能拿到
	}
}

// capsCacheTTL 能力缓存有效期（秒），对齐 PHP 的 300s
const capsCacheTTL = 300

// probeAndCacheCaps 缓存缺失时探测上游能力，成功则写回缓存
//
// 返回 nil 表示探测失败（无密钥 / 网络错误 / 上游无 data），此时不写缓存。
// 这一点与 PHP 一致：无能力信息时不写，避免把「探测失败」钉死 300 秒。
func (a *App) probeAndCacheCaps(sourceID int) map[string]ModelCaps {
	src := a.SourceByID(sourceID)
	if src == nil {
		return nil
	}
	res := a.ProbeModels(src)
	if !res.OK || len(res.Caps) == 0 {
		return nil
	}
	a.capsWriteCache(sourceID, res.Caps)
	return res.Caps
}
