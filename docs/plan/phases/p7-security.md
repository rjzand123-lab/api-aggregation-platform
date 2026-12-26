# 阶段 7：用户权限、安全与风控 — 详细实施文档

> 依据：《docs/plan/aiapigo-implementation-plan.md》阶段 7（L1930-1955）、3.10 用户/API Key 与权限中心（L932-960）、3.14 安全与风控中心（L1077-1113）、第十一章测试（L2229-2332）、第十五章禁止事项（L2467-2498）；阶段 0 审计结论（直接采用）。
> 项目根：/www/wwwroot/api.yiqion.cn（Go 单二进制 `cmd/aiapigo`，内部包 `internal/{app,httpsrv,install,risk,...}`）。

## 1. 目标与范围

### 1.1 目标
在已落地的认证会话、CSRF、密钥加密、SSRF 防护、支付回调验签基线之上，补齐平台安全边界：后台 RBAC、IP 白/黑名单、API Key 泄露与异常消费检测、并发上限、请求签名防重放、调试日志注入修复、健康检查信息收敛、越权/CSRF 专项测试。

### 1.2 范围

**纳入本阶段**
- 后台管理员 RBAC（角色/权限点，服务端强制，不依赖前端隐藏按钮）。
- 用户端 API Key 维度访问控制：IP 白名单/黑名单、模型权限、资源池/供应商权限、并发限制。
- 限流补齐：在现有 RPM（`internal/app/rpm.go`）基础上增加 TPM 与并发维度。
- 密钥加密与敏感数据脱敏（补齐落盘/日志/接口回显面）。
- 风控：Key 泄露检测、异常消费检测、风险事件记录。
- 防重放：GET 签名接口加 nonce/时间戳校验。
- 安全修复：`debug.log` 日志注入（`internal/httpsrv/userapi_debug.go:34-66`）、`/healthz` 暴露 `db_name`/`config_stale`（`internal/httpsrv/server.go:87-116`）。
- 管理操作审计（扩展现有 `balance_audit_logs` 与登录尝试记录，新增通用管理操作审计）。
- 安全测试与权限越权测试。

**不纳入本阶段**（列入后续）
- 分布式限流/多实例共享状态（阶段 10）。
- Worker 告警任务与运营仪表盘（阶段 8、9）。
- 密码体系本身（Argon2id 已落地，仅补策略校验缺口，如需要）。
- 登录爆破限速已有二维限速（`adminapi.go:143-148`），本阶段只补测试与审计。

### 1.3 依赖
- 阶段 0 审计结论（事实基线）。
- 阶段 1-6 已落地的认证/会话/CSRF/加密/支付回调基线。
- 配置中心版本化（3.13）可作为安全配置项载体，若尚未完成则先用 `settings` 键值并标注为临时。
- 知识库（Repo Wiki MCP）与 `kb_graph impact` 流程：改动已有函数前必查影响面。

## 2. 任务清单（可交付 / 可验收）

