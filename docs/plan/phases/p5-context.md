# 阶段 5：上下文、Token 估算与思考参数 —— 详细实施文档

> 依据：总计划书《docs/plan/aiapigo-implementation-plan.md》阶段 5（1850-1897 行）、3.6 上下文（634-714）、3.7 思考（714-760）、第四章数据架构（1237-1299）及阶段 0 审计结论。
> 项目根：`/www/wwwroot/api.yiqion.cn`（Go 模块化单体，`internal/app` 为主）。
> 本文档只描述设计与实施步骤，不改代码；实施时按任务清单逐项落地。

---

## 1. 目标与范围

### 1.1 目标

解决**上下文完整性**和**推理参数正确性**两大问题：

1. 请求进入网关后，原始请求可追溯；网关对请求的任何修改（裁剪、参数转换）都有记录，不静默删除历史消息、不静默改变用户语义。
2. Token 估算口径统一（文本 + 多模态），估算系数可校准、有版本；估算值与上游真实 Usage **分开记录**，不把估算伪装成计量。
3. 上下文窗口 / 输入限制 / 输出限制 / 思考预算 / 安全余量五者明确区分，不再把「上下文窗口」当「输入限制」。
4. 思考参数统一内部结构（Thinking On/Off、Reasoning Effort、Thinking Budget、Adaptive），每个上游适配器负责转换为供应商格式；优先级固定且可测；上游不支持时明确拒绝 / 有记录降级 / 明确允许忽略，不静默改变语义。
5. 补齐现存缺口：
   - 提前裁剪已下线，仅剩 `ctxOverflowTrimRetry` 上游超限后的裁剪重试，且该路径绕过 `context_trim_accept` 授权；
   - 三套 Token 估算系数不一致（文本 CJK 0.6/英文 0.25、工具按 4 字符/token、其它路径按 1/4），校准值未接入；
   - 无多模态估算；
   - Anthropic 上游转换丢 `thinking` 参数（`internal/app/anthropic.go:207-252`），入向转换丢 `thinking` 块（`internal/app/anthropic_request_in.go:50` 附近）；
   - 思考参数渲染分散在多个文件（`effort.go`、`effort_order.go`、`field_*.go`、各协议转换器）；
   - `ctxCapCache`（`internal/app/ctxcap.go:17`）为 `sync.Map` 进程内缓存、无 TTL、多实例不共享、上限只增不减；
   - 估算值不落日志/请求记录，无法做估算误差统计。

### 1.2 范围（做）

- 上下文预算模块：`contextbudget.go`、`contextgate.go`、`contextmode.go`、`contextaccept.go`、`inputbudget.go`、`ctxcap.go`、`ctxtrim_retry.go` 的整合与行为收敛。
- Token 估算器：单入口、多模态、系数表版本化、校准值接入、SQL 记录估算值。
- 思考参数中心：统一结构、解析、优先级、按上游能力转换、拒绝/降级记录、回传客户端 thinking 块保留。
- 请求原文保留（脱敏后可开关、有保留期）。
- 相关表结构变更（仅新增列/新表，不删不改语义）与迁移。
- 专项测试与长上下文压力测试。

### 1.3 范围外（不做）

- 计费金额、账本、TokenPlan（阶段 6）。
- 调度、会话粘性（阶段 4）、鉴权与风控（阶段 7）。
- 多实例共享的精确容量学习（本阶段用 Redis + TTL 即可，不强求一致性）。
- 模型能力自动探测的全量重写（沿用现有 `field_probe_*`，只接入统一结果）。

### 1.4 依赖

| 阶段 | 依赖内容 |
|------|----------|
| 阶段 1（请求引擎/协议层统一） | 统一请求管线与上游适配器接口；阶段 5 的思考参数转换点、上下文预算点挂在该管线内；若阶段 1 未完成，则先按现有 `failover_attempt.go` 挂接点实施，接口保持一致 |
| 阶段 2（模型/能力元数据） | 模型能力（上下文窗口、最大输出、是否支持思考、档位列表）来源；`model_meta.effort_json`；能力探测结果 |
| 阶段 3（供应商/渠道/账号） | `sources`/渠道配置、上游协议类型（openai chat / responses / anthropic / gemini 等）与模型映射；上下文窗口按「实际上游 + 真实模型」取 |
| 阶段 4（调度与会话） | 最终选中上游之后才做上下文预算与思考参数最终转换（与 3.6「先识别实际选中上游的能力」一致）；重试换源时要重新做预算/转换 |

