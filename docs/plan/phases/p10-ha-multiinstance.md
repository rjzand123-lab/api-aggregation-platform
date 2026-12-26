# 阶段 10：单机、多实例与高可用 — 详细实施文档

> 依据：`docs/plan/aiapigo-implementation-plan.md` 3.16、第九章「阶段 10」、第十三章、第十四章。
> 前置：阶段 1（迁移版本表、统一配置、Request ID）、阶段 4（会话粘性、密钥租约、调度）、阶段 6（账单幂等）、阶段 8（监控告警）、阶段 9（Worker 任务中心与租约模型）。
> 项目根：`/www/wwwroot/api.yiqion.cn`（单进程 Go 服务，MySQL + Redis，宝塔面板托管）。
> 性质：实施文档；单机与多实例**共用同一套业务逻辑**，仅进程角色与状态存储不同。

---

## 1. 目标与范围

### 1.1 目标

让同一份程序在**单机模式**与**多实例模式**下都可靠运行：API 节点可横向扩展且无状态化；Worker 可独立运行并可重启；会话、限流、密钥租约、缓存、配置、任务在实例间一致；启动迁移不并发冲突；具备就绪探针、优雅关闭、滚动升级、备份恢复与故障演练能力。

### 1.2 范围（本阶段做）

| 编号 | 事项 | 对应计划任务 | 交付结果 |
|---|---|---|---|
| S10.1 | API 无状态化 | 1 | API 节点不持有会话、任务、调度、粘性状态等需要跨实例共享的可变状态 |
| S10.2 | Worker 独立运行 | 2 | `-mode=api\|worker\|all`，Worker 进程不接流量、按角色启停 |
| S10.3 | 共享会话状态 | 3 | 管理端/用户端会话落 Redis，cookie/CSRF 契约不变 |
| S10.4 | 分布式限流 | 4 | 限流计数/配额门 Redis 原子化 + DB/本地降级策略 |
| S10.5 | 分布式任务协调 | 5 | 复用阶段 9 领取/租约/幂等；多 Runner 并发验证 |
| S10.6 | 多实例配置同步 | 6 | `settings.version` + 版本轮询（≤2s 生效） |
| S10.7 | 优雅关闭 | 7 | 已有基础（`main.go:159-177`）补齐：就绪摘除、Worker drain、租约释放、队列落库 |
| S10.8 | 健康检查 | 8 | `/healthz` 存活、`/readyz` 就绪（DB/迁移版本/Redis 状态/Worker 心跳） |
| S10.9 | 滚动升级 | 9 | 一次一台、就绪后再切流量、N-1 兼容迁移策略 |
| S10.10 | 数据库连接池 | 10 | 可配置连接池、按实例数核算总连接、慢查询超时 |
| S10.11 | Redis 故障处理 | 11 | 超时/熔断/降级策略表、恢复自检、无 goroutine 泄漏 |
| S10.12 | 数据库备份 | 12 | 全量 + binlog、校验、保留策略、异地副本（可选） |
| S10.13 | 数据恢复 | 13 | 恢复脚本与恢复手册；RPO/RTO 目标与演练记录 |
| S10.14 | 故障演练 | 14 | 9 个必须验证场景的演练脚本与结论记录 |
| S10.15 | 压力测试 | 15 | 单实例基线、双实例扩展比、瓶颈定位 |
| S10.16 | 长时间运行测试 | 16 | ≥72h 稳定性测试（内存/goroutine/fd/连接/任务积压） |

### 1.3 不在本阶段范围

- 插件与外部扩展协议（阶段 11）。
- 计费/账务业务语义修改（阶段 6 已冻结）；本阶段只保证跨实例一致与幂等。
- 引入新基础设施（如独立配置中心、消息队列）；MySQL + Redis 足够。
- 多机房/跨地域容灾；本阶段目标为同机房多实例与可恢复备份。

### 1.4 依赖

- 阶段 9：`worker_jobs`/`worker_runs`、任务租约与幂等、`settings.version`、操作审计。
- 阶段 1：迁移版本表、统一配置加载、Request ID。
- 阶段 4/6：密钥租约与账单幂等在多实例下复用。
- 阶段 8：指标与告警通道（用于故障与熔断告警）。

---

## 2. 现状审计结论（本阶段必须解决）

