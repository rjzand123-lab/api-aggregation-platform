# 模型中心与供应商账号体系

> 状态：**阶段 3 实现已完成并通过全量测试，尚未正式验收**（测试库回滚演练与前端页面/控件待补）。本文记录阶段 3 的设计口径与当前实现事实；逐项验收状态以 [进度看板](../plan/progress.md) 为准。
> 设计依据：[p3 详细实施文档](../plan/phases/p3-model-provider.md)；关键决策：[ADR 0003](../adr/0003-phase3-model-center.md)；表与迁移说明：[数据库文档](../database/README.md)；后台接口：[API 文档](../api/README.md)。

## 1. 四层对象模型

阶段 3 把「模型、供应商、渠道、账号」四层概念彻底拆开，各有独立实体、表与查询入口，后续阶段（调度、计费、监控、插件）只依赖这四层的稳定接口：

| 层 | 实体/表 | 定位 | 与其他层的关系 |
|---|---|---|---|
| 供应商 | `providers`（新表） | 提供 AI 服务的平台（official / aggregator / relay） | 一个供应商有多个渠道；供应商不参与热路径选源 |
| 渠道 | `api_sources`（既有表，补列） | 具体接入配置（base_url、protocol、models、model_map、model_aliases 等） | 通过 `provider_id` 归属供应商；一个渠道有多个账号、多条模型绑定 |
| 账号 | `source_keys`（既有表，补列） | 上游凭据（AES-256-GCM 密文）；通过 `account_key` 与反代账号态 `relay_account_state` 关联 | 一个渠道有多个账号；账号级并发/RPM/TPM/有效期/权重落在这里 |
| 模型注册中心 | 七件套（见 §2） | 公共模型、上游真实模型、别名绑定、版本、能力定义、能力快照、价格版本关联 | 公共模型经绑定表映射到「渠道 × 上游模型」，能力按上游模型归属，不做跨源并集 |

```mermaid
erDiagram
    providers ||--o{ api_sources : "provider_id"
    api_sources ||--o{ source_keys : "source_id"
    providers ||--o{ upstream_models : "provider_id"
    api_sources ||--o{ model_alias_bindings : "channel_id"
    providers ||--o{ model_alias_bindings : "provider_id"
    upstream_models |o--o{ model_alias_bindings : "upstream_model_id"
    model_catalog ||--o{ model_alias_bindings : "public_model"
    model_definitions ||--o{ model_versions : "capabilities_def_id"
    api_sources ||--o{ model_capability_snapshots : "channel_id"
    request_logs }o--o| model_capability_snapshots : "capability_snapshot_id"
    model_price_versions }o--|| price_rules : "price_rule_id"
    relay_account_state }o--|| source_keys : "source_id + account_key"
```

约定：

- **等价关系不越层**：不允许把供应商、渠道、账号混在一张表；`relay_account_state` 保留为「反代协议专属态」（签到/积分/设备指纹），不再承担账号通用状态。
- **渠道 = `api_sources`**：保留主键与既有列语义，只增列（`provider_id`、`weight`、`connect_timeout_ms`、`max_conns`、`status_reason`、`disabled_at`、`model_map_capability`）。
- **账号 = `source_keys`**：保留主键，只增列（`account_key`、`weight`、`max_concurrency`、`rpm_limit`、`tpm_limit`、`expires_at`、`status_reason`、`last_error_at`、`last_error_code`）。
- **`request_logs` 只增列**：`capability_snapshot_id`、`upstream_model_version`，用于追溯请求当时的能力约束。

## 2. 模型注册中心七件套与新表

模型注册中心七件套 = 公共模型（`model_catalog`，既有表升格为主表）+ 6 张新表（`upstream_models`、`model_alias_bindings`、`model_definitions`、`model_versions`、`model_capability_snapshots`、`model_price_versions`）。

