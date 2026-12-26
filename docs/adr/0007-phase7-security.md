# ADR 0007: 阶段 7 用户权限、安全与风控关键决策

- 状态：已接受
- 日期：2026-12-26
- 关联：[p7 文档](../plan/phases/p7-security.md)、[进度看板](../plan/progress.md)、[模块边界](../architecture/modules.md)、[数据库](../database/README.md)

## 背景

阶段 0 审计确认的安全缺口：后台管理端只有登录态没有权限粒度（任何管理员能调所有路由）；API Key 无 IP/模型/源访问控制，无并发与 TPM 维度限流；无 Key 泄露与异常消费检测；无管理操作审计；`debug.log` 存在日志注入风险；`/healthz` 匿名暴露 `db_name` 与 `config_stale`；GET 签名无 nonce，300s 窗口内可重放。

阶段 7 目标是在既有登录/CSRF/密钥加密/支付回调验签基线上补齐服务端安全边界，全部权限判断在服务端强制，不依赖前端隐藏按钮。

## 决策

1. **RBAC 权限点白名单（`internal/app/rbac.go` + `rbac_seed.go`）**：权限点命名 `<模块>:<动作>`，白名单 `AdminPermissionCodes` 为唯一权威；角色权限表里的脏值永不匹配。`admins.role_id IS NULL` 视为超管（兼容存量管理员，升级零风险）。内置四角色 `super_admin`（`*`）/`operator`/`finance`/`readonly` 由 `EnsureBuiltinRoles` 幂等种子，已存在角色不覆盖人工权限。路由→权限点由 `PermForRoute(route, ro)` 按模块组归并推导（`ro=true → :read`，否则 `:write`），推不出的权限点返回空串由启动自检 panic 拦住。
2. **管理端鉴权链（`internal/httpsrv/adminapi.go` + `adminperm.go`）**：`adminRoute` 增加 `perm` 字段与 `permCode(route)`；`handleAdminAPI` 在 `currentSession + adminAlive` 之后、自用模式隐藏/方法收口/CSRF 之前插入 `requireAdminPerm`；无权限 403（仅对已登录管理员，未知路由仍 404 不泄露存在性）。`Server.New` 调用 `assertAdminPerms()` 启动自检。角色/权限管理路由（`adminrbac.go`）仅超管可调（`admin:manage`），最后一个超管不可降级。
3. **API Key 访问控制（`internal/app/keyaccess.go` + `migrate_keyaccess.go`）**：`client_keys` 补 6 列（`ip_whitelist`/`ip_blacklist`/`allowed_models`/`allowed_sources`/`max_concurrent`/`tpm_limit`，默认空/0=不限，存量 Key 行为不变）。IP 判定支持 IPv4/IPv6/CIDR、黑名单优先、白名单空=不限；模型权限空则回退现有 `key_tiers`；源权限按 `api_sources.id`。真实 IP 统一走 `ResolveIPInfo`，禁止各自解析 X-Forwarded-For。
4. **`/v1` 前置校验链（`server.go` + `v1access.go` + `v1limits.go` + `v1common.go`）**：顺序为 `v1Auth` → 1 IP 黑名单 → 2 IP 白名单（`handleV1` 分发前）→ 3 既有日限/RPM/余额 → 4 模型权限（pipeline 记账前 + 选源后复查）→ 5 源权限（选源后）→ 6 并发上限 → 7 RPM/TPM。拒绝返回 403/429（`ip_blocked`/`ip_not_allowed`/`model_forbidden`/`source_forbidden`/`concurrency_limit_exceeded`/`tpm_limit_exceeded`），零上游调用、零计费、不写成功 `request_logs`。
5. **并发与 TPM（`internal/app/concurrency.go` + `tpm.go`）**：并发为进程内信号量（键语义 `conc:key:<id>`），`AcquireKey` 占名额、`handleV1` 的 `defer v1ConcurrencyRelease` 在请求结束（含流式中断/客户端断开）释放，无泄漏；TPM 为分钟窗口桶（`tpm:key:<id>:<minute>`），与 RPM 独立、不互相绕过。
6. **风控检测（`internal/risk/keyleak.go` + `anomaly.go` + `internal/app/riskbridge.go`）**：Key 泄露规则（多 IP / IP+UA 并发 / 短时新 IP / 多 UA）与异常消费规则（消费速率 / 日消费突变 / 异常单价）均为纯函数、可配置阈值（`risk_*` 设置键，0=关闭该规则）、冷启动不误报、IP/UA 归一防误报。`RecordKeyUse`（`handleV1` 鉴权后）与 `RecordSpend`（chat 结算后）喂入内存事实表，命中写 `risk_events`（detail 脱敏，仅规则/计数/倍数），默认仅 `alert`，自动禁用 Key 需 `risk_auto_disable_key=1`。
7. **风险事件与管理审计（`riskevent.go` + `adminaudit.go` + `migrate_risk.go`）**：`risk_events` 异步批量落库队列，队列满丢弃并节流记 debug.log；`admin_audit_logs` 记录管理写路由（成功/失败均落一条，含 request_id、IP、UA、脱敏 detail），只增不删；`adminriskevents.go`/`adminauditops.go` 提供只读分页筛选查询路由。
8. **脱敏与日志注入（`internal/app/logsanitize.go` + `internal/httpsrv/debuglog.go` + `userapi_debug.go`）**：统一 `SanitizeLogText`/`RedactKey`/`RedactAuthorization`/`RedactHeaders`/`RedactMap`/`RedactText`；`AppendDebugLog` 在写入前统一清洗（控制字符/换行/u2028 转义、脱敏、长度限制），用户端 `debug_logic`/`debug_report` 两入口走同一清洗；任意输入落盘为单行、不伪造字段。
9. **GET 签名 nonce 防重放（`internal/app/nonce.go` + `migrate_nonce.go` + `userauth_store.go`）**：`userAuthSignature` 统一为 `ts.nonce.body`（GET/POST 同一口径，nonce 必填），`verifySigTimeAndNonce` 校验 300s 时间窗与 nonce 形态，`ConsumeNonce` 以 `used_nonces` 主键冲突原子去重（过期清理）；`payclientsign.go` 支付平台契约不改。
10. **`/healthz` 信息收敛（`internal/httpsrv/server.go`）**：匿名只返回 `{ok,db,redis}`；`db_name`/`config_stale` 仅在带有效管理端会话或内网白名单（loopback/私有网段）时返回；200/503 语义不变。
11. **迁移只增不改**：新增 `admin_roles`/`admin_role_permissions`/`risk_events`/`admin_audit_logs`/`used_nonces` 五表与 `admins.role_id`、`client_keys` 6 列；表清单 `init()` 追加 `schemaMigrationTables`、列追加 `schemaMigrationsCore`，均幂等。

