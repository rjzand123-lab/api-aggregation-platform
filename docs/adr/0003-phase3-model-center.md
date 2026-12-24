# ADR 0003: 阶段 3 模型中心与供应商账号体系关键决策

- 状态：已接受
- 日期：2026-12-25
- 关联：[p3 模型中心文档](../plan/phases/p3-model-provider.md)、[模型中心架构说明](../architecture/model-center.md)、[模块边界](../architecture/modules.md)、[数据库文档](../database/README.md)、[API 文档](../api/README.md)、[版本兼容](../architecture/version-compat.md)、[进度看板](../plan/progress.md)

## 背景

阶段 0 审计与 p3 方案确认的模型/供应商/账号层问题：

- 无独立供应商表，渠道（`api_sources`）、账号（`source_keys`）、账号态（`relay_account_state`）与供应商混在一个概念链里；
- 账号级并发/RPM/TPM/有效期/权重字段全部缺失，`account_key` 每次运行时从明文凭据派生、未持久化；
- 模型注册中心概念缺失：`model_catalog` 半维护，`model_aliases` 表与 `api_sources.model_aliases` 列只读双轨并存，`model_map_capability` 在代码里被读取但表里无列；
- `/v1/models` 做跨源能力并集，与「同名模型不同能力必须保留」的验收要求冲突；
- 模型身份解析约 14 处直调 `SourceMapModel`/`SourceRequestModelName`，口径可能分叉。

阶段 3 的目标是把四层对象拆开落表，并让后续调度/计费/监控/插件只依赖稳定接口。详见 [p3 文档](../plan/phases/p3-model-provider.md) 第 1、2 节。

## 决策

### 1. 四层对象分离：供应商 / 渠道 / 账号 / 模型

- **决策**：新建 `providers` 表；渠道 = 既有 `api_sources`（补 `provider_id` 等列）；账号 = 既有 `source_keys`（补 `account_key`/限额/有效期/权重等列）；`relay_account_state` 只保留为反代协议专属态，按 `(source_id, account_key)` 关联。模型注册中心 = 公共模型（`model_catalog` 升格）+ 6 张新表（`upstream_models`、`model_alias_bindings`、`model_definitions`、`model_versions`、`model_capability_snapshots`、`model_price_versions`）。
- **落地**：`migrate_p3_tables.go` 建 7 张新表（`providers` + 模型注册中心 6 张），`migrate_p3_cols.go` 为 `api_sources`/`source_keys`/`request_logs` 补 18 列与 3 个索引，`schema_gen.go` 同步 7 张基础表；`migrate_p3_backfill.go` 建默认供应商 `default` 并回填渠道归属。
- **边界**：供应商不参与热路径选源；`internal/app` 仍是业务域，`httpsrv` 只做参数解析、鉴权/CSRF、脱敏与响应输出。

### 2. `model_alias_bindings` 是模型映射的单一来源，双读收敛带开关

- **决策**：公共模型 → 上游真实模型 × 渠道（± 供应商范围）的映射统一落到 `model_alias_bindings`；旧 `api_sources.model_aliases` 列与 `model_aliases` 表进入收敛流程：展平 → 双读 → 切读 → 停写与清理（清理留单独变更）。读来源开关 `model_bindings_source = new|legacy|both`，**默认 `both`**，非法值回退 `both`；差异只记数（`model_bindings_diff`）不阻断请求。
- **落地**：`model_alias_bindings.go` 提供校验与 CRUD（同渠道同上游模型只能绑一个公共模型；同公共模型多上游按 `priority`；`public_model` 不含 `/`、不为 `*`；写后清绑定缓存）；`migrate_p3_backfill.go` 按 `source_models`/`source_aliases`/`source_model_map` 展开并 `INSERT IGNORE`，标记 `p3_backfill_v1`；`config/registry.go` 登记 `model_bindings_source` 默认 `both`；三态读取已接入身份解析（`model_identity_app.go`）、选源（`selector_bindings.go`）、`/v1/models` 公共模型枚举（`models_list_refs.go`）与 `abilities` 重建，`both` 差异由 `logModelBindingsDiff` 去重记日志。
- **遗留**：旧列停写与 DDL 删除留单独变更；保存源当前仍只写旧 `model_aliases` 列、不自动同步 `model_alias_bindings`（绑定表通过回填与后台 `model_bindings_save` 维护）；回滚只需切 `legacy`，绑定表保留不删。