---

## 2. 现状与问题（阶段 0 审计结论，实施时以此为基线）

1. **提前裁剪已下线**：超限前置判断只看 `settings.context_trim_accept`，但授权判定与密钥级偏好（`-1/0/1`）混杂，见 `internal/app/contextaccept.go:20-61`、`internal/app/migrate_keyprefs.go:15-20`。
2. **超限后裁剪重试**：`ctxOverflowTrimRetry`（`internal/app/ctxtrim_retry.go:21-87`）在上游返回上下文超限错误时按 0.5 或 `MaxOKChars*0.5` 裁剪后重试，**未检查 `context_trim_accept` 授权**，删除内容无日志、客户端不知道发生过裁剪。
3. **Token 估算不一致**：
   - `contextbudget.go:16` `TokenCJKPerChar = 0.6`，非 CJK 0.25；`EstTokensTools` 固定 `len/4`；`ctxOverflowTrimRetry` 用字符数而非 token。
   - 校准值（`ratio` 参数 / 实测每字符 token）未接入任何调用点（所有调用传 `nil`）。
   - 多模态（图片、音频、文件）无估算。
   - 估算值不落 `request_logs`，无法统计估算误差。
4. **上下文参数混淆**：`CtxBudgetFor` 以窗口 × 占比 − 预留 − 安全余量算预算，输出预算与思考预算的扣减关系不清；`contextmode.go` 只分辨模式。
5. **思考参数**：
   - Chat→Anthropic（`internal/app/anthropic.go:207-252`）只复制 `temperature/top_p/stop/tools`，丢 `thinking`、`reasoning_effort`、`thinking_budget`。
   - Anthropic→Chat 入向丢 `thinking` 块（`internal/app/anthropic_request_in.go:50`「thinking 块丢弃」），多轮对话中回灌给上游的历史思考内容丢失。
   - 思考参数渲染分散（`effort.go`、`effort_order.go`、`field_adapt.go`、`field_compat.go`、`failover_degrade.go` 等），没有唯一转换入口。
6. **`ctxCapCache` 无 TTL**：`internal/app/ctxcap.go:17` `var ctxCapCache sync.Map`，进程内、永不淘汰、多实例各自为政。

---

## 3. 关键数据结构与表变更

### 3.1 内存/接口结构（Go，`internal/app/contextcenter.go` 新增）

```go
// TokenEstimate 一次估算的结果与来源（不伪装成上游计量）
type TokenEstimate struct {
    TextTokens   int
    ImageTokens  int64 // 多模态：按图片计费/估算规则
    AudioTokens  int64
    ToolTokens   int
    Overhead     int   // 消息结构开销
    Total        int64
    EstimatorID  string // 估算器与版本，如 "text/1.0+mm/1.0"
    RatioUsed    float64 // 实际使用的校准系数（0 表示字符构成估算）
    Confidence   string  // "calibrated" | "heuristic"
}

// ContextBudget 上下文预算的完整分解
type ContextBudget struct {
    Window        int  // 上下文窗口（模型能力）
    InputLimit    int  // 单次输入限制（min(模型输入限制, 渠道配置)）
    OutputLimit   int  // 单次输出限制（用户/系统/模型 min）
    ThinkingBudget int // 思考预算（如果开启思考）
    SafetyMargin  int  // 安全余量
    Available     int  // 实际可用于输入 + 输出的 token
    Chosen        int  // 最终采用的预算（含管理员自动裁剪策略）
    Strategy      string // "reject" | "trim" | "clamp_param"
    TrimInfo      *TrimInfo
}

// TrimInfo 任何裁剪的可追踪信息
type TrimInfo struct {
    BeforeMessages int
    AfterMessages  int
    BeforeTokens   int64
    AfterTokens    int64
    RemovedRanges  []MessageRange // 被删除消息的下标区间
    Reason         string         // "overflow" | "admin_trim"
    Authorized     bool           // 是否经过 context_trim_accept 授权
}

// ThinkingSpec 统一推理参数（网关内部标准）
type ThinkingSpec struct {
    Mode            string // "auto" | "on" | "off"（On/Off 语义）
    Effort          string // "none"|"minimal"|"low"|"medium"|"high"|"xhigh"|"max"（空=未指定）
    BudgetTokens    int    // 显式思考预算（0=未指定）
    Adaptive        bool   // adaptive thinking（Claude 4.6+ 一类）
    Source          string // "user" | "key_policy" | "model_cap" | "admin_default" | "upstream_default"
    RequestedByUser bool   // 用户是否明确传入
    Applied         bool   // 实际是否下发（被降级/忽略时为 false）
    DowngradeNote   string // 降级/忽略说明（可写入日志与诊断）
}
```

