# 架构总览

> 基线：2026-12-25（阶段 1 架构基础 + 阶段 2A 协议中心基础）。本文描述**当前真实代码**的架构与演进方向；涉及尚未落地的能力会明确标注「阶段 N 计划」。
> 详细模块边界规则见 [modules.md](modules.md)，版本与兼容策略见 [version-compat.md](version-compat.md)，关键决策见 [ADR 索引](../adr/README.md)。

## 文档导航

| 文档 | 内容 |
|---|---|
| [modules.md](modules.md) | internal 包边界规则、当前依赖事实、例外登记、违规检查方式 |
| [model-center.md](model-center.md) | 阶段 3 模型中心与供应商账号体系：四层对象、7 张新表、能力键与快照、模型身份解析、别名收敛、账号字段语义（阶段 3 实现完成，验收演练/页面待补） |
| [version-compat.md](version-compat.md) | 构建身份、版本对象、N-1 兼容承诺、重大变更流程 |
| [../modules/README.md](../modules/README.md) | 模块文档索引与模块设计模板 |
| [../database/README.md](../database/README.md) | 表清单概览、迁移机制、schema_gen 生成方式 |
| [../api/README.md](../api/README.md) | 接口分组、路由代码位置、错误码与认证 |
| [../adr/README.md](../adr/README.md) | 架构决策记录（ADR）机制与登记表 |
| [../operations/backup-restore.md](../operations/backup-restore.md) | 备份、恢复与验证清单 |
| [../plan/progress.md](../plan/progress.md) | 分阶段进度看板 |
| [../plan/phases/p0-audit-report.md](../plan/phases/p0-audit-report.md) | 阶段 0 现状审计（架构、数据、风险事实来源） |

## 系统形态（当前事实）

- **单进程 Go 模块化单体**：module 名 `aiapigo`，零外部依赖（`go.mod` 仅自身）；`CGO_ENABLED=0` 构建静态二进制。
- **入口**：`cmd/aiapigo/main.go`，命令行参数 `-root`、`-addr`（端口必须由参数传入且非 0）、`-install`、`-maintenance` 等。
- **运行方式**：宝塔 Go 项目通过 `run.sh` 前台启动，默认监听 `0.0.0.0:23188`；`scripts/build.sh` 只编译、**不自动重启**，重启由用户在宝塔面板手动执行。
- **持久化**：MySQL 负责业务、账务、配置与审计数据（`internal/mydb` 手写协议客户端）；Redis 负责缓存与短期协调状态（`internal/redisclient` 手写 RESP 客户端），**不作为唯一财务数据源**。
- **敏感载体**：
  - `common/config.json`（权限 600）：数据库、Redis、出站代理、时区等运行配置，含明文连接密码，禁止进 git。
  - `.keys/enc.key`（权限 600，目录 700）：上游密钥字段加密主密钥（AES-256-GCM），丢失后加密的上游凭据不可恢复，必须与数据库一起备份。
- **HTTP 入口**：`internal/httpsrv/server.go` 的 `Server.Handler()` 注册全部路由并套统一中间件；静态页面与资源（`static/`、`user/`、`yqapi/`）由 staticHandler 托管。
- **安装**：未安装时仅提供 `/install` 安装向导或 `-install` 命令；DDL 基础表由生产结构生成（`internal/install/schema_gen.go`），增量表/列由启动迁移补齐。

## 包职责

| 包 | 路径 | 当前职责 |
|---|---|---|
| `cmd/aiapigo` | `cmd/aiapigo/` | 进程组装根：解析参数、加载配置、安装模式/维护模式分支、启动 HTTP 服务、调用启动迁移 |
| `internal/httpsrv` | `internal/httpsrv/` | HTTP 接入层：路由分发、鉴权/会话/CSRF、协议解析与响应成型、CORS、静态托管、错误信封 |
| `internal/app` | `internal/app/` | 业务核心：选源/故障转移/会话粘性、上游协议适配（`upstream_protocol_registry.go` 按协议名查分派表）、模型与参数处理、计费与额度、用户/订单/退款、后台任务等 |
| `internal/app/usergrant` | `internal/app/usergrant/` | `app` 域内子包：额度包/赠送批次的扣减与过期计算（只依赖 `config`、`mydb`） |
| `internal/proto` | `internal/proto/` | 阶段 2A 新增：协议中心纯数据/接口层——统一请求/响应/流式帧/错误结构与校验、协议能力注册表（`registry.go` 为唯一协议清单来源）；不依赖其他 internal 包 |
| `internal/proto/adapters` | `internal/proto/adapters/` | 阶段 2A 新增：入站协议适配器（`openai-chat`、`openai-responses`、`anthropic-messages`）与通用 SSE 编解码；只依赖 `proto` 与标准库，尚未接入 `httpsrv` 主链路（阶段 2B） |
| `internal/config` | `internal/config/` | 配置加载：`common/config.json` 优先、兼容只读旧 `config.php`，内容指纹与来源识别 |
| `internal/mydb` | `internal/mydb/` | 手写 MySQL 协议驱动与连接池（注入转义、UTF-8、并发） |
| `internal/redisclient` | `internal/redisclient/` | 手写 Redis RESP 客户端、前缀隔离、熔断 |
| `internal/risk` | `internal/risk/` | 内容安全与风控支撑（审核模型、命中处理等） |
| `internal/password` | `internal/password/` | 密码哈希与校验：Argon2id / bcrypt / blake2b，兼容存量哈希 |
| `internal/install` | `internal/install/` | 全新安装：建库、按生成 DDL 建表、初始化管理员、生成配置与安装锁 |
| `internal/observability` | `internal/observability/` | 阶段 1 新增：统一日志入口与 Request ID 生成/校验/中间件/ctx 透传工具（叶子包，不依赖其他 internal 包；已接入 `httpsrv` 入口） |