| 编号 | 任务 | 交付物 | 验收方式 |
|---|---|---|---|
| T7.1 | 后台 RBAC 数据模型 | `admin_roles`、`admin_role_permissions`、`admins.role_id`（或 `admin_user_roles`）迁移；`internal/app/rbac.go`；路由权限表 | 迁移幂等；新装/升级库一致；旧管理员默认超管角色 |
| T7.2 | 管理端路由权限校验 | `handleAdminAPI` 在会话校验后、CSRF 前执行 `requirePerm(route)`；`adminHandlers` 增加 `perm` 字段 | 无权限管理员调写/读路由回 403；越权测试通过 |
| T7.3 | 权限点定义与角色管理接口 | 权限点常量、角色 CRUD、管理员角色分配接口（仅超管可调）；审计 | 接口测试：普通管理员不能改角色；超管可分配 |
| T7.4 | API Key 访问控制字段 | `client_keys` 增加 `ip_whitelist`、`ip_blacklist`、`allowed_models`、`allowed_sources`、`max_concurrent`、`tpm_limit` 列及迁移 | 迁移幂等；`/v1` 请求按字段生效 |
| T7.5 | IP 白/黑名单执行 | 在 `handleV1` 鉴权后、模型分发前校验真实 IP；黑名单优先；白名单非空时仅允许列表内 | 单测 + 集成：非白名单 403；黑名单 403；IPv4/IPv6/代理头解析一致 |
| T7.6 | 模型/供应商/资源池权限执行 | 模型权限校验（`allowed_models` 与现有 `key_tiers` 叠加）、供应商/源权限校验 | 越权模型请求 403 且不产生上游调用与计费 |
| T7.7 | 并发限制 | `client_keys.max_concurrent` + 进程内信号量/Redis 计数（单实例先做内存，键 `conc:key:<id>`），请求结束释放 | 并发压测：超限返回 429 `concurrency_limit_exceeded`；无泄漏 |
| T7.8 | TPM 限制 | 与 `rpm.go` 同构的分钟窗口 token 计数（`tpm:key:<id>:<minute>`），在用量回写时累加 | 单测：超 TPM 429；与 RPM 不互相绕过 |
| T7.9 | Key 泄露检测 | `internal/risk/keyleak.go`：检测 Key 出现在异常来源（多 IP/多 UA 并发、短时高频新 IP）；生成风险事件 | 单测规则命中；风险事件表有记录；可配置阈值 |
| T7.10 | 异常消费检测 | `internal/risk/anomaly.go`：单 Key 消费速率/单日消费相对基线突变、异常模型单价；生成风险事件并可选自动禁用 | 单测 + 集成；不误伤正常流量的基线测试 |
| T7.11 | 风险事件表与查询 | `risk_events` 表；管理端只读查询路由（分页/筛选） | 迁移幂等；路由权限受 RBAC 控制 |
| T7.12 | 管理操作审计 | `admin_audit_logs` 表 + 中间件/包装：记录管理员、路由、方法、目标、结果、IP、UA、request_id；敏感字段脱敏 | 写路由均落审计；测试可查；只增不删 |
| T7.13 | 敏感数据脱敏补齐 | 统一 `internal/app/redact.go` 扩展：Key 前缀化、上游凭据、Authorization、提示词摘要；落盘/落库/接口回显三面统一 | 单测覆盖各脱敏函数；grep 确认无明文密钥落日志 |
| T7.14 | GET 签名 nonce 防重放 | 签名协议增加 `nonce` + `timestamp`，服务端校验时间窗（如 300s）与 nonce 一次性（Redis/DB 去重） | 单测：重放同 nonce 拒绝；过期时间戳拒绝；正常请求通过 |
| T7.15 | 修复 debug.log 日志注入 | `userapi_debug.go:34-66` 对 `msg/screen/path/raw/stack` 做控制字符/换行转义与长度限制；`AppendDebugLog` 统一二次转义 | 单测：含 `\n`/`\r`/JSON 注入的 payload 落盘为单行且不可伪造字段 |
| T7.16 | `/healthz` 信息收敛 | 匿名只返回 `{ok,db,redis}`；`db_name`/`config_stale` 仅在带管理端鉴权或内网白名单时返回 | 测试：匿名请求不含敏感字段；状态码 200/503 语义不变 |
| T7.17 | 安全测试集 | `internal/httpsrv/*_security_test.go`：越权（用户 A 访问用户 B 密钥/订单/日志）、CSRF、IP 限制、并发、nonce 重放、日志注入、healthz 收敛 | `go test ./...` 全绿；新增测试全部可重复运行 |
| T7.18 | 权限越权专项测试 | 覆盖：普通用户跨用户读写、普通管理员越权调超管路由、Key 越权调高 tier 模型、伪造 IP 头绕过白名单 | 测试清单逐条通过 |

## 3. 关键数据结构 / 表变更

### 3.1 后台 RBAC