`ThinkingSpec` 的解析入口唯一：`ParseThinkingSpec(raw map[string]any, policy ThinkingPolicy, caps ModelCaps) ThinkingSpec`；每个上游适配器只实现 `RenderThinking(spec ThinkingSpec, caps ModelCaps) (map[string]any, Downgrade, error)`，不允许在适配器里做优先级判断。

### 3.2 数据库表变更（只新增，迁移可回滚）

**新表 `token_estimators`**（估算器与系数版本）：

| 列 | 类型 | 说明 |
|----|------|------|
| id | bigint unsigned PK | |
| estimator_id | varchar(64) NOT NULL | 如 `text/1.0`、`mm/1.0` |
| kind | varchar(16) NOT NULL | `text`/`mm`/`tool`/`calibration` |
| params_json | text NOT NULL | 系数（CJK、英文、每图 token、音频每秒 token 等） |
| version | varchar(32) NOT NULL | 版本号 |
| status | tinyint NOT NULL DEFAULT 1 | 1 启用 0 停用 |
| created_at | timestamp | |
| 唯一 | (estimator_id, version) | |

**`model_capabilities` 新增列**（若阶段 2 已有同类表则合并，否则新建）：

- `max_input_tokens int NULL`（单次输入限制，区别于窗口）
- `context_window int NULL`
- `max_output_tokens int NULL`
- `thinking_support smallint NULL`（0 不支持 / 1 支持 / 2 仅特定协议）
- `thinking_can_disable tinyint NULL`
- `thinking_protocol varchar(32)`（`openai_reasoning_effort`、`anthropic_thinking_budget`、`gemini_thinking_config`、`none`）
- `supported_efforts_json text`（支持档位列表）
- `cap_version int NOT NULL DEFAULT 1`

**`request_logs` 新增列**（不改变现有列语义，NULL 允许，存量回填为 NULL）：

- `est_prompt_tokens int NULL`、`est_completion_tokens int NULL`（估算值，与真实 `prompt_tokens`/`completion_tokens` 分开）
- `est_estimator_id varchar(64) NULL`
- `thinking_spec_json text NULL`（用户请求与最终下发，脱敏；用于诊断，不含思考正文）
- `thinking_downgrade varchar(64) NULL`（降级码：`effort_clamped`、`thinking_unsupported`、`budget_clamped` 等）
- `context_trim_json text NULL`（`TrimInfo` 摘要；裁剪发生才写）
- `context_budget_json text NULL`（窗口/输入/输出/思考预算/安全余量/最终预算）

### 3.3 迁移顺序

1. 先建新表/加列（`ALTER TABLE ... ADD COLUMN ... NULL`，无锁或在线 DDL，可回退：只保留列不删即可）。
2. 回填 `model_capabilities`（从 `model_meta`/现有 `effort_json` 推导，回填脚本幂等）。
3. 上线新估算器与思考转换（代码开关 `context_center_v2` 灰度：按 API Key 或用户白名单）。
4. 打开全部请求后，再评估是否清理 `ctxCapCache` 旧逻辑。
5. 迁移脚本放 `internal/app/migrate_*.go` 既有迁移体系（参照 `migrate_keyprefs.go`），**不写独立 SQL 文件手工执行**。

