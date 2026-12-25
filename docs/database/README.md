# 数据库文档入口

> 对应阶段 1 任务 9/14（数据库文档）。本文是数据库的总入口：表清单概览、迁移机制、`schema_gen.go` 生成方式与数据生命周期。
> 字段级细节与索引定义以迁移文件与 `internal/install/schema_gen.go` 中的 DDL 为唯一事实来源；本文不复制整段 DDL，避免与代码漂移。
> 阶段 3（模型中心与供应商账号体系）实现完成、未正式验收：新增 7 张表与既有表补列见第 2.1 节，设计口径见 [模型中心文档](../architecture/model-center.md)。
> 阶段 4（智能调度与会话管理）**实施中**：新增 4 张表、8 列与 1 个索引见第 2.2 节，迁移版本升至 `2026122502`；设计口径见 [调度与会话文档](../architecture/dispatch-session.md)。
> 审计现状见 [../plan/phases/p0-audit-report.md](../plan/phases/p0-audit-report.md) 第 3 节；备份恢复见 [../operations/backup-restore.md](../operations/backup-restore.md)。

## 1. 存储职责

- **MySQL**：业务数据、账务/余额/流水、订单与支付、配置、审计与请求日志的唯一持久化来源。连接参数在 `common/config.json` 的 `db` 节（`host/port/name/user/pass/charset`）。
- **Redis**：缓存、限流计数、短期协调/会话等，**不作为唯一财务数据源**；`common/config.json` 的 `redis.prefix` 做键前缀隔离。
- **加密字段**：上游密钥凭据等敏感字段由 `.keys/enc.key`（AES-256-GCM）加密后落库；备份数据库必须同时备份该密钥，否则密文不可恢复。

## 2. 表清单概览（2026-12-25 代码 DDL 统计：63 张）

统计口径：`internal/app/*.go`（非测试）的 `schemaMigration*` 建表清单 + `internal/install/schema_gen.go` 的 `tableDDL`，去重后共 **63 张**（阶段 3 新增 7 张见 2.1 节；阶段 4 新增 4 张见 2.2 节）。按业务域分组如下（表名即真实标识）：

| 域 | 表清单 |
|---|---|
| 用户与权限（12） | `users`、`admins`、`client_keys`、`user_registrations`、`app_api_keys`、`user_auth_codes`、`user_auth_tokens`、`login_logs`、`user_notice_acks`、`tickets`、`ticket_messages`、`api_bans` |
| 渠道、账号与模型（17） | `providers`（阶段 3 新）、`api_sources`、`source_keys`、`source_key_owners`、`source_rating`、`relay_account_state`、`model_meta`、`model_catalog`、`model_definitions`（阶段 3 新）、`model_versions`（阶段 3 新）、`upstream_models`（阶段 3 新）、`model_alias_bindings`（阶段 3 新）、`model_capability_snapshots`（阶段 3 新）、`model_price_versions`（阶段 3 新）、`model_aliases`、`abilities`、`probe_logs` |
| 请求日志、统计与限流（7） | `request_logs`、`request_payload_parts`、`usage_daily`、`usage_daily_model`、`usage_totals`、`rate_counters`、`billing_fail_records` |
| 调度与会话（4） | `circuit_breaker_state`（阶段 4 新）、`dispatch_decisions`（阶段 4 新）、`session_bindings`（阶段 4 新）、`health_checks`（阶段 4 新） |
| 资金、计费与额度（12） | `balance_logs`、`balance_audit_logs`、`user_grant_batches`、`user_extra_grant_batches`、`redeem_codes`、`price_rules`、`user_checkins`、`checkin_penalty_events`、`free_daily_claims`、`user_tier_plans`、`invite_grants`、`invite_rebates` |
| 订单、支付、退款与商品（4） | `pay_orders`、`pay_deliver_records`、`pay_refunds`、`products` |
| 内容、运营与治理（7） | `announcements`、`content_blocks`、`moderation_experience`、`contrib_submissions`、`settings`、`config_versions`、`schema_migrations` |

### 2.1 阶段 3 新增表与补列

新增 7 张表（建表清单：`internal/app/migrate_p3_tables.go`；已同步到 `internal/install/schema_gen.go`）：

