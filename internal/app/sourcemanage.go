// 用户自有 API 源的增删改。
//
// 对齐 PHP api/user-routes/source-manage.php。用户端是主要攻击面，因此：
//   - base_url / balance_url 必须过 SSRF 校验（UrlGuardError）
//   - 密钥落库前必须 AES-256-GCM 加密（KeyEncrypt，fail-closed）
//   - 只能操作 user_id = 自己 的源（归属校验，防 IDOR）
package app

import (
	"encoding/json"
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
	RateLimit    string
	Keys         []SourceKeyInput
}

// SourceKeyInput 上游密钥入参
type SourceKeyInput struct {
	ID       int
	Note     string
	Value    string
	Enabled  int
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

// SaveUserSource 保存用户自有源（新增或更新）
func (a *App) SaveUserSource(in SaveSourceInput) SaveSourceResult {
	if strings.TrimSpace(in.Name) == "" {
		return SaveSourceResult{Err: "名称不能为空"}
	}
	// 协议白名单：普通通道只有 openai/anthropic，但**反代渠道必须原样保留**。
	//
	// 早期这里只认 anthropic、其余一律写成 openai，后果是：在后台「反代渠道」页
	// 新增或编辑一个 Trae/Qoder 渠道并保存，protocol 被改成 openai —— 该源立刻
	// 掉出反代清单（relay_sources 查不到）、选源时被当普通源、凭据也不再按反代
	// 协议解析，等于点一次「保存」就把渠道打坏。PHP 侧 source-manage.php 的判定是
	// `($protocol === 'anthropic' || relay_is_relay_protocol($protocol))`，这里对齐。
	proto := "openai"
	raw := strings.ToLower(strings.TrimSpace(in.Protocol))
	if raw == "anthropic" {
		proto = "anthropic"
	} else if RelayProtocols()[raw] {
		proto = raw
	}

	// SSRF 防护：用户端是主要攻击面
	if msg := UrlGuardError(in.BaseURL, "API 地址"); msg != "" {
		return SaveSourceResult{Err: msg}
	}
	if strings.TrimSpace(in.BalanceURL) != "" {
		if msg := UrlGuardError(in.BalanceURL, "余额查询URL"); msg != "" {
			return SaveSourceResult{Err: msg}
		}
	}

	// 限流状态码校验：逗号分隔的 400-599
	rateLimit := strings.TrimSpace(in.RateLimit)
	if rateLimit != "" {
		parsed, ok := ParseRateLimitCodes(rateLimit)
		if !ok {
			return SaveSourceResult{Err: "限流状态码格式错误：仅支持逗号分隔的 400-599，例如 429,503"}
		}
		rateLimit = strings.Join(parsed, ",")
	}

	modelsJSON, err := json.Marshal(in.Models)
	if err != nil {
		return SaveSourceResult{Err: "模型列表格式错误"}
	}
	visionJSON, err := json.Marshal(in.VisionModels)
	if err != nil {
		return SaveSourceResult{Err: "视觉模型列表格式错误"}
	}
	mapJSON, err := json.Marshal(in.ModelMap)
	if err != nil {
		return SaveSourceResult{Err: "模型映射格式错误"}
	}
	headersJSON, err := json.Marshal(in.ExtraHeaders)
	if err != nil {
		return SaveSourceResult{Err: "附加请求头格式错误"}
	}

	// 模块 F：别名表归一化 + 校验（校验失败直接拒存，避免坏配置进库后
	// 变成「请求莫名 404 / 莫名打到另一个模型」这种线上难排查问题）
	aliases, aliasErr := NormalizeAliasMap(in.ModelAliases)
	if aliasErr != "" {
		return SaveSourceResult{Err: aliasErr}
	}
	// 别名落在已启用的模型上才有意义：未在 models 里声明的模型不会参与路由，
	// 静默丢弃会让人误以为配好了却没生效，这里直接提示。
	if len(aliases) > 0 {
		declared := make(map[string]bool, len(in.Models))
		for _, m := range in.Models {
			declared[m] = true
		}
		for model := range aliases {
			if !declared[model] {
				return SaveSourceResult{Err: "别名指向的模型「" + model + "」不在本源的模型列表里（请先勾选该模型再配别名）"}
			}
		}
	}
	aliasesJSON, err := json.Marshal(aliases)
	if err != nil {
		return SaveSourceResult{Err: "模型别名格式错误"}
	}
	if aliases == nil {
		aliasesJSON = []byte("{}")
	}

	if in.ID > 0 {
		// 更新：必须校验归属（防 IDOR）
		//
		// 全局源的 api_sources.user_id 是 NULL（不是 0）。早期这里一律用
		// `user_id = ?` 配 0 去比，SQL 里 NULL = 0 恒为假 —— 于是后台「反代渠道」
		// 页编辑任何一个全局渠道都会拿到「源不存在或无权修改」，等于反代渠道
		// 永远改不了。归属判定分两支：UserID>0 比本人，UserID==0 只认全局源。
		var ownerRow map[string]any
		var qerr error
		if in.UserID > 0 {
			ownerRow, qerr = a.DB.QueryRow(
				"SELECT id FROM api_sources WHERE id = ? AND user_id = ?", in.ID, in.UserID)
		} else {
			// 全局源：NULL 是规范写法；同时兼容历史脏数据 user_id=0
			//（早期 INSERT 写 0 而非 NULL，导致这批源建完就改不了）。
			ownerRow, qerr = a.DB.QueryRow(
				"SELECT id FROM api_sources WHERE id = ? AND (user_id IS NULL OR user_id = 0)", in.ID)
		}
		if qerr != nil || ownerRow == nil {
			return SaveSourceResult{Err: "源不存在或无权修改"}
		}
		// 保存前先记下旧别名：保存后据此判断「是否需要重建路由索引」。
		// 不比对就每次保存都全量重建，源多时是无谓开销。
		oldAliasRaw := ""
		if prev, err := a.DB.QueryRow("SELECT model_aliases FROM api_sources WHERE id = ?", in.ID); err == nil && prev != nil {
			oldAliasRaw = strOf(prev, "model_aliases")
		}
		// UPDATE 同样按归属分两支，避免 NULL = 0 让整条更新静默变成 0 行。
		if in.UserID > 0 {
			_, _, err = a.DB.Exec(
				`UPDATE api_sources SET name=?, base_url=?, protocol=?, balance_url=?, priority=?,
				        status=?, use_proxy=?, models=?, vision_models=?, model_map=?, model_aliases=?,
				        extra_headers=?, rate_limit_codes=?
				 WHERE id = ? AND user_id = ?`,
				in.Name, in.BaseURL, proto, in.BalanceURL, in.Priority,
				in.Status, in.UseProxy, string(modelsJSON), string(visionJSON),
				string(mapJSON), string(aliasesJSON), string(headersJSON), rateLimit, in.ID, in.UserID)
		} else {
			_, _, err = a.DB.Exec(
				`UPDATE api_sources SET name=?, base_url=?, protocol=?, balance_url=?, priority=?,
				        status=?, use_proxy=?, models=?, vision_models=?, model_map=?, model_aliases=?,
				        extra_headers=?, rate_limit_codes=?
				 WHERE id = ? AND (user_id IS NULL OR user_id = 0)`,
				in.Name, in.BaseURL, proto, in.BalanceURL, in.Priority,
				in.Status, in.UseProxy, string(modelsJSON), string(visionJSON),
				string(mapJSON), string(aliasesJSON), string(headersJSON), rateLimit, in.ID)
		}
		if err != nil {
			return SaveSourceResult{Err: "保存失败"}
		}
		a.CacheClear("sources")
		// 模块 F：别名进了模型集合，路由索引必须跟着更新。
		// 开着 route_use_abilities 时，索引里没有别名 → 候选一开始就空 →
		// SourceSupports 的别名判断根本没机会执行，表现为「配了别名还是 503」。
		// 这里按「该源单源重建」而不是全量重建：开销只有几十行 DELETE/INSERT，
		// 换来索引与源配置永不失配（models 改动同样依赖这条）。
		if a.RouteUseAbilities() || AliasAffectsRouting(oldAliasRaw, aliases) {
			a.AbilitiesRebuild(in.ID)
		}
		if err := a.saveSourceKeys(in.ID, in.Keys); err != nil {
			return SaveSourceResult{Err: "密钥保存失败：" + err.Error()}
		}
		return SaveSourceResult{ID: in.ID, Warnings: SourceAliasConflicts(aliases, in.Models)}
	}

	// 新增
	//
	// user_id 必须写 NULL 而不是 0：全局源（后台添加的反代/普通渠道）在库里
	// 用 user_id IS NULL 表示。若写 0，后续编辑走 `WHERE id=? AND user_id IS NULL`
	// 就永远匹配不到（NULL 与 0 不相等），表现为「新建成功但立刻改不了，
	// 报源不存在或无权修改」。这条曾真实踩坑：后台添加反代后无法再编辑。
	var owner any
	if in.UserID > 0 {
		owner = in.UserID
	} // 否则保持 nil → 写入 NULL
	_, lastID, err := a.DB.Exec(
		`INSERT INTO api_sources
			(user_id, name, base_url, protocol, tier, balance_url, priority, status, use_proxy,
			 models, vision_models, model_map, model_aliases, extra_headers, rate_limit_codes)
		 VALUES (?,?,?,?,0,?,?,?,?,?,?,?,?,?,?)`,
		owner, in.Name, in.BaseURL, proto, in.BalanceURL, in.Priority, in.Status, in.UseProxy,
		string(modelsJSON), string(visionJSON), string(mapJSON), string(aliasesJSON),
		string(headersJSON), rateLimit)
	if err != nil {
		return SaveSourceResult{Err: "保存失败"}
	}
	a.CacheClear("sources")
	// 新建源同样要进路由索引（含别名），否则开了 route_use_abilities 后新源不可达
	if a.RouteUseAbilities() || len(aliases) > 0 {
		a.AbilitiesRebuild(int(lastID))
	}
	if err := a.saveSourceKeys(int(lastID), in.Keys); err != nil {
		return SaveSourceResult{Err: "密钥保存失败：" + err.Error()}
	}
	return SaveSourceResult{ID: int(lastID), Warnings: SourceAliasConflicts(aliases, in.Models)}
}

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
			a.DB.Exec("UPDATE source_keys SET note=?, key_value=?, enabled=? WHERE id=? AND source_id=?",
				note, enc, k.Enabled, k.ID, sourceID)
			keep[k.ID] = true
			continue
		}
		_, lastID, err := a.DB.Exec(
			"INSERT INTO source_keys (source_id, note, key_value, enabled) VALUES (?,?,?,?)",
			sourceID, note, enc, k.Enabled)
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
		out = append(out, itoa(n))
	}
	return out, true
}