| 表 | 用途 | 关键列 / 唯一键 | 说明 |
|---|---|---|---|
| `model_catalog`（既有） | 公共模型主表 | 既有列 | 对外公共模型；兼容期继续可用 |
| `providers` | 供应商 | `code`（`uk_code`）、`name`、`kind`、`status` | 回填默认供应商 `default`（`relay`），存量渠道归属它 |
| `upstream_models` | 上游真实模型（供应商维度） | `provider_id`、`upstream_name`、`channel_id`（`uk_provider_channel_name`） | `channel_id = NULL` 表示该供应商下所有渠道可用 |
| `model_alias_bindings` | 公共模型 ↔ 上游模型绑定 | `public_model`、`provider_id`、`channel_id`、`upstream_model`、`upstream_model_id`、`priority`、`status`、`migrated_from`（`uk_binding`） | 公共模型到「上游真实模型 × 渠道 ± 供应商范围」的映射，是选源/解析的绑定来源 |
| `model_definitions` | 模型能力定义 | `scope`、`model_key`（`uk_scope_key`）、`capabilities`、`params`、`source` | `scope = public|upstream`；可被多个版本/快照引用 |
| `model_versions` | 模型版本 | `scope`、`model_key`、`version`（`uk_key_version`）、`status`、`capabilities_def_id`、`effective_from/to` | 同模型不同版本能力可不同；`capabilities_def_id` 指向定义 |
| `model_capability_snapshots` | 能力快照 | `provider_id`、`channel_id`、`upstream_model`、`version`、`capabilities`、`capability_hash`、`captured_from` | 请求可引用（`request_logs.capability_snapshot_id`），追溯当时约束 |
| `model_price_versions` | 模型与价格版本关联 | `scope`、`model_key`、`price_rule_id`、`version`、`effective_from/to` | 阶段 3 提供表与后台列表/保存关联，阶段 6 才接计费计算 |

`api_sources` / `source_keys` / `request_logs` 的补列与索引（只增，带默认值/NULL）见 [数据库文档](../database/README.md) 的阶段 3 清单。

绑定约束（保存时校验，`model_alias_bindings.go` 的 `validateBindingInput` / `conflictWithOtherPublic`）：

- 同一 `(channel_id, upstream_model)` 只能绑定到一个 `public_model`（冲突保存被拒）。
- 同一 `(channel_id, public_model)` 允许绑定多个 `upstream_model`，按 `priority` 升序取第一个启用绑定；`priority <= 0` 归一为 100。
- `public_model` 不能为空、不能包含 `/`、不能为 `*`（通配语义保留给渠道模型列表）。
- 渠道绑定的 `channel_id` 必须大于 0；供应商范围绑定可用 `channel_id = NULL` + `provider_id` 表达，读取时与渠道专属绑定合并（`mcLoadChannelBindings`）。

## 3. 能力键表（16 键与 NULL 语义）

`capabilities` JSON 的键名固定为以下 16 个，全部可为 NULL（未知）或缺失（未声明）：

| 键 | 类型 | 语义 |
|---|---|---|
| `context_window` | int | 上下文窗口（token） |
| `max_input_tokens` | int | 单次输入限制 |
| `max_output_tokens` | int | 最大输出限制 |
| `reasoning` | bool | 是否支持推理 |
| `reasoning_effort` | bool / string[] | 推理强度（是否支持 / 支持的档位；`string[]` 优先于 bool） |
| `thinking_budget` | bool | 思考预算 |
| `tools` | bool | 工具调用 |
| `vision` | bool | 图片输入 |
| `audio_input` | bool | 音频输入 |
| `audio_output` | bool | 音频输出 |
| `video` | bool | 视频能力 |
| `json_mode` | bool | JSON 输出 |
| `structured_output` | bool | 结构化输出 |
| `prompt_cache` | bool | 提示词缓存 |
| `batch` | bool | 批处理 |
| `streaming` | bool | 流式响应 |

NULL 语义（`ModelCapability` 用指针字段表达，`modelcenter.go` 已落盘）：

- **字段为 nil = 未知**，不是「不支持」，也**不允许用 0 伪装未知**；`ToMap()` 只输出已知键，未知键不出现。
- `EffectiveCapability(channelID, upstreamModel)` 返回 `(*ModelCapability, bool)`：`nil,false` 表示未知，调用方必须当作「不做该能力判定」而非「不支持」。
- 所有键未知（`hasAny()` 为 false）视为未命中，按优先级继续回退。
- `CanonicalJSON()` 固定字段顺序、省略未知键；`CapabilityHash()` 取其 sha1 十六进制串（40 字符），用于快照去重与变更检测。
- `reasoning_effort` 由 `ReasoningEffort` 承载（`Levels` 档位数组或 `Enabled` 布尔，nil 输出 null）。