| 表 | 用途 | 关键列 / 唯一键 |
|---|---|---|
| `providers` | 供应商 | `code`（`uk_code`）、`name`、`kind`、`website`、`status`（`idx_status`）、`remark` |
| `model_definitions` | 模型能力定义 | `scope`+`model_key`（`uk_scope_key`）、`capabilities`、`params`、`source` |
| `model_versions` | 模型版本 | `scope`+`model_key`+`version`（`uk_key_version`）、`status`、`capabilities_def_id`、`effective_from/to` |
| `upstream_models` | 上游真实模型（供应商维度） | `provider_id`+`channel_id`+`upstream_name`（`uk_provider_channel_name`）、`display_name`、`status` |
| `model_alias_bindings` | 公共模型 ↔ 上游模型绑定 | `public_model`+`channel_id`+`upstream_model`（`uk_binding`）、`provider_id`、`upstream_model_id`、`priority`、`status`、`migrated_from` |
| `model_capability_snapshots` | 能力快照 | `channel_id`+`upstream_model`+`created_at`（`idx_lookup`）、`provider_id`、`version`、`capabilities`、`capability_hash`、`captured_from` |
| `model_price_versions` | 模型与价格版本关联（阶段 6 计费取价） | `scope`+`model_key`+`effective_from`（`idx_model`）、`price_rule_id`（`idx_rule`）、`version`、`effective_to` |

既有表补列（清单：`internal/app/migrate_p3_cols.go`；18 列 + 3 个索引，全部只增、带默认值/NULL）：

| 表 | 新增列 | 新增索引 |
|---|---|---|
| `api_sources` | `provider_id`、`weight`、`connect_timeout_ms`、`max_conns`、`status_reason`、`disabled_at`、`model_map_capability` | `idx_provider (provider_id)` |
| `source_keys` | `account_key`、`weight`、`max_concurrency`、`rpm_limit`、`tpm_limit`、`expires_at`、`status_reason`、`last_error_at`、`last_error_code` | `idx_source_account (source_id, account_key)`、`idx_expires (expires_at)` |
| `request_logs` | `capability_snapshot_id`、`upstream_model_version` | — |

字段语义（NULL/0/正数）与能力键见 [模型中心文档](../architecture/model-center.md) 第 3、7 节；设计决策见 [ADR 0003](../adr/0003-phase3-model-center.md)。

### 2.2 阶段 4 新增表与补列（实施中）

新增 4 张表（建表清单：`internal/app/migrate_p4_tables.go`；已同步到 `internal/install/schema_gen.go`）：

| 表 | 用途 | 关键列 / 唯一键 |
|---|---|---|
| `circuit_breaker_state` | 熔断器状态快照（Redis 为主，本表可查询；按 `provider|channel|account` 分档） | `scope`+`target_id`（`uk_scope_target`）、`state`（`closed|open|half_open`）、`fail_count`、`success_count`、`consecutive_fail`、`last_error_code`、`opened_at`、`open_until`、`half_open_probes`、`manual_override`（`idx_state (state, open_until)`） |
| `dispatch_decisions` | 调度决策审计（按采样写入，失败请求 100% 记录） | `request_id`（`idx_request`）、`client_key_id`、`public_model`、`strategy`（生效策略链）、`candidates_json`、`excluded_json`、`chosen_channel_id`、`chosen_account_id`、`chosen_upstream_model`、`capability_snapshot_id`、`reason`、`session_id`、`created_at`（`idx_created`、`idx_channel (chosen_channel_id, created_at)`） |
| `session_bindings` | 会话绑定审计/查询（权威状态仍在 Redis 会话绑定键） | `session_id`+`is_active`（`idx_session`）、`client_key_id`（`idx_key`）、`user_id`、`channel_id`、`provider_id`、`account_id`（`source_keys.id`）、`account_key`（阶段 3）、`upstream_model`、`public_model`、`capability_snapshot_id`、`created_at`、`last_used_at`、`expires_at`、`bind_generation`、`invalidated_reason`、`is_active` |
| `health_checks` | 主动健康检查结果（被动统计仍以 `request_logs` 为准） | `scope`+`target_id`+`checked_at`（`idx_target`）、`check_type`（`http|credential|protocol`）、`ok`、`latency_ms`、`status_code`、`error_message` |

既有表补列（清单：`internal/app/migrate_p4_cols.go`；共 **8 列 + 1 个索引**，全部只增、带默认值/NULL）：

