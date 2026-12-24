# 阶段 0：现状全面审计与基线建立（汇总报告）

> 依据：《aiapigo 企业级 AI API 网关平台 总体建设与分阶段重构总计划书》（`docs/plan/aiapigo-implementation-plan.md`）
> 性质：只读审计，未修改任何业务代码、数据库结构、生产配置
> 仓库：`/www/wwwroot/api.yiqion.cn`；知识库 project_id=`e03e49fd-70d3-4f18-807e-820071e7b186`
> 分项审计：项目结构、API 与请求链路、供应商渠道账号模型、调度与会话、上下文与思考参数、计费与 TokenPlan、用户权限安全、后台管理/日志/Worker/数据库，共 8 份

## 0. 审计范围与边界
- 当前为**单进程 Go 模块化单体**（module `aiapigo`，Go 1.27，零外部依赖），默认监听 `0.0.0.0:23188`。
- 部署：宝塔 Go 项目前台入口 `run.sh`；构建脚本 `scripts/build.sh`（`go vet` + 前端体检 + 全核编译，**只编译不重启**）。
- 数据层：MySQL + Redis；`proxy/` 为 mihomo 出站代理目录，不是入站 API。
- 工作区状态：23 处未提交改动；`docs/plan/aiapigo-master-plan.md` 与 `docs/plan/chapters/` 已被删除，仅保留《实施计划》合并版。

## 1. 当前架构报告
- **入口**：`cmd/aiapigo/main.go`（含 `-install`、`-maintenance` 分支）；未安装时仅启动安装向导。
- **代码体量**：`internal/app` 716 文件、`internal/httpsrv` 245 文件；测试文件 110 个（app 85 / httpsrv 17 / usergrant 8）。
- **四类顶层入口**：
  - `/v1/*` 数据面：`/v1/chat/completions`、`/v1/responses`、`/v1/messages`、`/v1/messages/count_tokens`、`/v1/models`、`/v1/user/balance`、`/v1/user/quota`（`internal/httpsrv/server.go:53-85,123-262`）。
  - `/api/user?route=...`（122 条）、`/api/admin?route=...`（246 条）、`/api/public?route=...`。
  - `/api/v1/auth/*`、`/api/v1/apps/*`（开发者认证平台，HMAC + nonce）。
  - 运维：`/healthz`、`/debug/sources`、`/install`、`/ui-scale.css`、静态托管（`user/`、`yqapi/`、`static/`）。
- **上游协议 11 种**：openai、anthropic、alipay + trae、kiro、workbuddy、gemini-cli、qoder、qwen-code、iflow、doubao。
- **中间件链**：`recoverPanic(debugCapture(securityHeaders(bodyLimit(mux))))`。

### 1.1 模块耦合与技术债初判
- `internal/app` 与 `internal/httpsrv` 体量巨大，职责边界弱；一个业务对象往往跨 3~5 个文件横切（如账号状态分散在 `source_keys`、`relay_account_state`、Redis `kcd/qcd` 与 `api_sources` 列）。
- 协议、模型、计费、调度均存在「主/备两套路径」并行实现，口径漂移风险高。

## 2. 现有功能清单（高层）
| 域 | 现状能力 | 证据 |
|---|---|---|
| 数据面协议 | OpenAI Chat / Responses、Anthropic Messages、count_tokens、models、balance、quota | `internal/httpsrv/server.go:53-85` |
| 上游协议适配 | 11 种协议大 switch；trae/qoder/workbuddy/kiro/doubao/gemini-cli/qwencode/iflow/alipay | `internal/app/upstream.go:137-271` |
| 渠道与账号 | 源 CRUD、密钥 CRUD/启停、凭据 AES-256-GCM 加密、账号级代理、签到/积分/探测 | `sourcemanage*.go`、`sourcekey_toggle.go`、`crypt.go` |
| 模型与别名 | `model_catalog`、`model_meta`、`model_aliases`、`model_map`、`abilities`、能力探测 | `models*.go`、`model_identity_resolve.go` |
| 调度与容错 | 选源、备源遍历、密钥轮询、冷却、400 修复链、上下文超限裁剪重试、会话粘性 | `selector.go`、`failover*.go`、`sessionroute*.go`、`failover_degrade.go` |
| 思考参数 | ThinkingIntent、多方言解析、渲染、预算表、能力探测、400 修复 | `thinking_intent.go`、`relay_think_tier.go`、`thinking_probe.go` |
| 计费 | 请求前余额门、响应后异步扣费、余额通道 + 额度包通道、峰谷/节假日/档位/跨档倍率、人工退款审核 | `billing*.go`、`logging.go`、`usergrant/` |
| 用户与订单 | 用户端全套 CRUD、额度包/月卡、签到、工单、商品、支付下单、退款申请 | `userapi*.go`、`userpay*.go`、`userrefund*.go` |
| 内容安全与风控 | `internal/risk`、内容审核、额度包自动暂停 | `risk/*.go`、`risk_preflight.go` |
| 运维 | 进程内定时任务、日志保留清理、mihomo 代理管理、调试日志、/healthz | `scheduler*.go`、`logretention.go`、`proxy.go` |

