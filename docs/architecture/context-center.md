# 上下文与思考参数中心（阶段 5）

> 阶段 5 设计口径：[p5 实施文档](../plan/phases/p5-context.md)、[ADR 0005](../adr/0005-phase5-context-center.md)。
> 代码入口：`internal/app/tokenest.go`、`context_center.go`、`thinking.go`、`thinking_render.go`、`contextcap_redis.go`、`migrate_context_center.go`、`rawretention.go`、`context_diag.go`。

## 1. 目标与不变量

1. 请求可追溯：原始请求保留不静默删除历史消息；网关的裁剪必须经 `context_trim_accept` 授权，并写 `TrimInfo` 到 `request_logs.context_trim_json`。
2. Token 估算口径唯一：文本/工具/多模态统一走 `EstimateTokens`；估算值写 `est_prompt_tokens`/`est_estimator_id`，与真实 `prompt_tokens` 严格分开。
3. 窗口、输入限制、输出限制、思考预算、安全余量分别记录，不把上下文窗口当输入限制。
4. 思考参数唯一解析与渲染：`ParseThinkingSpec`（解析/优先级/能力钳制）→ 各协议 `RenderThinking`；不支持/降级必须留降级码，不静默改语义。
5. `ctxCapCache` 本地 TTL + Redis 共享，多实例能看到彼此学到的容量上限。

## 2. 模块分工

| 模块 | 职责 |
|---|---|
| `tokenest.go` | `EstimateTokens`/`TokenizerRatio`/`RecordEstimate`；系数表 `token_estimators` 读取与默认兜底 |
| `context_center.go` | `ContextBudget` 分解、`TrimInfo` 裁剪与授权判定 |
| `contextaccept.go` | `CtxTrimAuthorized` 三态唯一判定（密钥 `1/0/-1` + 全局开关） |
| `thinking.go` | `ThinkingSpec` 解析、优先级、能力约束、降级码 |
| `thinking_render.go` | OpenAI chat/responses、Anthropic、Gemini、私有协议字段渲染 |
| `contextcap_redis.go` | `ctxcap:{sourceID}:{model}` Redis 共享与本地 TTL 缓存 |
| `rawretention.go` | 请求原文开关/脱敏/保留期/清理 |
| `context_diag.go` | 估算 vs 真实 Usage 诊断查询与误差统计 |
| `migrate_context_center.go` | 3 表 + `request_logs` 7 列 + 估算器/能力回填 |

## 3. 表与配置

- 新表：`token_estimators`、`model_capabilities`、`raw_requests`；`request_logs` 新增 `est_prompt_tokens`、`est_completion_tokens`、`est_estimator_id`、`thinking_spec_json`、`thinking_downgrade`、`context_trim_json`、`context_budget_json`（全部可 NULL）。
- 配置（`internal/config/registry.go`）：`raw_request_store`（默认 0）、`raw_request_keep_days`（默认 7）、`raw_request_store_prompt`（默认 0）、`ctxcap_redis`（默认 1）、`ctxcap_ttl_sec`（默认 300）、`ctxcap_redis_ttl_sec`（默认 3600）、`context_center_v2`（默认 1）。
- 回滚：`scripts/rollback-p5.sql`（删 3 表 + 7 列 + 清 `p5_backfill_v1`）；`context_center_v2=0` 可回退到旧估算/转换路径。

## 4. 管理端诊断接口

- `GET /api/admin?route=context_diag_detail&request_id=...`：单请求诊断（估算/思考/裁剪/预算）；`include_raw=1` 时附脱敏原文（默认不存）。
- `GET /api/admin?route=context_diag_stats&days=7`：估算值 vs 真实 `prompt_tokens` 误差统计（按估算器分组）。

## 5. 默认行为与降级

- 默认不裁剪：超限返回含 `context`/`limit`/`estimated` 的拒绝文案；仅 `context_trim_accept` 授权（密钥 `1`，或 `-1` 跟随全局开启）才裁剪。
- 原文默认不保存；开启后仍默认不保留提示词正文，凭据字段始终脱敏。
- 能力未知时记录 `context_budget_incomplete`/`cap_unknown`，不静默套用窗口。