| 编号 | 问题 | 证据 | 本阶段处理 |
|---|---|---|---|
| A1 | 管理端/用户端会话为纯内存 `map`，重启即失效、多实例互不共享 | `internal/httpsrv/session.go:26-48`（注释明确「多实例时需换 Redis」）、`server.go:19` | S10.3：会话存储接口化 + Redis 实现 |
| A2 | L1 缓存为进程内 `ttlCache`（模拟 APCu），写失效只作用于本实例 | `internal/app/app.go:24-25`；`internal/app/limit.go:14-53`（L1 5s → Redis 5s → DB）；`contentblock_cache.go` | S10.6：命名空间版本号 + 跨实例失效 |
| A3 | 定时任务多实例重复执行 | 审计结论；阶段 9 前的 `scheduler*.go`；阶段 9 已改 DB 领取 | S10.5：复用并实测，多 Runner 不重复 |
| A4 | 密钥租约无 owner 校验：续期/释放按 keyID 盲操作，可能释放他人租约 | `internal/app/sessionbind.go:165-220`（`klease:<keyID>` 值恒为 `1`，`KeyLeaseRelease` 直接删除）、`failover_keyskip.go:105-141` | S10.4：租约 owner token + compare-and-renew/delete |
| A5 | 迁移无版本表与并发锁，多实例同时启动可能并发 DDL | 审计结论；`cmd/aiapigo/main.go:79` 每个进程启动都 `RunMigrations()`；`internal/app/migrate.go` | S10.9：阶段 1 版本表 + MySQL advisory lock |
| A6 | 单进程承载 API + Worker，无法独立扩缩与单独重启 | `cmd/aiapigo/main.go:120-122,134` | S10.2：进程角色拆分 |
| A7 | 优雅退出只覆盖 HTTP 与计费队列，不涉及任务租约与就绪摘除 | `cmd/aiapigo/main.go:159-177` | S10.7 |
| A8 | `/healthz` 仅返回基础信息和 `db_name`，无就绪语义与 Worker 心跳 | `internal/httpsrv/server.go:57,111-114` | S10.8（`db_name` 暴露按阶段 8 脱敏） |
| A9 | 无限流/会话/租约的 Redis 故障降级策略与熔断 | 全仓 `Redis.*` 调用各自处理错误 | S10.11 统一策略与熔断 |
| A10 | 无备份/恢复脚本、无演练与长稳压测 | `scripts/` 仅有构建/烟测/审计类脚本；`deploy/` 仅一份文档 | S10.12~S10.16 |

---

## 3. 任务清单（可交付 / 可验收）

| 任务 | 交付物 | 验收 | 依赖 |
|---|---|---|---|
| T10.1 | 进程角色：`-mode=all\|api\|worker`、`-node-id`；API 模式不启 Runner，Worker 模式不起 HTTP | 三种模式启动日志与行为正确；默认 `all` 与现网单机一致；`-addr` 显式传入，空/0 报错退出 | 阶段 9 |
| T10.2 | 会话抽象：`SessionStore` 接口 + Redis 实现；cookie 格式、CSRF 校验、`delByUID` 语义不变 | 双实例测试：A 节点登录、B 节点识别同一会话；改密/登出后其他节点立即失效 | — |
| T10.3 | 密钥/账号租约 owner 化：`klease:<keyID>` 存 token，条件续期与条件释放 | 双请求并发：A 租约不被 B 释放；A 崩溃后 TTL 到期 B 可获取；续期不抢他人 | 阶段 4 |
| T10.4 | 分布式限流：Redis 原子计数（Lua 或等价原子命令）+ DB 降级 + 本地兜底；策略表 | 双实例并发请求下计数准确不超限；Redis 断开后按策略降级且恢复自动回切 | 阶段 6 配额门 |
| T10.5 | 任务多实例协调验证与加固（复用阶段 9） | 2/3 Runner 同时运行 30 分钟：每槽位恰一次，死信与重试正确 | 阶段 9 |
| T10.6 | 缓存版本机制：`cache:ver:<ns>`；写方 bump，读方 ≤1s 轮询失效；鉴权敏感命名空间 ≤2s | 双实例改源/改内容/封禁用户后，另一实例在时限内生效 | A2 |
| T10.7 | 配置同步：`settings.version` 轮询 + Worker 任务；配置文件指纹进就绪信息 | 双实例改配置后双方生效；未改配置不触发无谓重载 | 阶段 9 |
| T10.8 | 健康检查：`/healthz`（无依赖）、`/readyz`（DB ping、schema 版本、Redis 状态、Worker 心跳时效、关闭中返回 503） | 探针语义单测 + 集成测试（停 DB/Redis/Worker 的状态变化） | T10.1 |
| T10.9 | 优雅关闭补全：就绪置 503 → drain 窗口 → `http.Server.Shutdown` → Runner 停领/释放租约 → 计费队列 flush → 关 DB/Redis | 在途流式请求不被截断；在途任务不丢；重启后无重复副作用；压测下关闭耗时符合预期 | 阶段 9 |
| T10.10 | 迁移并发锁：`GET_LOCK('aiapigo:migrate:<db>', 60)` + 完成后版本校验 + N-1 兼容策略 | 多实例同时启动仅一次 DDL；失败快速退出；旧版本可读取新库 | 阶段 1 |
| T10.11 | 连接池配置：`db.pool_size`/conn lifetime、worker 独立池、容量核算表 | 配置生效；100 并发下无连接耗尽；慢查询有超时 | — |
| T10.12 | Redis 故障处理：超时、熔断（连续失败阈值/半开）、退避重连、降级策略表、指标 | 注入 Redis 断连：API Key 请求按策略降级；会话登录明确 503；恢复后 30s 内自愈 | T10.2,T10.4 |
| T10.13 | 备份脚本：全量（`--single-transaction`）+ binlog 归档 + sha256 + 保留策略 + 校验（临时库恢复 + 行数/账本校验和）；关键配置与 `.keys/enc.key` 离线备份 | 备份产物可校验；恢复演练通过；账本表校验和一致 | — |
| T10.14 | 恢复脚本/手册：全量恢复、按时间点恢复（binlog）、部分表恢复、配置/密钥恢复；Redis 重建策略 | 在隔离环境完成一次完整恢复并记录 RPO/RTO | T10.13 |
| T10.15 | 故障演练脚本与报告（9 场景） | 每个场景有操作、预期、实际结果与结论；问题闭环 | T10.8,T10.9,T10.12 |
| T10.16 | 压测工具与压测报告（stdlib 负载生成器 + mock 上游，或现成工具） | 单实例吞吐/p50/p95/p99/错误率；双实例扩展比 ≥1.5x（非瓶颈环节）；瓶颈有分析 | T10.11 |
| T10.17 | 长稳测试脚本与报告（≥72h） | 内存/goroutine/fd/连接数曲线稳定；无持续增长；任务无积压；恢复后正常 | T10.16 |
| T10.18 | 部署文档与多实例拓扑图：单机/多实例脚本、LB 健康检查路径、滚动升级步骤 | 按文档可在测试机搭起双实例 + Worker | T10.1,T10.6 |

