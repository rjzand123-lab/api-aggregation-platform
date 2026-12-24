// 用户自有 API 源的增删改。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"strings"
)

// SaveSourceInput 源保存入参
type SaveSourceInput struct {
	ID           int
	UserID       int
	Name         string
	BaseURL      string
	Protocol     string
	BalanceURL   string
	Priority     int
	Status       int
	UseProxy     int
	Models       []string
	VisionModels []string
	ModelMap     map[string]string
	// 模块 F：源内模型名 → 对外别名；多个源填同名别名即组成故障转移组
	ModelAliases map[string]string
	ExtraHeaders map[string]string
	// AlipayJSON 支付宝渠道级设置（protocol=alipay 的默认厂商路由，随源保存）
	AlipayJSON   string
	// TraeLegacy Trae 渠道级通道开关（1=使用旧通道 llm_utils_chat，0=新通道 create_agent_task）
	TraeLegacy   int
	RateLimit    string
	Keys         []SourceKeyInput
	// SessionAffinity / KeyExclusive 防风控三态（-1 跟随全局 / 0 关 / 1 开）
	// 详细决策记录已移入知识库与提交说明。
	SessionAffinity int
	KeyExclusive    int
	// 三档冷却时长（秒）：0 = 跟随全局/代码默认，>0 = 该源单独指定
	//
	// 与上面两个三态开关共用 PreserveFeatureFlags：用户端表单没有这些控件，
	// 若照写零值会把管理端配好的时长冲掉（0 虽表示跟随默认，
	// 但语义上仍应「不动」而不是「重置」）。
	KeyCooldownSec    int
	QuotaCooldownSec  int
	CreditCooldownSec int
	// QuotaCooldownFollowReset 额度冷却改为「锁到刷新整点」（1）而非固定时长（0）
	QuotaCooldownFollowReset int
	// PreserveFeatureFlags 为 true 时不写 session_affinity/key_exclusive 两列，
	// 保持库里原值。用于「表单里没有这两个控件」的调用方（用户端 source_save）。
	// 管理端有控件、必须能写，故它不设这个标记。
	PreserveFeatureFlags bool
}

// SourceKeyInput 上游密钥入参
type SourceKeyInput struct {
	ID      int
	Note    string
	Value   string
	Enabled int
	// Shared 共享号（1 = 优先消耗，0 = 普通账号）
	//
	// 用途：接码平台买的临时号要先烧掉，再消耗自己的固定账号
	// （见 failover_keyshared.go）。它只决定「同一个源内部先试哪一把」，
	// 不跨源比较——源之间的先后仍由 api_sources.priority 决定。
	Shared int
	// SharedSet 本次请求是否提交了 shared 字段
	// 详细决策记录已移入知识库与提交说明。
	SharedSet bool
}

// SaveSourceResult 保存结果
type SaveSourceResult struct {
	ID  int
	Err string
	// Warnings 保存成功但值得提醒的事（不阻断保存）。
	// 典型场景：别名与本源另一个真实模型名撞车——那种配置不会报错，
	// 只是别名永远不会生效（真名优先），不提示用户会一直以为配好了。
	Warnings []string
}

// ---- 合并自 sourcemanage_part2.go ----

// 本文件由 sourcemanage.go 按职责拆分而来（原文件超 200 行硬上限）。

// SaveUserSource 保存用户自有源（新增或更新）
// 详细决策记录已移入知识库与提交说明。
func (a *App) SaveUserSource(in SaveSourceInput) SaveSourceResult {
	n, errMsg := normalizeSaveSource(in)
	if errMsg != "" {
		return SaveSourceResult{Err: errMsg}
	}
	// 归一化后的地址必须回写到 in：写库两处（update/insert）用的都是
	// in.BaseURL，而 in 是值传递，normalizeSaveSource 里改的是副本。
	// 不回写就等于「校验的是补全后的地址、存进去的是用户原始输入」，
	// 归一化白做。
	in.BaseURL = n.baseURL
	if in.ID > 0 {
		return a.saveSourceUpdate(in, n)
	}
	return a.saveSourceInsert(in, n)
}

// ---- 合并自 sourcemanage_part3.go ----

// 本文件由 sourcemanage.go 按职责拆分而来（原文件超 200 行硬上限）。

