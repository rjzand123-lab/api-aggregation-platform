# 架构决策记录（ADR）

> 对应阶段 1 任务 10（ADR 机制）。用于记录影响架构、数据、兼容性、安全或长期维护的关键决策，避免只能从提交历史或口头约定里推断「为什么这样设计」。

## 何时必须写 ADR

出现以下任一情况时，先写 ADR（状态至少为「已提议」并获确认），再改代码/迁移/配置：

- 调整模块边界、依赖方向，或新增 `internal/*` 顶层包/外部依赖；
- 改变对外/后台 API 契约、错误码语义、认证/授权/密钥体系；
- 数据库结构破坏性变更（删/改列或表、不可逆数据重写）或改变计费/余额/账务口径；
- 配置版本化/迁移版本机制、多实例/高可用方案、插件扩展机制；
- 兼容性策略变更或需要废弃旧接口；
- 其他难以回滚、影响范围跨多个模块的工程决策。

普通 bug 修复、内部重构（不改变外部契约与依赖方向）、文档/样式调整不需要单独立 ADR，可在提交说明或模块文档记录。

## 命名与状态

- 文件：`docs/adr/NNNN-kebab-case-title.md`（四位递增编号，不复用已删除编号）。
- 标题：`# ADR NNNN: <标题>`。
- 状态：`已提议` / `已接受` / `已废弃` / `被 ADR NNNN 替代`（变更状态时同步登记表与相关文档）。
- 新增 ADR 后在本文件登记表追加一行，并链接到受影响的架构/接口/数据库文档。

## 模板

```markdown
# ADR NNNN: <决策标题>

- 状态：已提议 / 已接受 / 已废弃 / 被 ADR NNNN 替代
- 日期：YYYY-MM-DD
- 关联：相关阶段文档、PR/提交、受影响代码路径

## 背景
当前问题/约束/触发事件；引用事实（审计报告、指标、事故、计划章节）。

## 决策
明确、可执行的结论；涉及边界/规则时写清适用范围。

## 后果
- 正向影响；
- 代价/风险/不承诺的内容；
- 后续任务/迁移/清理项（带阶段与责任范围）。

## 备选方案
考虑过但未采用的方案及原因。

## 兼容性与回滚
对 N-1 客户端/数据/接口的影响、迁移窗口、回滚方式（参见
docs/architecture/version-compat.md 与 docs/operations/backup-restore.md）。
```

## 登记表

| 编号 | 标题 | 状态 | 日期 | 关联 |
|---|---|---|---|---|
| [0001](0001-phase0-to-phase1-decisions.md) | 阶段 0 → 阶段 1 关键决策 | 已接受 | 2026-12-25 | [架构总览](../architecture/README.md)、[模块边界](../architecture/modules.md)、[数据库](../database/README.md)、[版本兼容](../architecture/version-compat.md)、[p1 文档](../plan/phases/p1-architecture-foundation.md) |
| [0002](0002-phase2-protocol-center.md) | 阶段 2A 协议中心关键决策 | 已接受 | 2026-12-25 | [架构总览](../architecture/README.md)、[模块边界](../architecture/modules.md)、[API 文档](../api/README.md)、[进度看板](../plan/progress.md)、[p2 文档](../plan/phases/p2-request-engine.md) |
| [0003](0003-phase3-model-center.md) | 阶段 3 模型中心与供应商账号体系关键决策 | 已接受 | 2026-12-25 | [模型中心](../architecture/model-center.md)、[模块边界](../architecture/modules.md)、[数据库](../database/README.md)、[API 文档](../api/README.md)、[进度看板](../plan/progress.md)、[p3 文档](../plan/phases/p3-model-provider.md) |
| [0004](0004-phase4-dispatch-session.md) | 阶段 4 智能调度与会话管理关键决策 | 已接受 | 2026-12-25 | [调度与会话](../architecture/dispatch-session.md)、[模块边界](../architecture/modules.md)、[数据库](../database/README.md)、[API 文档](../api/README.md)、[进度看板](../plan/progress.md)、[p4 文档](../plan/phases/p4-scheduler-session.md) |
| [0005](0005-phase5-context-center.md) | 阶段 5 上下文与思考参数中心化关键决策 | 已接受 | 2026-12-25 | [p5 文档](../plan/phases/p5-context.md)、[上下文中心](../architecture/context-center.md)、[模块边界](../architecture/modules.md)、[进度看板](../plan/progress.md) |
| [0006](0006-phase6-billing-v2.md) | 阶段 6 计费、账本与 TokenPlan 关键决策 | 已接受 | 2026-12-26 | [p6 文档](../plan/phases/p6-billing-tokenplan.md)、[模块边界](../architecture/modules.md)、[数据库](../database/README.md)、[进度看板](../plan/progress.md) |

| [0007](0007-phase7-security.md) | 阶段 7 用户权限、安全与风控关键决策 | 已接受 | 2026-12-26 | [p7 文档](../plan/phases/p7-security.md)、[模块边界](../architecture/modules.md)、[数据库](../database/README.md)、[进度看板](../plan/progress.md) |
| [0008](0008-phase8-observability.md) | 阶段 8 可观测性与监控日志关键决策 | 已接受 | 2026-12-26 | [p8 文档](../plan/phases/p8-observability.md)、[模块边界](../architecture/modules.md)、[数据库](../database/README.md)、[进度看板](../plan/progress.md) |
| [0009](0009-worker-admin.md) | 持久化任务与管理路由 | 实施中 | 2026-12-26 | [p9 文档](../plan/phases/p9-worker-admin.md)、[运维手册](../runbooks/worker.md) |
| [0010](0010-cluster.md) | 进程角色、共享会话与数据库迁移锁 | 本地实施 | 2026-12-26 | [看板](../plan/progress.md) |
| [0011](0011-extensions.md) | HTTP 插件与权限边界 | 本地实施 | 2026-12-26 | [看板](../plan/progress.md) |

> 当前登记 0001 至 0011。后续重大决策按编号追加。
