# ADR 0001: 阶段 0 → 阶段 1 关键决策

- 状态：已接受
- 日期：2026-12-25
- 关联：[p0 审计报告](../plan/phases/p0-audit-report.md)、[p1 架构基础文档](../plan/phases/p1-architecture-foundation.md)、[模块边界](../architecture/modules.md)、[数据库](../database/README.md)、[API](../api/README.md)、[版本兼容](../architecture/version-compat.md)

## 背景

阶段 0 只读审计确认：当前是零外部依赖的单进程 Go 模块化单体（`module aiapigo`）；`internal/app` 与 `internal/httpsrv` 体量大、职责边界弱；协议/模型/计费存在主备两套路径；迁移幂等但缺版本记录与回滚验证；`request_logs` 无请求关联 ID；计费、多实例协调、安全等存在高风险差距（详见 [p0 审计报告](../plan/phases/p0-audit-report.md)）。

阶段 1 的目标是建立后续所有重构的安全底座，而不是重写业务。以下六项决策确定阶段 0 → 阶段 1 的做法与边界，供后续阶段沿用。

## 决策

### 1. 不一次性重写，采用渐进式重构

- **决策**：保留现有功能与可运行路径，按 p1~p12 分阶段演进；阶段 1 只建基础（边界、配置/日志/Request ID/错误结构、迁移版本、测试与 CI、文档、备份、配置版本化、兼容基线），不在本阶段重写业务或迁移数据库到目标模型。
- **理由**：阶段 0 已确认现有功能清单与高风险点；一次性重写会丢失未覆盖行为、引入不可控回滚风险，违反实施计划第一章原则一/二与第十五章第 1、2 条。
- **后果**：短期内主备两套路径并存，由阶段 2/3/5/6 逐域收口；每阶段必须有验收证据后才能推进下一阶段（见 [进度看板](../plan/progress.md)）。

### 2. 渐进模块边界，不强制搬迁既有代码

- **决策**：
  - `internal/httpsrv` 可依赖 `internal/app`；`internal/app` 不得依赖 `internal/httpsrv`、`internal/install`。
  - `internal/config`、`mydb`、`redisclient`、`risk`、`password`、`observability` 为底层/支撑包，不得反向依赖 `app`、`httpsrv`、`install`。
  - `internal/install` 不得依赖 `httpsrv`；已有 `install → app`（仅 `app.RegisterValidatePassword` 1 处）登记为唯一例外，待密码策略校验下沉到 `internal/password` 后消除。
  - 不强制搬迁历史文件；规则约束新增与修改代码；新增 `internal/*` 顶层包先登记再落地；禁止内部包循环依赖。
  - 落地方式：`scripts/check-modules.sh` 静态扫描 + `scripts/build.sh` 第 3 步静态检查接入（违规即失败），规则与例外登记在 [modules.md](../architecture/modules.md)。
- **理由**：现有代码规模大（app 与 httpsrv 数百文件），强制搬迁风险高于收益；先把依赖方向与检查机制稳住，后续按域拆分才可持续。
- **后果**：`httpsrv` 内历史业务判断短期仍在，但新增逻辑不得继续加深耦合；检查脚本对明显反向依赖直接阻断。

### 3. 数据库迁移只增不改，补齐版本记录

- **决策**：
  - 迁移保持幂等与只增原则：新增表/列/索引，受控列属性修正（可空/长度），不 DROP/RENAME、不做无保护的大规模数据重写；失败不推进版本，下次启动重试。
  - 结构迁移以 `settings.schema_migration_version = 版本号:清单指纹` 为数据库权威标记，Redis 仅作加速缓存；`currentSchemaVersion` 单调递增，清单指纹兜底忘记 bump。
  - 新增 `schema_migrations(version, name, checksum, applied_at)` 记录已执行迁移版本（阶段 1 任务 6/7 继续完善语义与测试库重复执行/回滚验证）；阶段 1 起新表/新列（如 `request_logs.request_id`）走同一迁移清单。
  - 迁移在启动时执行；多实例过渡方案（独立 `-migrate` 或分布式锁）在阶段 10 前落地。
- **理由**：现有 `RunMigrations` 已具备幂等新增能力，但缺版本记录与回滚验证；只增不改可保证旧代码在回滚时忽略新结构，降低升级/回退风险。
- **后果**：涉及语义变更必须新增字段/表并双读验证，不能直接改旧列；需要回滚的迁移必须预先写清回滚方式与备份（见 [database/README.md](../database/README.md)、[backup-restore.md](../operations/backup-restore.md)）。

### 4. 统一错误码表沿用 `httpsrv/errcodes.go`，不另起第二套

