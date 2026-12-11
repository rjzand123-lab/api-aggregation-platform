// 启动自检：确认数据库结构与 Go 实现匹配。
//
// 为什么不做「自动迁移」：
//
//	PHP 侧的 common/migrate.php 有 1068 行、46 个版本步骤，靠 install/.migrated
//	标记文件跳过。Go 若复制这套 DDL，风险远大于收益：
//	  - DDL 无法在测试里安全验证（会真的改生产表结构）
//	  - 两套迁移逻辑并存时，谁先跑、谁覆盖谁无法预测
//	  - 当前库已由 PHP 迁移完成（.migrated = 46），实际没有迁移需求
//
// 因此 Go 侧改为**启动自检**：确认必需的表/列存在，缺失就拒绝启动并明确报出
// 缺什么。这比静默运行到某次查询才报错安全得多——后者会表现为「某个功能莫名失效」，
// 而前者在启动时就能看到原因。
//
// 如果将来数据库结构升级：先让 PHP 侧跑完迁移（它仍是权威），再切 Go。
package app

import (
	"errors"
	"fmt"
	"strings"
)

// requiredColumn 必需的列
type requiredColumn struct {
	Table  string
	Column string
	// Why 缺该列会影响什么（报错时给出可操作信息）
	Why string
}

// requiredColumns Go 实现读取的列清单
//
// 只列「Go 会读写、且缺失会导致功能异常」的列；纯展示列不在此列，
// 否则每次表结构变动都要改这里，反而增加维护负担。
var requiredColumns = []requiredColumn{
	{"users", "balance", "计费扣款"},
	{"users", "granted_balance", "赠送余额统计"},
	{"users", "level", "用户档位"},
	{"users", "enabled", "账号启停"},
	{"client_keys", "key_value", "客户端密钥鉴权"},
	{"client_keys", "key_tiers", "密钥档位掩码"},
	{"client_keys", "quota_limit", "密钥消费封顶"},
	{"client_keys", "quota_used", "密钥累计消费"},
	{"client_keys", "compat_json", "密钥级字段兼容策略（上游不支持某字段时转换/舍弃/报错）"},
	{"api_sources", "protocol", "协议路由"},
	{"api_sources", "models", "模型匹配"},
	{"api_sources", "model_aliases", "模型别名（跨上游同名故障转移）"},
	{"api_sources", "cooldown_until", "源冷却"},
	{"api_sources", "token_chars_ratio", "上下文预算校准"},
	{"api_sources", "context_mode", "上下文模式覆盖"},
	{"source_keys", "key_value", "上游密钥解密"},
	{"source_keys", "shared", "共享号优先消耗（缺列时全部账号按普通号处理，接码平台买的临时号不会被优先烧掉）"},
	{"model_meta", "context_window", "上下文预算"},
	{"model_meta", "coding_ref", "编程标签"},
	{"request_logs", "prompt_chars_sent", "质量诊断"},
	{"request_logs", "trim_applied", "裁剪诊断"},
	{"request_logs", "messages_count", "请求规模诊断"},
	{"request_logs", "client_ip", "请求来源 IP（日志页「请求 IP」列）"},
	{"users", "last_login_ip", "登录来源 IP（概览页/用户列表「登录 IP」）"},
	{"balance_logs", "grant_part", "赠送/充值拆分"},
	{"settings", "skey", "配置读写"},
	{"settings", "svalue", "配置读写"},
}

// requiredTables Go 实现要用的表
var requiredTables = []string{
	"users", "client_keys", "api_sources", "source_keys",
	"model_meta", "model_catalog", "settings",
	"request_logs", "balance_logs", "price_rules", "redeem_codes",
	"admins", "rate_counters",
}

// RequiredTables 必需表清单（只读副本，供启动日志打印实际检查项数）
//
// 为什么要暴露：启动日志原先写死「13 表 / 22 关键列」，每加一列就与实际
// 不符，而这条日志恰恰是「自检到底覆盖了多少」的唯一线索。
func RequiredTables() []string {
	out := make([]string, len(requiredTables))
	copy(out, requiredTables)
	return out
}

// RequiredColumns 必需列清单（只读副本，理由同上）
func RequiredColumns() []requiredColumn {
	out := make([]requiredColumn, len(requiredColumns))
	copy(out, requiredColumns)
	return out
}

// SchemaCheckResult 自检结果
type SchemaCheckResult struct {
	MissingTables  []string
	MissingColumns []string
	Details        []string
}

// OK 结构是否完整
func (r SchemaCheckResult) OK() bool {
	return len(r.MissingTables) == 0 && len(r.MissingColumns) == 0
}

// Error 汇总为可读错误
func (r SchemaCheckResult) Error() error {
	if r.OK() {
		return nil
	}
	var b strings.Builder
	b.WriteString("数据库结构与 Go 实现不匹配：\n")
	if len(r.MissingTables) > 0 {
		b.WriteString("  缺少表: " + strings.Join(r.MissingTables, ", ") + "\n")
	}
	if len(r.MissingColumns) > 0 {
		b.WriteString("  缺少列:\n")
		for _, d := range r.Details {
			b.WriteString("    - " + d + "\n")
		}
	}
	b.WriteString("  处理方式：先用 PHP 站点跑一次迁移（访问任意管理页即可触发），或手动补齐上述结构后再启动 Go")
	return errors.New(b.String())
}

// CheckSchema 自检数据库结构
func (a *App) CheckSchema() SchemaCheckResult {
	var res SchemaCheckResult

	// 1) 表是否存在
	for _, t := range requiredTables {
		row, err := a.DB.QueryRow(
			`SELECT COUNT(*) c FROM information_schema.TABLES
			 WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?`, t)
		if err != nil || row == nil || intOf(row, "c") == 0 {
			res.MissingTables = append(res.MissingTables, t)
		}
	}
	if len(res.MissingTables) > 0 {
		return res // 表都不全，列检查没意义
	}

	// 2) 列是否存在（一次性查 information_schema，避免每列一次查询）
	rows, err := a.DB.Query(
		`SELECT TABLE_NAME t, COLUMN_NAME c FROM information_schema.COLUMNS
		 WHERE TABLE_SCHEMA = DATABASE()`)
	if err != nil {
		res.MissingColumns = append(res.MissingColumns, "(无法读取 information_schema)")
		return res
	}
	have := make(map[string]bool, len(rows))
	for _, r := range rows {
		have[strOf(r, "t")+"."+strOf(r, "c")] = true
	}
	for _, rc := range requiredColumns {
		if !have[rc.Table+"."+rc.Column] {
			res.MissingColumns = append(res.MissingColumns, rc.Table+"."+rc.Column)
			res.Details = append(res.Details,
				fmt.Sprintf("%s.%s（影响：%s）", rc.Table, rc.Column, rc.Why))
		}
	}
	return res
}