## 3. 数据库设计报告
- **表规模**：约 38+ 张（`schema_gen.go` 21 张 + `migrate*.go` 新增约 17 张）。
- **核心关系**：
```
users 1──n client_keys ─┬─ request_logs ─┬─ request_payload_parts
                        │                └─ n:1 api_sources ─1:n source_keys
users 1──n balance_logs ──(balance_log_id)→ balance_audit_logs
users 1──n usage_daily / usage_daily_model；usage_totals(单行累计)
users 1──n pay_orders ─1:1→ pay_deliver_records；pay_refunds
settings(全局KV)；rate_counters；abilities(model_name,channel_id)
```
- **迁移**：`RunMigrations` 幂等（表→列→索引→列属性），全成功写 `migrate:<sig>`；**缺版本记录表、回滚脚本，多实例启动存在并发 DDL 竞争**。
- **可追溯性**：`request_logs` 无 `request_id` 列；`balance_logs` 默认 15 天物理删除，长期账本 `balance_audit_logs` 不含模型调用消费。

## 4. 请求链路报告
```
客户端 → /v1 鉴权(API Key) → IP 快照 → 路由分发
  → handleChat: preflight/配额门 → 选源(SessionIdentity/绑定优先/auto)
  → v1Prepare(参数校验+思考处理+上下文闸门) → 占位日志
  → ProxyWithFailoverRaw: 主源 → 密钥轮询 → sendAndRepair(400修复/超限裁剪)
     → 失败切备源(重建请求) → 写响应(流式/非流式)
  → finishLog: 内存队列 → LogRequest + BillingCharge(异步扣费)
```
- `/v1/messages` 走独立链路，与 chat 多处不对称（无占位日志、走旧 `ProxyWithFailover`、无诊断袋写入）。

## 5. 风险与问题清单（按优先级）
### 高
1. **计费**：无预扣、消费无幂等键、扣费走进程内内存队列（崩溃丢单）、余额与流水不同事务、`balance_logs` 15 天清理导致无法长期对账、金额用 float64。
2. **多实例**：除 `relay_cron`/`coding_ref` 本地文件锁外，定时任务无跨实例互斥；admin 会话纯内存；密钥租约续期无 owner 校验、释放盲删。
3. **API 正确性**：Anthropic 上游响应侧缺转换；qoder/gemini/doubao 私有流绕过透支限额且 qoder/gemini 丢客户端协议转换；`protocol=anthropic` 上游丢 thinking 参数。
4. **上下文**：`ctxOverflowTrimRetry` 绕过 `context_trim_accept` 授权；3 套 Token 估算系数不一致且校准值未接入。
5. **安全**：无 RBAC、无 IP 白名单、无 Key 泄露/异常消费检测；`/healthz` 暴露 `db_name`；`debug.log` 有日志注入面；GET 签名无 nonce。

### 中
6. 调度：无真正负载均衡/权重（`abilities.weight` 死字段）、无标准熔断器（无半开探测）。
7. 数据模型：无独立供应商表、无统一模型注册中心；协议清单 4 份手工列表漂移。
8. 运维：Worker 无任务表/重试/死信/手动重跑；**告警完全缺失**（`payload_alert` 恒 nil）；DB 迁移无版本表。
9. `model_identity` 解析约 14 处未收口（仍直调 `SourceMapModel`）。

