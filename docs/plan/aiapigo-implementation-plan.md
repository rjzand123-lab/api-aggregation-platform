# aiapigo 实施方案（总纲落地版）

- **文档性质**：项目实施方案（把《总体建设与分阶段重构总计划书》落到当前仓库的可执行版本）
- **状态**：待审阅（阶段 0 前置）
- **基准仓库**：`/www/wwwroot/api.yiqion.cn`
- **基准提交**：`e952e5b5`
- **编写日期**：2026-12-23
- **依据**：用户提供的《aiapigo 企业级 AI API 网关平台 总体建设与分阶段重构总计划书》+ 对当前仓库的只读盘点
- **约束**：本文档为方案，不代表已获准修改生产业务代码、数据库结构或生产配置

---

## 一、结论先行

1. 总纲可以作为项目长期目标，但**不能直接按它开始改代码**；必须先完成阶段 0 审计。
2. 当前仓库是**纯 Go、零外部依赖的单体**（`go.mod` 仅声明 `aiapigo` 自身），`internal/app` 已有 703 个 Go 文件（共 674 个文件条目），`internal/httpsrv` 有 245 个文件，107 个测试文件，DDL 20 张表；知识库 `wiki/` 已建立并含大量卡片。
3. 当前最核心的差距是：**代码全部堆在一个 `app` 包、没有独立 Worker 与迁移机制、领域边界未拆、文档体系只有 README 和零散 wiki**。因此阶段 0 的核心是基线建立与域级拆分设计，而不是重写。

---

## 二、对照总纲的现状速览

| 总纲要求 | 现状 | 差距处理方向 |
|---|---|---|
| 模块化单体 | `internal/app` 一个包 703 个 Go 文件 | 阶段 1 定边界，阶段 2+ 逐步抽出 domain 接口 |
| 独立 Worker | 无常驻 Worker，cron 在 app 内 | 阶段 9 拆 `cmd/worker` + 任务表 |
| MySQL + Redis | 手写协议驱动，零外部依赖 | 保留；补迁移版本管理 |
| 统一请求引擎 | `chat*.go`、`anthropic_*`、`responses_*` 分散 | 阶段 2 建内部请求/响应结构 |
| 模型中心 | `model_meta` / `model_catalog` / `model_aliases` | 阶段 3 补能力快照、价格版本 |
| 调度与会话 | `selector.go`、`session*.go` | 阶段 4 建策略注册、结构化决策日志 |
| 计费与账本 | `billing*`、`balance*`、`planpricing` | 阶段 6 建独立账本域、幂等与对账 |
| TokenPlan | `usergrant` / `userplan` 相关散落 | 阶段 6 归并权益与资源池 |
| 配置版本 | `settings` 表 + `config.json` | 阶段 1 加版本/快照/回滚 |
| 文档体系 | 仅 README + wiki | 阶段 1 建 `docs/{architecture,modules,adr,...}` |
| 测试基线 | 107 个测试文件，覆盖偏点状 | 阶段 0 建功能清单与回归基线 |
| 部署形态 | 单进程 `cmd/aiapigo` + `run.sh` | 阶段 9–10 拆 Worker、支持多实例 |

### 当前仓库事实（盘点证据）

- 顶层目录：`cmd/`、`internal/`、`scripts/`、`deploy/`、`docs/`、`wiki/`、`runtime/`、`static/`、`user/`、`yqapi/`、`proxy/`、`common/`、`bin/`、`tests` 相关目录。
- `cmd/` 当前只有 `aiapigo`（含 install / maintenance）与 `backfillsession`，无 `worker`、`migrate`。
- `internal/` 子包：`app`、`httpsrv`、`install`、`mydb`、`redisclient`、`password`、`config`、`risk`。
- 现有 DDL 表（20 张）：`users`、`admins`、`client_keys`、`api_sources`、`source_keys`、`request_logs`、`settings`、`balance_logs`、`model_meta`、`model_catalog`、`model_aliases`、`price_rules`、`redeem_codes`、`relay_account_state`、`user_checkins`、`user_registrations`、`usage_totals`、`rate_counters`、`request_payload_parts`、`abilities`。
- 现有测试：`*_test.go` 107 个；README 记录 `go test ./...` 已全绿。
- 知识库：`wiki/README.md`、`wiki/graph.json`、`wiki/manifest.json`、`wiki/knowledge/card/...`。
- 文档目录当前仅 `docs/register-machine.md`，缺总纲要求的 architecture / modules / adr / audit / migration 等体系。
- Git 远端：`gitee`、`github` 两个。
- 协议现状：已有 OpenAI Chat、Responses、Anthropic Messages；上游含 trae、workbuddy、kiro、qoder、qwen-code、iflow、gemini-cli 等反代协议。

---

## 三、可执行的分阶段方案（按仓库调整）

遵循总纲阶段 0→12，但**每个阶段必须先出实施文档、经项目负责人或主代理审核后再改代码**。关键调整：由于代码集中在 `internal/app`，阶段 2 与阶段 3 的抽离必须用**适配器模式包裹旧实现**，禁止一次性搬迁 700 个文件。