| 表 | 新增列 | 新增索引 |
|---|---|---|
| `request_logs` | `dispatch_decision_id`（`dispatch_decisions.id`，NULL）、`session_id`（归一化会话 ID，默认 `''`）、`dispatch_strategy`（最终生效策略链，默认 `''`） | `idx_session_id (session_id)` |
| `source_keys` | `cooldown_until`（datetime NULL，Redis 为主、此列留痕/展示）、`cooldown_reason`（默认 `''`）、`cooldown_hits`（默认 `0`） | — |
| `api_sources` | `consecutive_fail`（默认 `0`）、`cooldown_hits`（默认 `0`） | — |

说明：`request_logs` 三个调度列由 `logging.go`/`logging_rowvals.go` 经 `logging_dispatch_columns.go` 的列就绪探测写入（缺列自动降级）；`circuit_breaker_state` 由 `cbSnapshot` 异步 `ON DUPLICATE KEY UPDATE` 落痕，热路径以 Redis 为准；`source_keys`/`api_sources` 冷却列只做留痕，不替代 Redis 冷却键。设计口径、熔断键与回滚见 [调度与会话文档](../architecture/dispatch-session.md)，决策见 [ADR 0004](../adr/0004-phase4-dispatch-session.md)。

### 关键关系（概要）

```
users 1──n client_keys ─┬─ request_logs ─┬─ request_payload_parts
                        │                └─ n:1 api_sources ─1:n source_keys
providers 1──n api_sources 1──n model_alias_bindings ─o─ model_catalog（public_model）
providers 1──n upstream_models；model_alias_bindings.upstream_model_id → upstream_models
api_sources 1──n model_capability_snapshots；request_logs.capability_snapshot_id → model_capability_snapshots
model_definitions 1──n model_versions（capabilities_def_id）
model_price_versions.price_rule_id → price_rules
relay_account_state（source_id, account_key）↔ source_keys（阶段 3 起 account_key 落列）
dispatch_decisions 1──n request_logs（dispatch_decision_id）；session_bindings 按 session_id 审计会话绑定；health_checks 按 (scope, target_id) 记录探测；circuit_breaker_state 按 (scope, target_id) 独立状态
users 1──n balance_logs ──(balance_log_id)→ balance_audit_logs
users 1──n usage_daily / usage_daily_model；usage_totals（单行累计）
users 1──n pay_orders ─1:1→ pay_deliver_records；pay_refunds
settings（全局 KV）；rate_counters；abilities(model_name, channel_id)
```

- 账号状态跨 `source_keys`、`relay_account_state`、Redis `kcd/qcd` 与 `api_sources` 列；阶段 3 起按 provider/channel/account 三层落表（`relay_account_state` 保留反代协议专属态）。
- `request_logs` 已由阶段 1 迁移增加 `request_id` 列与 `idx_request_id` 索引（来源：`internal/app/migrate_governance.go`），用于日志、响应头与扣费流水对齐；阶段 3 追加 `capability_snapshot_id`、`upstream_model_version`（已由 `logging.go`/`logging_identity_columns.go` 按列就绪探测写入，缺列降级）。
- `request_logs` 之外另有 `balance_logs`（默认按保留期清理）与长期账本 `balance_audit_logs`；`usage_totals` 为不受日志清理影响的全站累计。

## 3. 迁移机制

### 3.1 执行入口与顺序

- 启动时：`cmd/aiapigo/main.go` 在初始化应用后调用 `a.RunMigrations()`；维护命令路径 `internal/app/maintenance.go` 也会调用。
- 实现：`internal/app/migrate.go` 的 `RunMigrations`，迁移清单分散在 `internal/app/migrate_*.go`（结构迁移切片）与 `migrate_governance.go`（阶段 1 治理表）；阶段 3 清单为 `migrate_p3_tables.go`、`migrate_p3_cols.go`，数据回填入口为 `migrate_p3_backfill.go` 的 `MigrateP3Backfill`（在 `RunMigrations` 结构迁移之后、失败分支之外执行，幂等标记 `settings.p3_backfill_v1`）；阶段 4 清单为 `migrate_p4_tables.go`、`migrate_p4_cols.go`（`init` 追加到同一批结构迁移切片，不新增迁移框架）。
- 当前迁移只做**幂等新增与受控修正**：新增表（`CREATE TABLE IF NOT EXISTS`）→ 新增列（先查 `information_schema`）→ 新增索引 → 可空属性修正（仅当现状不符时 `MODIFY`）→ `pay_orders.pay_url` 长度扩容；**不 DROP 表/列、不 RENAME、不做无保护的大规模数据重写**。
- 执行顺序：`RunMigrations` 按固定顺序合并表/列/索引切片（阶段 3 清单通过 `init` 追加到既有切片）；先结构迁移，全部成功后才写版本标记并执行数据迁移（历史批次搬迁、审计账本回填、额度单位换算、峰价修正、阶段 3 回填等）。