## 6. 功能迁移对照表
| 现有能力 | 迁移建议 |
|---|---|
| 渠道/账号 CRUD、源密钥加密 | 保留，补 provider 层与账号持久化身份 |
| 选源/会话粘性/冷却 | 保留机制，补负载均衡与熔断器 |
| 计费扣费 | 保留原子扣减，补预扣/幂等/账本/持久化队列 |
| TokenPlan 额度包 | 保留批次扣减，补套餐实体与逐笔明细 |
| 用户/密钥/源/订单管理 | 保留，补 RBAC 与操作审计 |
| 定时任务 | 保留任务实现，抽 Worker 框架与分布式锁 |
| 上下文裁剪 | 保留裁剪能力，接入授权开关并可见化 |
| 协议清单 | 合并为单一协议能力矩阵后再抽适配器接口 |

## 7. 目标架构差距表
| 目标（计划章节） | 差距等级 |
|---|---|
| 2.1 模块化单体 + 独立 Worker | 无独立 Worker，定时任务在进程内 |
| 3.1 协议注册机制（阶段 2） | 大 switch + 4 份手工清单 |
| 3.2 统一模型中心（阶段 3） | 目录半成品，无版本/能力归属映射 |
| 3.3 供应商/渠道/账号三层（阶段 3） | 缺 provider 层及并发/限速/权重列 |
| 3.4 智能调度（阶段 4） | 无权重/最少连接/轮询/熔断器/主动探活 |
| 3.5 会话粘性（阶段 4） | 有 Redis+Lua CAS，但账号层口径不一致、租约无 owner |
| 3.6/3.7 上下文与思考参数（阶段 5） | 裁剪未授权、估算器不统一、thinking 丢字段 |
| 3.8 计费中心（阶段 6） | 无预扣/结算/冲正/对账/价格版本 |
| 3.9 TokenPlan 中心（阶段 6） | 无套餐实体/权益分离/模拟定价 |
| 3.11/3.12 监控与日志（阶段 8） | 无 Request ID、无告警、指标聚合简单 |
| 3.15 Worker 与后台任务（阶段 9） | 无任务状态/重试/死信/手动重跑 |
| 3.14/阶段 7 安全与风控 | 缺 RBAC/IP 管理/泄露检测/并发控制 |
| 3.16/阶段 10 多实例高可用 | 存在多实例重复任务与内存状态 |

## 8. 分阶段任务拆分表（概览）
| 阶段 | 任务 | 依赖 |
|---|---|---|
| 1 | 模块边界、统一配置/日志/Request ID、迁移版本表、测试基线与 CI | 无 |
| 2 | 协议能力矩阵单一来源 → 统一请求引擎/内部消息结构 | 1 |
| 3 | 供应商/渠道/账号三层 + 统一模型注册与映射表 | 1 |
| 4 | 调度：负载均衡、熔断器、主动健康检查、多实例会话协调 | 3 |
| 5 | 上下文/Token 估算/思考参数中心化 + 裁剪授权与可见性 | 2 |
| 6 | 计费/账本/TokenPlan：预扣+结算+幂等+对账+价格版本+整数金额 | 1 |
| 7 | RBAC、IP 管理、异常消费/泄露检测、并发控制、安全测试 | 1 |
| 8 | 监控日志诊断：Request ID、指标分位、告警、脱敏 | 1 |
| 9 | Worker 框架 + 后台模块整合 | 1 |
| 10 | 单机/多实例高可用（分布式锁、会话共享、配置同步） | 4/8/9 |
| 11 | 插件与开放扩展 | 10 |
| 12 | 全面验收与长期维护体系 | 全部 |

## 9. 结论与下一步
- 阶段 0 完成。后续详细实施文档见 `docs/plan/phases/`（p1~p12）。
- 建议顺序：阶段 1 → 2 → 3 → 4 → 5 → 6 → 7 → 8 → 9 → 10 → 11 → 12，每个阶段独立验收后再进入下一阶段。
- 开工前需确认：当前 23 处未提交改动的归属与处理方式。