## 后果

- 正向：管理端权限服务端强制；Key 维度 IP/模型/源/并发/TPM 全在 `/v1` 进上游前生效；风控可配置且有事件落库；管理写操作可审计；日志注入与 `/healthz` 泄露收敛；签名可防重放；新增单测与越权测试矩阵常驻。
- 代价/风险：RBAC 路由标注遗漏会启动 panic（由自检强制兜底）；`client_keys` 加列需评估 MDL 锁（低峰执行）；并发为进程内实现，多实例共享计数留阶段 10；TokenPlan/风控自动动作默认仅告警，自动禁用需显式开关。
- 后续：分布式并发/限流共享状态（阶段 10）；管理端页面 RBAC 菜单按权限渲染；`allowed_sources` 若需按供应商/资源池层级再扩展。

## 备选方案

- 前端隐藏按钮代替服务端校验：不可靠，未采用；权限判断全部在服务端。
- 权限点自由字符串存库：脏值可能误放行，未采用；白名单 + 未命中拒绝。
- `admins.role_id` 默认回填受限角色：会削弱存量管理员或锁死后台，未采用；NULL=超管。
- GET 签名保留无 nonce 兼容：保留即保留重放窗口，未采用；统一 nonce 必填。
- 风控命中直接禁用 Key：误报损失大，未采用；默认仅 alert。

## 兼容性与回滚

- 存量 Key 新列默认空/0=不限，行为不变；存量管理员 `role_id IS NULL` 视为超管。
- 各开关（`risk_events_enabled`、`risk_auto_disable_key`、`risk_*` 阈值）可在 settings 关闭或调整；`/healthz` 收敛仅影响字段可见性，状态码语义不变。
- 结构回滚不删表不改历史审计；回滚为关闭对应开关或回退代码（新表保留）。
- 验证：`scripts/verify-p7.sh`（dry-run 默认，`--apply` 需 `MYSQL_DB` 以 `_test` 结尾）检查新表/列、RBAC 种子、风险事件与管理审计可查、并发/TPM 开关；`check-code-gate.sh --changed-only`、`check-kb-sync.sh` 通过。