---

## 4. 关键设计

### 4.1 运行形态与进程角色

```
单机模式： aiapigo -mode=all   -root <root> -addr <host:port>   （API + Worker + 内置调度）
多实例：   aiapigo -mode=api   -root <root> -addr <host:port>   × N（LB 后）
           aiapigo -mode=worker -root <root> -node-id <id>        （Worker 集群，可多副本）
```

- 端口规则：`-addr` 必须显式传且端口合法（空或 `0` 直接报错退出）；`run.sh` 已显式传入 `LISTEN_ADDR`。
- Worker 进程不监听 HTTP，不占用端口；其存活通过 `worker_nodes` 心跳表（Runner 每 15s upsert：`node_id`、`role`、`version`、`started_at`、`last_seen_at`、`in_flight`）与 `/readyz` 判定。
- 业务代码不做 `mode` 分支：`mode` 只决定启动哪些组件（HTTP Server / Runner）；两种形态调用同一套 app 逻辑。
- 单机与多实例唯一差异是状态存储位置（会话/限流/版本/租约在 Redis，任务在 DB），由接口实现选择，不在业务层分叉。

### 4.2 会话共享（S10.3）

- `internal/httpsrv/session.go` 抽 `SessionStore` 接口：`Create/Get/Touch/Delete/DeleteByUID`；现有内存实现保留用于测试/单机无 Redis 兜底（仅在配置明确允许时）。
- Redis 模型：
  - `sess:<id>` → JSON `{uid,name,csrf,last_active,kind}`，TTL = 空闲超时（与现回话一致，如 30 分钟，可配置）滑动续期；
  - `sess:uid:<kind>:<uid>` → 当前会话 id；登录时 Lua 原子替换并删除旧 `sess:<old>`（保留现「同账号同端后登录顶掉先登录」语义）；
  - `DeleteByUID` 删除索引与所有匹配会话（改密踢其它会话语义不变，`adminpassword.go:10`）。
- cookie 仍携带由现有 HMAC 机制签名的会话 id（`adminCookieName`/`userCookieName` 不变），CSRF 存于会话中。
- 故障策略：Redis 不可用 → 会话校验失败返回 503（`Retry-After`），**不降级为放行**；`/v1` 的 API Key 鉴权不依赖会话，继续服务（Key 封禁等一致性见 4.5）。
- 会话数据是短生命周期状态，丢失只要求重新登录；不写 MySQL。

### 4.3 密钥/账号租约 owner 化（S10.4）

现状 `klease:<keyID>` 值为 `1`，释放即 `DEL`；A 的请求超时后在 TTL 内释放可能删掉 B 的租约。
改造：

