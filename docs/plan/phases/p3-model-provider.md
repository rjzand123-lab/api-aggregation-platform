# 阶段 3：模型中心与供应商账号体系 — 详细实施文档

> 依据：《aiapigo 企业级 AI API 网关平台 总体建设与分阶段重构总计划书》
> 第九章「阶段 3」（`docs/plan/aiapigo-implementation-plan.md:1795-1821`）、
> 第三章 3.2 统一模型中心（`:402-467`）、3.3 供应商/渠道/账号（`:468-509`）、
> 第四章数据架构（`:1237-1296`）、第六章可靠性输入（`:1371-1440`）；
> 阶段 0 审计报告（`docs/plan/phases/p0-audit-report.md`）。
> 前置：阶段 1（迁移版本机制、模块边界、统一配置/日志/Request ID、测试基线）；
> 阶段 2（协议注册表 `internal/proto`，提供协议能力矩阵）。
> 性质：**实际改代码**阶段，须在用户确认本文档后开工。
> 项目根：`/www/wwwroot/api.yiqion.cn`（Go 1.27，零外部依赖，module `aiapigo`）。

---

## 1. 目标与范围

### 1.1 目标

把「模型、供应商、渠道、账号」四层概念彻底拆开并落成**可查询、可配置、可追溯**的一等对象，使后续阶段（调度、计费、监控、插件）只依赖这四层的稳定接口，不再依赖 `api_sources` 表里塞满的 JSON 列与临时派生值。

具体验收口（计划书原话，逐条落地）：

1. **模型注册中心**：公共模型、上游真实模型、模型别名、模型版本、能力定义、能力快照、价格版本关联 —— 七个概念各有实体与表，不再用一个 `models` JSON 数组 + `model_meta` 表拼凑。
2. **同名模型不同能力必须保留**：`/v1/models` 与能力查询不能再跨源做「能力并集」覆盖单个上游的真实能力（这是阶段 3 验收重点，计划书 `:1820`）。
3. **供应商 / 渠道 / 账号三层分离**：一个供应商有多个渠道，一个渠道有多个账号，一个账号有多个模型授权；不允许把三者混在一张表。
4. **凭据安全**：密钥密文存储、后台展示脱敏、日志与错误中不出现明文（复用现有 AES-256-GCM 加密机制，不新增密钥管理实现）。
5. **账号并发 / RPM / TPM / 有效期 / 权重 / 健康状态** 有字段承载、有读写路径、有查询入口；**没值的字段必须是 NULL/显式未知，不得用 0 伪装**。
6. **模型身份解析收口**：模块 B 的 `ResolveModelIdentity` 成为唯一入口，约 14 处直调 `SourceMapModel` 的路径全部迁入，并补齐 `model_map_capability` 的持久化列（当前该列在代码里被读、库里不存在）。

### 1.2 范围（做）

| 编号 | 事项 | 说明 |
|---|---|---|
| S1 | 供应商表 `providers` | 新建；渠道通过 `provider_id` 归属；供应商不参与热路径选源 |
| S2 | 渠道 = 现有 `api_sources` | 保留主键与既有列语义；补 `provider_id`、`connect_timeout_ms`、`max_conns`、`weight`、`enabled_models_auto` 等列 |
| S3 | 账号 = 现有 `source_keys` | 保留主键；补 `account_key` 持久化列、`weight`、`max_concurrency`、`rpm_limit`、`tpm_limit`、`expires_at`、`cooldown_*`（冷却状态从 Redis 单点扩展为「Redis 主 + 表留痕」） |
| S4 | 账号态 `relay_account_state` | 保留为「反代协议专属态」（签到/积分/设备指纹），不再作为账号通用状态表；与 `source_keys` 以 `(source_id, account_key)` 关联 |
| S5 | 模型注册中心 | 新表 `model_definitions`（能力定义）、`model_versions`（版本）、`upstream_models`（上游真实模型 × 渠道可选）、`model_capability_snapshots`（能力快照）、`model_price_versions`（价格版本关联）；改造 `model_catalog` 为公共模型主表 |
| S6 | 模型别名 | 新表 `model_alias_bindings`（公共模型 → 上游模型，带渠道/供应商范围）；废弃 `model_aliases` 表与 `api_sources.model_aliases` 列双轨，只保留一层并写迁移 |
| S7 | 模型映射 | `api_sources.model_map` 列继续承载传输层改名；补充 `model_map_capability` 持久化列（迁移补列） |
| S8 | 能力匹配 | 选源/建请求时按「实际选中的上游模型」取能力，不做并集；`/v1/models` 改为按「公共模型」聚合展示，附 `upstreams` 数组；`model_identity` 解析约 14 处直调点收口到 `ResolveModelIdentity` |
| S9 | 账号身份派生收口 | `RelayAccountKey` 结果在创建/更新密钥时落 `source_keys.account_key`，运行时读列，缺列按需回填 |
| S10 | 协议清单收口到阶段 2 注册表 | `tiers.go:87`、`relaycron.go:63`、`credential_check.go`、`response_proto.go` 四处列表改为读 `proto` 注册表（与阶段 2 T2.2 同源） |
| S11 | 后台管理接口与页面 | 供应商、渠道、账号、模型、别名、能力快照的 CRUD 与只读查询；复用现有 `/api/admin?route=` 风格 |

### 1.3 不在本阶段（后续阶段）

- 调度策略、权重使用、熔断、健康检查主动探测（阶段 4）。
- 会话粘性与会话管理（阶段 4）。
- 上下文窗口 / Token 估算 / 思考参数统一（阶段 5；本阶段只提供能力快照字段，不做转换逻辑）。
- 价格计算与账本（阶段 6；本阶段只建 `model_price_versions` 关联表，不接计费计算）。
- RBAC、IP 管理、审计增强（阶段 7）。
- Worker 独立进程与任务表（阶段 9）。
- 任何 PHP 代码；任何删除生产列/改列语义的操作（只增不删，见 §4.1 迁移策略）。

### 1.4 依赖（前置阶段产物）

| 前置 | 依赖内容 | 若未就绪的降级 |
|---|---|---|
| 阶段 1 | `schema_migrations` 版本表与幂等迁移执行器；模块依赖边界检查脚本；`request_id` 贯穿 | 复用现有 `RunMigrations`（`internal/app/migrate.go`）的「建表→加列→索引」幂等机制，新列统一走 `schemaMigrationsCore` 追加；回滚脚本手写 |
| 阶段 2 | `internal/proto` 协议注册表（`RelayProtocols()`、`RelayAccountProtocols()`、`ResponseSideUnsupported()` 由注册表派生） | 若阶段 2 未完成，本阶段先在 `internal/app` 建一个临时薄适配层供两处调用，接口签名与阶段 2 文档 §4.1 保持一致，阶段 2 完成后删适配层 |
| 阶段 1/2 | 现有 110 个测试可稳定运行 | 必须可运行，否则阶段 3 的「不破坏」验收无基线 |