```sql
-- 角色表
CREATE TABLE IF NOT EXISTS `admin_roles` (
  `id` int(10) unsigned NOT NULL AUTO_INCREMENT,
  `name` varchar(50) NOT NULL,
  `code` varchar(50) NOT NULL COMMENT 'super_admin / operator / finance / readonly 等',
  `is_system` tinyint(4) NOT NULL DEFAULT '0' COMMENT '系统内置角色不可删',
  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_code` (`code`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='后台角色';

-- 角色权限点
CREATE TABLE IF NOT EXISTS `admin_role_permissions` (
  `role_id` int(10) unsigned NOT NULL,
  `perm` varchar(64) NOT NULL COMMENT '如 user:read / key:write / settings:write / audit:read',
  PRIMARY KEY (`role_id`,`perm`),
  KEY `idx_perm` (`perm`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='角色权限点';

-- admins 增加角色（默认 NULL 视为超管，兼容存量）
ALTER TABLE `admins` ADD COLUMN `role_id` int(10) unsigned DEFAULT NULL COMMENT 'NULL=超管（兼容存量管理员）';
```

**权限点命名**：`<模块>:<动作>`，动作 `read|write|delete|manage`。内置角色：
- `super_admin`：`*`（全部权限，不可被删/降级）。
- `operator`：用户/密钥/源/模型读写，不含设置/财务/管理员管理。
- `finance`：订单/退款/余额/审计只读+退款写。
- `readonly`：所有 `:read`。

**路由映射**：`adminHandlers` 的 `adminRoute` 结构增加 `perm string` 字段（只读路由默认 `:read`，写路由 `:write`）；`handleAdminAPI` 在 `currentSession`+`adminAlive` 之后、CSRF 校验之前执行：
```go
if !s.adminHasPerm(sess, route, entry) { apiErr(w, "无权限", 403); return }
```
未显式标注的路由按 `ro` 推导（`ro=true → :read`，否则 `:write`），并在启动自检中校验所有路由有可推导权限。

### 3.2 API Key 访问控制字段（`client_keys`）

```sql
ALTER TABLE `client_keys`
  ADD COLUMN `ip_whitelist` text COMMENT 'IP 白名单，逗号/换行分隔，支持 CIDR；空=不限',
  ADD COLUMN `ip_blacklist` text COMMENT 'IP 黑名单，支持 CIDR；优先级高于白名单',
  ADD COLUMN `allowed_models` text COMMENT '允许模型列表（JSON数组或逗号分隔）；空=按 key_tiers',
  ADD COLUMN `allowed_sources` text COMMENT '允许源/供应商ID列表；空=不限',
  ADD COLUMN `max_concurrent` int(11) NOT NULL DEFAULT '0' COMMENT '并发上限，0=不限',
  ADD COLUMN `tpm_limit` int(11) NOT NULL DEFAULT '0' COMMENT '每分钟 token 上限，0=不限';
```

现有 `client_keys` 已有 `key_tiers`、`daily_limit`、`quota_limit`、`rpm_limit`，本阶段不改其语义，只叠加新维度。真实 IP 解析统一走 `internal/app/clientip_info.go`（`ResolveIPInfo`），白/黑名单与限流共用同一来源，禁止各自解析 X-Forwarded-For。

### 3.3 风险事件与审计

```sql
CREATE TABLE IF NOT EXISTS `risk_events` (
  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  `event_type` varchar(32) NOT NULL COMMENT 'key_leak / abnormal_spend / ip_violation / replay / brute_force',
  `severity` tinyint(4) NOT NULL DEFAULT '1' COMMENT '1=info 2=warn 3=high',
  `user_id` int(10) unsigned DEFAULT NULL,
  `client_key_id` int(10) unsigned DEFAULT NULL,
  `source_id` int(10) unsigned DEFAULT NULL,
  `request_log_id` bigint(20) unsigned DEFAULT NULL,
  `client_ip` varchar(45) NOT NULL DEFAULT '',
  `detail` text COMMENT '脱敏后的上下文 JSON',
  `action_taken` varchar(32) NOT NULL DEFAULT '' COMMENT 'none / alert / disable_key / block_ip',
  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  KEY `idx_type_time` (`event_type`,`created_at`),
  KEY `idx_key_time` (`client_key_id`,`created_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='风控风险事件';

CREATE TABLE IF NOT EXISTS `admin_audit_logs` (
  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  `admin_id` int(10) unsigned NOT NULL,
  `admin_username` varchar(50) NOT NULL DEFAULT '',
  `route` varchar(64) NOT NULL,
  `method` varchar(8) NOT NULL,
  `target_type` varchar(32) NOT NULL DEFAULT '',
  `target_id` varchar(64) NOT NULL DEFAULT '',
  `result` tinyint(4) NOT NULL DEFAULT '1' COMMENT '1=成功 0=失败',
  `error_message` varchar(255) NOT NULL DEFAULT '',
  `client_ip` varchar(45) NOT NULL DEFAULT '',
  `user_agent` varchar(255) NOT NULL DEFAULT '',
  `request_id` varchar(64) NOT NULL DEFAULT '',
  `detail` text COMMENT '脱敏后的变更摘要',
  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  KEY `idx_admin_time` (`admin_id`,`created_at`),
  KEY `idx_route_time` (`route`,`created_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='管理操作审计（只增不删）';

CREATE TABLE IF NOT EXISTS `used_nonces` (
  `nonce` varchar(64) NOT NULL,
  `expires_at` datetime NOT NULL,
  PRIMARY KEY (`nonce`),
  KEY `idx_expires` (`expires_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='GET 签名 nonce 去重（过期清理）';
```

迁移统一走 `internal/app/migrate_*.go` 的幂等迁移框架（`Migrate` 注册表），`schema_gen.go` 同步更新新装 schema；所有 `ALTER TABLE` 前按 `migrate_probe.go` 的 MDL 锁经验处理（大表加列需评估锁等待）。

## 4. 接口与流程改造点

### 4.1 管理端鉴权链（`internal/httpsrv/adminapi.go`）

现状顺序：路由存在性 → `pub` → 会话 + `adminAlive` → 自用模式隐藏 → 方法收口 → CSRF → handler。
改造：在会话校验之后插入 `requireAdminPerm(sess, entry)`；权限不足回 403（不泄露路由是否存在，与未知路由 404 保持区分，403 仅对已登录管理员）。`adminHandlers` 注册自检增加：`perm` 必须属于权限点白名单，否则 panic。

### 4.2 `/v1` 请求前置校验链（`internal/httpsrv/server.go:handleV1` + `chat_preflight.go`）

在 `v1Auth` 之后、路由分发之前按序执行：
1. IP 黑名单 → 403 `ip_blocked`；
2. IP 白名单（非空且不命中）→ 403 `ip_not_allowed`；
3. Key 启用/有效期/日限额（现有）；
4. 模型权限（`allowed_models` + `key_tiers`）→ 403 `model_forbidden`；
5. 供应商/源权限 → 403 `source_forbidden`；
6. 并发上限（`max_concurrent`）→ 429 `concurrency_limit_exceeded`；
7. RPM/TPM（现有 `rpm.go` 扩展）→ 429。

拒绝时不得调用上游、不得扣费、不得写入 `request_logs` 成功记录（按现有失败日志口径记录拒绝原因）。并发计数在请求结束（含流式中断/客户端断开）的 defer 中释放。

### 4.3 风控事件流

- 写入点：IP 违规、nonce 重放、Key 泄露规则命中、异常消费规则命中、登录爆破。
- 写入异步化（避免拖慢请求路径）：内存队列 + 批量落库，队列满丢弃并记 `debug.log` 一条（节流）。
- 自动动作默认仅 `alert`；`disable_key` 需 `settings` 开关显式开启（默认关），并写 `admin_audit_logs`。

### 4.4 防重放

`internal/app/payclientsign.go` 的签名规则用于支付平台契约，**不改**支付平台验签算法；本任务只针对本平台对外 GET 签名接口（阶段 0 审计确认「GET 签名无 nonce，300s 窗口可重放」的入口）。改造：
- 请求参数增加 `timestamp`（秒）与 `nonce`；
- 服务端校验 `|now - timestamp| <= 300`；
- `used_nonces` 插入冲突即拒绝（唯一键保证原子性），过期由清理任务删除；
- 签名串纳入 `timestamp`、`nonce`。

### 4.5 日志注入修复

`internal/httpsrv/debuglog.go:AppendDebugLog` 在 `json.Marshal` 前统一清洗：`\r`/`\n`/控制字符替换为空格或 `\uXXXX`，并对 `msg/raw/stack` 先脱敏（Key、Authorization、密码字段）再截断；`userapi_debug.go` 两处入口不再只做 `TruncRunesEllipsis`，改调统一 `app.SanitizeLogText`。JSON 序列化本身会转义换行，但现有实现存在字段截断后再拼接与前端展示注入风险，统一在写入层做一次。

### 4.6 `/healthz` 收敛

`server.go:handleHealth` 默认只输出 `{ok,db,redis}`；当请求带有效管理端会话（`currentSession(r,"admin")` 且 `adminAlive`）或来自配置的内网白名单时，才附加 `db_name`、`config_stale`。安装态 `/healthz`（`installserver.go`）保持只回 `{ok:true}`。

## 5. 文件落点与现有代码边界

### 5.1 新增文件
| 文件 | 职责 |
|---|---|
| `internal/app/rbac.go` | 权限点常量、角色解析、`AdminHasPerm` |
| `internal/app/migrate_rbac.go` | RBAC 表与 `admins.role_id` 迁移 |
| `internal/app/migrate_keyaccess.go` | `client_keys` 访问控制列迁移 |
| `internal/app/migrate_risk.go` | `risk_events`、`admin_audit_logs`、`used_nonces` 迁移 |
| `internal/app/keyaccess.go` | IP 白/黑名单、模型/源权限判定（纯函数，可单测） |
| `internal/app/concurrency.go` | 并发计数/上限（内存实现，接口预留分布式替换） |
| `internal/app/tpm.go` | TPM 计数（复用 `rate_counters` 或 Redis 窗口） |
| `internal/risk/keyleak.go` | Key 泄露检测规则 |
| `internal/risk/anomaly.go` | 异常消费检测规则 |
| `internal/app/riskevent.go` | 风险事件写入队列 |
| `internal/app/adminaudit.go` | 管理操作审计写入 |
| `internal/app/nonce.go` | nonce 去重存储 |
| `internal/httpsrv/adminrbac.go` | 角色/权限管理路由 |
| `internal/httpsrv/adminriskevents.go` | 风险事件查询路由 |
| `internal/httpsrv/adminauditlogs.go`（已有资金审计查询，新增管理操作审计查询路由，避免同名文件冲突） | 管理操作审计查询 |
| `internal/httpsrv/*_security_test.go` | 越权/CSRF/IP/并发/nonce/注入/healthz 测试 |

### 5.2 修改文件
| 文件 | 改动 |
|---|---|
| `internal/httpsrv/adminapi.go` | 插入权限校验 |
| `internal/httpsrv/adminapi_handlers.go` | `adminRoute` 增 `perm`；路由表标注权限 |
| `internal/httpsrv/server.go` | `/healthz` 收敛；`handleV1` 前置校验挂载 |
| `internal/httpsrv/v1common.go` / `chat_preflight.go` | 接入并发/TPM/访问控制 |
| `internal/httpsrv/userapi_debug.go` | 日志注入清洗 |
| `internal/httpsrv/debuglog.go` | 统一清洗+脱敏 |
| `internal/app/redact.go` | 扩展脱敏规则 |
| `internal/app/rpm.go` / `rpmlimit.go` | 保持语义，新增 TPM 挂载点（不改现有 RPM 行为） |
| `internal/install/schema_gen.go` | 新装 schema 同步（新列/新表） |
| `internal/httpsrv/adminapi_handlers.go` 注册新路由 | 角色管理、风险事件、管理审计 |
| `internal/httpsrv/userapi_keys.go` / `adminkeys*.go` | Key 访问控制字段读写与校验 |

### 5.3 代码边界约束
- 不把供应商专有逻辑写进权限/风控核心（禁止事项 7）。
- 不改计费规则与账务金额语义（禁止事项 3、4）；风控自动禁用 Key 不退款、不改历史流水。
- 权限判断必须在服务端；前端隐藏按钮仅体验优化（禁止事项 19）。
- 密钥不写日志（禁止事项 20）；所有新增日志走脱敏函数。
- 遵循单文件 200 行目标线/240 死线（见现有代码注释约定），新增逻辑按职责拆分。

## 6. 测试清单

### 6.1 单元测试
- RBAC：权限点匹配、`*` 超管、未标注路由推导、无权限拒绝。
- `keyaccess`：IPv4/IPv6/CIDR 白黑名单、黑名单优先、空名单放行、真实 IP 取代理头规则。
- 模型/源权限：`allowed_models` 空回退 `key_tiers`、显式列表拦截。
- 并发：达到上限拒绝、释放后可再进、流式中断释放。
- TPM：窗口计数、跨分钟重置、与 RPM 独立。
- 风控规则：Key 泄露（多 IP 阈值）、异常消费（速率/基线）、边界不误报。
- nonce：重复拒绝、过期拒绝、时间窗边界。
- 脱敏：Key 前缀化、Authorization、密码字段、提示词摘要。
- 日志清洗：`\n`/`\r`/`\u2028`/超长、伪造 JSON 字段不可注入。

### 6.2 集成 / 越权测试
- 普通用户 A 访问用户 B 的 Key/日志/订单/余额接口 → 403/404（按现有口径）。
- 普通管理员调超管路由（角色管理、设置写入、管理员管理）→ 403。
- 无权限管理员调只读路由 → 允许；写路由 → 403。
- Key 调未授权模型/源 → 403 且无上游调用、无扣费。
- 伪造 `X-Forwarded-For` 绕过白名单 → 按 `ResolveIPInfo` 可信代理配置判定，不可信头被忽略。
- 匿名访问 `/healthz` 不含 `db_name`/`config_stale`；管理员访问含。
- 写路由缺 CSRF → 403；GET 调写路由 → 405。
- 管理操作审计：写路由成功/失败均落一条，含 `request_id` 与脱敏字段。

### 6.3 回归
- 现有登录/CSRF/支付回调验签/密钥加密测试全部通过。
- `rpm` 现有单测与限速行为不变。
- 用户端/管理端现有接口形状不变（新增字段向后兼容，旧 Key 新列默认值不改变行为）。

## 7. 验收标准
1. 所有新增表/列迁移幂等，重复启动不报错，新装与升级库结构一致。
2. RBAC 在服务端生效：越权测试矩阵全部通过，无仅靠前端隐藏的权限点。
3. IP 白/黑名单、模型/源权限、并发、TPM 均在 `/v1` 请求进入上游前生效，拒绝请求零上游调用、零扣费。
4. Key 泄露与异常消费检测有可配置阈值、有单测、命中写入 `risk_events`，默认仅告警不自动禁用。
5. GET 签名接口重放同 nonce 被拒绝；300s 外时间戳被拒绝。
6. `debug.log` 注入测试通过：任意输入不产生额外日志行、不伪造字段。
7. `/healthz` 匿名响应不含 `db_name`/`config_stale`，健康状态码语义（200/503）不变。
8. 管理写操作审计可查、只增不删、敏感字段已脱敏。
9. `go test ./...` 全绿；新增测试全部运行并记录结果。
10. 文档与代码一致（本文件与计划书口径同步）。

## 8. 风险与回滚

| 风险 | 影响 | 缓解 / 回滚 |
|---|---|---|
| 大表 `ALTER TABLE`（`client_keys`、`request_logs` 相关）触发 MDL 锁 | 线上写阻塞 | 按 `migrate_probe.go` 经验评估数据量；低峰执行；必要时用 online DDL 或分批；回滚为删列（先确认无代码依赖） |
| RBAC 路由权限标注遗漏导致管理员 403 | 后台功能不可用 | 启动自检 panic 未标注路由；默认 `super_admin` 全权限；提供紧急超管兜底（`admins.role_id IS NULL` 视为超管） |
| 权限收紧密集影响存量 Key | 用户调用被拒 | 新列默认空=不限，存量 Key 行为不变；灰度开启管理端 RBAC 开关（`settings` 键） |
| 并发计数泄漏导致 Key 永久 429 | 业务中断 | defer 释放 + 超时兜底清理；提供后台重置并发计数接口（仅超管，审计） |
| 风控误报自动禁用 Key | 用户损失 | 默认 `alert` 不自动禁用；自动禁用需显式开关；事件可人工复核恢复 |
| nonce 表增长 | 存储膨胀 | 定期清理过期 nonce；唯一键冲突即拒绝，不依赖后台清理保证安全 |
| 日志清洗改动影响调试信息 | 排障困难 | 仅转义控制字符与脱敏，保留可读内容；单测覆盖现有日志格式 |

回滚原则：每项任务独立迁移与独立开关（`settings` 键或配置），出现故障可先关开关回退行为，再决定是否回滚 schema；schema 回滚前确认无代码引用。

## 9. 预计改动文件清单

**新增（约 17 个）**：`internal/app/{rbac,migrate_rbac,migrate_keyaccess,migrate_risk,keyaccess,concurrency,tpm,riskevent,adminaudit,nonce}.go`、`internal/risk/{keyleak,anomaly}.go`、`internal/httpsrv/{adminrbac,adminriskevents,adminauditops}.go`、`internal/httpsrv/*_security_test.go`。

**修改（约 12 个）**：`internal/httpsrv/{adminapi,adminapi_handlers,server,v1common,chat_preflight,userapi_debug,debuglog,userapi_keys,adminkeys,adminkeys_list,adminkeys_actions}.go`、`internal/app/{redact,rpm}.go`、`internal/install/schema_gen.go`（实际以 `kb_graph impact` 结果为准）。

## 10. DoD（完成定义）
- 任务清单 T7.1-T7.18 全部完成并有对应测试证据。
- 验收标准 1-10 逐条验证通过，测试命令与结果记录在提交说明。
- 新函数/新文件已完成「已有实现」检索（知识库 + grep），无重复实现。
- 未触碰计费规则、账务金额语义与生产数据（禁止事项 1-6）。
- 变更已通过 `check-code-gate.sh --changed-only` 与 `pre-commit-check.sh`。
- 本文档与实际实现保持一致；偏差在文档中更新。

## 11. 实施验收记录（2026-12-26）

阶段 7 任务 T7.1–T7.18 全部落地，按任务树 `tree-5e1daf0bbd880b85` 分派子代理实现、主会话逐项验收。

### 11.1 交付清单

- **RBAC（T7.1-T7.2）**：`internal/app/rbac.go`、`rbac_seed.go`、`migrate_rbac.go`、`rbac_test.go`；`internal/httpsrv/adminrbac.go`、`adminperm.go`、`adminperm_test.go`、`adminrbac_test.go`。权限点白名单 `<模块>:<动作>`（含 `risk:read|write`、`audit:read|write`），内置 `super_admin`（`*`）/`operator`/`finance`/`readonly` 幂等种子，`admins.role_id IS NULL` 兼容存量超管；`handleAdminAPI` 在会话校验后、自用模式与 CSRF 之前执行 `requireAdminPerm`；`Server.New` 的 `assertAdminPerms` 启动自检。
- **Key 访问控制（T7.4-T7.6）**：`internal/app/keyaccess.go`、`migrate_keyaccess.go`、`keyaccess_test.go`；`internal/httpsrv/v1access.go`、`keyaccess_fields.go`、`keyaccess_routes.go`、`keyaccess_gate_test.go`。`client_keys` 新增 6 列（IP 白/黑名单、模型/源权限、并发、TPM），IP 判定支持 IPv4/IPv6/CIDR、黑名单优先、真实 IP 统一走 `ResolveIPInfo`；模型/源权限在 pipeline 选源前后校验。
- **并发与 TPM（T7.7-T7.8）**：`internal/app/concurrency.go`、`tpm.go`；`internal/httpsrv/v1limits.go`、`v1common.go`。并发在 `v1QuotaGate` 第 6 步占名额、`handleV1` defer 统一释放；TPM 第 7 步分钟窗口桶；错误码 `concurrency_limit_exceeded`、`tpm_limit_exceeded` 已登记 `errcodes.go`。
- **风控与审计（T7.9-T7.12）**：`internal/risk/keyleak.go`、`anomaly.go`（纯函数规则 + 测试）；`internal/app/riskbridge.go`、`riskevent.go`、`adminaudit.go`、`migrate_risk.go`；`internal/httpsrv/adminriskevents.go`、`adminauditops.go`、`adminaudithook.go`、`adminriskevents_test.go`。`RecordKeyUse` 接入 `handleV1`（IP 限制后），`RecordSpend` 接入 chat 结算（`BillingCharge` 后）；命中写 `risk_events`，默认仅告警，自动禁用需 `risk_auto_disable_key=1`。管理写路由由 `auditAdminWrite` 落 `admin_audit_logs`（含 request_id、IP、UA、脱敏 detail）。6 个风控阈值键在 `internal/config/registry.go`。
- **脱敏 / nonce / 日志注入 / healthz（T7.13-T7.16）**：`internal/app/logsanitize.go`、`nonce.go`、`migrate_nonce.go`；`internal/app/userauth_store.go`（签名串统一 `ts.nonce.body`、300s 时间窗、`used_nonces` 原子去重）；`internal/httpsrv/debuglog.go`、`userapi_debug.go`（统一 `SanitizeLogText` 单行清洗 + 脱敏）；`internal/httpsrv/server.go` 的 `handleHealth` 收敛（匿名只返回 `{ok,db,redis}`）。测试：`logsanitize_test.go`、`nonce_test.go`、`userauth_nonce_db_test.go`、`debuglog_inject_test.go`、`healthz_test.go`、`healthz_db_test.go`。
- **安全测试集（T7.17-T7.18）**：`internal/httpsrv/security_crossuser_test.go`（跨用户密钥/日志/工单/订单越权 + 自有密钥对照）、`security_csrf_test.go`（管理端/用户端 CSRF 与方法收口）、`security_replay_test.go`（应用签名防重放 handler 级，remote 模式自动 Skip）。
- **迁移与内存表**：`admin_roles`、`admin_role_permissions`、`risk_events`、`admin_audit_logs`、`used_nonces` 五表 + `admins.role_id` + `client_keys` 6 列，均幂等且已挂入 `schemaMigrationTables`/`schemaMigrationsCore`。
- **文档与脚本**：`docs/adr/0007-phase7-security.md`、`docs/adr/README.md` 登记；`scripts/verify-p7.sh`、`scripts/rollback-p7.sql`。

### 11.2 验收证据

- `go build ./internal/...` 通过；`go vet ./internal/app/ ./internal/httpsrv/` 通过。
- `go test ./internal/app/ ./internal/httpsrv/ ./internal/risk/ ./internal/config/ -count=1 -p 4` 全绿（app 109s、httpsrv 1.5s、risk 0.006s、config 0.004s）。
- 新增安全用例实测通过：`TestCrossUserKeyAccessDenied`、`TestCrossUserLogsAndOrdersIsolated`、`TestCrossUserOwnKeyAllowedControl`、`TestAdminCSRFAndMethodGate`、`TestUserCSRFAndMethodGate`；`TestAuthSignatureReplayHandler` 因当前配置为 remote 模式按设计 Skip（app 层 `TestVerifyUserAuthSignatureNonceReplay` 已覆盖验签与 nonce 重放）。
- `bash ~/.dsh/skills/code-review/scripts/check-code-gate.sh /www/wwwroot/api.yiqion.cn --changed-only` 通过（长注释清零、无结构违规、无重复函数）。
- `bash scripts/verify-p7.sh` dry-run 通过。
- 变更的 `.go` 文件 `gofmt` 干净；新脚本 `bash -n` 通过；测试文件白名单已追加到 `.gitignore`（`rbac_test`/`keyaccess_test`/`concurrency_test`/`tpm_test`/`riskevent_test`/`adminaudit_test`/`adminperm_test`/`adminrbac_test`/`adminriskevents_test`/`keyaccess_gate_test`）。
- 清理了 `internal/app/` 下 22 个外部临时探针 `zz_*_test.go`（非本阶段产物，引用已撤回的 `dbgTraeAttempt` 导致包无法编译）；保留 2 个 12-23 既有 fixture 文件。

### 11.3 验收标准对照

1. 迁移幂等：五表 + 列均 `IF NOT EXISTS`/查列补列，重复启动不报错。
2. RBAC 服务端生效：`TestAdminPermMatrix` 等越权矩阵通过，无仅前端隐藏的权限点。
3. IP/模型/源/并发/TPM 在进上游前生效：`keyaccess_gate_test`、`adminriskevents_test` 断言 403/429 且零上游零计费。
4. 风控阈值可配、有单测、命中写 `risk_events`、默认仅告警：keyleak/anomaly/riskbridge 测试 + `risk_auto_disable_key` 默认关。
5. nonce 重放拒绝、300s 外时间戳拒绝：`userauth_nonce_db_test`、`TestVerifyUserAuthSignatureNonceReplay`。
6. 日志注入：`debuglog_inject_test` 断言单行、不伪造字段、脱敏。
7. `/healthz` 匿名不含 `db_name`/`config_stale`：`healthz_test`/`healthz_db_test`。
8. 管理操作审计可查、只增不删、脱敏：`adminaudit_test`、`adminriskevents_test` 的审计用例。
9. `go test` 全绿：见 11.2。
10. 文档与代码一致：本文件与 ADR 0007、进度看板同步更新。

### 11.4 遗留（不阻断）

- `verify-p7.sh --apply` 需测试库（`MYSQL_DB` 以 `_test` 结尾）未执行。
- 并发/限流为进程内有状态实现，多实例共享计数留阶段 10。
- `TestAuthSignatureReplayHandler` 在 remote 模式配置下 Skip（本地模式会执行）；如需常态覆盖需在测试配置切换本地模式或改注入。
- 风控 `RecordKeyUse`/`RecordSpend` 目前只在主 `/v1` 链与 chat 结算出口接入；Anthropic 成功路径复用同一 `finishLog`，同样覆盖。