```go
// 值 = "<nodeID>:<requestID>:<rand>"，不落日志明文
KeyLeaseAcquire(keyID) (token string, ok bool)      // SET key token NX PX ttl
KeyLeaseRenew(keyID, token) bool                     // Lua: if GET==token then PEXPIRE
KeyLeaseRelease(keyID, token)                        // Lua: if GET==token then DEL
```

- 接口集中在 `internal/app/sessionbind.go`，调用方 `failover_keyskip.go:105-141` 改为持有 `token` 并 `defer release`；续期循环传 token，续期失败表示租约已被回收，应取消本地占用逻辑。
- 账号/会话粘性租约（审计提到的 `kcd`/`qcd` 等 Redis 状态）同样加 owner 校验，避免误删。
- Redis 不可用：租约视为「无法取得」，该密钥本轮跳过或按阶段 4 策略降级（不允许多节点同时独占使用同一密钥的硬约束由配置决定）；记指标与告警，不静默。
- `internal/redisclient` 若无 `EVAL` 封装，本阶段补最小 `Eval(script, keys, args)`（stdlib RESP 实现，无外部依赖）。

### 4.4 分布式限流（S10.4）

现状 `internal/app/limit.go`：`RateHit` 写 DB `rate_counters` upsert，读走 L1(5s) → Redis(5s) → DB；多实例下读缓存不一致导致短时超限。
设计（三类，单一入口）：

| 类别 | 主路径 | 降级 1 | 降级 2 | 失败策略 |
|---|---|---|---|---|
| API/密钥/用户 RPM 与日限额 | Redis 原子 `INCR`+首次 `PEXPIRE`（Lua 保证原子）；键含窗口周期 | DB `rate_counters` 原子 upsert（现路径） | 本地令牌桶（配额 × 50%） | 记录降级指标并告警；不静默放行无限额 |
| 登录/改密/重置密码/短信/邮件 | Redis 计数（跨实例一致） | DB 计数 | 本地内存计数 + 拒绝新尝试 | 认证类 fail-closed（返回 429/503），避免被撞库 |
| 上游密钥/账号级速率与并发 | 阶段 4 租约 + Redis 计数 | DB 原子更新 | 本地并发信号量 | 降级时保守（宁可少放不超用） |

- 周期结束写入 DB 用于日统计（`rate_counters` 仍可查）；读路径优先 Redis 计数；`ClientUsedToday` 的 L1/Redis 缓存改为版本化（见 4.5）。
- 原子性要求：检查与自增在同一 Lua 脚本内完成，避免「先读后加」竞态；脚本返回值同时给出是否超限与当前计数。
- 压测验收：双实例 200 并发打同一限流键，最终计数与允许量精确一致（无超发）。

### 4.5 L1 缓存与配置跨实例一致性（S10.6）

现状 `App.l1`（`ttlCache`）为进程内；写操作只清本实例。设计 `internal/cache`：

- 命名空间：`settings`、`content`、`models`、`abilities`、`sources`、`keys`、`users`、`authz` 等；每个命名空间一个 Redis 版本键 `cache:ver:<ns>`（整数，单调递增）。
- 读：本地缓存条目带命中时的版本号；本地版本每隔 1s（可配置）由后台 goroutine `MGET` 所有版本键刷新；版本变化即淘汰该命名空间本地条目。
- 写：业务写库成功后 bump 对应命名空间版本（`INCR`）；本实例立即清对应 L1，保证「本节点写后立即可读」。
- 安全敏感（用户封禁、API Key 删除/禁用、管理员权限变更、密钥凭据变更）：命名空间版本轮询周期 1s 且写入同步 bump；`/v1` 鉴权若本地命中缓存，必须校验版本新鲜度（≤2s SLO）。若要求更强即时性，可在鉴权路径读一次 Redis 版本（1 次 RTT），由配置 `auth.cache_mode=strict|economy` 决定，默认 `strict` 给鉴权关键项。
- Redis 不可用：L1 退化为短 TTL（默认 5s）并用 DB 读兜底；写操作仅清本实例并记录降级；告警提示其他实例可能延迟。
- 配置文件（`common/config.json`）保持启动只读；`/readyz` 暴露 `config_stale`（已有字段）；运行时可变项统一走 `settings`（阶段 9 schema）。

### 4.6 迁移版本与并发启动（S10.9）

- 阶段 1 提供 `schema_migrations` 版本表与迁移清单；本阶段在 `RunMigrations` 外层加 `GET_LOCK('aiapigo:migrate:<db名>', 60)`，持有期间执行迁移并写入版本，完成后 `RELEASE_LOCK`；其他实例等待锁后读取版本：
  - DB 版本 = 二进制需要的版本 → 正常启动；
  - DB 版本 > 二进制支持版本 → 拒绝启动并给出明确错误（防旧二进制写坏新结构）；
  - 等待锁超时 → 启动失败退出（由进程管理器重试），不得跳过迁移继续跑。
