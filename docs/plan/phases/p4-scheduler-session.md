# 阶段 4：智能调度与会话管理 — 详细实施文档

> 依据：《aiapigo 企业级 AI API 网关平台 总体建设与分阶段重构总计划书》
> 第九章「阶段 4」（`docs/plan/aiapigo-implementation-plan.md:1822-1849`）、
> 第三章 3.4 智能调度（`:510-587`）、3.5 会话粘性与会话管理（`:588-633`）、
> 第六章可靠性（`:1371-1440`）、第四章数据架构（`:1237-1296`）；
> 阶段 0 审计报告（`docs/plan/phases/p0-audit-report.md`）；
> 阶段 3 文档 `docs/plan/phases/p3-model-provider.md`（前置：模型中心、渠道/账号字段）。
> 前置：阶段 3 完成（`model_alias_bindings`、能力快照、渠道/账号新列、`account_key` 持久化）。
> 性质：**实际改代码**阶段，须在用户确认本文档后开工。
> 项目根：`/www/wwwroot/api.yiqion.cn`（Go 1.27，零外部依赖，module `aiapigo`）。

---

## 1. 目标与范围

### 1.1 目标

建立**一个**可解释、可扩展、多实例一致的上游调度与会话系统，替换当前散落在选源、账号轮询、冷却、failover、会话绑定之间的隐式规则：

1. **调度链路单一**：识别公共模型 → 解析别名绑定 → 筛供应商 → 筛渠道 → 筛账号 → 查能力 → 查账号状态与并发 → 执行策略 → 确定实际模型 → 发送。每一层产出结构化的候选/排除原因。
2. **策略注册与显式优先级**：策略可注册、可排序、可配置；不存在「主题策略散落十几个 if」；手动指定与健康策略的覆盖规则写死并有测试。
3. **真实负载均衡**：权重（渠道级 + 账号级）、轮询、最少并发、最低延迟、健康度、成本、成功率、固定会话、用户等级路由、能力匹配全部有实现，权重不再是死字段。
4. **熔断与恢复**：标准熔断器（失败阈值/失败率/连续失败/熔断时长/半开探测/自动恢复/手动恢复/恢复观察）；主动健康检查（探测），不再只有被动聚合。
5. **会话粘性**：会话 ID 归一化、绑定记录完整字段、有效期与过期、账号不可用后的迁移规则明确；**不为了粘性无限期向已不可用账号发送请求**。
6. **多实例一致**：密钥租约带 owner 与 token 校验、释放前校验归属；定时任务有分布式互斥；冷却/熔断状态跨实例可见。
7. **可追溯**：每次请求的调度决策（候选列表、排除原因、最终选择、策略、依据、实际模型、能力快照）可查；有调度审计记录。

### 1.2 计划书任务映射

| 计划书任务（`:1828-1844`） | 本文任务 |
|---|---|
| 1. 调度候选筛选 | T4.2 |
| 2. 调度策略注册 / 3. 策略优先级 | T4.3 |
| 4. 权重调度 / 5. 轮询调度 / 6. 延迟调度 / 7. 健康度调度 / 8. 并发调度 / 9. 成本调度 | T4.4 |
| 10. 会话粘性 | T4.6、T4.7 |
| 11. 账号冷却 / 12. 熔断 / 13. 自动恢复 / 14. 重试 / 15. 故障转移 | T4.5、T4.8 |
| 16. 调度审计 | T4.9 |
| 17. 多实例一致性 | T4.1、T4.10 |

### 1.3 范围（做）

| 编号 | 事项 | 说明 |
|---|---|---|
| S1 | 调度决策引擎 | 新增 `internal/app/scheduler/`（或 `internal/app/dispatch.go` 模块组，落地以阶段 1 模块边界文档为准）：统一候选构建 → 过滤 → 排序 → 决策输出结构体 |
| S2 | 策略注册表与优先级 | 策略接口 `Strategy` + 注册表；优先级固定顺序可测；配置项（`settings`、渠道级、账号级）控制启用与参数 |
| S3 | 权重/轮询/最少并发/延迟/健康/成本/成功率/固定会话/等级路由/能力匹配策略 | 见 §5.2 各策略定义与数据来源 |
| S4 | 熔断器 | 新表 `circuit_breaker_state` + Redis 计数器；三态（closed/open/half-open）；按供应商/渠道/账号分别管理（计划书 `:1439`） |
| S5 | 主动健康检查 | 定时探测任务（进入阶段 9 Worker 的任务清单）：渠道级 HTTP/协议探测、账号级凭据有效性探测；结果入健康表，不覆盖被动统计 |
| S6 | 冷却统一口径 | 源级/账号级冷却收敛到「调度状态读取函数」单一入口；保留现有 Redis 键与语义，补统一读取与到期恢复 |
| S7 | 会话 ID 归一化 | 多协议会话 ID 提取与归一化（`session_id`/`conversation_id`/`previous_response_id`/消息指纹降级）；绑定记录字段扩展；**禁止**仅凭首条消息或 system prompt 文本哈希做长期会话身份 |
| S8 | 会话迁移与冲突处理 | 迁移原因枚举扩充（阶段 3 绑定 + 熔断/额度/过期）；冲突（同会话多实例同时迁移）走 CAS 保留先到；过期/失效原因可查 |
| S9 | 多实例一致性 | 租约 owner+token 校验（Lua 释放/续期）；定时任务分布式锁；会话与调度状态共享（Redis 既有 + 新增字段） |
| S10 | 重试与故障转移边界 | 复用现有失败分类，但把「是否换账号/换渠道/换供应商/熔断/冷却/计费/告警」写成显式策略表（计划书 §6.1），不再散落判断 |
| S11 | 调度审计 | 新表 `dispatch_decisions`（采样落库）或写 `request_logs` 扩展列；管理端可查某请求的候选与排除原因 |

### 1.4 不在本阶段（后续阶段）

- 模型中心、渠道/账号新列（阶段 3，已前置）。
- 上下文/Token 估算/思考参数（阶段 5）。
- 计费金额、成本调度所需的真实价格计算（阶段 6；阶段 4 的「成本调度」先用阶段 3 建的价格版本关联/现有倍率字段做代理指标，接口留好）。
- 告警体系与监控指标分位（阶段 8）。
- Worker 独立进程化（阶段 9；本阶段先由进程内定时任务 + 分布式锁实现互斥，任务实现留在当前进程，阶段 9 再迁移）。
- 多实例完整高可用（阶段 10；本阶段先保证状态共享与互斥正确）。

### 1.5 依赖

| 前置 | 依赖内容 |
|---|---|
| 阶段 3 | `model_alias_bindings`（公共模型 → 上游模型）、`model_capability_snapshots`、`api_sources.provider_id/weight/max_conns/connect_timeout_ms`、`source_keys.account_key/weight/max_concurrency/rpm_limit/tpm_limit/expires_at`、`ResolveModelIdentity` 收口 |
| 阶段 2 | 协议注册表（`ResponseSideUnsupported` 等）、统一请求流水线（调度点挂在流水线内） |
| 阶段 1 | 模块边界与配置读取、Request ID、迁移版本机制、测试基线（110 个测试） |

