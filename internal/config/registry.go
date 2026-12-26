// 重要配置项注册表：统一默认值、合法范围与说明，供读取侧做范围校验。
package config

import (
	"fmt"
	"strconv"
	"strings"
)

// SettingSpec 单个配置项规格；Kind 取 int / bool / string
type SettingSpec struct {
	Key     string
	Kind    string
	Default string
	Min     int
	Max     int
	Desc    string
}

// specs 注册表（只读，进程内不修改）
var specs = []SettingSpec{
	{Key: "failover_max_sources", Kind: "int", Default: "3", Min: 1, Max: 8, Desc: "故障切换遍历备源上限"},
	{Key: "log_retain_days", Kind: "int", Default: "7", Min: 1, Max: 3650, Desc: "请求日志保留天数"},
	{Key: "balance_log_retain_days", Kind: "int", Default: "15", Min: 1, Max: 3650, Desc: "余额流水保留天数"},
	{Key: "pay_order_retain_days", Kind: "int", Default: "30", Min: 1, Max: 3650, Desc: "未支付订单保留天数"},
	{Key: "moderation_retain_days", Kind: "int", Default: "15", Min: 1, Max: 3650, Desc: "违规留证保留天数"},
	{Key: "ctx_gate_paid_tokens", Kind: "int", Default: "512000", Min: 512000, Max: 1048576, Desc: "付费用户输入 token 上限"},
	{Key: "key_cooldown_sec", Kind: "int", Default: "60", Min: 1, Max: 604800, Desc: "密钥限流冷却秒数"},
	{Key: "quota_cooldown_sec", Kind: "int", Default: "86400", Min: 1, Max: 604800, Desc: "额度耗尽冷却秒数"},
	{Key: "credit_cooldown_sec", Kind: "int", Default: "86400", Min: 1, Max: 604800, Desc: "反代积分用完冷却秒数"},
	{Key: "session_idle_timeout", Kind: "int", Default: "120", Min: 1, Max: 525600, Desc: "会话空闲超时分钟数"},
	{Key: "timeout.connect", Kind: "int", Default: "10", Min: 1, Max: 300, Desc: "上游建连超时秒数"},
	{Key: "timeout.first_byte", Kind: "int", Default: "60", Min: 1, Max: 3600, Desc: "上游首字节（响应头）超时秒数，非流式不低于 120 秒"},
	{Key: "timeout.stream_idle", Kind: "int", Default: "60", Min: 1, Max: 3600, Desc: "流式响应无新数据空闲超时秒数"},
	{Key: "timeout.total", Kind: "int", Default: "600", Min: 1, Max: 86400, Desc: "单次上游请求总时长上限秒数"},
	{Key: "route_cooldown_enabled", Kind: "bool", Default: "1", Desc: "源级冷却总开关"},
	{Key: "quota_cooldown_follow_reset", Kind: "bool", Default: "0", Desc: "额度冷却改为锁到刷新整点"},
	{Key: "model_bindings_source", Kind: "string", Default: "both", Desc: "模型绑定读取来源：new|legacy|both"},
	{Key: "model_center_snapshot_write", Kind: "bool", Default: "1", Desc: "是否写入模型能力快照"},
	{Key: "dispatch_engine", Kind: "string", Default: "legacy", Desc: "调度引擎：legacy 走旧选源，enabled 走新调度引擎"},
	{Key: "dispatch_strategy", Kind: "string", Default: "weighted", Desc: "默认调度排序策略：weighted|round_robin|least_concurrency|lowest_latency|success_rate|cost"},
	{Key: "dispatch_weight_source", Kind: "string", Default: "channel_then_account", Desc: "调度权重来源：channel_then_account|channel|account"},
	{Key: "dispatch_audit_sample", Kind: "int", Default: "1", Min: 0, Max: 100, Desc: "调度审计采样百分比（0-100；失败请求恒记）"},
	{Key: "dispatch_circuit_enabled", Kind: "bool", Default: "1", Desc: "调度熔断器总开关"},
	{Key: "cb_fail_rate", Kind: "string", Default: "0.5", Desc: "熔断失败率阈值（0~1）"},
	{Key: "cb_min_requests", Kind: "int", Default: "10", Min: 1, Max: 10000, Desc: "熔断窗口最小样本数"},
	{Key: "cb_open_seconds", Kind: "int", Default: "30", Min: 1, Max: 3600, Desc: "熔断打开时长（指数退避基数秒）"},
	{Key: "cb_open_max_seconds", Kind: "int", Default: "600", Min: 1, Max: 86400, Desc: "熔断指数退避时长封顶秒数"},
	{Key: "cb_half_open_probes", Kind: "int", Default: "1", Min: 1, Max: 100, Desc: "半开状态放行探测数"},
	{Key: "dispatch_lease_token", Kind: "bool", Default: "1", Desc: "密钥租约 owner token 校验（阶段 4 强制开，保留键兼容）"},
	{Key: "dispatch_health_check_enabled", Kind: "bool", Default: "1", Desc: "主动健康检查总开关"},
	{Key: "dispatch_health_interval", Kind: "int", Default: "60", Min: 5, Max: 86400, Desc: "主动健康检查间隔秒数"},
	{Key: "dispatch_health_fail_threshold", Kind: "int", Default: "3", Min: 1, Max: 100, Desc: "主动健康检查连续失败触发熔断阈值"},
	{Key: "session_id_fallback_enabled", Kind: "bool", Default: "1", Desc: "无显式会话标识时是否允许按 (clientKeyID, fingerprint) 降级绑定"},
	{Key: "random_assign_scope", Kind: "string", Default: "", Desc: "上游账号随机分配适用渠道/档位范围，JSON，空=不限"},
	// —— 阶段 5：上下文/思考与原文保留 ——
	{Key: "raw_request_store", Kind: "bool", Default: "0", Desc: "是否保存脱敏后的请求原文（默认关闭）"},
	{Key: "raw_request_keep_days", Kind: "int", Default: "7", Min: 1, Max: 365, Desc: "请求原文保留天数"},
	{Key: "raw_request_store_prompt", Kind: "bool", Default: "0", Desc: "原文保留时是否保留提示词正文（默认替换为占位）"},
	{Key: "ctxcap_redis", Kind: "bool", Default: "1", Desc: "上下文容量学习是否走 Redis 共享（关闭回退本地）"},
	{Key: "ctxcap_ttl_sec", Kind: "int", Default: "300", Min: 1, Max: 86400, Desc: "上下文容量本地缓存 TTL 秒数"},
	{Key: "ctxcap_redis_ttl_sec", Kind: "int", Default: "3600", Min: 1, Max: 604800, Desc: "上下文容量 Redis 键 TTL 秒数"},
	{Key: "context_center_v2", Kind: "bool", Default: "1", Desc: "上下文中心 v2 灰度开关（关闭回退旧估算/旧转换路径）"},
	// —— 阶段 6：账本 v2 与旧批次退役 ——
	{Key: "billing_v2", Kind: "bool", Default: "0", Desc: "账本 v2 扣费开关：1=请求扣费走新账本（预扣/结算），0=回旧路径"},
	{Key: "grantbatch_legacy_consume", Kind: "bool", Default: "1", Desc: "旧赠送额度批次扣费入口：1=启用，0=退役（迁移后置 0）"},
	// —— 阶段 7：风控阈值（T7.9 Key 泄露检测 / T7.10 异常消费检测）——
	// 阈值口径与 internal/risk 的 KeyLeakDefaultConfig / AnomalyDefaultConfig 一致；
	// 0 表示关闭该条规则（或取消下限），不是「回退默认」。
	{Key: "risk_keyleak_distinct_ips", Kind: "int", Default: "3", Min: 0, Max: 1000, Desc: "Key 泄露：窗口内同一 Key 不同 IP 数达到即命中（0=关闭该规则）"},
	{Key: "risk_keyleak_distinct_uas", Kind: "int", Default: "4", Min: 0, Max: 1000, Desc: "Key 泄露：窗口内同一 Key 不同 UA 数达到即命中（0=关闭该规则）"},
	{Key: "risk_keyleak_burst_new_ips", Kind: "int", Default: "6", Min: 0, Max: 1000, Desc: "Key 泄露：短窗内同一 Key 新 IP 数达到即命中（0=关闭该规则）"},
	{Key: "risk_anomaly_rate_multiplier", Kind: "int", Default: "5", Min: 0, Max: 1000, Desc: "异常消费：短窗消费 / 历史基线的倍率阈值（0=关闭该规则）"},
	{Key: "risk_anomaly_daily_multiplier", Kind: "int", Default: "4", Min: 0, Max: 1000, Desc: "异常消费：单日消费 / 基线倍率阈值（0=关闭该规则）"},
	{Key: "risk_anomaly_unit_price_multiplier", Kind: "int", Default: "5", Min: 0, Max: 1000, Desc: "异常消费：平均单价 / 基线单价倍率阈值（0=关闭该规则）"},
	// —— 阶段 8：可观测性与监控日志（注册表仅支持 int/bool/string，text 即 string）——
	{Key: "log_retention_days", Kind: "string", Default: `{"request_logs":7,"payload":15,"debug_log":15,"structured_log":7}`, Desc: "按类型日志保留天数 JSON（request_logs/payload/debug_log/structured_log）"},
	{Key: "log_archive_enabled", Kind: "int", Default: "0", Min: 0, Max: 1, Desc: "日志归档任务开关：1=启用 0=关闭"},
	{Key: "log_archive_dir", Kind: "string", Default: "archive", Desc: "日志归档目录（相对 runtime/）"},
	{Key: "log_max_bytes", Kind: "int", Default: "0", Min: 0, Max: 1099511627776, Desc: "日志存储空间上限字节数（0=不限）"},
	{Key: "metrics_rollup_enabled", Kind: "int", Default: "0", Min: 0, Max: 1, Desc: "指标聚合与并发采样开关：1=启用 0=关闭"},
	{Key: "metrics_retention_days", Kind: "int", Default: "30", Min: 1, Max: 3650, Desc: "指标表（metrics_*）保留天数"},
	{Key: "alert_eval_enabled", Kind: "int", Default: "0", Min: 0, Max: 1, Desc: "告警规则评估任务开关：1=启用 0=关闭"},
	{Key: "structured_log_level", Kind: "string", Default: "info", Desc: "结构化日志级别：debug/info/warn/error"},
}