- 滚动升级兼容策略：所有 DDL 采用 expand/contract（新增可空/有默认值列、新表 → 双读双写或兼容读写 → 下个版本删除旧列）；一个发布版本内保证 N-1 二进制可运行。禁止破坏性 DDL 与不兼容列改名。
- 迁移失败处理：记录失败版本与错误，停止启动；修复后重试；迁移前自动备份（与 4.9 衔接）。

### 4.7 健康检查与就绪（S10.8）

| 端点 | 语义 | 检查内容 | 依赖故障时 |
|---|---|---|---|
| `/healthz` | 存活探针 | 进程可响应、未进入关闭流程 | 不查 DB/Redis；返回 200（关闭中返回 503） |
| `/readyz` | 就绪探针 | DB `Ping` + schema 版本匹配 + Redis 可用（降级时标注，不必然失败）+ Worker 心跳新鲜（当启用 Worker 时，超过 3 个心跳周期无心跳则不就绪）+ 关闭中 | 未就绪返回 503 + 原因列表（不含内部地址/库名等敏感信息，按阶段 8 脱敏） |

- 负载均衡以 `/readyz` 为健康检查路径，`/healthz` 仅用于进程存活判定；两者不互相替代。
- Worker 节点心跳：`worker_nodes.last_seen_at` 由 Runner 每 15s 更新；`/readyz` 查 `MAX(last_seen_at)`（只查一次轻量 SQL，缓存 ≤5s）。单机 `all` 模式同样写心跳，规则一致。

### 4.8 优雅关闭与滚动升级（S10.7/S10.9）

关闭顺序（在现有 `main.go:159-177` 基础上扩展）：

1. 就绪标志置为 draining（`/readyz` 返回 503），等待 `drain_delay`（默认 5s 或 LB 摘除时间）让负载均衡停止分流。
2. `http.Server.Shutdown(ctx)` 等待在途请求完成（长流式请求最多等到 `shutdown_timeout`，默认 20s，超时强制关闭；超时请求由客户端重试/账单幂等保障）。
3. Runner 停止领取新任务；等待在途任务至 `worker_drain_timeout`（默认 15s）；未完成的 run 按阶段 9 规则释放为 `pending`（attempt 回退）或待租约过期回收。
4. 关闭计费/日志异步队列（现有 `CloseBillingQueue`），确保已入队数据落库。
5. 关闭 DB 连接池、Redis 连接；写一条停机审计/运行日志。

滚动升级步骤：备份 → 部署新二进制（`bin/aiapigo` 原子替换，不自动重启）→ 逐台重启 API 节点（先摘流量或依赖 `/readyz`）→ 观察错误率/延迟/死信 → 升级 Worker（先停新领取、drain、再换版本）→ 全量验证；每步记录版本与时间。禁止一次性重启全部实例。

### 4.9 备份、恢复与灾难处理（S10.12/S10.13）

- **MySQL**：每日全量 `mysqldump --single-transaction --routines --triggers --events`（不锁业务表）→ gzip → sha256；开启 binlog 并每 15 分钟归档，实现时间点恢复；保留 7 日全量 + 4 周归档（按磁盘容量调整，配置化）。
- **完整性检查**：每次备份后用临时库恢复并校验：表数量、关键表行数范围、账本表（`balance_audit_logs`、`balance_logs`、`pay_orders`、`pay_deliver_records`）校验和、迁移版本表；失败即告警并标记该备份不可用。
- **恢复**：提供 `scripts/restore-mysql.sh <backup> [--to-time ...]`（全量 + binlog 回放）与手册；先在隔离库恢复并跑阶段 6 对账，通过后才切生产（由人工/DBA 在宝塔操作，脚本不自动切流）。
- **Redis**：仅存会话、限流计数、租约、缓存、版本号等可再生状态；不要求持久化恢复；丢失后的影响与自愈路径写入手册（会话需重登、限流计数从 DB 回落、租约 TTL 到期自动释放、缓存重填）。
- **关键配置与密钥**：`common/config.json`、`.keys/enc.key` 离线加密备份（0600，与数据库备份分开存放）；加密密钥丢失则上游凭据不可解，恢复手册必须包含密钥恢复步骤；严禁进入 git 或备份日志。
- **账本保护**：清理任务（阶段 9）执行前先确认已备份；长期账本表不做物理删除；恢复后先对账再开放流量。
- **应用版本回滚**：保留上一版本二进制与配置指纹；回滚依赖 N-1 兼容迁移策略；插件/配置通过管理端关闭开关回滚。
- 目标：RPO ≤ 15 分钟（依赖 binlog 归档；若未启用 binlog 则 RPO ≤ 24 小时，需在部署前确认），RTO ≤ 2 小时（含恢复校验与对账）。演练记录写入 `docs/runbooks/dr-drill.md`。