### 3.1.1 阶段 3 迁移顺序、幂等与回滚

迁移顺序（对应 [p3 文档 §4.1](../plan/phases/p3-model-provider.md)，只增不删、可重跑）：

1. 建 7 张新表（`providers`、`model_definitions`、`model_versions`、`upstream_models`、`model_alias_bindings`、`model_capability_snapshots`、`model_price_versions`）；
2. 补列：`api_sources`（7 列）、`source_keys`（9 列）、`request_logs`（2 列）与 3 个索引；
3. 回填：默认供应商 `default` → 渠道 `provider_id`；`source_keys.account_key`（`BackfillAccountKeys`，仅空串幂等回填）；由 `api_sources.models`/`model_map`/`model_aliases` 展开 `model_alias_bindings`（`INSERT IGNORE`）；
4. 切读与旧列清理（`abilities.weight` 死列、旧 `model_aliases` 列/表等）留待单独变更；当前切读由 `model_bindings_source` 控制（默认 `both`），`abilities` 在非 `legacy` 模式下可由绑定重建（`RebuildAbilitiesFromBindings` / 后台 `abilities_rebuild`）。

幂等保证：建表 `IF NOT EXISTS`、加列先查 `information_schema`、绑定展开 `INSERT IGNORE` 依赖唯一键 `uk_binding`、回填完成标记 `settings.p3_backfill_v1`（失败不写标记，下次启动重试；缺表缺列安全跳过）；版本号 `currentSchemaVersion` 已从 `2026121902` 升至 `2026122501`。

回滚与验证脚本（已落盘；`verify-p3.sh` dry-run 通过，`--apply` 测试库演练待阶段 3 验收执行）：

- `scripts/rollback-p3.sql`：结构回滚，先备份相关表，再按「删本阶段新增索引与列（`api_sources` / `source_keys` / `request_logs`）→ `DROP` 7 张新表」顺序执行；不删既有列与历史数据，回滚后重新启动服务会再跑幂等迁移把结构加回来。
- `scripts/verify-p3.sh`：测试库「迁移 → 回滚 → 再迁移」验证；默认 dry-run 不连库，`--apply` 要求完整 `MYSQL_*` 环境变量且库名以 `_test` 结尾，并校验 `common/config.json`（可用 `APS_ROOT` 指定配置目录）中的库名一致；迁移经维护入口 `-maintenance backfill-usage -value 1` 触发，不启动/重启 HTTP 服务。

### 3.1.2 阶段 4 迁移顺序、幂等与回滚（实施中）

迁移顺序（对应 [p4 文档 §4.1](../plan/phases/p4-scheduler-session.md)，只增不删、可重跑）：

1. 建 4 张新表（`circuit_breaker_state`、`dispatch_decisions`、`session_bindings`、`health_checks`，`CREATE TABLE IF NOT EXISTS`）；
2. 补 8 列：`request_logs`（`dispatch_decision_id`、`session_id`、`dispatch_strategy`）、`source_keys`（`cooldown_until`、`cooldown_reason`、`cooldown_hits`）、`api_sources`（`consecutive_fail`、`cooldown_hits`），先查 `information_schema` 幂等加列；
3. 补 1 个索引：`request_logs.idx_session_id (session_id)`；
4. 回填：冷却是 Redis 为主、表列只做留痕/展示；`session_bindings` 由会话绑定流程写入（`session_bindings_store.go` 待落盘），阶段 4 **无强制数据回填**（脚本清理的 `p4_backfill_v1` 为预留标记键，当前代码未写入）；
5. 切读/切写：`dispatch_engine=enabled` 后选源与 failover 走新引擎，`legacy` 保持旧路径；
6. 旧的本地文件锁（`relay-cron.lock` / `coding-ref.last`）保留到阶段 9 迁移完成。

幂等保证：建表 `IF NOT EXISTS`、加列/加索引先查 `information_schema`（`migrate_p4_test.go` 对 DDL、列、索引、回滚脚本与 `schema_gen.go` 做锁定测试）；`currentSchemaVersion` 已从 `2026122501` 升至 `2026122502`；阶段 4 不修改既有列语义、不删旧对象。