与既有 `model_meta` 的映射（迁移回填与运行时回退共用口径）：`context_window`→同名列、`max_output_tokens`→同名列、`supports_tools`→`tools`、`supports_reasoning`→`reasoning`、`vision`→`vision`、`effort_json`→`reasoning_effort`；`model_meta` 列保留不删，继续承担速度/免费/编程分等运营标签。

## 4. 模型身份解析顺序

模型身份解析的唯一请求链路入口是 `App.ResolveModelIdentityFor(src, clientModel)`（`internal/app/model_identity_app.go`）；`ResolveModelIdentity(src, clientModel)`（`internal/app/model_identity_resolve.go`）是保留 legacy 口径的纯函数，供无 `App` 场景与对账测试使用；调用点禁止自行改名，统一经 `UpstreamModelFor` / `CapabilityModelNameFor` 或直接读 `ModelIdentity`。解析顺序固定如下：

1. **绑定表优先**：`ClientAlias` → `model_alias_bindings`（按渠道 + `public_model`，大小写不敏感，取 `status=1` 且 `priority, id` 升序第一条）→ `SourceModelID = binding.upstream_model`。渠道绑定与供应商范围绑定一起参与（`ResolveUpstreamModel` → `ChannelModelBindings`：`channel_id = 渠道` 或 `channel_id IS NULL AND provider_id = 渠道所属供应商`）。命中绑定时 `ProviderID` 取绑定上的供应商（>0 时覆盖渠道归属），`BindingID` 记录绑定 id 供审计。
2. **别名回退（按 `model_bindings_source` 三态）**：`legacy` 不查绑定表，只走旧别名层（`legacyAliasModelName`：`api_sources.model_aliases`）；`new` 只用绑定表，未命中时 `SourceModelID = ClientAlias`，不做旧别名转换；`both` 先查绑定表，未命中回退旧别名层。`both` 下「绑定未命中且回退得到不同源模型名」会记一条去重日志（`model_bindings_source=both 差异`），仅记录不阻断请求。
3. **传输层改名**：`UpstreamModel = mapModelFromSourceModel`（`model_map` 作用于 `SourceModelID`，仅传输层改名，不改变模型身份，大小写不敏感匹配）。
4. **能力归属覆盖**：`CapabilityModelID = SourceModelID`；若 `api_sources.model_map_capability` 命中（`capabilityModelOverride`，大小写不敏感）则覆盖，供能力查询与 `model_meta` 身份使用。
5. **真名优先**：若 `ClientAlias` 本身就是本源声明的真实模型名（`SourceDeclaresRealModel`）且绑定把它改写到别的模型，则绑定不生效（保留真名语义）。
6. **未命中不进入候选**：选源按三态判定（`selectorSupportsModel`）：`new` 要求绑定命中或 `models` 含 `*`；`legacy` 沿用旧 `SourceSupports`；`both` 两者并集（迁移期不减少候选）。`*` 通配渠道保持接受任意模型，`SourceModelID = ClientAlias` 再按第 3 步应用 `model_map`。
7. **上游版本**：`UpstreamVersion` 优先取源行 `upstream_version`，为空时经 `upstreamModelVersion` 查 `model_versions`（`scope=upstream`、`status=1` 最新一条，L1 缓存 `mc:upver:` 5 秒），查不到留空不阻断请求。

`ModelIdentity` 字段：`ClientAlias`、`SourceID`、`ProviderID`、`SourceModelID`、`UpstreamModel`、`UpstreamVersion`、`CapabilityModelID`、`BindingID`；`UpstreamModelNameOf()` 在 `UpstreamModel` 为空时退回 `SourceModelID`。

**当前实现状态**：`ResolveModelIdentityFor`、`UpstreamModelFor`、`CapabilityModelNameFor` 已接入选源（`selector.go`/`resolve.go`）、建请求（`attempt_build.go`）、故障切换/探针/预处理、`/v1/models` 与能力读取；`SourceMapModel`/`SourceRequestModelName` 直调点为 0（`grep` 仅剩 `sources.go` 中的 `SourceMapModel` 定义与解析器内部辅助 `legacyAliasModelName`）。单测见 `internal/app/model_identity_resolve_test.go`（字段与能力覆盖、legacy 对账、三态绑定模式）与 `internal/app/selector_bindings_test.go`（三态与通配）。