---

## 2. 现状审计结论（本阶段必须解决的问题）

> 以下为阶段 0 审计结论 + 本次实施文档编写时现场核对结果。每条给出证据位置，实施时以此为基线。

| 编号 | 问题 | 证据 | 本阶段处理 |
|---|---|---|---|
| A1 | **无独立供应商表**：渠道 = `api_sources`，账号 = `source_keys`，账号态 = `relay_account_state`，三者+供应商混在一个概念链里 | `internal/install/schema_gen.go:16-17,26`；`internal/app/sourcemanage.go` | S1/S2/S3：新建 `providers`，`api_sources` 补 `provider_id`，概念四层分离 |
| A2 | **无 weight/并发/RPM/TPM/有效期列**：账号级调度参数全部缺失，`abilities.weight` 是死字段（写入侧恒写 0，消费侧已删） | `internal/app/abilities.go:38,136`、`abilities_weight_cleanup.go:1-28`；`api_sources`/`source_keys` DDL 无相关列 | S2/S3：两边都补列；`abilities.weight` 一并清理（见 §4.1 迁移顺序第 6 步） |
| A3 | **`account_key` 运行时派生未持久化**：`RelayAccountKey` 每次从明文凭据派生，`relay_account_state` 按 `(source_id, account_key)` 存但 `source_keys` 没有 `account_key` 列，账号身份无法从账号行直接查询 | `internal/app/relaycron.go:122-157`；`schema_gen.go:26` | S3/S9：`source_keys.account_key` 落列，读写两侧同函数 |
| A4 | **`model_catalog` 半维护**：存在管理端写入路径（`admin-models.go`）但只覆盖 `is_free/coding_ref/capabilities/status`，无公共模型/上游模型/版本/能力快照区分 | `internal/httpsrv/admin-models.go:232-295`；`internal/app/modelmeta.go:149-204` | S5：`model_catalog` 升为公共模型主表，其余五张新表承接 |
| A5 | **`model_aliases` 只读双轨**：表 `model_aliases` 无任何写路径（只有 `resolve.go:28` 一处 SELECT），与 `api_sources.model_aliases` 列（源级别名）是两套并存体系 | `internal/app/resolve.go:21-40`；`internal/app/model_alias.go` | S6：新表 `model_alias_bindings` + 迁移；旧的表与列进入废弃流程（先读双写、再切读、最后删） |
| A6 | **`model_map_capability` 无列不可配**：代码读取 `src["model_map_capability"]`，但 `api_sources` DDL 没有该列，导致忽略能力归属的显式覆盖永远不生效，只能靠「model_map 键名恰好等于源内真名」的字符串巧合 | `internal/app/model_identity_resolve.go:104-129`；`schema_gen.go:16` 无此列 | S7：迁移补列；后台表单补控件 |
| A7 | **`/v1/models` 跨源并集与「同名模型不同能力保留」冲突**：`modelsCollectRefs` 把同一 `pubID` 下的所有源引用合并成一行，`capsByPubID` 对每个公共 ID 做能力并集 | `internal/app/models_list_refs.go:22-75`；`models.go:39-67` | S8：`/v1/models` 输出改为「公共模型 + upstreams 明细」，能力字段只在无多上游分歧时给出并集，有分歧时逐上游标明 |
| A8 | **`model_identity` 解析约 14 处未收口**：唯一入口 `ResolveModelIdentity` 目前只有 1 个调用点（`attempt_build.go:35`），其余路径仍直调 `SourceMapModel`（13 处）/`SourceRequestModelName`（11 处），口径可能分叉 | `internal/app/model_identity_resolve.go:50-77`；`grep SourceMapModel(` 13 处、`grep SourceRequestModelName(` 11 处 | S8：逐处收口，清单见 §6.4 |
| A9 | **协议清单 4 份漂移**：`tiers.go:87` `RelayProtocols`、`relaycron.go:63` `relayAccountProtocols`、`credential_check.go:10-65` switch、`response_proto.go:14-25` 分派，各写一份字面量 | 上述 4 文件 | S10：全部改为读阶段 2 注册表 |
| A10 | **`model_meta` 按「源内真名」录入，别名查询靠字符串兜底**：别名行的 `context_window` 为 NULL，`ModelCapIntFor` 用 `SourceRequestModelName` 归一后才查到真名行 | `internal/app/modelcap_for.go:1-40`（文件头注释记录了 30 个模型行失效实例） | S5：能力查询改走「能力快照 + CapabilityModelID」，别名不再参与能力归属 |
| A11 | **无能力快照**：每次请求直接读 `model_meta` 当前值，请求记录里无法追溯「当时按什么能力约束的」 | `request_logs` 无能力快照列；`model_meta` 可随时被覆盖 | S5：`model_capability_snapshots` + `request_logs` 追加 `capability_snapshot_id`（只增列） |

---

## 3. 任务清单（可交付 / 可验收）

| 任务 | 交付物 | 验收 | 依赖 |
|---|---|---|---|
| T3.1 | `providers` 表 + 迁移 + 后台查询/CRUD；存量渠道回填默认供应商 | 任意渠道必属一个供应商；`SELECT COUNT(*) FROM api_sources WHERE provider_id IS NULL` 为 0；CRUD 接口单测 | 阶段 1 迁移器 |
| T3.2 | `api_sources` 补列：`provider_id`、`weight`、`connect_timeout_ms`、`max_conns`、`status_reason`、`disabled_at` | 迁移幂等（重复执行两次不报错、列存在）；旧行默认值合法；选源行为与改造前逐字节一致（回归测试） | T3.1 |
| T3.3 | `source_keys` 补列：`account_key`、`weight`、`max_concurrency`、`rpm_limit`、`tpm_limit`、`expires_at`、`status_reason`、`last_error_at`、`last_error_code` | 新建密钥即写入 `account_key`；存量密钥回填（启动一次性、幂等）；`account_key` 与 `RelayAccountKey` 输出一致（单测） | T3.2 |
| T3.4 | 账号并发/RPM/TPM 的**字段与读取接口**（计数器与限流判定在阶段 4） | 接口返回结构体带这些字段；`NULL` 表示不限；单测覆盖 NULL/0/正数语义 | T3.3 |
| T3.5 | 模型注册中心表：`model_definitions`、`model_versions`、`upstream_models`、`model_capability_snapshots`、`model_price_versions` | 迁移幂等；五张表均可从管理端查询；`model_catalog` 仍可用（兼容期） | T3.1 |
| T3.6 | 公共模型与上游模型的关系落库：`model_alias_bindings`（公共模型 → 上游真实模型 × 渠道 ± 供应商范围） | 迁移脚本把现有 `api_sources.models + model_map + model_aliases` 展开为绑定行；对账：每个现有「源×模型」至少一条绑定；未命中绑定不得进入候选 | T3.5 |
| T3.7 | `api_sources.model_map_capability` 补列 + 后台控件 + 保存校验 | 管理端可配置；`ResolveModelIdentity` 读到覆盖值；单测覆盖命中/未命中/大小写 | T3.2 |
| T3.8 | 模型身份解析收口：14 处直调点迁入 `ResolveModelIdentity`（清单见 §6.4） | `grep -rn "SourceMapModel(" --include=*.go internal/` 只剩定义与内部辅助；行为对账测试（见 §7） | T3.6 |
| T3.9 | `/v1/models` 改为公共模型 + upstreams 明细，能力并集仅在同值/无分歧时输出 | 黄金响应快照测试；同名不同能力场景（两源同别名、能力不同）在响应中分别为两个 upstream 条目 | T3.6 |
| T3.10 | 能力查询改走能力快照 + `CapabilityModelID`；`/v1/models` 与建请求路径同一函数 | 别名场景不再出现「别名行 NULL 导致窗口未知」；单测复现 `modelcap_for.go` 头部记录的生产实例 | T3.8 |
| T3.11 | 协议清单收口：4 处旧列表读阶段 2 注册表 | `grep "trae" --include=*.go internal/app/tiers.go` 无字面量；`RelayProtocols()` 结果与注册表一致（单测） | 阶段 2 |
| T3.12 | `abilities` 索引重建改为读取「模型绑定」来源；`abilities.weight` 清理 | `abilities` 自愈（`AbilitiesSelfHeal`）仍工作；`abilities` 行可由 `model_alias_bindings` 重建并一致 | T3.6 |
| T3.13 | 后台管理：供应商/渠道/账号/模型/别名/能力快照页面与接口 | 页面可用，敏感字段脱敏（复用现有脱敏函数）；接口越权测试（用户端不能改全局渠道） | T3.1-T3.12 |
| T3.14 | 回滚脚本与双读校验工具 | 任一迁移提供反向 SQL；`scripts/verify-p3.sh` 可在测试库跑通「迁移→反向→再迁移」 | T3.2-T3.7 |