---

## 2. 现状审计结论（本阶段必须解决的问题）

| 编号 | 问题 | 证据 | 本阶段处理 |
|---|---|---|---|
| B1 | **选源 = priority + 随机 shuffle，无权重**：`SourceCandidatesSort` 按「免费优先 → 速度快 → priority → id」排序；账号层 `prepareKeyCandidates` 只是 `shuffleMaps` + 共享号优先 + 自有号优先 + 会话锁定 | `internal/app/selector.go:1-6,86`、`internal/app/failover_keys.go:31-48` | T4.2/T4.4：实打实的权重/轮询/最少并发/延迟策略，排序不再只有「priority + 随机」 |
| B2 | **`abilities.weight` 是死字段**：写入侧恒写 0，读取侧已删，但表里仍有列，运营误以为能调权重 | `internal/app/abilities.go:38,136`、`abilities_weight_cleanup.go:1-28` | 阶段 3 清理死列；本阶段权重改从 `api_sources.weight` / `source_keys.weight` 读取，并在策略里真正消费 |
| B3 | **无标准熔断器**：只有源级冷却（60/300/900 退避阶梯）+ `sourceCooldownAuthSeconds=1800`，无三态、无半开探测、无失败率阈值、无手动恢复 | `internal/app/cooldown.go:1-60,89`；`source_health.go:1-15` | T4.5：`circuit_breaker_state` + 状态机 + 半开探测 + 手动恢复接口 |
| B4 | **健康检查仅被动聚合，无主动探测**：`SourceHealth` 只读聚合现有冷却/账号状态，不探测上游 | `internal/app/source_health.go:1-110`；`source_health_keys.go` | T4.5：主动探测任务（渠道/账号两层）+ 结果表；被动流量统计保留为熔断输入 |
| B5 | **会话绑定 Redis+Lua CAS 已有，但粘性策略层缺失**：`ResolveBoundSource` 只处理「绑定是否可用」；没有会话 ID 归一化（客户端会话标识优先）、没有绑定过期（TTL 由 `sessionroute` 管理）、迁移规则散在 `failover_bindctx.go` / `sessionroute_commit.go` | `internal/app/sessionroute.go:1-60`、`sessionroute_cas.go:1-60`、`sessionroute_resolve.go:1-120` | T4.6/T4.7：会话 ID 归一化与绑定字段扩展；迁移规则集中到调度器 |
| B6 | **密钥独占租约无 token 校验、释放盲删**：`KeyLeaseAcquire` 用 `SetNXEx(key,"1",ttl)`；`KeyLeaseRelease` 直接 `Del(key)`；续期用 `SetEX` 覆盖 TTL。多实例/并发下可能删掉别的请求的租约 | `internal/app/sessionbind.go:165-225`、`failover_keyskip.go:122-143` | T4.10：租约带 owner token，释放/续期用 Lua 校验归属；`KeyLeaseActive` 语义不变 |
| B7 | **多实例定时任务无分布式互斥**：除 `relay_cron`/`coding_ref` 用本地文件锁（`scheduler_relay.go:27-60`）外，其余维护任务（探测、日志清理、积分等）靠进程内 `atomic.Bool` 防重入 | `internal/app/scheduler.go:19-30`、`scheduler_relay.go:27-60` | T4.10：统一分布式锁封装（Redis `SET NX EX` + token 释放），替换文件锁与进程内互斥 |
| B8 | **账号层/选源层复查口径可能分叉**：`account_session_guard` 默认关（`sessionroute_messages.go:24,36-38`），关闭时账号层直接锁 `route.KeyID` 不复查「新会话」，而选源层复查 `ShouldTreatAsNewSession` | `internal/app/sessionroute_messages.go:1-60`、`failover_keys.go:53-56`、`sessionroute_resolve.go:62-67` | T4.7：两处共用同一判定函数；开关保留但默认值纳入决策（见 §6.4） |
| B9 | **重试/换源/换账号的「什么错误走什么动作」无策略表**：失败分类散在 `failover_*.go` 多个文件，计划书 §6.1 要求「每种错误定义：是否重试/换账号/换渠道/换供应商/熔断/冷却/计费/告警」 | `internal/app/failover.go`、`failover_attempt.go`、`failover_policy_test.go` | T4.8：显式 `FailurePolicy` 表（代码内数据表 + 测试），failover 按表执行 |
| B10 | **无调度决策记录**：出现「为什么选到/没选到某渠道账号」只能翻日志 | `request_logs` 无调度决策列；`logging.go` | T4.9：`dispatch_decisions` 表（采样或全量可配）+ 与 `request_logs` 关联 |
| B11 | **并发/RPM/TPM 无字段**（阶段 3 补列）但无计数器与限流判定 | 阶段 3 §4.4；现状无计数器 | T4.4/T4.10：Redis 计数器（`rpm:<key>`、`tpm:<key>`、`conc:<key>`），多实例共享；超限的排除原因进入候选输出 |

---

## 3. 任务清单（可交付 / 可验收）

| 任务 | 交付物 | 验收 | 依赖 |
|---|---|---|---|
| T4.1 | 调度域包结构与接口边界：候选结构、决策输出结构、策略接口、配置读取 | 新增包/文件通过阶段 1 依赖检查；接口有单测 | 阶段 1/3 |
| T4.2 | 统一候选构建与过滤：公共模型 → 绑定 → 供应商 → 渠道 → 账号 → 能力 → 状态/并发；每步产出排除原因 | 候选结构单测；每条排除原因有对应场景测试；与现有「候选为空 → 503」语义一致 | T4.1 |
| T4.3 | 策略注册表 + 优先级表：注册顺序、优先级数值、可配置开关；手动指定与健康策略的覆盖规则写死并测试 | 策略列表可查询（管理端/调试接口）；优先级单测 | T4.1 |
| T4.4 | 策略实现：权重、轮询、最少并发、最低延迟、健康度、成本、成功率、固定会话、用户等级路由、能力匹配、手动指定 | 每个策略有单测（含边界：全 0 权重、无历史数据、单候选）；权重分布统计测试 | T4.3 |
| T4.5 | 熔断器：`circuit_breaker_state` 表 + Redis 计数 + 状态机（closed/open/half-open）+ 半开探测 + 自动恢复 + 手动恢复 + 恢复观察；主动健康检查任务 | 状态机单测；半开探测单测；崩溃恢复测试；管理端手动恢复接口；探测任务分布式锁 | T4.1 |
| T4.6 | 会话 ID 归一化：多协议会话标识提取、优先级、降级策略；绑定记录字段扩展（用户/密钥/渠道/账号/账号键/模型/版本/能力快照/时间/原因） | 归一化单测（各协议头/字段）；绑定记录字段齐全；「禁止首条消息哈希做长期身份」有测试 | T4.1 |
| T4.7 | 会话迁移与冲突处理：迁移原因枚举、迁移策略、CAS 冲突保留先到、过期与失效原因可查；账号层/选源层同一判定 | 迁移场景测试（账号禁用/额度耗尽/渠道下架/熔断/过期）；两处判定函数同一（测试断言） | T4.6 |
| T4.8 | 失败策略表：错误类别 × 动作（重试/换账号/换渠道/换供应商/熔断/冷却/计费/告警）；failover 按表执行 | 策略表单测逐项覆盖；现有 `failover_policy_test.go` 语义不回归 | T4.1 |
| T4.9 | 调度审计：`dispatch_decisions` 表（或 request_logs 扩展列）+ 采样开关 + 管理端查询 | 每条请求可查候选/排除原因/策略/依据/实际模型/能力快照 id | T4.2 |
| T4.10 | 多实例一致性：租约 owner+token（Lua 释放/续期）；定时任务分布式锁；并发/RPM/TPM 计数器；冷却/熔断跨实例状态 | 租约归属测试（并发抢/释放不串）；锁互斥测试；计数器原子性测试 | T4.4,T4.5 |
| T4.11 | 管理端：策略配置、健康状态、熔断状态、手动恢复、调度审计查询、会话查询/清理 | 页面可用；越权测试；敏感字段脱敏 | T4.2-T4.10 |
| T4.12 | 回归基线与开关 | 110 个旧测试全绿；新旧调度路径开关（`dispatch_engine=enabled|legacy`）可切换 | T4.2-T4.10 |