---

## 4. 核心接口与流程改造点

### 4.1 Token 估算器（唯一入口）

- 新增 `internal/app/tokenest.go`，提供：
  - `EstimateTokens(input EstimateInput) TokenEstimate` —— 输入为消息列表（含多模态 content 块）、tools、system；内部调文本、工具、多模态三个子估算器。
  - `TokenizerRatio(model string) *float64` —— 从 `token_estimators` 取校准系数（缓存 + TTL + Redis 共享）。
  - `RecordEstimate(reqLogID int64, est TokenEstimate)` —— 写 `request_logs.est_*` 与 `est_estimator_id`；**不写** `prompt_tokens`（那是真实值）。
- 系数统一：文本 CJK/非 CJK 系数表、工具 JSON 4 字符/token 规则、多模态每图/每秒音频的 token 常量全部来自 `token_estimators`，代码内只保留兜底默认常量并标 `default`。
- 所有调用点改为 `EstimateTokens`：`contextgate.go:162`、`stream_overdraft.go:62-65`（`outputTokensPerChar` 改为调用 `TokenizerRatio`）、`ctxtrim_retry.go`（字符数改 token 估算）。

### 4.2 上下文预算与裁剪策略

- `CtxBudgetFor`（`contextbudget.go:140`）改为返回 `ContextBudget`（保留旧函数签名作薄包装，避免破坏既有测试；内部调新实现）。
- 判定顺序固定：先取实际选中上游的模型能力 → 计算 `InputLimit`、`OutputLimit`、`ThinkingBudget`、`SafetyMargin` → `Available = Window(或 InputLimit) - OutputLimit - ThinkingBudget - SafetyMargin`（不得把窗口当输入限制）。任何一步依赖缺失（未知能力）时记录 `context_budget_incomplete` 并在诊断中可见，不静默按窗口估算。
- 超限处理：
  - 默认 `reject`：返回明确错误，错误体包含 `context` `limit` `estimated`（给用户/客户端可识别）。
  - 只有 `context_trim_accept` 全局开启（且密钥偏好不是 `0` 显式拒绝）才允许裁剪；**`ctxOverflowTrimRetry` 必须走同一授权函数**，未授权直接返回上游错误，不重试。
  - 自动裁剪记录 `TrimInfo` 并写 `request_logs.context_trim_json`，响应头（HTTP）/ `finish_reason` 扩展字段通知客户端发生过裁剪；不得删除工具调用与其结果、系统消息；删除只允许从最早的非系统消息开始，保留最近 N 轮与所有 tool 结果配对完整性。
  - 可安全调整参数（优先 `max_tokens` 下调、其次压缩思考预算）时先调整参数并记录，不裁剪消息。

### 4.3 `ctxCapCache` 改造

- 改为 `contextcap` 层：本地小缓存（有 TTL，默认 5 分钟，可配置）+ Redis 共享键 `ctxcap:{sourceID}:{model}`（TTL 默认 1 小时），失败回退本地；`CtxCapRecordOK/Fail` 写两处；键内容为 `{max_ok_chars, fail_chars, updated_at, version}`。
- 进程退出/模型映射变更（`model_alias.go`）时失效对应键。

### 4.4 思考参数中心