---

## 4. 关键数据结构与表变更

### 4.1 迁移顺序（只增不删，按序执行）

顺序原则：**先建新表 → 补新列（带默认值/NULL）→ 回填数据 → 切读 → 再考虑删旧**。任何一步失败可重跑（`RunMigrations` 幂等），不改列语义、不删生产列；删旧列放在所有切读验证通过后的单独变更里。

```
第 0 步  记录基线：mysqldump 相关表（providers/api_sources/source_keys/model_*/abilities/relay_account_state）
第 1 步  建表：providers、model_definitions、model_versions、upstream_models、
              model_alias_bindings、model_capability_snapshots、model_price_versions
第 2 步  补列：api_sources（provider_id、weight、connect_timeout_ms、max_conns、status_reason、disabled_at）
第 3 步  补列：source_keys（account_key、weight、max_concurrency、rpm_limit、tpm_limit、
              expires_at、status_reason、last_error_at、last_error_code）
第 4 步  补列：request_logs（capability_snapshot_id、upstream_model_version）
第 5 步  回填：providers 默认供应商 → api_sources.provider_id
第 6 步  回填：source_keys.account_key（RelayAccountKey 一次算好写列）
第 7 步  回填：由 api_sources.models/model_map/model_aliases 展开 model_alias_bindings
第 8 步  切读：选源/建请求/列表/能力查询改读新表（旧列保留只写兼容）
第 9 步  清理：abilities.weight 的死列（代码已不读写，DDL 删除放到本步）
第 10 步 验收与回滚演练（见 §8）
```

### 4.2 新表 DDL

> 字符集统一 `utf8mb4 COLLATE utf8mb4_unicode_ci`；所有表带 `created_at`/`updated_at`；注释说明语义。可以拆到 `internal/app/migrate_p3_*.go` 的清单里由现有迁移器建表，不新建迁移框架。

#### 4.2.1 `providers`（供应商）

```sql
CREATE TABLE IF NOT EXISTS `providers` (
  `id` int(10) unsigned NOT NULL AUTO_INCREMENT,
  `code` varchar(64) NOT NULL COMMENT '供应商唯一短码，如 deepseek/openrouter/trae',
  `name` varchar(100) NOT NULL COMMENT '展示名',
  `kind` varchar(32) NOT NULL DEFAULT '' COMMENT '平台类型: official|aggregator|relay',
  `website` varchar(255) NOT NULL DEFAULT '',
  `status` tinyint(4) NOT NULL DEFAULT '1' COMMENT '0=停用 1=启用（停用=其下渠道不参与新调度）',
  `remark` varchar(255) NOT NULL DEFAULT '',
  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `updated_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_code` (`code`),
  KEY `idx_status` (`status`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='供应商（提供 AI 服务的平台）';
```

回填：建一条 `code='default', name='默认供应商'`，所有现有 `api_sources` 归属它；后续管理员可拆。

#### 4.2.2 `model_definitions`（模型能力定义）

```sql
CREATE TABLE IF NOT EXISTS `model_definitions` (
  `id` int(10) unsigned NOT NULL AUTO_INCREMENT,
  `model_key` varchar(191) NOT NULL COMMENT '能力定义键（公共模型名或上游模型名，由 scope 决定）',
  `scope` varchar(16) NOT NULL DEFAULT 'public' COMMENT 'public=公共模型能力定义（走 catalog）| upstream=上游能力定义',
  `capabilities` text COMMENT '能力 JSON，见 §4.3 能力键表',
  `params` text COMMENT '采样参数白名单等扩展 JSON',
  `source` varchar(32) NOT NULL DEFAULT 'manual' COMMENT 'manual|probe|declared（来源，可追溯）',
  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `updated_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_scope_key` (`scope`,`model_key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='模型能力定义（可被多个版本/快照引用）';