## 5. 能力查询、快照写入与缓存

能力读取只走 `EffectiveCapability(channelID, upstreamModel)`，优先级固定为：

1. **能力快照**：`model_capability_snapshots` 中同 `(channel_id, upstream_model)` 最新一条（按 `id DESC`）。
2. **上游能力定义**：`model_definitions` 中 `scope = 'upstream'` 且 `model_key = upstreamModel` 一条。
3. **探测/标签回退**：`model_meta` 同 `(source_id, model_id)` 行，按 §3 映射；NULL 列保持未知。

不做跨源能力并集；同名公共模型在不同渠道/上游的真实能力各自保留。业务调用点经 `ModelCapIntFor`（`modelcap_for.go`）按 `ResolveModelIdentityFor` 得到的 `CapabilityModelID` 调 `EffectiveCapability`：能力结构覆盖的列（`context_window`、`max_input_tokens`、`max_output_tokens`、`supports_tools`、`supports_reasoning`、`vision`）直接返回（`nil` = 未知，不回退旧值）；未命中或列不在能力结构内（如 `context_mode`）回退旧 `ModelCapInt`，保持兼容行为。

能力快照写入（`SnapshotCapability`、`SnapshotForIdentity`）：

- **哈希去重**：`capability_hash = sha1(CanonicalJSON())`（40 位 hex）。同 `(channel_id, upstream_model, capability_hash)` 已存在则复用已有 `id`，不重复写；能力变化（hash 变化）才新增一行。
- **写入开关**：`model_center_snapshot_write`（默认 `1`，`config/registry.go` 已登记）关闭时跳过写入并返回 `(0,nil)`。
- **来源标记**：`captured_from` 取 `manual|probe|declared|upstream`，空值归一 `manual`；当前插入行 `provider_id` 留空、`version` 为空串，按需回填。
- **缓存失效**：写入成功后清对应 `(channel, upstreamModel)` 能力缓存。
- **请求引用**：`attempt_build.go` 在解析身份后经 `SnapshotForIdentity` 取有效能力并写快照（未命中/开关关闭返回 0）；`pipeline.go` 在结果缺失时兜底补写；`request_logs.capability_snapshot_id` 与 `upstream_model_version` 由 `logging.go` 写入（`logging_rowvals.go` 按列就绪探测 `logging_identity_columns.go`，迁移未加列时自动降级不报错）。

缓存口径（`modelcenter_cache.go` 等）：绑定与能力走 L1（5 秒）+ Redis（60 秒）；键名 `mc:bindings:<channel>`、`mc:cap:<channel>:<sha1(小写去空白 upstream_model)>`（另 `mc:upver:<model_key>`、`mc:prov:<provider_id>` 为 5 秒 L1 短缓存），与旧键区分；查过未命中写负缓存（`Found=false`），查库出错不写缓存；缓存失败一律当未命中，不影响查库正确性。

## 6. 别名双轨收敛（`model_bindings_source`）

现状两套别名：`api_sources.model_aliases` 列（旧热路径）与 `model_aliases` 表（只读兜底）。阶段 3 用 `model_alias_bindings` 作为单一模型映射来源，分步收敛、每步可回滚：

1. **展平**（`migrate_p3_backfill.go`，`INSERT IGNORE`，settings 标记 `p3_backfill_v1`）：
   - `api_sources.models` 每个真名（过 `model_map`）→ `migrated_from = 'source_models'`；
   - `api_sources.model_aliases`（`{源内模型: 对外别名}`）→ `public_model = 别名`、`upstream_model = 源内模型`，`migrated_from = 'source_aliases'`；
   - `api_sources.model_map` → `public_model = 键`、`upstream_model = 值`，`migrated_from = 'source_model_map'`；
   - 跳过空值；`api_sources.models` 中的通配 `*` 不展开为绑定；回填后按唯一键 `(public_model, channel_id, upstream_model)` 去重。