### 阶段 0：只读审计（当前待执行）

拆成 8 个只读子任务，可并行，均不得写文件：

| 子任务 | 范围 | 产出 |
|---|---|---|
| A 工程基础 | `go.mod`、`cmd/`、`run.sh`、`scripts/`、`internal/install` | 构建、部署、DDL 机制清单 |
| B 协议与 API | `internal/httpsrv` 的 v1 与 API 路由、`chat*`、`anthropic*`、`responses*` | 入站/出站协议矩阵、字段差异 |
| C 供应商/渠道/账号/模型 | `api_sources`、`source_keys`、`relay*`、`model_*` | 概念关系图与混用点 |
| D 调度/会话 | `selector`、`session`、`failover`、`cooldown` | 调度链路与策略现状 |
| E 上下文/思考参数 | `ctxcap*`、`prepare_thinking*`、`trae_effort*` | 预算、裁剪、优先级现状 |
| F 计费/TokenPlan | `billing*`、`balance*`、`planpricing`、`usergrant` | 资金流与一致性风险 |
| G 用户/权限/安全 | `userapi*`、`admin*`、`session`、`moderation`、`risk` | 鉴权、越权、密钥面清单 |
| H 后台/日志/监控/Worker | `admin*`、`logs`、`cron`、`runtime` | 任务与可观测性清单 |

统一交付到 `docs/audit/`（**先审阅后落盘**）：
`architecture-report.md`、`feature-inventory.md`、`db-relations.md`、`api-inventory.md`、`request-flow.md`、`scheduling-flow.md`、`billing-flow.md`、`issues-and-risks.md`、`migration-map.md`、`gap-analysis.md`、`task-breakdown.md`。

**阶段 0 验收**：功能清单覆盖现有约 98 条路由与 20 张表；每项功能标注“保留/改造/重设计/淘汰”及理由；禁止改动生产代码与表结构。

### 阶段 1：工程治理（第一版最小改动）

- 建 `docs/` 标准目录与 ADR 模板；建迁移机制（把现有 `schema_gen.go` 生成式 DDL 变为带版本号、可重复执行的 migration，不直接改生产表）。
- 统一 `Request ID`、错误结构、日志接口、配置读取与 Redis 访问入口。
- 把现有 `go test ./...` 固化为回归基线，补快照与契约测试。
- **不做**：不搬目录、不改计费、不改协议语义。

### 阶段 2～3：请求引擎与模型/供应商体系

- 新代码写进独立包（如 `internal/protocol`、`internal/modelcenter`），用适配器调用旧 `app` 实现；旧代码保持行为不变。
- 先统一内部请求/响应/Usage/错误结构，再把协议适配器逐个迁入。
- 模型中心补“能力快照 + 价格版本 + 实际模型记录”，解决同名模型不同能力问题。

### 阶段 4～5：调度会话、上下文与推理参数

- 调度输出结构化决策记录（候选、排除原因、最终策略）。
- 会话 ID 归一化写入共享状态（Redis），MySQL 持久化绑定。
- 上下文默认不裁剪；思考参数按“用户显式 > 策略 > 模型 > 管理员默认 > 上游默认”落成规则表并配专项测试。

### 阶段 6～8：计费账本、TokenPlan、安全、可观测

- 建独立账本域：预扣-结算-退款-冲正全走流水，金额用整数最小单位，幂等键落库。
- TokenPlan 与按量计费分域但共用价格引擎，提供模拟计算。
- 安全基线与审计在第一版就补：密钥脱敏、RBAC 服务端校验、限流、越权测试。

### 阶段 9～12：Worker、多实例、插件、验收

- `cmd/worker` 独立进程 + 任务表（状态/重试/租约/幂等），先迁健康检查、对账、清理三类。
- 单机不引入额外依赖；多实例依赖 MySQL 锁 + Redis 协调，保持同一套业务逻辑。
- 插件先用内部接口注册，外部走 HTTP/gRPC 并受认证/计费约束。
- 阶段 12 做全量回归、故障演练、备份恢复验证和文档一致性检查。

---

## 四、执行与协调规则（本项目强制约束）

- 主代理统一维护本方案和接口契约；子代理开工前必须先交调查、范围、风险、设计与测试方案，审核后才改代码。
- 子代理只改被分配的文件；核心公共结构（内部请求、计费账本、全局配置、迁移）禁止并行改。
- 每阶段门禁：代码检查 → 单元测试 → 集成测试 → 旧功能回归 → 文档/知识库更新 → 验收，才可进入下一阶段。
- 改任何已存在函数/方法前按全局规则跑 `kb_graph impact`，改完跑 `kb_changes impact`。
- 所有回合按 `code-review` 检查后提交，并推送到 `gitee`、`github` 两个远端。

---

## 五、待确认事项

请项目负责人确认二选一：

- **A（推荐）**：按本方案立即派子任务做阶段 0 只读审计，产出报告供审阅。
- **B**：先输出阶段 0 的 8 份子任务任务书（范围、产出、验收），确认任务书后再派子代理执行。