回滚与验证脚本（已落盘；`verify-p4.sh` 仅 dry-run，`--apply` 测试库演练待阶段 4 验收执行）：

- `scripts/rollback-p4.sql`：先备份相关表（`api_sources`、`source_keys`、`request_logs`、`settings` 与 4 张新表），再按「删 `request_logs.idx_session_id` 与 8 个新增列 → 清 `settings` 迁移标记（`schema_migration_version`、`p4_backfill_v1`）→ `DROP` 4 张新表」执行；不删既有列、不动阶段 3 对象；回滚后重启新二进制会再跑幂等迁移把结构加回来。回滚前应先做配置级回退（`dispatch_engine=legacy`、`dispatch_circuit_enabled=0`、`dispatch_health_check_enabled=0`）。
- `scripts/verify-p4.sh`：测试库「迁移 → 回滚 → 再迁移」验证；默认 dry-run 不连库；`--apply` 要求完整 `MYSQL_HOST/MYSQL_USER/MYSQL_PASS/MYSQL_DB` 且库名以 `_test` 结尾，校验 `common/config.json`（`APS_ROOT` 可指定）库名一致，经维护入口 `-maintenance backfill-usage -value 1` 触发 `RunMigrations`（不启动/重启 HTTP 服务），校验迁移后 4 表/8 列/1 索引存在、回滚后全部消失、再迁移后结构一致。

### 3.2 版本标记与指纹（当前实现）

| 机制 | 位置/取值 | 说明 |
|---|---|---|
| 代码期望版本 | `internal/app/migrate.go` 的 `currentSchemaVersion = 2026122502` | 每新增迁移应单调递增；忘记 bump 由清单指纹兜底自愈（阶段 4 已升至 `2026122502`） |
| 数据库权威标记 | `settings.skey = 'schema_migration_version'`，值 = `版本号:指纹` | 指纹由表名/列名/索引名的 FNV-64a 计算（`migrationMark`）；启动时 DB 标记与当前指纹一致则跳过结构迁移 |
| Redis 加速缓存 | `migrate:schema_migration_version`（TTL 3600 秒） | 仅缓存；与 DB 标记不一致时以 DB 为准并清掉 Redis 陈旧值 |
| 失败处理 | `failed > 0` 时不写标记 | 失败项保持幂等，下次启动重试；单条失败只告警不阻断启动 |
| 迁移版本表 | 公共表 `schema_migrations(version, name, checksum, applied_at)` | 阶段 1 新增（`internal/app/migrate_governance.go`）：`recordSchemaMigration` 幂等 upsert 版本记录（当前写入数据迁移阶段版本 `100001`/`100002`），`SchemaMigrationVersion` 可读最新版本；结构迁移目前仍以 `settings` 标记为准 |
| 配置版本表 | 公共表 `config_versions(id, scope_type, scope_id, version, value_json, changed_by, changed_at, effective_at, rollback_ref)` | 阶段 1 新增（同上）：已提供 `ConfigVersionRecord`（按 scope 递增版本写入）与 `ConfigVersionLatest`（查询最新版本）函数；运行期配置写入调用点、请求级配置快照、校验/预览/回滚及 11 类作用域接入按 p1 任务 13 继续推进（当前尚未接入所有后台配置写路径） |

> 阶段 1 任务 6/7 计划进一步完善 `schema_migrations` 的语义（结构版本、回读、测试库重复执行验证与回滚验证）；实现变化时以 `internal/app/migrate*.go` 为准并同步本节。

### 3.3 迁移规范（新增迁移必须遵守）

1. **只增不改**：新增表/列/索引，不删除、不改名、不改变已有列含义/计费语义；需要变更语义时先新增字段/表并双读验证。
2. **幂等**：重复执行不报错、不重复写数据；先查 `information_schema` 或使用 `IF NOT EXISTS`/条件语句；数据迁移必须可重入（带 `settings` 标记或按唯一键去重）。
3. **版本递增**：新增迁移后同步更新 `currentSchemaVersion`（单调递增），并确认指纹变更。
4. **可回滚说明**：每次迁移在提交说明/设计文档中写清回滚方式；新表可直接 `DROP`，新列旧代码不读可保留/忽略；数据迁移需提供反向脚本或只前滚（无自动回滚脚本时明确写出）。
5. **测试验证**：在独立测试库（不碰生产）连续执行两次，确认第二次无变更且版本稳定；涉及结构的测试通过 `internal/app` 相关测试；生产执行前评估大表锁表风险。
6. **多实例**：当前迁移在进程启动时执行，多实例同时启动存在 DDL 竞争风险（启动期幂等与检查吸收部分影响）；阶段 10 前采用独立 `-migrate` 命令或分布式锁作为过渡（见 p1/p10 文档）。