// SpecOf 按 key 查规格
func SpecOf(key string) (SettingSpec, bool) {
	for _, s := range specs {
		if s.Key == key {
			return s, true
		}
	}
	return SettingSpec{}, false
}

// AllSpecs 返回全部规格的副本
func AllSpecs() []SettingSpec {
	out := make([]SettingSpec, len(specs))
	copy(out, specs)
	return out
}

// ParseSpecInt 解析整型配置；空值、非法或越界回退 Default 并返回 ok=false
func ParseSpecInt(spec SettingSpec, raw string) (int, bool) {
	def, _ := strconv.Atoi(spec.Default)
	s := strings.TrimSpace(raw)
	if s == "" {
		return def, false
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return def, false
	}
	if n < spec.Min || n > spec.Max {
		return def, false
	}
	return n, true
}

// ValidateSpecValue 校验配置值是否符合规格（类型与范围）
func ValidateSpecValue(spec SettingSpec, raw string) error {
	s := strings.TrimSpace(raw)
	switch spec.Kind {
	case "int":
		n, err := strconv.Atoi(s)
		if err != nil {
			return fmt.Errorf("配置 %s 不是合法整数：%q", spec.Key, raw)
		}
		if n < spec.Min || n > spec.Max {
			return fmt.Errorf("配置 %s 超出范围 [%d,%d]：%d", spec.Key, spec.Min, spec.Max, n)
		}
		return nil
	case "bool":
		switch strings.ToLower(s) {
		case "0", "1", "true", "false", "on", "off", "yes", "no":
			return nil
		}
		return fmt.Errorf("配置 %s 不是合法布尔值：%q", spec.Key, raw)
	case "string":
		return nil
	}
	return fmt.Errorf("配置 %s 类型未知：%q", spec.Key, spec.Kind)
}