### 4.10 Redis / MySQL 故障处理（S10.11）

- Redis 客户端：连接/读写超时（已有 2s 超时），增加连续失败阈值熔断（如 5 次/10s 打开，30s 后半开），打开期间直接走降级路径，避免每请求耗 2s；恢复后自动半开探测。
- 各调用点按统一策略表处理（会话 fail-closed；限流 Redis→DB→本地；租约不可得降级；缓存读 DB；版本轮询保持旧值并告警），不得每处各自决定。
- MySQL：连接池上限、查询超时、`/readyz` 探活；数据库短暂不可用时请求返回 503 并 `Retry-After`，不 panic、不泄露错误细节；恢复后连接池自动重建。
- 禁止在故障路径上无界重试或堆积 goroutine；所有后台重试走 Worker 退避策略。

---

## 5. 流程改造点与现有代码边界

| 现有位置 | 改造 | 说明 |
|---|---|---|
| `cmd/aiapigo/main.go:20-35` | 新增 `-mode`、`-node-id`；`-addr` 空/0 校验 | 默认 `-mode=all` 兼容单机 |
| `cmd/aiapigo/main.go:120-122,134,159-177` | 按 mode 启动 Runner/HTTP；关闭流程按 4.8 扩展；写心跳 | 不动计费队列内部逻辑 |
| `internal/httpsrv/session.go:26-120` | 抽接口 + Redis 实现 + Lua 原子替换 | cookie 名/HMAC 格式不变；`adminpassword.go`、用户端会话读取调用方不改语义 |
| `internal/httpsrv/server.go:57,105-118` | `/healthz` 保留存活语义；新增 `/readyz`；脱敏 | `db_name` 等敏感字段去掉（阶段 8 已要求） |
| `internal/app/app.go:56-80` | 连接池可配置；初始化 cache/session 依赖 | DB pool 默认保持 24，按实例规划调整 |
| `internal/app/limit.go:14-63` | Redis 原子计数 + 降级路径 | `rate_counters` 保留为持久化与降级存储 |
| `internal/app/sessionbind.go:165-220`、`failover_keyskip.go:105-141` | 租约 token/owner 校验 | 阶段 4 粘性/冷却逻辑不变 |
| `internal/app/scheduler*` / `internal/worker` | 仅 Worker 模式或 all 模式启动 Runner；API 模式不启动 | 复用阶段 9，无新调度 |
| `internal/app/migrate.go`、`cmd/aiapigo/main.go:79` | 迁移加 advisory lock 与版本校验 | 依赖阶段 1 版本表 |
| `internal/redisclient` | 增加 EVAL 封装、熔断/半开 | 无外部依赖 |
| `run.sh` | 保持 API 启动（单机）；新增 Worker 启动脚本/说明 | 端口显式传参 |
| `internal/httpsrv/health.go`（或 server 内拆分） | 新就绪检查逻辑 | — |

---

## 6. 测试、必测场景与验收标准

### 6.1 单元测试

- 会话：`SessionStore` 接口契约测试（内存实现 + Redis 实现同一套用例：创建/读取/滑动过期/单会话顶替/按 UID 删除/CSRF）。
- 租约：获取/续期/释放的 owner 校验；并发竞态测试（A 续期失败、B 抢到后 A 释放无效）。
- 限流：原子计数脚本单元测试（阈值边界、窗口过期、计数与超限判定一致）；降级路径切换测试。
- 缓存版本：写入 bump、轮询失效、鉴权严格模式；版本号溢出/初始值。
- 迁移锁：锁名隔离不同库；超时与版本不兼容分支。
- 健康：`/readyz` 各依赖组合矩阵（表驱动单测）。

### 6.2 必须验证的场景（计划书硬性要求）