// saveSourceKeys 保存源的密钥列表（明文必须加密后落库）
func (a *App) saveSourceKeys(sourceID int, keys []SourceKeyInput) error {
	if len(keys) == 0 {
		return nil
	}
	// 现有密钥 id 集合（用于区分更新/新增）
	existing := map[int]bool{}
	rows, _ := a.DB.Query("SELECT id FROM source_keys WHERE source_id = ?", sourceID)
	for _, r := range rows {
		existing[intOf(r, "id")] = true
	}
	keep := map[int]bool{}
	for _, k := range keys {
		note := truncateUTF8(strings.TrimSpace(k.Note), 100)
		val := strings.TrimSpace(k.Value)
		if val == "" {
			continue
		}
		// fail-closed：加密不可用就报错，绝不落明文
		enc, err := a.KeyEncrypt(val)
		if err != nil {
			return err
		}
		if k.ID > 0 && existing[k.ID] {
			// Trae 重新扫码/换凭据后清掉该账号旧的单独设备号，回到登录设备号
			if a.sourceProtocolOf(sourceID) == "trae" {
				if oldRow, oerr := a.DB.QueryRow("SELECT key_value FROM source_keys WHERE id = ? AND source_id = ?", k.ID, sourceID); oerr == nil && oldRow != nil {
					oldPlain := a.KeyDecrypt(strOf(oldRow, "key_value"))
					oldCred, newCred := TraeParseCredential(oldPlain), TraeParseCredential(val)
					if oldCred != nil && newCred != nil &&
						strings.TrimSpace(strOf(oldCred, "deviceId")) != strings.TrimSpace(strOf(newCred, "deviceId")) {
						if key := RelayAccountKey("trae", val); key != "" {
							a.clearTraeDeviceOverride(sourceID, key)
						}
					}
				}
			}
			if k.SharedSet {
				a.DB.Exec("UPDATE source_keys SET note=?, key_value=?, enabled=?, shared=? WHERE id=? AND source_id=?",
					note, enc, k.Enabled, clampShared(k.Shared), k.ID, sourceID)
			} else {
				// 没提交 shared 就保持原值：用户端弹窗没有这个控件，
				// 无条件写 0 会把管理员标好的共享号静默清零。
				a.DB.Exec("UPDATE source_keys SET note=?, key_value=?, enabled=? WHERE id=? AND source_id=?",
					note, enc, k.Enabled, k.ID, sourceID)
			}
			keep[k.ID] = true
			continue
		}
		_, lastID, err := a.DB.Exec(
			"INSERT INTO source_keys (source_id, note, key_value, enabled, shared) VALUES (?,?,?,?,?)",
			sourceID, note, enc, k.Enabled, clampShared(k.Shared))
		if err != nil {
			return err
		}
		keep[int(lastID)] = true
	}
	// 删除不再提交的密钥（保留历史 rem 语义：未提交即删除，与 PHP 一致）
	for id := range existing {
		if !keep[id] {
			a.DB.Exec("DELETE FROM source_keys WHERE id = ? AND source_id = ?", id, sourceID)
		}
	}
	a.CacheClear("sources")
	return nil
}

// clampShared 共享号标记归一成 0/1（tinyint 不接受其它数字）
//
// 非 0 一律按 1：管理员勾了就是「优先烧掉」，把 2 或 -1 当 0 处理会让
// 他勾了却看不出为什么没生效。
func clampShared(v int) int {
	if v != 0 {
		return 1
	}
	return 0
}

// ToggleUserSource 启停用户自有源
func (a *App) ToggleUserSource(sourceID, userID, status int) string {
	row, err := a.DB.QueryRow("SELECT id FROM api_sources WHERE id = ? AND user_id = ?", sourceID, userID)
	if err != nil || row == nil {
		return "源不存在或无权修改"
	}
	a.DB.Exec("UPDATE api_sources SET status = ? WHERE id = ? AND user_id = ?", status, sourceID, userID)
	a.CacheClear("sources")
	return ""
}

// DeleteUserSource 删除用户自有源（连带密钥）
func (a *App) DeleteUserSource(sourceID, userID int) string {
	row, err := a.DB.QueryRow("SELECT id FROM api_sources WHERE id = ? AND user_id = ?", sourceID, userID)
	if err != nil || row == nil {
		return "源不存在或无权删除"
	}
	a.DB.Exec("DELETE FROM source_keys WHERE source_id = ?", sourceID)
	a.DB.Exec("DELETE FROM api_sources WHERE id = ? AND user_id = ?", sourceID, userID)
	a.CacheClear("sources")
	return ""
}

// ParseRateLimitCodes 解析并校验限流状态码列表
func ParseRateLimitCodes(raw string) ([]string, bool) {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	seen := map[int]bool{}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		n, ok := toIntStrict(p)
		if !ok || n < 400 || n > 599 {
			return nil, false
		}
		if seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, Itoa(n))
	}
	return out, true
}