### 3. 能力快照按内容哈希去重

- **决策**：`model_capability_snapshots` 以 `capability_hash = sha1(CanonicalJSON())` 去重；同一 `(channel_id, upstream_model, capability_hash)` 复用既有行，能力变化（hash 变化）才新增；写入受 `model_center_snapshot_write`（默认 `1`）开关控制，关闭时返回 `(0,nil)` 跳过。请求记录通过 `request_logs.capability_snapshot_id` 引用，追溯当时能力约束。`model_meta` 保留为运营标签表，不承担快照职责。
- **落地**：`SnapshotCapability`、`mcFindSnapshotByHash`、`mcInsertSnapshot` 与开关读取已落盘；快照写入失败/并发竞争时二次查 hash 复用既有 id；`attempt_build.go`/`pipeline.go` 经 `SnapshotForIdentity` 携带快照 id，`logging.go` 写入 `request_logs.capability_snapshot_id` 与 `upstream_model_version`（列就绪探测 `logging_identity_columns.go`，缺列降级）。

### 4. 强类型 `ModelCapability`，未知 = nil

- **决策**：能力用强类型结构体 `ModelCapability`（16 个能力键，对应 [model-center.md](../architecture/model-center.md) §3）在模块间传递，不再用 `map[string]any`；字段指针为 nil 表示**未知**，禁止用 0 伪装未知。`EffectiveCapability(channelID, upstreamModel)` 按「快照 > upstream 能力定义 > `model_meta` 探测值」取能力，不做跨源能力并集；返回 `nil,false` 时调用方必须当作「不做该能力判定」而非「不支持」。缓存用 `mc:` 前缀（L1 5 秒 + Redis 60 秒）与旧缓存隔离。
- **落地**：`modelcenter.go` 的 `ModelCapability`、`ReasoningEffort`、`CanonicalJSON`/`CapabilityHash`、`EffectiveCapability` 与 `modelcenter_cache.go` 已落盘；`modelcap_for.go`、`/v1/models`（`models_upstreams.go`）、选源/建请求已切换到 `EffectiveCapability`（未覆盖列回退旧 `ModelCapInt`）；单测 `modelcenter_test.go`、`modelcenter_capability_test.go`、`models_list_bindings_test.go` 覆盖未知语义、哈希稳定、快照去重、能力优先级与同名不同能力。

### 5. 只增列迁移与回滚

- **决策**：阶段 3 迁移只增表/列/索引，全部幂等（`CREATE TABLE IF NOT EXISTS`、`columnExists`、`INSERT IGNORE`、`settings` 标记）；不删旧列、不改既有列语义。结构回滚用独立脚本 `scripts/rollback-p3.sql`（先备份；只删本阶段新增索引、列与 7 张新表），验证用 `scripts/verify-p3.sh`（默认 dry-run，`--apply` 要求测试库名以 `_test` 结尾，跑「迁移 → 回滚 → 再迁移」）。
- **落地**：`migrate.go` 的 `currentSchemaVersion` 升至 `2026122501` 并调用 `MigrateP3Backfill()`；`schema_gen.go` 同步 7 张新表与补列；`rollback-p3.sql` 与 `verify-p3.sh` 已落盘，`verify-p3.sh` dry-run 通过。
- **遗留**：`verify-p3.sh --apply` 尚未在真实测试库演练（阶段 3 验收时执行）；旧表/旧列与 `abilities.weight` 的 DDL 删除放单独变更。

### 6. 协议清单已由阶段 2 注册表派生

- **决策**：阶段 3 不再维护 `tiers.go`/`relaycron.go`/`response_proto.go`/`credential_check.go` 的协议字面量清单，统一读阶段 2 的 `internal/proto/registry.go`（`RelayProtocols`/`RelayAccountProtocols`/`ResponseSideUnsupported` 派生），以锁定测试防漂移。阶段 3 的协议相关任务（T3.11）沿用该结果，不重复实现。
- **落地**：阶段 2（2A 提交 `aa333c98`，2B 收口 `f3d9c520`）已完成派生与 `internal/app/protocol_single_source_test.go` 锁定。