| # | 场景 | 操作 | 预期结果 | 验证方式 |
|---|---|---|---|---|
| 1 | 单实例 | `-mode=all` 启动 | 全部功能正常，与阶段 9 行为一致 | 烟测脚本 + 回归测试 |
| 2 | 双实例 | 2 × API + 1 × Worker + LB | 会话互通、限流一致、任务不重复、缓存 ≤2s 一致 | 自动化集成测试 |
| 3 | 多实例 | 3 × API + 2 × Worker | 同上；任一节点重启不影响整体；吞吐随节点扩展 | 压测 + 集成测试 |
| 4 | Worker 重启 | 执行中 SIGTERM 重启 Worker | 在途任务不丢、任务恢复执行；业务无重复副作用 | 故障注入脚本 |
| 5 | API 节点重启 | 压测中滚动重启一台 API | 就绪摘除生效、无 5xx（或仅 LB 预摘除窗口内）；会话不丢 | 压测 + LB 日志 |
| 6 | Redis 短暂不可用 | 停止 Redis 30s 后恢复 | API Key 请求按降级策略继续；登录明确 503；恢复后 30s 内自愈；无 goroutine 堆积 | 故障注入 + 指标 |
| 7 | 数据库短暂不可用 | 停止 MySQL 30s 后恢复 | 返回 503/Retry-After，不 panic、不泄露细节；恢复后连接池自愈；无数据错乱 | 故障注入 + 日志 |
| 8 | 上游大量失败 | mock 上游 50%+ 超时/5xx | 冷却/熔断/切源按阶段 4 生效；任务不积压到失控；告警触发 | mock 压测 |
| 9 | 网络异常 | 注入延迟/丢包/连接重置 | 超时分层生效、请求取消透传、凭据不泄露、无连接泄漏 | 网络故障注入（tc/iptables 于测试机） |

每个场景记录：操作步骤、观察指标、结果、发现的问题与修复、复测结论。

### 6.3 迁移与恢复测试

- 空库 → 最新版本；N-1 快照 → 最新版本；多实例同时启动（10 个进程并发）仅一次 DDL；迁移中途失败可重试。
- 备份 → 校验 → 恢复至隔离库 → 对账一致；按时间点恢复（全量 + binlog）恢复到指定时间，验证之后数据不存在；账本表校验和一致。
- 恢复演练记录含实际 RPO/RTO，与 4.9 目标对比。

### 6.4 压测与长稳

- 压测工具：`cmd/loadgen`（纯标准库：并发 API Key 请求、支持 SSE 流、固定/随机模型、统计 p50/p95/p99、错误分类）+ `cmd/mockupstream`（可配置延迟/错误率的模拟上游）。不引入第三方压测依赖。
- 场景：只读模型列表、非流式聊天、流式聊天、混合比例；分别测单实例与双实例；记录 CPU/内存/DB QPS/Redis QPS/连接数/GC。
- 基线建立：在固定硬件与配置下记录吞吐、延迟分位、错误率、资源占用，写入 `docs/perf/baseline-p10.md`；阶段 12 以同一基线做回归门禁。
- 长稳：≥72h 混合流量 + 周期任务运行；每小时采样内存、goroutine、fd、DB/Redis 连接数、任务积压与死信；结束时内存增长率 <5%（排除缓存预热）、无 fd/goroutine 持续增长、无任务积压。

### 6.5 验收清单

- [ ] 单机/双实例/多实例拓扑均可按文档启动并通过烟测。
- [ ] 会话共享、限流一致、缓存/配置同步、任务不重复均有自动化测试证据。
- [ ] 9 个必测场景全部演练并记录结果，P0/P1 问题清零。
- [ ] 备份可校验、可恢复；恢复演练达标或差距有明确说明与后续计划。
- [ ] 压测基线与长稳报告完成；滚动升级步骤经过一次完整演练。
- [ ] `go test ./...` 全绿；`check-code-gate.sh`、`pre-commit-check.sh` 通过。

---

## 7. 风险与回滚

| 风险 | 影响 | 缓解 |
|---|---|---|
| 会话迁移到 Redis 后 Redis 抖动 | 管理端/用户端登录不可用 | 明确 fail-closed 策略与 503；Redis 高可用（主从/哨兵）在部署层确认；监控告警；API Key 流量不受影响 |
| Lua 原子计数增加 Redis 压力 | Redis CPU 升高、延迟上升 | 键设计按窗口分桶，避免热 key；压测验证；必要时本地缓存只读结果；阈值可配 |
| 缓存版本轮询延迟 | 封禁/Key 删除在其他实例延迟 ≤2s | 鉴权严格模式直接读 Redis 版本；写路径同步 bump；指标监控版本延迟 |
| 租约 owner 改造破坏阶段 4 冷却/粘性语义 | 选源异常、请求失败 | 保持接口语义不变，仅新增 token 参数；阶段 4 回归测试全量复跑 |
| 迁移锁/版本校验导致启动失败 | 实例无法启动 | 提前在测试库演练；锁超时可重试；`/readyz` 与启动日志给出明确原因；回滚保留旧二进制 |
| 滚动升级跨版本不兼容 | 旧实例读写新结构出错 | expand/contract 强制评审；CI 加 schema N-1 兼容测试；禁止破坏性 DDL |
| 备份未验证/密钥丢失 | 无法恢复 | 备份后自动校验；定期恢复演练；密钥离线备份并双人保管；告警 |
| 单机 `all` 默认行为变化 | 现网异常 | 默认 `-mode=all` 且保持原启动参数兼容；发布前烟测 |
| Redis 熔断误判 | 正常请求被降级 | 半开探测与阈值可配；指标可观测；降级只对非关键路径 |
| 演练污染生产 | 数据丢失 | 演练只在隔离环境或只读/可恢复范围进行；生产操作需人工审批与备份 |