- 新增 `internal/app/thinking.go`（结构化定义、解析、优先级、验证）+ `thinking_render.go`（按上游协议渲染，各协议一个函数）。
- 优先级：用户明确传入 > API Key/用户策略限制 > 模型能力限制 > 管理员默认 > 上游默认。**限制类与默认类分开**：管理员默认只在用户未指定时生效，不覆盖用户 HIGH；策略限制（如禁止思考）可以覆盖用户但必须记录 `thinking_downgrade=policy_denied`。
- 各协议渲染：
  - OpenAI Chat：`reasoning_effort`（支持的档位按 `supported_efforts_json` 映射到最接近档位，记录 `effort_clamped`）；`thinking` 关闭用上游支持的表达（如 `reasoning_effort:none` 或模型不支持时不发并记录）。
  - OpenAI Responses：`reasoning: {effort, summary}`。
  - Anthropic：`thinking: {type: "enabled", budget_tokens: N}` 或 `{type:"disabled"}`；关闭时 Anthropic 原生用省略 `thinking` + 配置（不要静默保留旧值）。
  - Gemini：`thinkingConfig`。
  - 私有协议：沿用 `field_*` 探针结果，统一读 `RenderThinking` 输出。
- 入向 Anthropic→Chat：保留 `thinking` 块（作为助手历史内容，按 OpenAI 兼容 provider 可接受的形态携带或标记，绝不静默丢弃；不能携带时写 `thinking_drop` 诊断并保持消息完整性）。
- Chat→Anthropic（`anthropic.go:207-252`）：不再手写字段拷贝，改为调用 `RenderThinking` + 通用字段映射；`thinking` 必须在转换结果中出现（当用户开启/有预算时）。
- 思考预算与输入/输出/窗口关系：`budget_tokens` 不得超过 `Available`，不得因长上下文让思考预算自动增长；超限时钳制并记录 `budget_clamped`。

### 4.5 请求原文保留

- `rawrequest.go` 已有原文抓取能力；本阶段补：原文仅在配置开启时保存，脱敏（API Key、Authorization、Cookie 等已由通用脱敏覆盖，需补 prompt 内容开关）、保留期（区别于日志保留期可单独设置），并提供管理端诊断查询（按 request id）。
- 不默认永久保存用户完整提示词（与 3.12 一致）。

### 4.6 诊断输出

- 每个请求在 `request_logs` 写入 `est_*`、`thinking_spec_json`、`thinking_downgrade`、`context_trim_json`、`context_budget_json`；`usage` 差异统计由 Worker（阶段 6 之前可先用定时任务）按估算值 vs 真实值汇总成 `token_estimator_errors` 日报（可选，最小版本写日志即可）。

---

## 5. 文件落点与现有代码边界

### 5.1 新增文件（`internal/app/`）

| 文件 | 职责 |
|------|------|
| `tokenest.go` | `EstimateTokens`、系数读取、多模态估算、记录估算值 |
| `context_center.go` | `ContextBudget` 计算、裁剪策略、`TrimInfo`、授权判定统一函数（`context_trim_accept`） |
| `thinking.go` | `ThinkingSpec`、解析、优先级、能力约束、降级码 |
| `thinking_render.go` | 各上游协议渲染（openai chat/responses/anthropic/gemini/私有） |
| `contextcap_redis.go` | `ctxCapCache` 的 TTL + Redis 共享实现 |
| `migrate_context_center.go` | 新表、加列、能力回填 |
| `tokenest_test.go`、`thinking_test.go`、`context_center_test.go` | 专项测试 |
| `context_trim_test.go` | 授权与裁剪行为测试 |

### 5.2 修改文件（边界说明）