## 数据面请求链路（`/v1/*` 当前实现）

```
客户端（OpenAI/Anthropic/Responses 等协议）
  → internal/httpsrv/server.go Handler()
      中间件：observability.RequestIDMiddleware → recoverPanic → debugCapture → securityHeaders → bodyLimit → mux
  → handleV1（/v1 路由解析、CORS、v1Auth API Key 鉴权、来源 IP 快照；chat 路径把 Request ID 写入 app ctx）
  → 按路由分发：
      /v1/chat/completions、/v1/responses → handleChat（app 侧选源、参数准备、转发、写回、计费）
      /v1/messages、/v1/messages/count_tokens → Anthropic 链路
      /v1/models、/v1/user/balance、/v1/user/quota → 模型与余额查询
  → internal/app：选源/备源/密钥轮询、协议与思考参数处理、上下文处理、上游转发、日志与异步扣费
  → internal/mydb / redisclient / risk / app/usergrant
  → 响应返回客户端；日志与扣费信息异步落库（request_logs、balance_logs 等）
```

- 当前 `/v1/messages` 链路与 chat 链路在多处细节上尚不对称（见 [p0 审计报告](../plan/phases/p0-audit-report.md) 第 4 节），属于后续请求引擎阶段（阶段 2）收口范围。
- 阶段 2B 进行中（统一流水线方向）：客户端协议 → 入站适配器（`internal/proto/adapters`）解析为 `proto.Request` → 上游分派注册表（`internal/app/upstream_protocol_registry.go` 的 `upstreamBuildHandlers`）构建上游请求 → 上游响应/流式帧归一化为 `proto.Response`/`proto.StreamFrame` → 入站适配器按客户端协议编码；错误统一为 `proto.Error` 后按入站协议输出形状（`httpsrv/protocol_error.go` 当前已覆盖 413）。协议清单单一来源为 `internal/proto/registry.go`；入站适配器与统一流水线尚未接入 `httpsrv` 主链路，阶段 2B 完成。
- Request ID（`X-Request-Id`）：`httpsrv/server.go` 的 `Handler()` 最外层已套 `observability.RequestIDMiddleware`（生成/复用合法 ID、写入 ctx、回写响应头）；`chat.go` 把 ID 转入 app ctx，`internal/app/logging_requestid_column.go` 负责 ctx 适配与列写入保护；`request_logs.request_id` 列与 `idx_request_id` 索引由 `internal/app/migrate_governance.go` 迁移新增。统一日志入口（`observability.Log`）在关键路径的覆盖按阶段 1 任务 3/4 继续验收（详见 [p1 文档](../plan/phases/p1-architecture-foundation.md) 与 [ADR 0001](../adr/0001-phase0-to-phase1-decisions.md)）。

## 依赖方向与边界

依赖只能从上往下，低层不得反向依赖高层：

```
cmd/aiapigo（组装根，可依赖全部 internal 包）
  ├──> internal/httpsrv ──> internal/app ──> config / mydb / redisclient / risk / app/usergrant
  │          │                  ├──> proto（阶段 2A 起：协议注册表派生与上游分派对齐）
  │          │                  └──> observability（阶段 1 起横切工具）
  │          ├──> config / mydb / redisclient / risk / password
  │          ├──> install
  │          └──> observability
  ├──> internal/proto/adapters ──> internal/proto
  ├──> internal/install ──> config / mydb / password（+ 已登记例外：app）
  └──> internal/app / config / password
```

- `httpsrv` 可依赖 `app`；`app` **不**依赖 `httpsrv`。
- `proto` 为纯数据/接口层，不依赖 `app`、`httpsrv`、`install`；`adapters` 只依赖 `proto` 与标准库；`httpsrv` 依赖 `proto` 属阶段 2B 接入方向（当前尚未 import）。`scripts/check-modules.sh` 尚未登记 proto 反向依赖规则，缺口见 [modules.md](modules.md) 第 3 节。
- `config`、`mydb`、`redisclient`、`risk`、`password`、`observability` 为支撑/底层包，不依赖 `app`、`httpsrv`、`install`。
- `install` 不依赖 `httpsrv`；当前有唯一已登记例外 `install → app`（`internal/install/install.go` 复用 `app.RegisterValidatePassword`），详见 [modules.md](modules.md)「例外登记」。
- 禁止内部包之间形成 import 环。
- 规则、扫描方式与例外管理见 [modules.md](modules.md)；`bash scripts/check-modules.sh` 可随时扫描，已接入 `scripts/build.sh` 第 3 步静态检查。

## 渐进演进原则

1. **不一次性重写**：阶段 0 审计已确认现有功能与风险，重构按 p1~p12 分阶段推进，先建安全底座，再逐域收口。
2. **不强制搬迁现有代码**：边界规则约束新增与修改的代码；既有大文件按所属业务域留在原处，在阶段 2+ 按领域逐步拆分，不做一次性大搬家。
3. **新能力先登记再落地**：新增 `internal/*` 包、跨层依赖或对外/对内协议变更，先在模块文档/ADR 登记，再改代码。
4. **数据只增不改**：数据库迁移遵循幂等、只增表/列/索引原则，见 [database/README.md](../database/README.md)。
5. **决策留痕**：架构边界、错误码体系、Request ID、配置版本化、迁移方向等关键决策记录在 [docs/adr](../adr/README.md)，不靠口头约定。