## 4. `schema_gen.go` 生成方式

- 文件：`internal/install/schema_gen.go` —— 文件头明确 `DO NOT EDIT BY HAND`，存放全新安装的基础表 DDL（当前 **31 张**，与 `internal/install/gen_schema.py` 的 `TABLES` 列表一致）。
- 覆盖范围：基础表（`users`、`admins`、`client_keys`、`api_sources`、`source_keys`、`request_logs`、`settings`、`balance_logs`、`model_meta`、`model_catalog`、`model_aliases`、`price_rules`、`redeem_codes`、`relay_account_state`、`user_checkins`、`user_registrations`、`usage_totals`、`rate_counters`、`request_payload_parts`、`abilities`，阶段 3 新增的 `providers`、`model_definitions`、`model_versions`、`upstream_models`、`model_alias_bindings`、`model_capability_snapshots`、`model_price_versions`，以及阶段 4 新增的 `circuit_breaker_state`、`dispatch_decisions`、`session_bindings`、`health_checks`）。其余 32 张表由 `RunMigrations` 的增量清单创建。
- 生成命令（需要可连生产库的 MySQL 客户端）：

  ```bash
  python3 internal/install/gen_schema.py <db_user> <db_pass> <db_name>
  ```

  脚本对每张表执行 `SHOW CREATE TABLE`，按固定顺序写入 `tableDDL`；**生产库结构变更后需重新生成**，否则新装库会与生产库漂移。
- 验证方式：参考 [internal/install/README.md](../../internal/install/README.md) 的「验证方式」——在独立库/测试库把表重命名后用安装器从零重建，再逐表 `SHOW CREATE TABLE` diff（本项目实测口径：20 张基础表 0 差异）。
- 与迁移的关系：全新安装先执行 `schema_gen.go` 的基础表 DDL（安装器只做全新安装，不复制增量迁移），随后应用启动时 `RunMigrations` 幂等补齐其余表/列/索引；因此**两者必须共同与生产结构一致**。

## 5. 数据生命周期与保留（现状摘要）

- `request_logs`：请求明细与诊断列；载荷按 `request_payload_parts`/落盘文件存储；保留清理由 `internal/app/logretention.go` 等后台任务执行（具体保留期可由后台配置）。
- `balance_logs`：默认按保留期物理清理（约 15 天，见 p0 报告）；长期资金事件由 `balance_audit_logs` 承担（启动时 `AuditBackfillFromBalanceLogs` 幂等回填）；阶段 6 计费中心将进一步补齐账本与对账口径。
- `usage_daily` / `usage_daily_model` / `usage_totals`：日汇总与全站累计，清空请求日志不影响汇总。
- `settings`：全局 KV 配置；`config_versions`：配置修改版本留痕（阶段 1 起）。
- `schema_migrations`：迁移执行版本记录（阶段 1 起）。

## 6. 文档缺口与后续

- 字段级说明、完整索引/唯一约束清单、数据字典在阶段 3（模型/供应商）与阶段 6（计费/账本）拆分时补全到对应模块文档，避免与迁移 DDL 重复维护；阶段 3 的模型/绑定/能力快照语义已整理在 [模型中心文档](../architecture/model-center.md)，能力键与 NULL 语义以其为准。
- 阶段 3 实现完成、未正式验收：测试库回滚演练（`verify-p3.sh --apply`）与 T3.13 前端页面/控件待补；逐项状态见 [进度看板](../plan/progress.md)。
- 阶段 4 **实施中**：测试库回滚演练（`verify-p4.sh --apply`）待执行；`session_bindings` 写入、健康检查结果写入与 `request_logs.session_id` 的请求侧来源（会话归一化接入流水线）随阶段 4 实现补齐；逐项状态见 [进度看板](../plan/progress.md) 与 [调度与会话文档](../architecture/dispatch-session.md)。
- 备份、恢复与校验步骤见 [../operations/backup-restore.md](../operations/backup-restore.md)。