| 文件 | 改动 | 边界/不破坏 |
|------|------|-------------|
| `contextbudget.go` | 保留 `EstTokensText/Message/Messages/Tools` 签名（现有测试与调用依赖），内部改走新估算器；`CtxBudgetFor` 返回新结构，旧字段保留 | 不删任何公开函数；`TokenCJKPerChar` 常量保留为默认值 |
| `ctxtrim_retry.go` | 接入授权统一函数与 token 估算；写 `TrimInfo` | 未授权时行为从「裁剪重试」变为「返回上游错误」——只影响管理员已关闭授权时，需在发布说明写明 |
| `ctxcap.go` | `ctxCapCache` 换实现，保留 `CtxCapLookup/RecordOK/RecordFail` 签名 | 多实例时精度提高，单测可用注入 fake |
| `contextgate.go`、`contextmode.go`、`contextaccept.go`、`inputbudget.go` | 调统一预算/估算；`contextaccept.go` 抽出唯一判定 `CtxTrimAuthorized(c)` | 现有用户偏好 `-1/0/1` 语义不变 |
| `effort.go`、`effort_order.go` | 读能力表改为读 `model_capabilities`（阶段 2 产出），保留 `EffortUnion` 输出 | `/v1/models` 输出契约不变 |
| `anthropic.go`、`anthropic_request_in.go` | 使用 `RenderThinking`；入向保留 thinking 块 | 输出协议不变 |
| `failover_attempt.go`、`attempt_build.go` | 在最终选源后调用预算重算与思考渲染 | 阶段 4 的调度接口保持签名 |
| `rawrequest.go` | 原文保留开关、保留期、脱敏补 prompt 开关 | 默认不保存全文 |
| `logging.go`/`LogRequest` | 接收 `est_*`、`thinking_*`、`context_*` 字段写入 | `LogRequest(p LogParams)` 保持兼容：新增字段走可选结构 `LogDiag` |
| `internal/install/gen_schema.py`/`schema_gen.go`、`internal/app/migrate.go` | 新表与列 | 走既有 schema 生成 + migrate 列表 |

### 5.3 不改的文件

- 计费与账本相关（阶段 6 文件：`billing*.go`、`logging.go` 的 `BillingCharge` 主体、`balance*.go`、`billqueue.go`、`planmultiplier*.go`、`grantbatch*.go`）——只读、不在此阶段改动扣费路径。
- `stream_overdraft.go` 只改 `outputTokensPerChar` 取系数方式（一行），不改变阈值语义。
- 管理后台前端 UI 不在本阶段（仅接口字段，后端先行）。

---

## 6. 测试清单

### 6.1 已有测试（必须不破坏）

- `go test ./...` 全量通过。重点保护：`billing_tokens.go` 相关测试（`planbilled_test.go` 等）不涉及上下文；`ctxcap`、`contextbudget` 现有单测；`anthropic` 转换单测（若有）；`migrate_keyprefs` 单测。
- 公开函数签名保留：`EstTokens*`、`CtxBudgetFor`、`CtxCap*`、`EffortUnion`、`ChatRequestToAnthropic`、`LogRequest`。若必须改签名，增加薄包装并在提交说明列出受影响测试。
- 估算系数默认值保持不变（CJK 0.6、英文 0.25、工具 4 字符/token），确保 `stream_overdraft` 既有测试（`MaxNegativeBalanceYuan`、字符上限）不漂移。

### 6.2 专项测试（新增）

- **短上下文**：几轮对话 + tools → 预算充足，不裁剪，估算与实际同量级。
- **长上下文**：接近窗口、靠近输入上限、超过输入上限各一组；超过输入上限默认拒绝且错误包含 limit/estimated；开启 `context_trim_accept` 才裁剪并写 `TrimInfo`。
- **不同上游能力**：能力未知 / 已知窗口 / 已知输入限制 / 无输出限制 → 预算分解正确，窗口不被当输入限制。
- **不同协议**：OpenAI chat、OpenAI responses、Anthropic、Gemini、私有协议各自 `RenderThinking` 输出快照测试（golden file）。
- **思考参数**：on/off、各档位（none/minimal/low/medium/high/xhigh/max）映射到每个上游；thinking budget 边界（0、超过 Available、负值钳制）；adaptive thinking；管理员默认不覆盖用户 HIGH。
- **不支持处理**：上游不支持思考 → 按配置拒绝或降级；降级必须写 `thinking_downgrade`；不能静默丢字段。
- **工具调用**：裁剪时不得破坏 tool_calls 与 tool 消息配对；Anthropic 入向 thinking 块保留。
- **多模态**：图片/音频/文件输入估算有结果且写入 `est_prompt_tokens` 与 `est_estimator_id`；不写入 `prompt_tokens`。
- **`ctxCapCache`**：TTL 过期、Redis 不可用回退本地、多实例共享（用 fake Redis 或集成测试）。
- **长上下文压力测试**：脚本/Go test -bench：构造 100k、500k、1M token 的请求（重复文本），验证估算耗时在毫秒级、不 OOM、不改变语义；记录基准数据到提交说明。