### 7. 不变式：解析与能力各只有一个入口

- **决策**：模型身份解析只走 `ResolveModelIdentityFor`（App 入口；纯函数 `ResolveModelIdentity` 为 legacy 口径）：绑定表优先 → 按 `model_bindings_source` 三态回退 → `model_map` 传输层改名 → `model_map_capability` 能力归属覆盖，真名优先；能力只走 `EffectiveCapability`。`SourceMapModel`/`SourceRequestModelName` 收敛为定义/解析器内部辅助，不再被调用点直接使用（当前直调点为 0）。

## 后果

- **正向**：四层对象各有表与查询入口；同名公共模型在不同渠道/上游的真实能力可分别保留；能力快照可追溯请求当时的约束；别名双轨有明确收敛路径与回滚开关；旧代码面对新列/新表无感（全部带默认值/NULL）。
- **代价/风险**：绑定展开若遗漏会使未配置绑定的渠道不再进候选（缓解：`model_bindings_source` 默认 `both` 记差异，可按 `legacy` 回滚）；`/v1/models` 响应结构改为公共模型 + `upstreams` 需按兼容性策略给迁移窗口（顶层能力并集仅在无分歧时输出）；能力快照写放量由 hash 去重与写入开关控制；`provider_id = 0` 表示未归属，回填后应无 0 行。
- **遗留（阶段 3 实现完成、未正式验收）**：测试库迁移/回滚演练（`verify-p3.sh --apply`）未执行；T3.13 前端页面/控件未改造（后台接口已落地并测试）；已知限制：源保存无法把已设账号限额清空回 `NULL`、保存源不自动同步绑定表；`-race` 下 `internal/app` 有既有与本阶段无关的失败（`TestSkeletonPerf`、`TestDeliverCustomQuotaWithoutProduct`），非 race 全量 `go test ./... -count=1` 通过、`go vet ./...` 通过；逐项状态见 [进度看板](../plan/progress.md)。

## 备选方案

| 备选 | 未采用原因 |
|---|---|
| 把供应商并入 `api_sources` 或另建独立 `providers` 之外的层级 | 供应商与渠道职责不同（供应商不参与热路径选源），混表会让统计与停用语义继续含糊 |
| 直接删除 `model_aliases` 表与 `api_sources.model_aliases` 列 | 存量数据与线上读路径未对账前删除不可回滚；违背只增不改原则 |
| 请求时实时把能力写入快照（每次请求一行） | 写放大明显；hash 去重 + 开关可控即可满足追溯需求 |
| 能力继续用 `map[string]any` 传递 | 键拼写与类型漂移无法在编译期发现；已有 `modelcap_for.go` 记录的别名行失效实例 |
| 一次性切换 `/v1/models` 与选源读取到绑定表 | 影响全部线上模型列表与路由，需灰度与差异对账；改为三态开关分步收敛 |
| 新建独立迁移框架/回滚工具 | 复用现有 `RunMigrations` 幂等机制与维护入口即可，脚本保持最小 |

## 兼容性与回滚

- **对外契约**：`/v1/models` 已改为公共模型 + `upstreams` 明细，顶层 `capabilities` 仅在所有 upstream 能力一致时输出（兼容字段，存在分歧时省略）；后台接口为新增 route，不改既有 route 语义；前端页面/控件待补。接口契约与迁移窗口见 [version-compat.md](../architecture/version-compat.md) 与 [API 文档](../api/README.md)。
- **数据**：只增表/列/索引；旧二进制可对迁移后的库启动；回滚脚本只删本阶段新增对象，不动既有列与历史数据。
- **回滚步骤**：先切 `model_bindings_source=legacy` 并关闭 `model_center_snapshot_write` → 回退二进制 → 如需结构回退先备份再执行 `scripts/rollback-p3.sql`；已回填的绑定行不删除，重跑迁移幂等复用。详见 [p3 文档 §8.3](../plan/phases/p3-model-provider.md) 与 [备份恢复](../operations/backup-restore.md)。
- **文档**：只增 ADR 0003 与模型中心架构说明，补充模块/数据库/API/进度看板；回滚不需要回滚文档。