2. **双读**：读取先查 `model_alias_bindings`，未命中按模式回退旧列；开关 `model_bindings_source = new|legacy|both`，**默认 `both`**（`config/registry.go` 已登记，非法值回退 `both`，`ModelBindingsSource()`）。三态同时作用于身份解析（`model_identity_app.go`）、选源（`selector_bindings.go`）、`/v1/models` 公共模型名枚举（`models_list_refs.go` 的 `modelsSourcePublicNames`）与 `abilities` 重建（非 `legacy` 时按绑定重建）。`both` 差异由 `logModelBindingsDiff` 去重记录（按渠道×模型只记一次、上限 512 条），**只记日志不阻断请求**。
3. **切读**：可把 `model_bindings_source` 切为 `new`（默认仍为 `both`，待差异归零后再切）。注意：当前保存源仍只写旧 `model_aliases` 列、**不自动同步** `model_alias_bindings`，绑定表通过回填与后台 `model_bindings_save` 维护；默认 `both` 下旧别名继续生效。
4. **停写与清理**：旧列/旧表的停写与 DDL 删除放到单独的变更，不在阶段 3 内完成。

回滚：`model_bindings_source=legacy` 一步切回旧列；`model_alias_bindings` 表与已回填绑定行保留不删，重跑迁移幂等复用。三态读取已接入解析/选源/列表/abilities，回滚开关可直接生效。

## 7. 账号字段语义（NULL / 0 / 正数）

| 字段 | 表 | NULL | 0 | 正数 |
|---|---|---|---|---|
| `max_concurrency` | `source_keys` | 不限并发 | 禁止使用（保存校验拦截，提示用 `disabled`） | 并发上限 |
| `rpm_limit` / `tpm_limit` | `source_keys` | 不限 | 同 NULL（保存时归一为 NULL，避免两套语义） | 每分钟上限 |
| `expires_at` | `source_keys` | 永不过期 | 保存校验拒绝（读取时按立即过期判定） | 到期时间 |
| `weight` | `source_keys` / `api_sources` | 不存在（`NOT NULL DEFAULT 100`） | 不参与加权（仅保底候选） | 权重 |
| `connect_timeout_ms` | `api_sources` | 不存在（`NOT NULL DEFAULT 0`） | 跟随全局 | 毫秒 |
| `max_conns` | `api_sources` | 不存在（`NOT NULL DEFAULT 0`） | 不限 | 渠道级最大并发 |

- **字段、读取入口与输入校验属于阶段 3**（`account_limits.go` 的 `AccountLimits` 指针字段 `nil` 即数据库 `NULL`，绝不转 0；`AccountLimitsFromRow` 在 `weight` 列缺失时按列默认值 100 处理）；并发/RPM/TPM 的计数器与限流判定、权重使用属于阶段 4。
- **归一与校验（`NormalizeAccountLimits` / `validateSourceKeyLimits`）**：`max_concurrency` 为 0 或负数拒绝（提示改用禁用）；`rpm_limit`/`tpm_limit` 负数拒绝、0 归一为 `NULL`；`expires_at` 空/NULL = 永不过期，`"0"`/全零/过去时间拒绝，格式化为 `YYYY-MM-DD HH:MM:SS`；`weight` 负数拒绝、0 合法。保存密钥前整体校验，空明文行跳过校验。
- **`account_key`**：`source_keys.account_key`（`varchar(64) NOT NULL DEFAULT ''`，空 = 待回填），`DeriveAccountKey` 直接复用 `RelayAccountKey` 派生并持久化；写入密钥时落列（`sourceKeyExtAssignments`），读取时 `AccountKeyForRow` 优先读列、空则解密回退派生；`BackfillAccountKeys` 仅回填空串行（幂等，返回更新行数，列缺失/DB 不可用返回 `0,nil`）；`relay_account_state` 继续按 `(source_id, account_key)` 关联，`relaycron.go` 优先读列值（缺列/空串回退推导）。
- **审计留痕**：`source_keys.status_reason`/`last_error_at`/`last_error_code` 只做留痕，热路径冷却仍看 Redis；`api_sources.status_reason`/`disabled_at` 记录停用原因与时间。
- **已知限制**：`sourceKeyExtAssignments` 只在限额字段非 `nil` 时写列，保存源时无法把已设置的账号限额清空回 `NULL`（取消限额需后续单独实现）。
- 保存校验与前端表单必须按上表执行，**禁止把 0 当「未知」写入数据库**（后台接口校验已落地；T3.13 前端页面/控件待补）。

