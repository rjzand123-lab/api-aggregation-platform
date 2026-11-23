## 前后端接口契约核对要点
- **结论**：前后端字段/参数契约不一致是本项目高频 bug 类型，排查套路：①后端返回字段名必须与前端读取键逐字一致（users 路由曾只回 keys，前端读 key_n → 密钥数/接入源两列永远空）；②同一语义的参数名前端可能用 uid 也可能用 user_id，后端只认一种就静默忽略筛选（key_quotas/balance_logs 曾如此）→ 已提取 queryUserID 统一收口；③GET 路由别只读 JSON body（log_payload、user_sources 都踩过）。新增/改动接口时必须同时看前端调用点。
- **依据**：internal/httpsrv/admincore.go、static/js/admin-users.js、static/js/admin-logs-render.js
- **文件**：internal/httpsrv/admincore.go
- **文件**：static/js/admin-users.js
- **文件**：static/js/admin-logs-render.js
- **更新**：2026-11-22

## 请求日志诊断列字段（logs 路由）
- **结论**：请求日志「诊断」列曾整体失效：logs 路由的 SELECT 只查 22 列，漏掉全部质量保障诊断字段（upstream_model / trim_applied / attempt_count / response_state / protocol_findings / model_identity_changed / parameter_profile / messages_count / protocol_out / tool_calls_count / recv_at / sent_at / resp_at / payload_path），而前端 admin-logs-diag.js 正是读这些键，于是诊断列永远只显示「—」。已补齐到 40 列。另：has_payload 之前恒写 0，导致日志列表「查看请求」按钮永不出现，已改为按 payload_path 是否非空判定。
- **依据**：internal/httpsrv/admincore.go（adminLogs 的 logs 分支）
- **文件**：internal/httpsrv/admincore.go
- **更新**：2026-11-22

## 用户端「我的API源」越权泄露管理端全局源
- **结论**：**事故（2026-11-22）**：用户端 `/api/user.php?route=sources` 曾用 `SourcesForUser(&uid)` 返回「本人源 + **全部全局源**」，而全局源是管理员后台配置的（`api_sources.user_id IS NULL`），含上游 `base_url`、真实模型名、`model_map`、`model_aliases`——普通用户打开「我的API源」页面即看到管理端整份渠道清单。**双重缺陷**：① 后端用错了查询口径（路由视角 vs 管理视角），② 前端过滤器写 `!s.is_relay` 但后端**从不返回 `is_relay` 字段**，`undefined` 恒为假值 → 过滤静默失效、反代源照样列出。**修复**：新增 `app.OwnSources(userID)` 只按 `user_id = 本人` 查（并**刻意不过滤 status**，否则用户停用的源会从列表消失、误以为被删），`userSourcesList` 改用它；同时补上 `is_relay` 字段由 `app.RelayProtocols()` 判定。注入点检查：`source_save/toggle/delete/probe` 早已有 `WHERE user_id = ?` 归属校验（防 IDOR），本次泄露只在「读列表」这一处。
- **依据**：代码实现 + 线上库实测（api_sources 20 条全局源 user_id 全为 NULL）+ 接口层回归测试通过
- **文件**：internal/app/sources.go
- **文件**：internal/httpsrv/userapi.go
- **文件**：internal/app/own_sources_test.go
- **文件**：internal/httpsrv/usersources_leak_test.go
- **文件**：static/js/user-sources.js
- **更新**：2026-11-22

## 503「没有可用API源」根因：限流查询被写成计数
- **结论**：**答案：不是「没兜底」，而是限流计数被写成了「查询即计数」，一次请求消耗 N 个源的配额**。`SourceRateLimited`（名字是查询）实现为 `Redis INCR 后返回是否超限`，而它唯一的调用点在 `selector.SourceCandidates` 的**候选源循环内部** → 一次用户请求会给该请求可见的**每个源**各 +1。别名 `deepseek-flash` 挂 5 个源兜底时：60 次请求 → 5 个源全部到 61，同时越过 60/分钟上限 → 第 61 次候选为空 → 503「模型没有可用的 API 源」。**兜底源越多耗尽越快**，正好抵消别名故障转移的设计目的（实测复现：第 60 次请求 5 个源计数全是 61）。另有放大因素：计数键 `rate:source:<id>` **只按源不区分模型**，同名下挂的所有模型共享同一 60/分钟额度。**修复**：拆成两个函数——`SourceRateLimited` 改纯只读（Redis GET / DB SELECT），新增 `RateHitSource` 显式计数，只在 `failover.attempt()`（唯一的真实上游出口）调用。修复后 100 次选源候选恒为 6、计数为 0。同步改造了 `ratelimit_fallback_test.go`（原假设查询即计数），新增「降级路径查询也只读」断言。
- **依据**：代码分析 + 线上 503 日志 + 复现实验（60次请求耗尽5源） + 修复后回归测试
- **文件**：internal/app/cooldown.go
- **文件**：internal/app/selector.go
- **文件**：internal/app/failover.go
- **文件**：internal/app/ratelimit_test.go
- **文件**：internal/app/ratelimit_fallback_test.go
- **文件**：common/config.json
- **更新**：2026-11-22

## 一次请求可能打多次上游的 5 条路径（反代风控成因）
- **结论**：「一次客户端请求 = 一次上游请求」只在正常路径成立。会打多次上游的路径共 5 条：①换密钥重试（429/401/403/5xx/网络错误，会跨**不同账号**）②换源/换模型 ③400 字段降级重试 ④后台能力探测（异步）⑤流式挂起重试。反代渠道（WorkBuddy 等）因此有风控风险：trySourceKeys 每轮随机打乱密钥顺序，同一对话会在多账号间来回切换。缓解手段：会话粘性（internal/app/sessionbind.go）+ 密钥独占，两开关默认关、可按源三态覆盖。
- **依据**：一次客户端请求可能打多次上游的路径清单，风控相关
- **文件**：internal/app/failover.go
- **文件**：internal/app/sessionbind.go
- **更新**：2026-11-23