---

## 7. 验收标准

1. 无「模型能力明明允许，却因网关内部错误提前拒绝」的用例（覆盖各协议、各上游能力、各思考档位的测试矩阵通过）。
2. 不裁剪历史消息是默认行为；裁剪只发生在授权开启时，且 `request_logs.context_trim_json` 有记录、客户端可识别（响应头或错误码）；`ctxOverflowTrimRetry` 不再绕过授权。
3. 上下文变长不会无条件改变用户推理参数（档位映射仅按能力钳制并记录，不会从 HIGH 静默降到 LOW）；思考预算不随输入增长（单测断言）。
4. 估算值与真实 Usage 分开记录；`est_prompt_tokens` 与 `prompt_tokens` 可对比出误差率；没有任何路径把估算写进真实 token 列。
5. Anthropic 上游请求携带用户 `thinking` 参数（快照测试）；入向 `thinking` 块不被丢弃（有诊断记录）。
6. 估算器唯一入口：`grep` 无第二处 Token 估算公式（排除 `tokenest.go` 与默认常量）。
7. `go test ./...` 全量通过；`bash ~/.dsh/skills/code-review/scripts/check-code-gate.sh` 与 `pre-commit-check.sh` 通过；`go build` 通过。
8. 多实例部署下 `ctxcap` 通过 Redis 共享（两台实例交替请求同一模型，相互能看到学到的容量上限）。

---

## 8. 风险与回滚

| 风险 | 缓解 |
|------|------|
| 改变估算系数导致 `stream_overdraft` 阈值变化 | 默认系数只增不降；`outputTokensPerChar` 仍取中文样本最高档；变更只来自 `token_estimators` 显式配置 |
| 授权统一后，原本被裁剪重试「救回来」的请求变成失败 | 发布前统计 `ctxOverflowTrimRetry` 命中量；若管理员希望保留，开启 `context_trim_accept` 后行为与旧逻辑一致；灰度开关 `context_center_v2` 可回退 |
| 裁剪日志/诊断 JSON 增大 `request_logs` 行宽 | 诊断字段只存摘要与下标范围，不存正文；保留期随日志策略 |
| Anthropic 入向保留 thinking 块导致上下文变长 | 保留策略可配置（默认保留最近 N 条），超预算时按裁剪策略处理并记录 |
| 新迁移与阶段 2/3 的能力表冲突 | 迁移以「列存在则跳过」幂等写法；阶段 2 已建的表只加列，不改语义 |
| 思考参数统一后某些模型行为变化 | 渲染器按协议 + 能力，能力未知时保持旧行为（只透传原有字段）并记录 `cap_unknown` |

回滚：关闭 `context_center_v2` 开关 → 回到旧估算/旧转换路径；新列保留不使用；`ctxCapCache` 切回本地 Map（开关 `ctxcap_redis=0`）；迁移无删除操作，无需回滚 SQL。

---

## 9. 预计改动文件清单

新增：
- `internal/app/tokenest.go`
- `internal/app/context_center.go`
- `internal/app/thinking.go`
- `internal/app/thinking_render.go`
- `internal/app/contextcap_redis.go`
- `internal/app/migrate_context_center.go`
- `internal/app/tokenest_test.go`
- `internal/app/thinking_test.go`
- `internal/app/context_center_test.go`
- `internal/app/context_trim_test.go`

修改：
- `internal/app/contextbudget.go`
- `internal/app/ctxtrim_retry.go`
- `internal/app/ctxcap.go`
- `internal/app/contextgate.go`
- `internal/app/contextmode.go`
- `internal/app/contextaccept.go`
- `internal/app/inputbudget.go`
- `internal/app/effort.go` / `effort_order.go`
- `internal/app/anthropic.go` / `anthropic_request_in.go`
- `internal/app/failover_attempt.go` / `attempt_build.go`
- `internal/app/rawrequest.go`
- `internal/app/logging.go`（LogParams 可选字段）
- `internal/app/stream_overdraft.go`（仅取系数方式）
- `internal/app/migrate.go`
- `internal/install/gen_schema.py`（以及生成的 `schema_gen.go`）