---

## 4. 关键数据结构与表变更

### 4.1 迁移顺序（只增不删）

```
第 0 步  备份：api_sources / source_keys / relay_account_state / request_logs / settings
第 1 步  建表：circuit_breaker_state、dispatch_decisions、session_bindings、
              health_checks、dispatch_strategy_config（或复用 settings 键）
第 2 步  补列：request_logs（dispatch_decision_id、session_id、strategy）
第 3 步  补列：source_keys（cooldown_until、cooldown_reason、cooldown_hits）
第 4 步  补列：api_sources（consecutive_fail、cooldown_hits、circuit_state 快照列，可选）
第 5 步  回填：由现有 Redis 冷却键/会话绑定键回填到表（可选，只做展示用）
第 6 步  切读/切写：调度引擎开关打开后走新路径
第 7 步  清理：旧的本地文件锁（relay-cron.lock / coding-ref.last）保留到阶段 9 迁移完成
```

> 说明：冷却状态以 Redis 为主、表留痕用于展示与审计（与现有 `quota_exhausted_until` 的既有做法一致，见 `migrate_corecols.go:22-30`）；不可把表当热路径数据源。

### 4.2 新表 DDL

#### 4.2.1 `circuit_breaker_state`（熔断器状态快照）

```sql
CREATE TABLE IF NOT EXISTS `circuit_breaker_state` (
  `id` int(10) unsigned NOT NULL AUTO_INCREMENT,
  `scope` varchar(16) NOT NULL COMMENT 'provider|channel|account',
  `target_id` bigint(20) unsigned NOT NULL COMMENT '供应商/渠道/账号 id（scope 决定）',
  `state` varchar(16) NOT NULL DEFAULT 'closed' COMMENT 'closed|open|half_open',
  `fail_count` int(11) NOT NULL DEFAULT '0' COMMENT '窗口内失败数',
  `success_count` int(11) NOT NULL DEFAULT '0' COMMENT '窗口内成功数',
  `consecutive_fail` int(11) NOT NULL DEFAULT '0',
  `last_error_code` varchar(32) NOT NULL DEFAULT '',
  `opened_at` datetime DEFAULT NULL COMMENT '进入 open 的时间',
  `open_until` datetime DEFAULT NULL COMMENT '自动恢复时间（到点转 half_open）',
  `half_open_probes` int(11) NOT NULL DEFAULT '0' COMMENT '半开期已探测次数',
  `manual_override` tinyint(4) NOT NULL DEFAULT '0' COMMENT '0=无 1=管理员强制关闭熔断',
  `updated_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_scope_target` (`scope`,`target_id`),
  KEY `idx_state` (`state`,`open_until`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='熔断器状态（Redis 为主，本表为可查询快照）';
```

状态机（阈值可配，默认值给在代码里并写入默认配置文档）：

- `closed`：统计 `fail_count/success_count`；窗口（滑动或固定 60s，Redis 计数）内失败率 ≥ 阈值 或 `consecutive_fail` ≥ 阈值 → `open`，`open_until = now + open_duration`（默认 30s，指数退避可配）。
- `open`：候选阶段直接排除；`now >= open_until` → `half_open`。
- `half_open`：只放行 `half_open_probes`（默认 1）个探测请求；成功 → `closed`（清计数，恢复观察期可配）；失败 → `open` 且退避加倍。
- `manual_override=1`：管理员手动恢复 → 强制 `closed`；`manual_override` 在下一次自动转态时清除。
- 按计划书 `:1439`「阈值必须按供应商、渠道和账号分别管理」：`scope` 三档独立配置（优先级：账号级 > 渠道级 > 供应商级 > 全局默认）。
- 跨实例：状态写 Redis（`cb:<scope>:<id>` 的完整状态 JSON 或分字段），表只做异步落痕（低频率），读热路径以 Redis 为准；Redis 不可用时按 `closed` 处理并记指标（不因熔断数据缺失堵死全站）。

#### 4.2.2 `dispatch_decisions`（调度决策记录）

```sql
CREATE TABLE IF NOT EXISTS `dispatch_decisions` (
  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  `request_id` varchar(64) NOT NULL DEFAULT '' COMMENT '阶段 1 统一 Request ID',
  `client_key_id` int(10) unsigned DEFAULT NULL,
  `public_model` varchar(191) NOT NULL DEFAULT '',
  `strategy` varchar(64) NOT NULL DEFAULT '' COMMENT '最终生效策略链（逗号分隔）',
  `candidates_json` mediumtext COMMENT '候选快照：每个候选的渠道/账号/权重/评分',
  `excluded_json` mediumtext COMMENT '排除原因列表',
  `chosen_channel_id` int(10) unsigned DEFAULT NULL,
  `chosen_account_id` int(10) unsigned DEFAULT NULL,
  `chosen_upstream_model` varchar(191) NOT NULL DEFAULT '',
  `capability_snapshot_id` int(10) unsigned DEFAULT NULL,
  `reason` varchar(255) NOT NULL DEFAULT '' COMMENT '选择依据摘要',
  `session_id` varchar(191) NOT NULL DEFAULT '',
  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  KEY `idx_request` (`request_id`),
  KEY `idx_created` (`created_at`),
  KEY `idx_channel` (`chosen_channel_id`,`created_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='调度决策审计（按采样率写入，便于排查）';
