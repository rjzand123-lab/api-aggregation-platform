// 阶段 3 增量回填（幂等）：默认供应商、渠道归属、账号标识、别名绑定展开。
//
// 全部只在表/列存在时执行，缺表缺列只跳过并记日志；任一项失败不写完成标记，
// 下次启动重试。详细决策记录已移入知识库与提交说明。
package app

import (
	"log"
	"strings"
)

// p3BackfillMarkKey settings 键：阶段 3 回填是否已全部完成
const p3BackfillMarkKey = "p3_backfill_v1"

// MigrateP3Backfill 阶段 3 数据回填的唯一入口（幂等）
func (a *App) MigrateP3Backfill() {
	if a == nil || a.DB == nil {
		return
	}
	if a.SettingGet(p3BackfillMarkKey, "") == "1" {
		return
	}
	ok := true
	if !a.backfillP3DefaultProvider() {
		ok = false
	}
	if _, err := a.BackfillAccountKeys(); err != nil {
		log.Printf("migrate: 回填 account_key 失败（下次启动重试）: %v", err)
		ok = false
	}
	if !a.backfillP3Bindings() {
		ok = false
	}
	if ok {
		if err := a.SettingPut(p3BackfillMarkKey, "1"); err != nil {
			log.Printf("migrate: 写阶段 3 回填标记失败（下次启动重试）: %v", err)
		}
	}
}

// backfillP3DefaultProvider 建默认供应商并把未归属渠道挂过去（provider_id=0 → default）
//
// 返回 false 仅表示发生了非幂等错误，调用方因此不写完成标记。
func (a *App) backfillP3DefaultProvider() bool {
	if !a.tableExists("providers") {
		log.Printf("migrate: 回填供应商跳过（providers 表不存在，视为结构未就绪）")
		return false
	}
	if !a.tableExists("api_sources") || !a.columnExists("api_sources", "provider_id") {
		log.Printf("migrate: 回填供应商跳过（api_sources.provider_id 列不存在，视为结构未就绪）")
		return false
	}
	if _, _, err := a.DB.Exec(
		"INSERT IGNORE INTO `providers` (`code`, `name`, `kind`, `status`) VALUES ('default', '默认供应商', 'relay', 1)"); err != nil {
		log.Printf("migrate: 建默认供应商失败（下次启动重试）: %v", err)
		return false
	}
	row, err := a.DB.QueryRow("SELECT `id` FROM `providers` WHERE `code` = 'default' LIMIT 1")
	if err != nil || row == nil {
		log.Printf("migrate: 读默认供应商失败（下次启动重试）: %v", err)
		return false
	}
	pid := intOf(row, "id")
	if pid <= 0 {
		log.Printf("migrate: 默认供应商 id 非法（%d），跳过渠道归属回填", pid)
		return false
	}
	if _, _, err := a.DB.Exec(
		"UPDATE `api_sources` SET `provider_id` = ? WHERE `provider_id` = 0", pid); err != nil {
		log.Printf("migrate: 回填 api_sources.provider_id 失败（下次启动重试）: %v", err)
		return false
	}
	return true
}

// backfillP3Bindings 由 api_sources.models/model_map/model_aliases 展开 model_alias_bindings
//
// 展平口径见 §4.6：aliases → source_aliases；models 真名 → source_models（上游名过 model_map）；
// model_map 映射 → source_model_map。全部 INSERT IGNORE，唯一键 (public_model,channel_id,upstream_model)。
func (a *App) backfillP3Bindings() bool {
	if !a.tableExists("model_alias_bindings") {
		log.Printf("migrate: 展开别名绑定跳过（model_alias_bindings 表不存在，视为结构未就绪）")
		return false
	}
	if !a.tableExists("api_sources") {
		return false
	}
	rows, err := a.DB.Query("SELECT `id`, `models`, `model_map`, `model_aliases` FROM `api_sources`")
	if err != nil {
		log.Printf("migrate: 读 api_sources 展开绑定失败（下次启动重试）: %v", err)
		return false
	}
	ok := true
	for _, src := range rows {
		channelID := intOf(src, "id")
		if channelID <= 0 {
			continue
		}
		for _, b := range p3BindingsOfSource(src) {
			if _, _, err := a.DB.Exec(
				"INSERT IGNORE INTO `model_alias_bindings` "+
					"(`public_model`, `channel_id`, `upstream_model`, `priority`, `status`, `migrated_from`) "+
					"VALUES (?, ?, ?, 100, 1, ?)",
				b.publicModel, channelID, b.upstreamModel, b.migratedFrom); err != nil {
				log.Printf("migrate: 写绑定 channel=%d %s→%s 失败: %v", channelID, b.publicModel, b.upstreamModel, err)
				ok = false
			}
		}
	}
	return ok
}

// p3Binding 一条展平后的绑定
type p3Binding struct {
	publicModel   string
	upstreamModel string
	migratedFrom  string
}

// p3BindingsOfSource 纯函数：把单个源的旧列展开成绑定行（不碰库，便于测试）
//
// upstream_model 一律存「源内身份 SourceModelID」：model_map 是传输层改名，
// 由解析器在拿到 SourceModelID 之后再应用（p3-model-provider.md §5.2），
// 这里不做映射，否则 CapabilityModelID 会与改造前语义分叉。
func p3BindingsOfSource(src map[string]any) []p3Binding {
	var out []p3Binding
	seen := map[string]bool{}
	add := func(b p3Binding) {
		b.publicModel = strings.TrimSpace(b.publicModel)
		b.upstreamModel = strings.TrimSpace(b.upstreamModel)
		if b.publicModel == "" || b.upstreamModel == "" {
			return
		}
		// 与数据库唯一键 (public_model, channel_id, upstream_model) 同口径去重
		k := b.publicModel + "\x00" + b.upstreamModel
		if seen[k] {
			return
		}
		seen[k] = true
		out = append(out, b)
	}
	// 1. 源内真名：upstream=源内原名，不过 model_map
	for _, name := range jsonStrings(strOf(src, "models")) {
		name = strings.TrimSpace(name)
		if name == "" || name == "*" {
			continue
		}
		add(p3Binding{name, name, "source_models"})
	}
	// 2. 别名：{源内模型: 对外别名} → public=别名，upstream=源内模型
	for model, alias := range SourceAliasMap(src) {
		add(p3Binding{alias, model, "source_aliases"})
	}
	// 3. model_map 映射：保留源内身份作 upstream，映射值只由解析器应用
	for k := range jsonMap(strOf(src, "model_map")) {
		k = strings.TrimSpace(k)
		add(p3Binding{k, k, "source_model_map"})
	}
	return out
}