---

## 10. 任务清单（可交付/可验收）

| # | 任务 | 交付/验收 |
|---|------|-----------|
| 5.1 | 估算器单入口（文本/工具/多模态）+ 系数表 + 校准值接入 | `EstimateTokens` 全部调用点替换；`token_estimators` 表；估算写入 `request_logs.est_*` |
| 5.2 | `ctxCapCache` TTL + Redis 共享 | 过期/回退/多实例测试通过 |
| 5.3 | 上下文预算分解（窗口/输入/输出/思考/余量） | `CtxBudgetFor` 新结构；窗口不再当输入限制；诊断记录 `context_budget_json` |
| 5.4 | 裁剪策略统一与授权 | 默认拒绝；授权开启才裁剪；`TrimInfo` 记录；`ctxOverflowTrimRetry` 走授权；客户端可识别 |
| 5.5 | 统一推理参数结构与优先级 | `ThinkingSpec`；优先级单测（用户 HIGH 不被管理员 LOW 覆盖） |
| 5.6 | 各上游协议渲染 | Anthropic/OpenAI/Responses/Gemini/私有 渲染 golden 测试；修复 `anthropic.go` 丢 thinking；入向保留 thinking 块 |
| 5.7 | 不支持处理与降级记录 | `thinking_downgrade` 码表；拒绝/降级/忽略三类路径均有测试 |
| 5.8 | 请求原文保留（开关 + 脱敏 + 保留期） | 默认不保存全文；开启后可诊断查询 |
| 5.9 | 迁移与回填 | 新表/列幂等迁移；能力回填；旧列不动 |
| 5.10 | 专项测试矩阵 + 长上下文压力测试 | 第 6 节全部场景；基准数据写入提交说明 |
| 5.11 | 上下文差异诊断输出 | 估算 vs 真实 Usage 对比；诊断查询接口 |

---

## 11. DoD（完成定义）

- 任务 5.1–5.11 全部完成，验收标准 1–8 全部验证。
- `go build ./...`、`go test ./...` 通过；`check-code-gate.sh` 与 `pre-commit-check.sh` 通过。
- 文档更新：本文件与总计划书阶段 5 对应关系、迁移说明、开关默认值说明。
- 提交说明包含：测试命令与结果、新函数/新文件在仓库中 grep 到的已有实现（说明是否复用）、「下个月加一个同类思考协议要改几处」。
- 无静默改变用户语义、无静默删除消息、无估算伪装真实计量、无绕过授权的裁剪。

---

## 12. 实施验收记录（2026-12-25）

- 交付提交：见 git log 阶段 5 提交（`feat(context): 阶段5 上下文与思考参数中心化…`）。
- 5.1–5.11 全部落地：`tokenest.go`/`context_center.go`/`thinking.go`/`thinking_parse.go`/`thinking_render.go`/`contextcap_redis.go`/`rawretention.go`/`context_diag.go`/`migrate_context_center.go`/`logging_context_columns.go`；`httpsrv/context_diag_fields.go`、`admin-context.go`；配置项登记于 `internal/config/registry.go`。
- 验收证据：`go build ./...`、`go vet ./internal/app ./internal/httpsrv`、`go test ./... -count=1` 全绿；`check-code-gate.sh --changed-only` 通过；`check-graph-usage.sh` 与 `check-kb-sync.sh` 通过。
- 默认开关：`context_trim_accept=0`（默认拒绝裁剪）、`raw_request_store=0`（默认不存原文）、`ctxcap_redis=1`、`context_center_v2=1`；回滚见 `scripts/rollback-p5.sql`。
- 未完成项（后续）：`scripts/verify-p5.sh --apply` 测试库迁移→回滚→再迁移演练；`field_codecs.Render`/`applyRelayThinkTier` 委托统一 `RenderThinking` 的旧路径切齐；管理端页面。