```

#### 4.2.3 `model_versions`（模型版本）

```sql
CREATE TABLE IF NOT EXISTS `model_versions` (
  `id` int(10) unsigned NOT NULL AUTO_INCREMENT,
  `model_key` varchar(191) NOT NULL COMMENT '所属模型（公共模型名或上游模型名）',
  `scope` varchar(16) NOT NULL DEFAULT 'upstream' COMMENT 'public|upstream',
  `version` varchar(64) NOT NULL COMMENT '版本标识（如 2025-01-20 / v4.1 / 上游返回的版本串）',
  `status` tinyint(4) NOT NULL DEFAULT '1' COMMENT '1=当前版本 0=历史版本',
  `capabilities_def_id` int(10) unsigned DEFAULT NULL COMMENT 'model_definitions.id',
  `effective_from` datetime DEFAULT NULL,
  `effective_to` datetime DEFAULT NULL,
  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `updated_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_key_version` (`scope`,`model_key`,`version`),
  KEY `idx_key_status` (`scope`,`model_key`,`status`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='模型版本（同模型不同版本能力可不同）';
```

#### 4.2.4 `upstream_models`（上游真实模型）

```sql
CREATE TABLE IF NOT EXISTS `upstream_models` (
  `id` int(10) unsigned NOT NULL AUTO_INCREMENT,
  `provider_id` int(10) unsigned NOT NULL COMMENT 'providers.id',
  `upstream_name` varchar(191) NOT NULL COMMENT '上游真实模型名（base URL 之下、协议认识的名字）',
  `channel_id` int(10) unsigned DEFAULT NULL COMMENT '可选：仅该渠道可用；NULL=该供应商下所有渠道',
  `display_name` varchar(191) NOT NULL DEFAULT '',
  `status` tinyint(4) NOT NULL DEFAULT '1',
  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `updated_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_provider_channel_name` (`provider_id`,`channel_id`,`upstream_name`),
  KEY `idx_provider` (`provider_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='上游真实模型（供应商维度）';
```

说明：`upstream_models` 是「供应商侧的真实模型存在性」，`model_alias_bindings` 是「公共模型 → 上游模型 × 渠道」的映射。两者分离，才能表达「一个公共模型映射到多个上游模型」（计划书 §3.2 别名规则 2）。

#### 4.2.5 `model_alias_bindings`（公共模型 ↔ 上游模型绑定）

```sql
CREATE TABLE IF NOT EXISTS `model_alias_bindings` (
  `id` int(10) unsigned NOT NULL AUTO_INCREMENT,
  `public_model` varchar(191) NOT NULL COMMENT '对外公共模型名（客户端可见）',
  `provider_id` int(10) unsigned DEFAULT NULL COMMENT '范围：供应商（NULL=不限）',
  `channel_id` int(10) unsigned DEFAULT NULL COMMENT '范围：渠道（NULL=该供应商所有渠道）',
  `upstream_model` varchar(191) NOT NULL COMMENT '上游真实模型名（发往上游的 model 字段）',
  `upstream_model_id` int(10) unsigned DEFAULT NULL COMMENT 'upstream_models.id（可空，历史数据可先不填）',
  `priority` int(11) NOT NULL DEFAULT '100' COMMENT '同公共模型下的绑定优先级',
  `status` tinyint(4) NOT NULL DEFAULT '1' COMMENT '1=启用 0=停用（停用=不再用于解析）',
  `migrated_from` varchar(32) NOT NULL DEFAULT '' COMMENT '来源标记: source_models|source_aliases|source_model_map|manual',
  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `updated_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_binding` (`public_model`,`channel_id`,`upstream_model`),
  KEY `idx_public` (`public_model`,`status`),
  KEY `idx_channel` (`channel_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='模型别名绑定：公共模型名 → 上游真实模型（可多渠道/多供应商）';
```

约束（保存时校验，与计划书 §3.2 别名规则对应）：

- 同一 `(channel_id, upstream_model)` 只能绑定到一个 `public_model`（否则落源后无法确定该用哪个模型）。
- 同一 `(channel_id, public_model)` 允许绑定多个 `upstream_model`（一个公共模型映射多个上游模型）；按 `priority` 决定优先，同优先级由阶段 4 调度策略决定。
- `public_model` 不含 `/`（档位前缀由前缀解析层处理，与现有 `SplitModelPrefix` 约定一致）。

#### 4.2.6 `model_capability_snapshots`（能力快照）

```sql
CREATE TABLE IF NOT EXISTS `model_capability_snapshots` (
  `id` int(10) unsigned NOT NULL AUTO_INCREMENT,
  `provider_id` int(10) unsigned DEFAULT NULL,
  `channel_id` int(10) unsigned DEFAULT NULL,
  `upstream_model` varchar(191) NOT NULL,
  `version` varchar(64) NOT NULL DEFAULT '',
  `capabilities` text NOT NULL COMMENT '能力 JSON 快照（完整，不随源变动）',
  `capability_hash` char(40) NOT NULL COMMENT '能力 JSON 的 sha1，用于去重/变更检测',
  `captured_from` varchar(32) NOT NULL DEFAULT 'manual' COMMENT 'manual|probe|declared|upstream',
  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  KEY `idx_lookup` (`channel_id`,`upstream_model`,`created_at`),
  KEY `idx_provider_model` (`provider_id`,`upstream_model`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='模型能力快照（请求记录可引用，追溯当时约束）';
```

写入策略：同一 `(channel_id, upstream_model, capability_hash)` 已存在则复用（不做每次请求都写）；能力变化（hash 变化）才新增一行；`model_meta` 继续保留为「源 × 模型」的运营标签表（速度/免费/编程分），不承担能力快照职责。

#### 4.2.7 `model_price_versions`（价格版本关联）

```sql
CREATE TABLE IF NOT EXISTS `model_price_versions` (
  `id` int(10) unsigned NOT NULL AUTO_INCREMENT,
  `model_key` varchar(191) NOT NULL COMMENT '公共模型名或（scope=upstream 时）上游模型名',
  `scope` varchar(16) NOT NULL DEFAULT 'public',
  `price_rule_id` int(10) unsigned NOT NULL COMMENT 'price_rules.id（现有表）',
  `version` varchar(64) NOT NULL DEFAULT '' COMMENT '价格版本标识（如 2026-01-01）',
  `effective_from` datetime NOT NULL,
  `effective_to` datetime DEFAULT NULL,
  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  KEY `idx_model` (`scope`,`model_key`,`effective_from`),
  KEY `idx_rule` (`price_rule_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='模型与价格版本关联（阶段 6 计费按此取价）';
```

本阶段只建表与查询接口，**不接计费计算**（阶段 6 接入）；现有 `price_rules` 计算路径不动。

### 4.3 能力键表（`capabilities` JSON）

按计划书 §3.2 表格，键名固定，全部可为 NULL（未知）或缺失（未声明），**不允许用 0 表示未知**：

| 键 | 类型 | 语义 |
|---|---|---|
| `context_window` | int | 上下文窗口（token） |
| `max_input_tokens` | int | 单次输入限制 |
| `max_output_tokens` | int | 最大输出限制 |
| `reasoning` | bool | 是否支持推理 |
| `reasoning_effort` | bool / string[] | 推理强度（是否支持 / 支持的档位） |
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

与现有 `model_meta` 列的映射：`context_window`→同名列、`max_output_tokens`→同名列、`supports_tools`→`tools`、`supports_reasoning`→`reasoning`、`vision`→`vision`、`effort_json`→`reasoning_effort`。迁移回填时做一次映射，`model_meta` 列保留不删（只读兼容期）。

### 4.4 既有表变更（只增列）

```sql
-- 渠道（api_sources）：新增列（全部带默认值，向后兼容）
ALTER TABLE `api_sources`
  ADD COLUMN `provider_id` int(10) unsigned NOT NULL DEFAULT '0' COMMENT 'providers.id，0=未归属' AFTER `id`,
  ADD COLUMN `weight` int(11) NOT NULL DEFAULT '100' COMMENT '调度权重（阶段 4 消费；0=不参与加权）',
  ADD COLUMN `connect_timeout_ms` int(11) NOT NULL DEFAULT '0' COMMENT '连接超时毫秒，0=跟随全局',
  ADD COLUMN `max_conns` int(11) NOT NULL DEFAULT '0' COMMENT '渠道级最大并发连接，0=不限',
  ADD COLUMN `status_reason` varchar(120) NOT NULL DEFAULT '' COMMENT '停用原因（审计）',
  ADD COLUMN `disabled_at` datetime DEFAULT NULL COMMENT '最近一次被停用时间',
  ADD COLUMN `model_map_capability` text COMMENT 'model_map 的能力归属覆盖 JSON {源内模型: 能力归属模型}',  -- 修复 A6
  ADD KEY `idx_provider` (`provider_id`);

-- 账号（source_keys）：新增列（NULL = 未知/不限，语义见 §4.5）
ALTER TABLE `source_keys`
  ADD COLUMN `account_key` varchar(64) NOT NULL DEFAULT '' COMMENT '账号稳定标识（RelayAccountKey 持久化），空=待回填',
  ADD COLUMN `weight` int(11) NOT NULL DEFAULT '100' COMMENT '账号权重（阶段 4 消费）',
  ADD COLUMN `max_concurrency` int(11) DEFAULT NULL COMMENT '最大并发；NULL=不限，0=禁止（等价停用）',
  ADD COLUMN `rpm_limit` int(11) DEFAULT NULL COMMENT '每分钟请求上限；NULL=不限',
  ADD COLUMN `tpm_limit` int(11) DEFAULT NULL COMMENT '每分钟 token 上限；NULL=不限',
  ADD COLUMN `expires_at` datetime DEFAULT NULL COMMENT '账号凭据有效期；NULL=永不过期',
  ADD COLUMN `status_reason` varchar(120) NOT NULL DEFAULT '' COMMENT '停用/冷却原因（审计用，热路径仍看 Redis）',
  ADD COLUMN `last_error_at` datetime DEFAULT NULL COMMENT '最近一次上游错误时间',
  ADD COLUMN `last_error_code` varchar(32) NOT NULL DEFAULT '' COMMENT '最近一次上游错误码/类别',
  ADD KEY `idx_source_account` (`source_id`,`account_key`),
  ADD KEY `idx_expires` (`expires_at`);

-- 请求记录：能力快照引用（阶段 5 会用到，本阶段先写入）
ALTER TABLE `request_logs`
  ADD COLUMN `capability_snapshot_id` int(10) unsigned DEFAULT NULL COMMENT 'model_capability_snapshots.id',
  ADD COLUMN `upstream_model_version` varchar(64) NOT NULL DEFAULT '' COMMENT '上游模型版本（若已知）';
```

注：`api_sources.model_map_capability` 是**修复 A6 的补列**；`model_alias_bindings` 建完之后，`api_sources.model_aliases` 列在切读通过后停止写入（先保留一版兼容读，见 §4.6）。

### 4.5 字段语义（NULL / 0 / 正数，必须写进接口校验）

| 字段 | NULL | 0 | 正数 |
|---|---|---|---|
| `max_concurrency` | 不限并发 | 禁止使用（保存校验拦截，提示用 `disabled`） | 上限 |
| `rpm_limit` / `tpm_limit` | 不限 | 同 NULL（保存时归一为 NULL，避免两套语义） | 上限 |
| `expires_at` | 永不过期 | 视为「立即过期」仅在读取时判定，保存校验拒绝 | 到期时间 |
| `weight` | 不存在（列 NOT NULL DEFAULT 100） | 不参与加权（等价「仅保底候选」） | 权重 |
| `connect_timeout_ms` | 不存在（列 NOT NULL DEFAULT 0） | 跟随全局 | 毫秒 |

前端表单与后台接口必须按此表做输入校验，**禁止把 0 当「未知」放进数据库**。

### 4.6 别名双轨收敛计划（A5 的处理）

现状两套：`api_sources.model_aliases`（列，运行时热路径在用）+ `model_aliases`（表，只被 `resolve.go:28` 读，无写路径）。

收敛步骤（每步可回滚）：

1. **展平**：迁移把每个源的 `model_aliases`（`{源内模型: 对外别名}`）展开成 `model_alias_bindings` 行：`public_model = 对外别名`、`channel_id = 源 id`、`upstream_model = 源内模型`、`migrated_from='source_aliases'`。同时把 `api_sources.models` 里每个真名也展开为 `public_model = 真名` 的绑定（`migrated_from='source_models'`，保证「真名优先」在表里也有代表）。
2. **双读**：读取路径先查 `model_alias_bindings`，未命中回退旧列（`SourceAliasMap`）；新增设置项 `model_bindings_source = new|legacy|both`，默认 `both`。差异写入 `model_bindings_diff` 日志/指标（只记数，不阻断）。
3. **切读**：`model_bindings_source` 默认切 `new`；`SourceAliasMap` 只作为「保存源时同步写模型绑定」的兼容入口（保存源时同时更新 `model_alias_bindings`）。
4. **停写与清理**：确认差异为 0 后，`api_sources.model_aliases` 停止读写；`model_aliases` 表不再被任何路径读取（`resolve.go` 的读改走新解析器）；旧表/旧列的 DDL 删除放到单独的变更（不在本阶段必须做），代码中不留「已废弃」注释原样保留。

回滚：`model_bindings_source=legacy` 一步切回；`model_alias_bindings` 表保留不删。

---

## 5. 接口设计

### 5.1 内部 Go 接口（包内接口，不引入新依赖）

新增文件 `internal/app/modelcenter.go`（模型注册中心 façade），把散的查询收口：

```go
// ResolveUpstreamModel 公共模型 → 该渠道下的上游真实模型（绑定表）
// 返回 (绑定, 是否命中)。未命中时返回 (nil,false)，调用方按「无绑定则不进入候选」处理。
func (a *App) ResolveUpstreamModel(channelID int, publicModel string) (*ModelBinding, bool)

// ChannelModelBindings 渠道可用绑定列表（选源与 /v1/models 共用）
func (a *App) ChannelModelBindings(channelID int) []ModelBinding

// EffectiveCapability 取「某渠道 × 上游模型」的当前能力（快照优先，其次定义，最后探测值）
// nil 表示未知——调用方必须把 nil 当「不做该能力判定」而非「不支持」。
func (a *App) EffectiveCapability(channelID int, upstreamModel string) (*ModelCapability, bool)

// SnapshotCapability 把能力写入快照（capability_hash 去重），返回快照 id
func (a *App) SnapshotCapability(channelID int, upstreamModel string, cap ModelCapability, from string) (int64, error)
```

`ModelBinding` / `ModelCapability` 是强类型结构体（字段对应 §4.2.5 / §4.3 键表），不再用 `map[string]any` 在模块间传能力。

### 5.2 身份解析收口后的接口约定

`ResolveModelIdentity`（`internal/app/model_identity_resolve.go`）语义扩展为：

```go
type ModelIdentity struct {
    ClientAlias       string // 客户端请求名
    SourceID          int    // 渠道 id
    ProviderID        int    // 供应商 id（新增）
    SourceModelID     string // 绑定表解析出的源内身份
    UpstreamModel     string // 实际发往上游的 model 字段
    UpstreamVersion   string // 上游模型版本（新增，可为空）
    CapabilityModelID string // 能力归属模型名（默认 = SourceModelID）
    BindingID         int64  // model_alias_bindings.id（新增，审计用）
}
```

解析顺序（绑定表模式下）：

1. `ClientAlias` → `model_alias_bindings`（按 `channel_id` + `public_model`，取 `priority` 最小且启用的绑定）→ `SourceModelID = binding.upstream_model`。
2. 未命中绑定 → 回退现有别名层（兼容期），命中后同样记录 `migrated_from` 以便日志区分。
3. `UpstreamModel` = `model_map`（传输层改名）应用于 `SourceModelID`。
4. `CapabilityModelID` = `SourceModelID`，若 `model_map_capability` 命中则覆盖。
5. 真名优先规则不变：若 `ClientAlias` 本身是本源真实模型名，不做别名转换。

### 5.3 HTTP 管理接口（沿用 `/api/admin?route=` 风格）

| 路由 | 方法 | 说明 |
|---|---|---|
| `providers_list` / `provider_save` / `provider_delete` | GET/POST | 供应商 CRUD；删除前校验其下无渠道（或级联改为停用，不物理删） |
| `sources_list`（既有）扩展返回 | GET | 返回新增列（provider_id、weight、超时、并发、模型绑定摘要） |
| `source_save`（既有）扩展 | POST | 接受新列 + `model_map_capability`；保存时同步 `model_alias_bindings` |
| `source_keys_list` / `source_key_save`（既有）扩展 | — | 接受 `weight/max_concurrency/rpm_limit/tpm_limit/expires_at`；`key_value` 写入时派生 `account_key` |
| `model_definitions_list/save` | GET/POST | 能力定义 CRUD |
| `model_versions_list/save` | GET/POST | 版本 CRUD |
| `model_bindings_list/save/delete` | GET/POST | 别名绑定 CRUD，保存时套 §4.2.5 约束 |
| `model_capability_snapshots_list` | GET | 快照只读查询（按渠道/上游模型） |
| `model_price_versions_list/save` | GET/POST | 价格版本关联（阶段 6 消费） |
| `accounts_bindings_list` | GET | 账号 → 模型授权视图（由绑定 + 渠道模型展开） |

用户端接口（`/api/user?route=`）本阶段只扩展展示字段（例如用户查看自己渠道的模型绑定），不放开供应商/全局模型写入。

### 5.4 数据访问层约定

- 新表查询统一走新增的 `internal/app/modelcenter_store.go`（SQL 集中，不在 httpsrv 里写 SQL），与 `modelmeta.go` 的既有查询并存；切换完成后 `modelmeta.go` 的能力读取改调 `EffectiveCapability`。
- 所有 SQL 参数化（现状已参数化，保持），动态表名/列名不得由请求参数拼入。
- 缓存：模型绑定/能力走现有 L1（5s）+ Redis 60s 的既有缓存模式，键名与旧键区分（`mc:bindings:<channel>`、`mc:cap:<channel>:<hash>`），避免与旧缓存串读。

---

## 6. 流程改造点与文件落点

### 6.1 选源 / 候选过滤

- `internal/app/selector.go:34-87` `SourceCandidates`：`SourceSupports(src, model)` 改为「查 `model_alias_bindings` 是否有该渠道下该公共模型的启用绑定」（保留 `*` 通配语义：`models` 含 `*` 的渠道仍接受任意公共模型，但此时上游模型按 `UpstreamModel = model` 处理）；未配置绑定的渠道**不再自动进入候选**（这是「不靠字符串碰巧命中」的关键）。兼容期用 `model_bindings_source` 控制。
- `internal/app/selector.go:64` `SourceRouteAllowedRelay` 等权限过滤不动。

### 6.2 建请求 / 发上游

- `internal/app/attempt_build.go:35` 已调用 `ResolveModelIdentity`；改为读新结构（`ProviderID`/`BindingID` 写入 `AttemptRequest`）。
- `prepareForAttempt`（`attempt_build.go:83`）中 `AdaptContext.Model` 继续用 `CapabilityModelID`，语义不变。
- 能力查询：`CtxApply`、`ClampMaxOutput` 使用 `EffectiveCapability` 结果（阶段 5 再扩展上下文计算逻辑）。
- 能力快照写入：`finishLog`（`logging.go` 路径）写 `request_logs.capability_snapshot_id`；快照 id 由 `AttemptRequest` 携带。

### 6.3 `/v1/models`

- `internal/app/models_list_refs.go` 的「跨源并集」改为：按公共模型分组，输出每条公共模型 + `upstreams: [{provider, channel, upstream_model, capabilities}]`。
- 兼容字段（`capabilities` 顶层并集）仅在所有 upstream 同值时输出；有分歧时顶层不带该字段（客户端按 upstream 明细判断）。这是对「同名模型不同能力保留」的直接落地。
- 排序规则不变（auto 第一、prefer、speed、id）；速度取 `model_meta` 不变。

### 6.4 `model_identity` 解析 14 处未收口清单（A8）

实施时以 `grep -rn "SourceMapModel(\|SourceRequestModelName(" --include=*.go internal/` 的实时结果为准；当前基线 13 处 `SourceMapModel(` / 11 处 `SourceRequestModelName(`（含定义与辅助函数）。逐处确认后：

| 文件 | 位置（基线） | 处理 |
|---|---|---|
| `internal/app/attempt_build.go:35` | 已是唯一入口 | 保留，扩字段 |
| `internal/app/modelcap_for.go:42` | 能力查询 | 改 `EffectiveCapability` |
| `internal/app/prepare_part3.go:17` | 曾用 `SourceMapModel` | 改读 `AttemptRequest.Identity` |
| `internal/app/model_identity.go:95` | `UpstreamModelName` 日志辅助 | 改签名接收 `ModelIdentity` |
| 其余 `SourceMapModel(` / `SourceRequestModelName(` 命中点 | 以实时 grep 为准 | 一律经 `ResolveModelIdentity` 或 `EffectiveCapability`，不允许直接调用；把 `SourceMapModel`/`SourceRequestModelName` 保留为包内未导出辅助（`mapModelFromSourceModel` 风格） |

验收：`grep -rn "SourceMapModel(" --include=*.go internal/ | grep -v "func SourceMapModel" | grep -v "_test.go"` 为空（或只剩新解析器内部）。

### 6.5 协议清单收口（A9）

| 文件 | 原实现 | 改为 |
|---|---|---|
| `internal/app/tiers.go:87-97` | `RelayProtocols()` 字面量 map | 读阶段 2 `proto.RelayProtocols()`（或注册表派生） |
| `internal/app/relaycron.go:63` | `relayAccountProtocols` 字面量 slice | 读注册表 `RelayAccountProtocols()` |
| `internal/app/credential_check.go:10-65` | 协议 switch | 改为查注册表后的分派表 |
| `internal/app/response_proto.go:14-25` | 私有流 switch | 已由 `ResponseSideUnsupported` 读注册表；私有流分派改为注册表回调 |

### 6.6 账号层

- `internal/app/relaycron.go:122` `RelayAccountKey`：结果在 `sourcemanage_write.go` 的密钥写入路径落 `source_keys.account_key`；`SourceKeysEnabled` 返回的行带出 `account_key`；`relay_account_state` 的读写继续用推导值（改成读列值，缺列回退推导）。
- `internal/app/sourcemanage.go` `SourceKeyInput`：增加 `Weight`、`MaxConcurrency`、`RPMLimit`、`TPMLimit`、`ExpiresAt` 字段与校验（§4.5）。

### 6.7 文件落点总表

**新增：**

- `internal/app/modelcenter.go`（façade 接口与类型）
- `internal/app/modelcenter_store.go`（新表 SQL 读写）
- `internal/app/modelcenter_cache.go`（新缓存键）
- `internal/app/migrate_p3_*.go`（建表/补列/回填清单，接现有 `schemaMigrationsCore` 机制）
- `internal/app/account_key.go`（`account_key` 持久化与回填）
- `internal/app/account_limits.go`（账号并发/RPM/TPM 字段读取与校验）
- `internal/app/model_alias_bindings.go`（绑定表 CRUD 与约束校验）
- `internal/app/abilities_rebuild_from_bindings.go`
- `internal/httpsrv/admin-modelcenter.go` / `admin-providers.go` / `admin-model-bindings.go`
- `internal/httpsrv/user-modelcenter.go`（用户端只读扩展）
- 测试文件见 §7
- 迁移回滚脚本：`scripts/rollback-p3.sql`（反向 DDL）+ `scripts/verify-p3.sh`

**修改：**

- `internal/app/selector.go`（候选过滤改读绑定）
- `internal/app/models.go` / `models_list_refs.go` / `models_list_row.go`（公共模型 + upstreams）
- `internal/app/model_identity.go` / `model_identity_resolve.go`（结构体扩字段，入口扩语义）
- `internal/app/modelcap_for.go`（改走能力快照）
- `internal/app/resolve.go`（别名读改走绑定表，去双轨）
- `internal/app/modelmeta.go`（保留标签职能，能力查询迁出）
- `internal/app/sourcemanage.go` / `sourcemanage_write.go` / `sourcemanage_normalize.go`（新列、绑定同步写）
- `internal/app/sources.go`（行带出新列）
- `internal/app/abilities.go` / `abilities_selfheal.go` / `abilities_weight_cleanup.go`（绑定来源重建、weight 清理收尾）
- `internal/app/tiers.go` / `relaycron.go` / `credential_check.go` / `response_proto.go`（协议清单收口）
- `internal/app/migrate_corecols.go`（追加本阶段迁移项；或拆 `migrate_p3` 由 init 注册，遵循文件 200 行上限）
- `internal/app/attempt_build.go` / `prepare_part3.go` / `logging.go`（新结构与日志字段）
- `internal/httpsrv/admin-models.go`、`admin-sources-list.go`、`admin-sources-save.go`、`admin-source-keys.go`、`sourceinput.go`（新字段与接口）
- `internal/install/schema_gen.go`（新增表/列，保持与生产 schema 生成一致）

**不改：** `internal/app/failover*.go`、`sessionroute*.go`、`cooldown*.go`、`billing*.go`（阶段 4/6 范围）；`internal/redisclient`；`internal/risk`。

---

## 7. 回归测试清单

### 7.1 现有 110 个测试不得破坏

- 跑法：`go test ./... -count=1`（全仓库）；`-race` 跑 `internal/app`、`internal/httpsrv`。
- 重点盯防（与模型/别名/能力/源直接相关，改了读取路径最容易翻车）：
  - `internal/app/sources_sort_test.go`
  - `internal/app/sessionroute_messages_test.go`、`sessionroute_watermark_test.go`
  - `internal/app/modelmeta_write_test.go`
  - `internal/app/workbuddy_effort_alias_test.go`
  - `internal/app/failover_policy_test.go`、`upstream_reject_test.go`、`upstream_queue_test.go`
  - `internal/app/thinking_cap_memory_test.go`、`prepare_thinking_test.go`
  - `internal/httpsrv/admincross_test.go`
- 规则：改造只增结构不改旧签名；需要改签名的函数，在同一提交里把调用点与测试一起改，并在提交说明列出「为什么必须改签名」。任何测试要「改期望值才能过」的，先停下来核对是不是行为回归（计划书 `:2233` 测试与质量保证体系）。
- 基线固化：开工前记录 `go test ./...` 的通过清单与耗时，作为阶段内回归对照。

### 7.2 本阶段新增测试（按任务）

| 测试文件 | 覆盖点 |
|---|---|
| `internal/app/model_alias_bindings_test.go` | 绑定约束（同渠道同上游模型只能绑一个公共模型；同公共模型多上游模型按 priority）；真名优先；大小写不敏感 |
| `internal/app/model_identity_resolve_test.go` | 新字段（ProviderID/BindingID/UpstreamVersion）；`model_map_capability` 命中/未命中/大小写；与旧 `SourceMapModel` 结果对账（同一输入逐条相等，差异记录） |
| `internal/app/modelcenter_capability_test.go` | 快照去重（同 hash 不重复写）；`EffectiveCapability` 优先级（快照 > 定义 > 探测）；`nil` 语义 |
| `internal/app/models_list_bindings_test.go` | 同名不同能力：两源同公共模型、能力不同 → `/v1/models` 返回两条 upstream 且顶层不输出歧义并集 |
| `internal/app/account_key_test.go` | 新建密钥落 `account_key`；存量回填幂等；与 `RelayAccountKey` 输出一致 |
| `internal/app/account_limits_test.go` | `max_concurrency` 0/NULL/正数语义；`rpm_limit`/`tpm_limit` 0 归一 NULL；`expires_at` |
| `internal/app/proto_lists_test.go` | `RelayProtocols()` 等 4 处派生值与注册表一致；无字面量漂移（可加静态检查） |
| `internal/app/migrate_p3_test.go` | 迁移幂等：库结构测试（复用 `migrate_valley_products_db_test.go` 的测试库做法） |
| `internal/httpsrv/admin-modelcenter_test.go` | 权限：用户端改不了全局模型/绑定；供应商删除校验；敏感字段脱敏 |
| `internal/app/selector_bindings_test.go` | 未配置绑定的渠道不进入候选；兼容开关 `legacy` 下行为与改造前一致 |

### 7.3 数据对账测试（上线前在测试库跑）

- 存量展开对账：`api_sources.models × model_map × model_aliases` 能一一还原为 `model_alias_bindings`，缺失为 0。
- `source_keys.account_key` 回填覆盖率 100%，空串为 0。
- `abilities` 由绑定重建后与旧索引逐行一致（`abilities_rebuild_from_bindings_test.go`）。

---

## 8. 验收标准、风险与回滚

### 8.1 验收标准

1. 计划书阶段 3 的 16 个任务条目全部有可查询实体与读写路径（§3 任务表逐项勾选）。
2. **不同上游使用相同公共模型名时，各自真实能力被保留**：以测试数据（两渠道同公共模型、`context_window` 不同）验证 `/v1/models` 与建请求时使用的窗口不同，且互不覆盖。
3. `go test ./...` 全绿（含新增测试与 -race）；现有 110 个测试无回归。
4. 迁移幂等：在测试库连续执行两次，表结构/数据一致；回滚脚本执行后回到基线结构（新表可留空表）。
5. 从 `api_sources`/`source_keys` 旧列读取的路径全部迁入新表读取，`model_alias_bindings` 与旧列差异为 0。
6. `grep` 验收：协议清单无 4 份字面量；`SourceMapModel(` 只剩解析器内部；`model_map_capability` 有真实列。
7. 后台敏感字段（密钥）展示脱敏，接口不返回明文；越权测试通过。

### 8.2 风险与缓解

| 风险 | 影响 | 缓解 | 回滚 |
|---|---|---|---|
| 绑定展开遗漏（某渠道模型没生成绑定） | 请求 503/候选变少 | 展开口径与 `SourceSupports` 逐条对账；上线前先 shadow 比对（`model_bindings_source=both` 记录差异） | 切 `legacy` 读旧列 |
| `/v1/models` 响应结构变化破坏客户端 | 用户端模型列表异常 | 顶层字段保持兼容（`capabilities` 仅在无分歧时输出）；前端同步改；灰度先只对非 404 客户端 | 切回旧装配函数（保留开关） |
| 能力快照写放大 | 请求记录写入变慢 | hash 去重；只写 id；异步/同事务评估（阶段 6 统一） | 关闭快照写入开关 |
| 别名双轨迁移不彻底 | 两套数据分叉 | 设 `model_bindings_source` 三态与差异计数，差异归零才切 `new` | 切 `legacy` |
| 新增列影响旧构建 | 启动/写库报错 | 全部有默认值/NULL；旧代码 SELECT * 不感知新列；发布顺序：先迁移再换二进制（与现有 `-install` 流程一致） | 新列可留（无害），回退二进制 |
| `provider_id=0` 语义混乱 | 供应商统计缺失 | 明确 0=未归属，回填后应为 0 行；校验保存时必须选供应商（或显式 default） | 重新回填 |
| 改 `SourceSupports` 语义导致用户自有源/贡献源不候选 | 用户侧投诉 | 自有源与贡献源走同一绑定展开；`models` 含 `*` 的通配渠道保持原语义 | `legacy` 开关 |

### 8.3 回滚步骤（从这次变更整体回退）

1. 把 `model_bindings_source` 切回 `legacy`（读回旧列）；`model_center_snapshot_write` 关闭。
2. 回退二进制到上一版本（新列/新表对旧二进制无害）。
3. 如需结构回退：执行 `scripts/rollback-p3.sql`（DROP 新表、DROP 新增列/索引）。**先备份**。
4. 数据层不删除已回填的绑定行（重跑迁移会幂等复用）。

---

## 9. 预计改动文件清单

**新增（约 25 个）**

- `internal/app/modelcenter.go`、`modelcenter_store.go`、`modelcenter_cache.go`
- `internal/app/model_alias_bindings.go`、`model_alias_bindings_test.go`
- `internal/app/account_key.go`、`account_limits.go`、`account_key_test.go`、`account_limits_test.go`
- `internal/app/migrate_p3_tables.go`、`migrate_p3_cols.go`、`migrate_p3_backfill.go`、`migrate_p3_test.go`
- `internal/app/abilities_rebuild_from_bindings.go`
- `internal/app/model_identity_resolve_test.go`、`modelcenter_capability_test.go`、`models_list_bindings_test.go`、`selector_bindings_test.go`、`proto_lists_test.go`
- `internal/httpsrv/admin-modelcenter.go`、`admin-providers.go`、`admin-model-bindings.go`、`user-modelcenter.go`、`admin-modelcenter_test.go`
- `scripts/rollback-p3.sql`、`scripts/verify-p3.sh`

**修改（约 25 个）**

- `internal/app/selector.go`、`models.go`、`models_list_refs.go`、`models_list_row.go`
- `internal/app/model_identity.go`、`model_identity_resolve.go`、`modelcap_for.go`、`model_alias.go`、`model_alias_config.go`
- `internal/app/resolve.go`、`modelmeta.go`、`sources.go`、`abilities.go`、`abilities_selfheal.go`、`abilities_weight_cleanup.go`
- `internal/app/sourcemanage.go`、`sourcemanage_write.go`、`sourcemanage_normalize.go`
- `internal/app/tiers.go`、`relaycron.go`、`credential_check.go`、`response_proto.go`
- `internal/app/attempt_build.go`、`prepare_part3.go`、`logging.go`、`migrate_corecols.go`
- `internal/httpsrv/admin-models.go`、`admin-sources-list.go`、`admin-sources-save.go`、`admin-source-keys.go`、`sourceinput.go`
- `internal/install/schema_gen.go`

---

## 10. 完成定义（DoD）

1. 四层对象（供应商/渠道/账号/模型）各有独立实体、表与接口；`api_sources` 不再承担「供应商」语义；`relay_account_state` 只保留反代协议专属态。
2. 模型注册中心七件套（公共模型/上游真实模型/别名绑定/版本/能力定义/能力快照/价格版本关联）全部落表并可查询；`/v1/models` 与建请求按「公共模型 → 上游模型」解析，同名不同能力各自保留。
3. `ResolveModelIdentity` 为唯一模型身份解析入口，14 处直调点清零；`model_map_capability` 有持久化列并生效。
4. 账号并发/RPM/TPM/有效期/权重字段落库、有校验、NULL 语义明确；`account_key` 持久化且回填 100%。
5. 协议清单 4 份漂移收口到阶段 2 注册表。
6. 迁移可重复执行、可回滚；测试库演练通过。
7. §7 全部新增测试通过、`go test ./...` 与 `-race` 通过、现有 110 个测试无回归。
8. 构建产物：`go build` 通过，源码与 `bin/` 二进制一致提交（按项目规则，不自动重启进程）。
9. 文档与知识库同步：模块说明、表关系图、迁移与回滚步骤、`docs/plan/phases/p3` 变更记录；回答计划书「换一个未参与 AI 能否读懂」的问题。
