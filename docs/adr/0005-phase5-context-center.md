# ADR 0005: 阶段 5 上下文与思考参数中心化关键决策

- 状态：已接受
- 日期：2026-12-25
- 关联：[p5 文档](../plan/phases/p5-context.md)、[上下文中心](../architecture/context-center.md)、[模块边界](../architecture/modules.md)、[进度看板](../plan/progress.md)

## 背景

阶段 0 审计发现：Token 估算分散且系数不一致（CJK 0.6/英文 0.25、工具 4 字符/token），校准值未接入；多模态无估算；估算值不落日志；上下文窗口与输入限制混用；`ctxOverflowTrimRetry` 绕过 `context_trim_accept` 授权静默裁剪；Anthropic 出向丢 `thinking`、入向丢 `thinking` 块；思考参数渲染分散无唯一入口；`ctxCapCache` 进程内 `sync.Map` 无 TTL、多实例不共享。

## 决策

1. **估算器单入口**：`EstimateTokens(EstimateInput)` 统一文本/工具/多模态；系数来自 `token_estimators` 启用版本，缺表/DB 不可用回落默认常量（CJK 0.6、非 CJK 0.25、工具 4 字符/token、每图 1000、音频每秒 32、文件每页 1000），确保旧 `stream_overdraft`/闸门阈值不漂移。
2. **估算与真实 Usage 分开**：估算写 `request_logs.est_prompt_tokens`/`est_estimator_id`，不写真实 `prompt_tokens`；诊断只做对比统计。
3. **预算分解显式化**：`ContextBudget` 分别记录 `Window/InputLimit/OutputLimit/ThinkingBudget/SafetyMargin/Available/Chosen/Strategy`；能力缺失记 `context_budget_incomplete`，不把窗口冒充输入限制。
4. **裁剪默认拒绝、授权唯一**：`CtxTrimAuthorized` 统一三态（密钥 `1` 允许、`0` 拒绝、`-1`/缺省跟随全局 `context_trim_accept`）；`ctxOverflowTrimRetry` 走同一授权，未授权直接返回上游错误不重试；裁剪写 `TrimInfo`（前后条数/token、删除区间、原因、授权），不删 system、不破坏 tool_calls 与 tool 配对。
5. **思考参数中心**：唯一解析 `ParseThinkingSpec` + 优先级「用户明确传入 > 策略限制 > 能力限制 > 管理员默认 > 上游默认」；管理员默认不覆盖用户 HIGH，策略限制可覆盖但记 `policy_denied`；各协议 `RenderThinking` 输出字段；能力不支持/钳制/预算越界必须有降级码（`effort_clamped`/`thinking_unsupported`/`budget_clamped`/`policy_denied`/`cap_unknown`/`thinking_drop`），不静默丢字段。
6. **Anthropic 双向保留**：出向 `ChatRequestToAnthropic` 调 `RenderThinking` 写出 `thinking`；入向 `thinking` 块保留为助手历史 `reasoning_content`（不复用即降级记 `thinking_drop`），不污染正文、不破坏 tool 配对。
7. **ctxCap Redis 共享**：本地 TTL 缓存 + Redis 键 `ctxcap:{sourceID}:{model}`（JSON `max_ok_chars/fail_chars/updated_at/version`），Redis 不可用回退本地+DB；`ctxcap_redis=0` 可退回本地。
8. **原文保留默认关闭并脱敏**：`raw_request_store=0` 默认不存；开启后 `raw_request_store_prompt=0` 仍将提示词正文替换占位，凭据键（Authorization/Cookie/api_key 等）始终递归脱敏；按 `raw_request_keep_days` 过期清理。
9. **迁移只增不改**：3 张新表 + `request_logs` 7 个可空列，幂等回填（`p5_backfill_v1`），`scripts/rollback-p5.sql` 可删对象回退。
10. **管理端诊断只读**：`context_diag_detail`/`context_diag_stats` 只读、脱敏，DB/列缺失返回错误地图不 panic。

## 后果

- 正向：估算误差可统计；裁剪可审计、不静默；思考参数语义稳定可测（五协议 golden）；多实例容量学习共享；原文可诊断且默认最小化。
- 代价/风险：`ctxOverflowTrimRetry` 未授权时不再裁剪重试（管理员需开启 `context_trim_accept` 恢复旧行为）；新增列/表需迁移；能力表回填依赖 `model_meta`；多实例容量仍为最终一致。
- 后续：`context_center_v2` 灰度评估后清理旧路径；`scripts/verify-p5.sh --apply` 测试库演练；管理端页面待补。

## 备选方案

- 估算合并进真实 Usage 列：会伪装计量、破坏计费口径，未采用。
- `ctxOverflowTrimRetry` 保持绕过授权：违背默认不裁剪与可追溯，未采用。
- 思考参数继续分散在各转换器：无法统一优先级与降级码，未采用。
- 原文默认保存：承载用户提示词带来隐私风险，未采用（默认关闭 + 脱敏 + 保留期）。

## 兼容性与回滚

- 配置级：`context_center_v2=0`、`ctxcap_redis=0`、`raw_request_store=0` 热生效回退。
- 二进制回退：回到阶段 4 提交 `0a953259`。
- 结构回退：`scripts/rollback-p5.sql`（DROP 3 表、7 列，清 `p5_backfill_v1`）；无删除/修改既有列语义，无需数据回滚。