**回滚方法**：应用层全部通过旧二进制回退（保留 `bin/aiapigo` 上一版本）；新增表/列按 expand/contract 向后兼容；Redis 中新增的会话/版本/租约键为可再生态，回退后旧版本忽略它们或 TTL 自然过期；备份恢复作为数据层最终兜底。

---

## 8. 预计改动文件清单

**新增**
- `internal/httpsrv/sessionstore.go`（接口 + Redis 实现）、`sessionstore_test.go`、`health_ready.go`
- `internal/app/lease.go`（或改造 `sessionbind.go` 抽出）、`ratelimit_redis.go`、`cache_version.go`、`migrate_lock.go`、`worker_node.go`（心跳）及对应测试
- `internal/redisclient/eval.go`、`breaker.go`（若 redisclient 尚无）
- `cmd/loadgen/main.go`、`cmd/mockupstream/main.go`
- `scripts/backup-mysql.sh`、`scripts/verify-backup.sh`、`scripts/restore-mysql.sh`、`scripts/backup-keys.sh`、`scripts/drills/*.sh`、`scripts/run-worker.sh`
- `docs/runbooks/{ha-deploy,backup-restore,fault-drills,rolling-upgrade,redis-failure,database-failure}.md`
- `docs/perf/baseline-p10.md`、`docs/runbooks/dr-drill.md`

**修改**
- `cmd/aiapigo/main.go`（mode/node-id、启动组件、关闭顺序、心跳）
- `internal/app/app.go`（连接池配置、缓存/存储接线）
- `internal/app/limit.go`（限流主路径与降级）
- `internal/app/sessionbind.go`、`failover_keyskip.go`（租约 owner）
- `internal/app/migrate.go`（advisory lock、版本校验）
- `internal/httpsrv/session.go`（调用接口化）、`server.go`（`/healthz`、`/readyz`、脱敏）
- `internal/redisclient/*`（超时/熔断/Eval）
- `run.sh`（如需拆分/说明 Worker 启动方式）

**删除**
- Redis 不可用时的静默放行/吞错分支（改为统一策略）
- `/healthz` 中的 `db_name` 等敏感字段
- 内存会话作为生产默认存储的路径（仅保留测试/显式兜底配置）

---

## 9. 完成定义（DoD）

1. 同一二进制支持单机 `all` 与多实例 `api`+`worker`，业务逻辑不分叉；默认启动行为向后兼容。
2. 会话、密钥租约、限流、任务、缓存、配置在实例间达到本文规定的一致性时限，并有自动化测试。
3. 启动迁移具备并发锁与版本校验；滚动升级与 N-1 兼容策略经过一次完整演练。
4. `/healthz`、`/readyz`、优雅关闭、Redis/MySQL 故障降级策略落地并有故障注入验证。
5. 备份、校验、恢复脚本与手册可用，完成一次恢复演练并记录 RPO/RTO。
6. 9 个必测场景全部演练并通过；压测基线与 ≥72h 长稳报告完成。
7. `go test ./...` 与验收脚本全绿；文档、运维手册、演练记录更新并由主代理评审。

## 10. 本地实施与证据

2026-12-26，见 [ADR 0010](../../adr/0010-cluster.md)、[运行手册](../../runbooks/cluster.md) 和 [恢复手册](../../runbooks/dr-drill.md)。

- 实现 S10.1–11 的角色、Redis 会话、独占密钥租约、双维原子限流、Worker 协调、每节点缓存和配置轮询、退出摘流、就绪检查、连接池参数。沿用 Redis 客户端的超时和熔断。迁移串行执行并校验签名。修复此前静默跳过的 content_blocks 建表语法错误。
- 在 Alpine 快照执行单进程安装、两个 API 加一个 Worker 并发启动、两个 API 共用 CSRF、保持 Cookie 滚动重启一台、独立 Worker 不监听 HTTP、跨节点登录撤销、限流和租约隔离。脚本退出 0。`TestClusterAdmission` 用 48 个并发请求验证准入 10 个。`go test ./...` Windows 999 通过、135 跳过。`go vet`、模块检查与 Linux 构建通过。
- S10.12–16 的备份、校验、隔离恢复、长稳采样脚本已交付。快照备份恢复实测 10 秒。真实集群负载均衡、三 API 双 Worker 持续负载、N-1 版本、全链路依赖故障、网络注入、账本与 binlog 时点恢复、72 小时长稳仍需验收。QEMU 测时不可作为硬件基线。签到票据等进程内状态仍需单独验证。