- **决策**：对外错误码与 `error.type` 的唯一来源继续是 `internal/httpsrv/errcodes.go` 的 `errCodeTable`（`errCodeDoc{Code, Type, Msg}`）；用户端错误码文档通过 `apiErrorDocs()` 从同一张表生成；新增错误必须先登记真实产生点，再在调用点使用；`error.type` 与 HTTP 状态码语义一致，同一 type 不挂两个状态码。内部错误常量留在 `internal/app`，对外映射/登记集中在 `errCodeTable`，不新建第二份错误表。
- **理由**：阶段 0 审计发现历史上手写错误文档与代码必然漂移；当前登记制已统一两端，另起第二套会重新引入漂移。
- **后果**：新增/调整错误类型的成本是「先改表再改调用点」；删除或改写已公开 type 属重大变更，按 [version-compat.md](../architecture/version-compat.md) 走 ADR 与迁移窗口。

### 5. Request ID 入口透传并贯穿日志与请求记录

- **决策**：
  - 统一头名 `X-Request-Id`；入口中间件优先复用客户端传入的合法值（长度 8–64，仅 `[A-Za-z0-9._-]`），否则生成 32 位 hex；写入请求 `ctx` 并在响应头回写；所有入口（`/v1/*`、`/api/*` 等）统一经过中间件。
  - 工具集中在 `internal/observability`（生成/校验/中间件/ctx 读取、统一日志入口 `Log` 输出 `request_id=` 并过滤控制字符）；`app` 侧通过 `internal/app/logging_requestid_column.go` 保持同契约的 ctx 适配与列写入保护。
  - `request_logs` 新增 `request_id` 列与 `idx_request_id` 索引（`migrate_governance.go`）；日志与扣费流水按 request_id 关联。
- **理由**：排查需要把「客户端看到的一次请求」与日志、扣费流水串起来；阶段 0 确认 `request_logs` 无关联 ID、调试链路断点多。控制入口取值防止日志注入与存储放大。
- **后果**：客户端传入非法/超长 Request ID 会被丢弃并重新生成；未接入的调用点需逐步补齐，统一日志走 `observability.Log`（不再散写带外部输入的日志行）。

### 6. 配置版本化：带默认值与范围、按版本留痕、请求级快照

- **决策**：
  - 重要业务参数统一从 `settings` 读取并带默认值、合法范围（`internal/config/registry.go` 注册表 + `internal/app/settings_registry.go` 读取封装）；非法/越界回退默认值。
  - 新增 `config_versions(id, scope_type, scope_id, version, value_json, changed_by, changed_at, effective_at, rollback_ref)`：每次配置修改追加版本记录，覆盖全局/供应商/渠道/账号/模型/用户/APIKey/资源池/调度/计费/安全共 11 类作用范围；`ConfigVersionRecord`/`ConfigVersionLatest` 提供写入与查询。
  - 请求开始时获取一次配置快照并随请求传递，避免同一请求前后读到两套矛盾规则；支持校验、预览、回滚（表与记录函数已落地；运行期配置写入调用点、请求级快照与预览/回滚交互按阶段 1 任务 13 完整落地并验收）。
  - 安全边界、财务正确性、协议正确性不可被普通后台配置任意破坏。
- **理由**：实施计划 3.13 与原则七要求重要能力可配置、可追溯、可回滚；阶段 0 发现大量规则硬编码或配置无范围校验，且请求内多次读取可能不一致。
- **后果**：配置变更路径需写版本记录；新增配置项必须登记规格（默认值/范围）；历史请求可通过配置版本还原关键规则（阶段 6/8 随请求日志与审计补齐完整关联）。

## 备选方案

| 备选 | 未采用原因 |
|---|---|
| 阶段 1 一次性把 `app`/`httpsrv` 拆分为微服务或大规模搬迁目录 | 风险高、影响全部测试与线上行为，违背渐进原则与阶段 1 目标 |
| 新建独立错误码/错误包替换 `httpsrv/errcodes.go` | 会破坏现有用户端错误文档自动生成与已公开 `error.type` 兼容，产生第二套来源 |
| 引入版本化迁移工具或外部依赖 | 项目硬约束零外部依赖、离线可构建；现有幂等迁移 + 指纹机制可渐进增强 |
| 要求每个请求修改时同步落一版整份配置快照 | 请求内只需获取一次快照即可避免不一致；持久化逐请求快照成本高，先按配置版本记录 + 请求携带快照标识（任务 13 细化） |

## 兼容性与回滚

- API/错误码：本 ADR 不删除既有路由或已登记错误类型；新增字段/路由向后兼容。后续破坏性变更按 [version-compat.md](../architecture/version-compat.md) 走 ADR 与迁移窗口。
- 数据库：`schema_migrations`、`config_versions`、`request_logs.request_id` 均为只增变更，旧代码不读新列/表即可正常运行；回滚应用版本无需先回滚数据库结构（必要时可手工 DROP 新表/列，见备份文档）。
- 边界检查例外：`install → app` 为临时例外，清理后同步更新脚本与文档；不允许新增明显反向依赖例外。
- 回滚步骤：应用回退到上一验收版本；数据库按 [backup-restore.md](../operations/backup-restore.md) 备份与恢复；配置回滚优先用 `config_versions`/备份文件，不直接覆盖生产配置。