## 8. 阶段 3 不变式与落地状态

不变式（新增/修改代码必须遵守）：

1. **模型身份解析只走 `ResolveModelIdentityFor`**（App 入口；纯函数 `ResolveModelIdentity` 为 legacy 口径，供无 App 场景与对账测试）：不允许在调用点直接使用 `SourceMapModel`/`SourceRequestModelName`（当前直调点为 0，仅保留定义与内部辅助）。
2. **能力只走 `EffectiveCapability`**：不跨源做能力并集；`nil` = 未知，不做该能力判定而非判定为不支持。
3. **绑定与能力缓存集中在 `modelcenter_cache.go`**，键名 `mc:` 前缀与旧缓存隔离。
4. **新表 SQL 集中在 `modelcenter_store.go`/`modelcenter_admin_store.go`/`providers_store.go`**，`httpsrv` 不写 SQL、不直接拼表名/列名。
5. **只增列迁移**：新表/列/索引全部幂等；回滚脚本只回退本阶段新增对象，不删既有列与历史数据。
6. **绑定来源三态受 `model_bindings_source` 控制**（默认 `both`）：身份解析、选源、`/v1/models`、`abilities` 重建共用同一开关，回滚切 `legacy` 一步生效。

当前实现文件（阶段 3 实现完成，未正式验收）：

- 迁移：`migrate_p3_tables.go`、`migrate_p3_cols.go`、`migrate_p3_backfill.go`、`migrate_p3_test.go`、`migrate.go`（`2026122501`）、`schema_gen.go`。
- 模型中心：`modelcenter.go`、`modelcenter_store.go`、`modelcenter_cache.go`、`model_alias_bindings.go`、`abilities_rebuild_from_bindings.go`、`modelcenter_admin.go`、`modelcenter_admin_store.go`、`modelcenter_views.go`、`providers_store.go`。
- 账号：`account_key.go`、`account_limits.go`，以及 `sourcemanage*.go`、`sources.go`、`relaycron.go` 改造。
- 身份/选源/列表：`model_identity.go`、`model_identity_resolve.go`、`model_identity_app.go`、`modelcap_for.go`、`selector.go`、`selector_bindings.go`、`models.go`、`models_list_refs.go`、`models_list_row.go`、`models_upstreams.go`、`resolve.go`、`attempt_build.go`、`logging_identity_columns.go`、`logging*.go` 等。
- 后台：`internal/httpsrv/admin-modelcenter.go`、`admin-providers.go`、`admin-model-bindings.go`、`user-modelcenter.go`、`adminapi_handlers.go`、`userapi_handlers.go`、`sourceinput.go`、`admin-sources-list.go`、`admin-sources-save.go`、`admin-source-keys.go`、`admin-source-key-test.go`。
- 脚本与测试：`scripts/rollback-p3.sql`、`scripts/verify-p3.sh`；`internal/app/account_key_test.go`、`account_limits_test.go`、`migrate_p3_test.go`、`model_identity_resolve_test.go`、`modelcenter_capability_test.go`、`modelcenter_test.go`、`models_list_bindings_test.go`、`proto_lists_test.go`、`selector_bindings_test.go`、`internal/httpsrv/admin-modelcenter_test.go`。

验证与遗留（详见 [进度看板](../plan/progress.md)）：

- 全量 `go test ./... -count=1`、`go vet ./...`、`check-code-gate`、`check-graph-usage`（97 符号）通过；带库单测在缺新表/连不上测试库环境自动 `t.Skip`；`-race` 下 `internal/app` 有既有、与本阶段无关的失败（`TestSkeletonPerf`、`TestDeliverCustomQuotaWithoutProduct`），非 race 全量通过。
- 测试库迁移→回滚→再迁移演练（`scripts/verify-p3.sh --apply`）尚未执行；T3.13 管理端接口已可用但前端页面/控件仍用旧字段；源保存不能清空已设限额回 `NULL`、保存源不自动同步绑定表；旧表/旧列与 `abilities.weight` 的 DDL 清理由单独变更处理。