```

写入策略：默认采样率 `dispatch_audit_sample`（如 1%，或失败/迁移请求 100%）；`candidates_json` 超长截断并标记；按保留期清理（阶段 8 统一保留策略）。

#### 4.2.3 `session_bindings`（会话绑定元数据/审计）

Redis 仍是会话绑定的**权威存储**（现有 `session_route:{clientKeyID}:{fingerprint}` + Lua CAS，不推翻）；本表用于：审计、过期/失效原因查询、管理端列表、迁移历史。

```sql
CREATE TABLE IF NOT EXISTS `session_bindings` (
  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  `session_id` varchar(191) NOT NULL COMMENT '归一化会话 ID',
  `client_key_id` int(10) unsigned DEFAULT NULL,
  `user_id` int(10) unsigned DEFAULT NULL,
  `channel_id` int(10) unsigned DEFAULT NULL,
  `provider_id` int(10) unsigned DEFAULT NULL,
  `account_id` int(10) unsigned DEFAULT NULL COMMENT 'source_keys.id',
  `account_key` varchar(64) NOT NULL DEFAULT '' COMMENT '阶段 3 account_key',
  `upstream_model` varchar(191) NOT NULL DEFAULT '',
  `public_model` varchar(191) NOT NULL DEFAULT '',
  `capability_snapshot_id` int(10) unsigned DEFAULT NULL,
  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `last_used_at` timestamp NULL DEFAULT NULL,
  `expires_at` timestamp NULL DEFAULT NULL COMMENT '绑定过期时间',
  `bind_generation` int(11) NOT NULL DEFAULT '1',
  `invalidated_reason` varchar(64) NOT NULL DEFAULT '' COMMENT '失效/迁移原因：key_gone/source_gone/circuit_open/expired/...',
  `is_active` tinyint(4) NOT NULL DEFAULT '1',
  PRIMARY KEY (`id`),
  KEY `idx_session` (`session_id`,`is_active`),
  KEY `idx_key` (`client_key_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='会话绑定审计（权威状态在 Redis）';
```

#### 4.2.4 `health_checks`（主动健康检查结果）

```sql
CREATE TABLE IF NOT EXISTS `health_checks` (
  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  `scope` varchar(16) NOT NULL COMMENT 'channel|account',
  `target_id` int(10) unsigned NOT NULL,
  `check_type` varchar(32) NOT NULL DEFAULT 'http' COMMENT 'http|credential|protocol',
  `ok` tinyint(4) NOT NULL DEFAULT '0',
  `latency_ms` int(11) NOT NULL DEFAULT '0',
  `status_code` int(11) NOT NULL DEFAULT '0',
  `error_message` varchar(255) NOT NULL DEFAULT '',
  `checked_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  KEY `idx_target` (`scope`,`target_id`,`checked_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='主动健康检查结果（被动统计仍以 request_logs 为准）';
```

### 4.3 既有表补列

```sql
ALTER TABLE `request_logs`
  ADD COLUMN `dispatch_decision_id` bigint(20) unsigned DEFAULT NULL,
  ADD COLUMN `session_id` varchar(191) NOT NULL DEFAULT '' COMMENT '归一化会话 ID',
  ADD COLUMN `dispatch_strategy` varchar(64) NOT NULL DEFAULT '';

ALTER TABLE `source_keys`
  ADD COLUMN `cooldown_until` datetime DEFAULT NULL COMMENT '账号冷却到期（Redis 为主，此列留痕/展示）',
  ADD COLUMN `cooldown_reason` varchar(120) NOT NULL DEFAULT '',
  ADD COLUMN `cooldown_hits` int(11) NOT NULL DEFAULT '0';

ALTER TABLE `api_sources`
  ADD COLUMN `consecutive_fail` int(11) NOT NULL DEFAULT '0',
  ADD COLUMN `cooldown_hits` int(11) NOT NULL DEFAULT '0';
```

> 既有窗口/阈值配置走 `settings` 键（`cb_fail_rate`、`cb_min_requests`、`cb_open_seconds`、`cb_half_open_probes`、`dispatch_strategy_*`、`dispatch_audit_sample`），不新建配置表；阶段 1 的统一配置读取负责默认值与合法范围。

### 4.4 冷却与熔断的关系（语义必须写清）

| 层 | 触发 | 作用范围 | 存储 | 恢复 |
|---|---|---|---|---|
| 账号冷却（`kcd:`/`qcd:`/credit） | 429/额度/积分 | 单账号 | Redis 现有键（TTL） | TTL 到期 / 积分恢复 / 手动清除（现有） |
| 源冷却（`source_cd_hits` + `cooldown_until` 列） | 5xx 连续 / 401/403 凭据失效 / 限流 | 整渠道 | Redis + `api_sources` 列（现有） | 退避阶梯到期 |
| 熔断器 | 失败率/连续失败（被动流量） | 供应商/渠道/账号（三档） | `cb:*` Redis + `circuit_breaker_state` 表 | open 到期 → half-open → 成功恢复；手动恢复 |
| 主动健康检查 | 定时探测失败 | 渠道/账号 | `health_checks` 表 | 下次探测成功 |

规则：熔断器与冷却**并存但职责不同**——冷却是「短期避开」的轻量机制，熔断是「系统性故障」的三态断路器；候选过滤顺序为：账号冷却 → 源冷却 → 熔断 → 健康检查结果 → 权重/并发。同一账号同时命中冷却与熔断时，排除原因记录两者（审计可查）。

---

## 5. 调度引擎设计

### 5.1 调度上下文与决策输出（强类型）

```go
// DispatchRequest 调度请求（来自流水线）
type DispatchRequest struct {
    RequestID   string
    ClientKeyID int
    UserID      int
    PublicModel string          // 客户端请求的公共模型名
    TierMask    *int
    HasVision   bool
    SessionID   string          // 归一化后的会话 ID（可空）
    ExcludeIDs  []int           // 已失败渠道，不再重选
    Manual      *ManualTarget   // 手动指定（渠道/账号/供应商），可空
    IsRetry     bool
}

// DispatchDecision 调度决策（可解释、可审计）
type DispatchDecision struct {
    Candidates []DispatchCandidate // 通过过滤的候选（含评分）
    Excluded   []DispatchExcluded  // 被排除的（含原因）
    Chosen     *DispatchChoice     // 最终选择
    Strategy   string              // 最终生效策略链
    Reason     string              // 选择依据摘要
    UpstreamModel string           // 实际发送模型（由阶段 3 绑定解析）
    CapabilitySnapshotID int64     // 能力快照 id（可空）
}

type DispatchCandidate struct {
    ProviderID  int
    ChannelID   int
    AccountID   int
    AccountKey  string
    Score       float64
    StrategyRank int    // 命中的主策略
}

type DispatchExcluded struct {
    Scope     string // provider|channel|account
    ID        int
    Reason    string // 机器可读：cooldown|circuit_open|rate_limited|no_capacity|expired|unsupported_model|...
    Detail    string // 可读详情（脱敏）
}
```

### 5.2 策略注册表与优先级

策略接口：

```go
type Strategy interface {
    Name() string
    // Order 数值越小越先执行（越强的约束越靠前）
    Order() int
    // Apply 返回对候选的变换：过滤（不能选）、排序（顺序）、打分（权重）
    Apply(ctx *DispatchContext, cands []DispatchCandidate) []DispatchCandidate
    // 是否启用（读配置）
    Enabled(cfg StrategyConfig) bool
}
```

注册顺序与优先级（固定，测试断言）：

| Order | 策略 | 作用 | 说明 |
|---|---|---|---|
| 10 | 能力匹配 | 过滤：不满足本次请求能力/上下文条件的候选（如 `HasVision` 需 vision） | 硬约束；能力未知按「不做判定」处理（阶段 3 语义） |
| 20 | 手动指定 | 过滤：只保留手动指定目标；**可覆盖健康策略**（规则写死：手动指定时熔断/冷却仍生效，但权重/轮询不生效） | 计划书 `:572` 的明确规则 |
| 30 | 会话固定 | 过滤/排序：有有效会话绑定时只保留绑定账号（迁移规则见 §6.3） | 计划书 `:562` |
| 40 | 用户等级路由 | 过滤：按 `TierMask`/等级限制可用渠道 | 现有权限逻辑迁移进来 |
| 50 | 健康度 | 过滤：熔断 open / 冷却中 / 主动检查失败超阈值的排除 | 被动+主动 |
| 60 | 并发上限 | 过滤：并发计数达 `max_concurrency` 的账号排除；渠道 `max_conns` 达限 | 计数来自 Redis |
| 70 | RPM/TPM | 过滤：超 `rpm_limit`/`tpm_limit` 的账号排除 | 计数来自 Redis，窗口 1 分钟 |
| 80 | 成本优先 | 排序：按阶段 3 价格版本/倍率（代理指标）升序 | 阶段 6 接真实价格 |
| 90 | 权重调度 | 加权随机（或加权排序，按策略配置）：`api_sources.weight` × `source_keys.weight` | 权重为 0 的候选仅作保底 |
| 100 | 轮询 | 未命中权重/无权重配置时的确定性轮询：按 `channel_id`/`account_id` 递增游标 | 多实例用 Redis 原子自增 |
| 110 | 最少并发 | 排序：当前并发数升序 | 并发来自 Redis 计数 |
| 120 | 最低延迟 | 排序：历史延迟（`model_meta.speed_ms` / 近窗口 `request_logs`）升序 | 无数据排后 |
| 130 | 成功率优先 | 排序：近窗口成功率降序 | 数据不足按中性值 |
| — | 故障转移 | 不在候选生成内：单次尝试失败后由 failover 用 `ExcludeIDs` 重新调度 | 计划书 §6.2 边界 |

规则：

- 策略之间**不互相调用**，只通过候选列表变换衔接；`Order` 固定，配置只能启用/禁用与调参数，不能改顺序。
- 「候选为空」时按排除原因聚合返回（全冷却/全熔断/全并发/无支持模型），由 httpsrv 映射为稳定的 503/429 语义（保持现有对外错误行为，不新增泄露内部细节的文案）。
- 策略结果确定可复现：给定相同输入与相同随机种子，决策一致（测试可注入种子）。

### 5.3 配置项（`settings` 键，默认值写进代码与文档）

| 键 | 默认 | 说明 |
|---|---|---|
| `dispatch_engine` | `legacy` | `legacy` 走现有选源/轮询；`enabled` 走新引擎；灰度切换 |
| `dispatch_strategy` | `weighted` | 默认排序策略 |
| `dispatch_weight_source` | `channel_then_account` | 权重来源（渠道权重优先，账号权重兜底） |
| `dispatch_circuit_enabled` | `1` | 熔断总开关 |
| `cb_fail_rate` | `0.5` | 失败率阈值 |
| `cb_min_requests` | `10` | 窗口最小样本 |
| `cb_open_seconds` | `30` | 熔断时长（指数退避基数） |
| `cb_half_open_probes` | `1` | 半开探测数 |
| `dispatch_health_check_enabled` | `1` | 主动健康检查 |
| `dispatch_health_interval` | `60` | 主动探测间隔（秒） |
| `dispatch_audit_sample` | `1` | 审计采样百分比 |
| `dispatch_lease_token` | `1` | 租约 owner 校验（阶段 4 强制开，保留键兼容旧行为） |

### 5.4 调度审计与可追溯

- `DispatchDecision` 落 `dispatch_decisions`（按采样），并在 `request_logs` 写 `dispatch_decision_id`/`session_id`/`dispatch_strategy`。
- 管理端查询：按请求 ID / 渠道 / 时间查决策；展示候选与排除原因（脱敏：不展示凭据/密钥，账号仅展示 id + 备注脱敏）。
- 失败请求 100% 记录（采样只对成功请求生效），保证「出问题能追」。

---

## 6. 流程改造点与文件落点

### 6.1 选源入口（替换现有散落逻辑）

- `internal/app/selector.go`：`SourceCandidates` / `PickSource` / `PickRandomSource` 保留为兼容包装（先查 `dispatch_engine`，`legacy` 走原逻辑，`enabled` 调新引擎的渠道级部分）；新引擎实现在 `internal/app/dispatch*.go`（按 200 行上限拆文件，同仓库现有约定）。
- `internal/app/sessionroute_resolve.go`：`ResolveBoundSource` 的「绑定可用性判定」拆成 `dispatch` 的「会话固定策略」输入，不再单独决定渠道；迁移原因枚举与 `dispatch` 共用。
- `internal/app/failover.go` 及 `failover_*.go`：单次尝试失败后调用新引擎重新调度（`ExcludeIDs` 累积）；失败分类改查 §6.2 策略表。

### 6.2 失败策略表（计划书 §6.1 的落地）

`internal/app/failure_policy.go`（数据表，测试逐项断言）：

| 错误类别 | 重试 | 换账号 | 换渠道 | 换供应商 | 熔断计数 | 冷却 | 计费 | 告警 |
|---|---|---|---|---|---|---|---|---|
| 连接失败/DNS/TLS | 是 | 是 | 是 | 是 | 是 | 否 | 否 | 累计 |
| 401/403 凭据失效 | 否 | 是 | 是（本渠道无其他账号） | 是 | 是（渠道级） | 是（长冷却，沿用 1800s） | 否 | 是 |
| 账号过期（`expires_at`） | 否 | 是 | 是 | 否 | 否 | 本账号标记过期 | 否 | 累计 |
| 429 限流 | 是（预算内） | 是 | 是 | 否 | 累计 | 是（`kcd`） | 否 | 否 |
| 额度耗尽（402/关键词） | 否 | 是 | 是 | 否 | 否 | 是（`qcd`，可锁到刷新点） | 否 | 累计 |
| 5xx | 是 | 是 | 是 | 是 | 是（渠道级） | 是（退避阶梯） | 否 | 累计 |
| 请求超时（未收到响应） | 是 | 是 | 是 | 是 | 是 | 否 | 否 | 累计 |
| 流式中断（已开始向客户端输出） | **否** | 否 | 否 | 否 | 是 | 否 | 按已产生用量 | 累计 |
| 上游明确拒绝（400 参数） | 否（走 400 修复链） | 否 | 否 | 否 | 否 | 否 | 否 | 否 |
| 响应格式异常/Usage 缺失 | 否 | 是 | 是 | 否 | 是 | 否 | 按缺口策略（阶段 6） | 是 |

约束：流式一旦向客户端输出内容，**禁止换账号重新生成拼接**（计划书 `:1424`）；表内所有「是」都受现有重试预算约束（如 429 上限 55s）。

### 6.3 会话管理（计划书 §3.5 的落地）

会话 ID 来源优先级（写进 `SessionIDNormalize` 函数与文档）：

1. 客户端显式提供的可信会话 ID：请求头/字段（按协议适配器提取：OpenAI `user`/`session_id` 扩展字段、Anthropic `metadata.user_id` 中会话段、Responses `conversation_id`/`previous_response_id` 映射等，具体字段名由阶段 2 协议适配器声明）。
2. 网关生成、客户端持续回传的会话 ID（网关在响应头下发，客户端沿用）。
3. 经校验的其他稳定标识（例如 `previous_response_id` 链）。
4. 无可靠标识时的降级：按 `(clientKeyID, fingerprint)` 现行为（消息结构指纹），**明确标注为「降级绑定」**，可配置关闭。

禁止：仅凭首条用户消息或 system prompt 文本哈希作为长期会话身份（多个用户/相似任务/子代理会碰撞）。

绑定记录字段（扩展现有 `SessionRoute` 结构，并同步 `session_bindings` 表）：`session_id、user_id、client_key_id、channel_id、provider_id、account_id、account_key、upstream_model、public_model、capability_snapshot_id、created_at、last_used_at、expires_at、bind_generation、invalidated_reason`。

迁移规则（集中到调度器，不在 failover 里零散判断）：

- 触发迁移：账号禁用/过期/额度耗尽/积分用完、渠道禁用/不支持模型、熔断 open 超过阈值、绑定过期、新会话判定成立。
- 迁移动作：CAS 写新绑定（`generation+1` + 新原因）；失败（他实例已迁移）→ 重读绑定沿用胜出者；**同一请求内不会因为一次失败把绑定改到已排除的渠道**。
- 粘性上限：绑定不得让请求无限期打向不可用账号——渠道或账号进入熔断/冷却/禁用时迁移；连续失败达到阈值时强制迁移并记录原因（计划书 `:632`）。
- 过期：TTL 沿用现有 `sessionroute` 的 TTL 语义，但**活跃会话续期、过期后清空绑定**（新会话重新调度）；过期时间写入绑定记录。

### 6.4 账号层/选源层口径统一（B8）

- `boundKeyForRequest` 与 `ResolveBoundSource` 共用同一个 `SessionBindingHost` 判定（`ShouldTreatAsNewSession` + 新引擎的会话固定策略），**函数同一个，不允许两处各写一份**。
- `account_session_guard` 与 `messages_bound_priority` 两个开关保留（它们是不同的调度层），但默认值在新引擎启用时统一为 `1`；`legacy` 路径保持原默认（`sessionroute_messages_test.go` 的断言继续通过）。
- 测试断言：同一输入，选源层与账号层对「是否新会话」结论一致。

### 6.5 并发 / RPM / TPM 计数（T4.4/T4.10）

- Redis 键：`conc:acct:<account_id>`（原子 INCR/DECR，请求结束或异常结束释放；超时兜底 TTL）、`rpm:acct:<account_id>:<minute>`（INCR + EXPIRE 60）、`tpm:acct:<account_id>:<minute>`（按完成后的 usage token 数累加）。
- 渠道级：`conc:ch:<channel_id>`（对应 `api_sources.max_conns`）。
- 失败/中断请求的并发计数必须释放（`defer` + 超时 TTL 双保险）；释放用 Lua 校验 owner（同一 token），防止误减。
- 限流判定在候选过滤阶段（Order 60/70）；**计数不可用（Redis 故障）时放行**（不因计数故障堵全站），并记指标。

### 6.6 多实例一致性（T4.10）

- **租约**：`KeyLeaseAcquire` 改为 `SET klease:<id> <token> NX EX 600`，token 由请求生成（`request_id` 派生）；续期用 Lua「GET == token 才 SETEX」；释放用 Lua「GET == token 才 DEL」；`KeyLeaseActive` 不受影响（只检查键存在）。兼容旧值：旧值 `"1"` 视为无 owner，**允许被新请求直接覆盖**（过渡期）。
- **定时任务分布式锁**：新增 `internal/app/distlock.go`（Redis `SET NX EX` + token 释放 + 续期），替换 `scheduler_relay.go` 的文件锁与 `scheduler.go` 的进程内 `atomic.Bool`；任务键如 `lock:relay_cron`、`lock:coding_ref`、`lock:health_check`、`lock:log_cleanup`；获取失败直接跳过本轮（与现语义一致）；Redis 不可用时退化为进程内互斥（不叠加成重复执行，但跨实例不保证——记录告警指标）。
- 冷却/熔断状态：Redis 为唯一热状态（现有键语义保留），表只做留痕。
- 轮询游标：`rr:ch:<channel_id>` / `rr:acct:<channel_id>` 用 Redis `INCR` 取模，保证多实例轮询一致。

### 6.7 主动健康检查（T4.5）

- 渠道级：对启用渠道做轻量探测（复用现有 source 测试逻辑 `source_test_pipeline.go` 的「最小请求/模型列表」路径，不在本阶段重写协议实现）；频率 `dispatch_health_interval`；结果写 `health_checks`。
- 账号级：凭据有效性检查复用 `credential_check.go` 的分派；反代账号复用 `probe_relay.go`（按协议注册表分派）。
- 探测结果不直接改冷却/熔断（避免探测抖动误杀），只作为「健康度策略」的输入与展示；连续 N 次探测失败才触发渠道级 `open`（阈值可配）。
- 探测任务完全走 §6.6 的分布式锁，避免多实例重复探测。

### 6.8 文件落点总表

**新增：**

- `internal/app/dispatch.go`（DispatchRequest/Decision/Candidate 结构 + 入口）
- `internal/app/dispatch_candidate.go`（候选构建与过滤）
- `internal/app/dispatch_strategy.go`（策略接口 + 注册表 + 优先级）
- `internal/app/dispatch_strategy_*.go`（各策略实现，按 200 行拆）
- `internal/app/dispatch_failure.go`（失败策略表）
- `internal/app/dispatch_audit.go`（决策落库/查询）
- `internal/app/circuitbreaker.go`（熔断器状态机 + Redis + 表落痕）
- `internal/app/circuitbreaker_store.go`
- `internal/app/healthcheck.go`（主动探测任务 + 写 `health_checks`）
- `internal/app/distlock.go`（分布式锁）
- `internal/app/lease.go`（租约 token 化，替换 `sessionbind.go` 租约段）
- `internal/app/session_id.go`（会话 ID 归一化 + 来源优先级）
- `internal/app/session_bindings_store.go`（`session_bindings` 表读写）
- `internal/app/account_counter.go`（并发/RPM/TPM 计数）
- `internal/app/migrate_p4_tables.go`、`migrate_p4_cols.go`
- `internal/httpsrv/admin-dispatch.go`（策略配置、审计查询、熔断/健康状态、手动恢复、会话管理）
- 测试文件见 §7
- `scripts/rollback-p4.sql`、`scripts/verify-p4.sh`

**修改：**

- `internal/app/selector.go`（兼容包装 + 新引擎衔接）
- `internal/app/sessionroute_resolve.go`、`sessionroute_commit.go`、`sessionroute_messages.go`、`sessionroute.go`（会话固定策略与迁移原因接入调度器；口径统一）
- `internal/app/failover.go`、`failover_attempt.go`、`failover_keys.go`、`failover_keyskip.go`、`failover_bindctx.go`（失败策略表 + 重新调度 + 租约 token）
- `internal/app/sessionbind.go`（租约段迁出）、`sessionroute_cas.go`/`sessionroute_lua.go`（如会话固定策略需要新的 Lua，扩展现有脚本）
- `internal/app/cooldown.go`、`cooldown_auth_scope.go`（冷却读取接入统一「调度状态读取」入口，键语义不变）
- `internal/app/source_health.go`（健康摘要合并主动检查结果）
- `internal/app/scheduler.go`、`scheduler_relay.go`（分布式锁替换）
- `internal/app/attempt_build.go`、`logging.go`（请求日志写 `session_id`/`dispatch_decision_id`/`dispatch_strategy`）
- `internal/app/migrate_corecols.go`（追加迁移项或注册 `migrate_p4_*`）
- `internal/install/schema_gen.go`（新表/列）
- `internal/httpsrv/chat.go`、`admin-sources-list.go`、`admin-source-keys.go`（展示健康/熔断/会话信息；调度引擎开关接入）

**不改：** `internal/app/billing*.go`、`payment*`（阶段 6）；`internal/proto`（阶段 2）；协议适配器内部实现（只调用其 `SessionID` 提取接口，若阶段 2 未提供，则在本阶段用协议名分派的最小实现，接口签名留给阶段 2 统一）。

---

## 7. 回归测试清单

### 7.1 现有 110 个测试不得破坏

- 全量：`go test ./... -count=1`；`-race` 跑 `internal/app`、`internal/httpsrv`。
- 重点盯防（与调度/会话/冷却/租约相关）：
  - `internal/app/failover_policy_test.go`、`failover_timeout_test.go`、`upstream_reject_test.go`、`upstream_queue_test.go`、`upstream_header_timeout_test.go`
  - `internal/app/sessionroute_messages_test.go`、`sessionroute_watermark_test.go`、`sessionidentity_test.go`、`dshsession_test.go`、`risk_session_test.go`
  - `internal/app/cooldown_auth_scope_test.go`、`sources_sort_test.go`、`account_proxy_test.go`
  - `internal/app/scheduler` 相关（`scheduler_relay.go` 的锁行为有测试则保留；无测试则本阶段补）
  - `internal/app/zz_test_fixture_redis_test.go`（测试夹具，租约/锁改动不能破坏）
- 兼容原则：`dispatch_engine=legacy` 时所有旧路径行为与现在逐字节一致（排序、错误、重试次数、冷却时长），这是「不破坏」的硬条件；新引擎的开关与旧路径互不污染。
- 规则：`sessionroute_messages_test.go` 里「`account_session_guard` 默认必须关闭」「不应被连带打开」的断言在 legacy 下必须继续通过（B8 的默认值调整只在新引擎启用时生效）。

### 7.2 本阶段新增测试

| 测试文件 | 覆盖点 |
|---|---|
| `internal/app/dispatch_candidate_test.go` | 候选构建顺序：绑定→供应商→渠道→账号→能力→状态；每类排除原因；空候选聚合原因 |
| `internal/app/dispatch_strategy_test.go` | 策略优先级固定；注册表可查询；启用/禁用；随机种子可复现 |
| `internal/app/dispatch_weight_test.go` | 权重分布（大样本统计偏差）；权重 0 保底；渠道权重 × 账号权重；全 0 行为 |
| `internal/app/dispatch_affinity_test.go` | 会话固定命中/不可用迁移/新会话判定；选源层与账号层判定一致 |
| `internal/app/circuitbreaker_test.go` | 三态转移；失败率阈值；半开探测成功/失败；手动恢复；按 provider/channel/account 分档阈值；Redis 不可用降级 closed |
| `internal/app/healthcheck_test.go` | 探测结果写表；连续失败触发 open（阈值）；探测任务分布式锁避免重复 |
| `internal/app/dispatch_failure_policy_test.go` | 失败策略表逐项：每类错误的重试/换账号/换渠道/熔断/冷却/计费/告警；流式已输出不换账号 |
| `internal/app/lease_test.go` | 并发抢租约只有一个成功；释放只删自己的；续期只续自己的；旧值兼容；TTL 兜底 |
| `internal/app/distlock_test.go` | 互斥、超时释放、持有者续期、Redis 不可用退化 |
| `internal/app/account_counter_test.go` | 并发计数增减平衡；RPM/TPM 窗口滚动；释放校验 owner；超限排除原因 |
| `internal/app/session_id_test.go` | 会话 ID 来源优先级；多协议归一化；降级策略；首条消息哈希不得作为长期身份 |
| `internal/app/session_bindings_store_test.go` | 绑定字段完整性；迁移历史；失效原因；过期 |
| `internal/app/dispatch_audit_test.go` | 采样写入；失败 100% 记录；截断标记；查询接口 |
| `internal/httpsrv/admin-dispatch_test.go` | 策略配置读写；手动恢复权限（仅管理员）；审计查询脱敏；会话管理接口 |
| `internal/app/dispatch_bindings_test.go` | 与阶段 3 `model_alias_bindings` 的联动：公共模型→上游模型的调度解析 |

### 7.3 回归对账

- `legacy` vs `enabled` 在相同测试数据上的行为差异清单（逐条确认是有意改进），作为切换灰度依据。
- 现有 `failover_policy_test.go` 等测试若因新引擎而需要改期望，必须先确认「旧行为是 bug 还是约定」；是 bug 的走新引擎路径并保留旧测试（legacy 模式）。

---

## 8. 验收标准、风险与回滚

### 8.1 验收标准

1. 计划书阶段 4 的 17 个任务条目全部落地并有测试（§3 勾选）。
2. **同一会话在正常情况下保持稳定账号；账号故障时能够根据明确规则恢复服务**（计划书 `:1848`）：
   - 正常：会话绑定命中，账号不变；渠道 priority 变化不影响已绑定会话。
   - 故障：账号禁用/冷却/熔断/过期时迁移到明确规则给出的下一候选，并在绑定记录写明原因。
3. 权重、轮询、最少并发、最低延迟、健康度、成本、成功率、固定会话、用户等级路由、能力匹配策略各有单测且可配置。
4. 熔断器三态、半开探测、手动恢复可验证；多实例下熔断状态一致（Redis 权威）。
5. 租约带 owner 校验：并发/多实例下不会误删他人租约；定时任务有分布式互斥（测试可模拟两实例）。
6. 调度决策可查：任一失败请求能查到候选、排除原因、策略、最终选择、实际模型、能力快照。
7. `dispatch_engine=legacy` 时现有 110 个测试全绿；新引擎测试全绿（含 `-race`）。
8. 冷却/熔断/健康检查/会话绑定的表与 Redis 状态一致（对账脚本通过）。

### 8.2 风险与缓解

| 风险 | 影响 | 缓解 | 回滚 |
|---|---|---|---|
| 新引擎与旧选源语义不一致 | 请求落到不同渠道，用户感知「模型变了」 | 双跑对比（`dispatch_shadow` 记录两套结果差异）；灰度切；按渠道维度先切 | `dispatch_engine=legacy` |
| 熔断阈值过保守/激进 | 误熔断导致 503，或该熔断没熔断 | 默认阈值保守 + 最小样本 `cb_min_requests`；灰度观察；手动恢复入口 | 关闭熔断总开关；手动恢复 |
| 主动健康检查增加上游流量/成本 | 上游计费/限流 | 探测用轻量端点（/models 或等价），频率可配；按注册表只对支持的协议探测；探测不计入计费 | 关闭 `dispatch_health_check_enabled` |
| 租约改 token 化后旧数据不兼容 | 旧租约无法释放/看似占用 | 旧值 `"1"` 视为无 owner，到期自然消失；过渡期容忍 | 保留旧函数作为 fallback（短窗口） |
| 分布式锁 Redis 故障 | 多实例重复执行任务（签到/探测） | Redis 不可用退化进程内互斥 + 告警指标；任务本身幂等（签到按日期、探测只写表） | 维持现状并观察 |
| 并发/RPM 计数失败 | 限流失效或误限 | 计数不可用放行；超限判定只读成功写入的计数；TTL 兜底 | 关闭对应策略开关 |
| 会话 ID 归一化误判 | 不同会话被当同一会话（绑错账号） | 归一化只接受明确来源；降级模式显式标记；冲突时保留先到并记录 | 关闭会话固定策略 |
| 新表/新列上线 | 启动/迁移失败 | 幂等迁移 + 备份 + 验证脚本；只增不删 | 回退二进制，新表新列无害 |
| 调度审计写放大 | 日志表膨胀 | 采样 + 保留期 + 截断标记 | 调低采样率/关闭审计 |

### 8.3 回滚步骤

1. `dispatch_engine=legacy`、`dispatch_circuit_enabled=0`、`dispatch_health_check_enabled=0`（配置级回退）。
2. 回退二进制到上一版本。
3. 租约旧值兼容期内不需要清理；`klease:*` 键到期自动消失。
4. 结构回退：`scripts/rollback-p4.sql`（DROP 新表、DROP 新增列；先备份）。

---

## 9. 预计改动文件清单

**新增（约 30 个）**

- `internal/app/dispatch.go`、`dispatch_candidate.go`、`dispatch_strategy.go`、`dispatch_strategy_*.go`、`dispatch_failure.go`、`dispatch_audit.go`
- `internal/app/circuitbreaker.go`、`circuitbreaker_store.go`、`healthcheck.go`
- `internal/app/distlock.go`、`lease.go`、`session_id.go`、`session_bindings_store.go`、`account_counter.go`
- `internal/app/migrate_p4_tables.go`、`migrate_p4_cols.go`
- `internal/httpsrv/admin-dispatch.go`
- 测试文件（§7.2，约 15 个）
- `scripts/rollback-p4.sql`、`scripts/verify-p4.sh`

**修改（约 30 个）**

- `internal/app/selector.go`
- `internal/app/sessionroute_resolve.go`、`sessionroute_commit.go`、`sessionroute_messages.go`、`sessionroute.go`、`sessionroute_cas.go`、`sessionroute_lua.go`
- `internal/app/failover.go`、`failover_attempt.go`、`failover_keys.go`、`failover_keyskip.go`、`failover_bindctx.go`
- `internal/app/sessionbind.go`、`cooldown.go`、`cooldown_auth_scope.go`、`source_health.go`、`source_health_keys.go`
- `internal/app/scheduler.go`、`scheduler_relay.go`、`scheduler_pool.go`
- `internal/app/attempt_build.go`、`logging.go`、`migrate_corecols.go`
- `internal/httpsrv/chat.go`、`admin-sources-list.go`、`admin-source-keys.go`、`server.go`（路由注册）
- `internal/install/schema_gen.go`

> 注：项目沿用「单文件 ≤200 行、超出拆文件」的既有约定（仓库中大量 `*_part2.go`/合并注释即为此），上述新增文件按职责拆分，不再出现超长单文件。

---

## 10. 完成定义（DoD）

1. 调度链路单一：候选构建 → 过滤 → 策略 → 决策输出，全部经新引擎；`legacy` 仅作开关兜底，文档与代码不留「已废弃」并存标记。
2. 策略注册表 + 固定优先级；计划书列出的 15 种策略全部实现并可配置；手动指定与健康策略的覆盖规则写死并有测试。
3. 熔断器（三态/半开/自动恢复/手动恢复/恢复观察）与主动健康检查落地；按供应商、渠道、账号分别配置阈值。
4. 会话：会话 ID 归一化、绑定字段完整、迁移规则集中、过期与失效可查；账号层与选源层判定一致；不为粘性无限期打向不可用账号。
5. 多实例：租约 owner+token、定时任务分布式锁、并发/RPM/TPM 原子计数、轮询游标共享；冷却/熔断跨实例一致。
6. 调度审计可查：失败请求 100% 记录候选/排除原因/策略/依据/实际模型/能力快照。
7. §7 测试全部通过，`go test ./...` 与 `-race` 通过，现有 110 个测试无回归；`legacy` 模式行为与改造前一致。
8. 迁移可重复执行、可回滚；测试库与（预发）演练通过。
9. 构建产物：`go build` 通过，源码与 `bin/` 二进制一致提交（按项目规则，不自动重启进程）。
10. 文档与知识库同步：调度链路说明、策略与配置表、熔断阈值、会话迁移规则、回滚步骤；回答计划书「换一个未参与 AI 能否读懂」的问题。
