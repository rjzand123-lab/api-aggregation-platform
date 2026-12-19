## 前后端接口契约核对要点
- **结论**：前后端字段/参数契约不一致是本项目高频 bug 类型，排查套路：①后端返回字段名必须与前端读取键逐字一致（users 路由曾只回 keys，前端读 key_n → 密钥数/接入源两列永远空）；②同一语义的参数名前端可能用 uid 也可能用 user_id，后端只认一种就静默忽略筛选（key_quotas/balance_logs 曾如此）→ 已提取 queryUserID 统一收口；③GET 路由别只读 JSON body（log_payload、user_sources 都踩过）。新增/改动接口时必须同时看前端调用点。
- **依据**：internal/httpsrv/adminutil.go、static/js/admin-users.js、static/js/admin-logs-render.js
- **文件**：internal/httpsrv/adminutil.go
- **文件**：static/js/admin-users.js
- **文件**：static/js/admin-logs-render.js
- **更新**：2026-11-22

## 请求日志诊断列字段（logs 路由）
- **结论**：请求日志「诊断」列曾整体失效：logs 路由的 SELECT 只查 22 列，漏掉全部质量保障诊断字段（upstream_model / trim_applied / attempt_count / response_state / protocol_findings / model_identity_changed / parameter_profile / messages_count / protocol_out / tool_calls_count / recv_at / sent_at / resp_at / payload_path），而前端 admin-logs-diag.js 正是读这些键，于是诊断列永远只显示「—」。已补齐到 40 列。另：has_payload 之前恒写 0，导致日志列表「查看请求」按钮永不出现，已改为按 payload_path 是否非空判定。
- **依据**：internal/httpsrv/adminlogs.go（adminLogs 的 logs 分支）
- **文件**：internal/httpsrv/adminlogs.go
- **更新**：2026-11-22

## 用户端「我的API源」越权泄露管理端全局源
- **结论**：**事故（2026-11-22）**：用户端 `/api/user?route=sources` 曾用 `SourcesForUser(&uid)` 返回「本人源 + **全部全局源**」，而全局源是管理员后台配置的（`api_sources.user_id IS NULL`），含上游 `base_url`、真实模型名、`model_map`、`model_aliases`——普通用户打开「我的API源」页面即看到管理端整份渠道清单。**双重缺陷**：① 后端用错了查询口径（路由视角 vs 管理视角），② 前端过滤器写 `!s.is_relay` 但后端**从不返回 `is_relay` 字段**，`undefined` 恒为假值 → 过滤静默失效、反代源照样列出。**修复**：新增 `app.OwnSources(userID)` 只按 `user_id = 本人` 查（并**刻意不过滤 status**，否则用户停用的源会从列表消失、误以为被删），`userSourcesList` 改用它；同时补上 `is_relay` 字段由 `app.RelayProtocols()` 判定。注入点检查：`source_save/toggle/delete/probe` 早已有 `WHERE user_id = ?` 归属校验（防 IDOR），本次泄露只在「读列表」这一处。
- **依据**：代码实现 + 线上库实测（api_sources 20 条全局源 user_id 全为 NULL）+ 接口层回归测试通过
- **文件**：internal/app/sources.go
- **文件**：internal/httpsrv/userapi.go
- **文件**：static/js/user-sources.js
- **更新**：2026-11-22

## 503「没有可用API源」根因：限流查询被写成计数
- **结论**：**答案：不是「没兜底」，而是限流计数被写成了「查询即计数」，一次请求消耗 N 个源的配额**。`SourceRateLimited`（名字是查询）实现为 `Redis INCR 后返回是否超限`，而它唯一的调用点在 `selector.SourceCandidates` 的**候选源循环内部** → 一次用户请求会给该请求可见的**每个源**各 +1。别名 `deepseek-flash` 挂 5 个源兜底时：60 次请求 → 5 个源全部到 61，同时越过 60/分钟上限 → 第 61 次候选为空 → 503「模型没有可用的 API 源」。**兜底源越多耗尽越快**，正好抵消别名故障转移的设计目的（实测复现：第 60 次请求 5 个源计数全是 61）。另有放大因素：计数键 `rate:source:<id>` **只按源不区分模型**，同名下挂的所有模型共享同一 60/分钟额度。**修复**：拆成两个函数——`SourceRateLimited` 改纯只读（Redis GET / DB SELECT），新增 `RateHitSource` 显式计数，只在 `failover.attempt()`（唯一的真实上游出口）调用。修复后 100 次选源候选恒为 6、计数为 0。同步改造了限流回归测试（原假设查询即计数），新增「降级路径查询也只读」断言。
- **依据**：代码分析 + 线上 503 日志 + 复现实验（60次请求耗尽5源） + 修复后回归测试
- **文件**：internal/app/cooldown.go
- **文件**：internal/app/selector.go
- **文件**：internal/app/failover.go
- **文件**：common/config.json
- **更新**：2026-11-22

## 一次请求可能打多次上游的 5 条路径（反代风控成因）
- **结论**：「一次客户端请求 = 一次上游请求」只在正常路径成立。会打多次上游的路径共 5 条：①换密钥重试（429/401/403/5xx/网络错误，会跨**不同账号**）②换源/换模型 ③400 字段降级重试 ④后台能力探测（异步）⑤流式挂起重试。反代渠道（WorkBuddy 等）因此有风控风险：trySourceKeys 每轮随机打乱密钥顺序，同一对话会在多账号间来回切换。缓解手段：会话粘性（internal/app/sessionbind.go）+ 密钥独占，两开关默认关、可按源三态覆盖。
- **依据**：一次客户端请求可能打多次上游的路径清单，风控相关
- **文件**：internal/app/failover.go
- **文件**：internal/app/sessionbind.go
- **更新**：2026-11-23

## 用户额外额度（临时提档 + token 封顶）
- **结论**：用户额外额度独立成 internal/app/usergrant 包（grant.go 判定 / level.go 等级折扣 / store.go 读写 / store_util.go 值转换），**原 UserAllowedTierMask 一行未改**。核心是 Client.EffectiveTierMask = key_tiers & (等级掩码 | 有效额外掩码)：额度失效时 ExtraTierMask=0，超出等级的位被自动剔除 = 自动回落，库里 key_tiers 不动，额度恢复后无需数据修复。回落不靠定时任务而靠读时计算，出错方向永远是「少放行」。三张表：user_extra_grants（user_id 唯一键）。扣费：等级折扣 1.0/0.9/0.8/0.7/0.6 与额度模式（0白送/1全价/2半价默认）**取最低值不叠加**，且仅对「源 tier 超出 BaseTierMask」的调用生效（由 BillingCharge 内 UsedExtraTier 按实际源判定，不靠调用方传参）。额度耗尽**不阻断请求**，只加 X-Extra-Grant-Status/Remain/Notice 响应头（中文需 urlEncode，HTTP 头只能 ASCII）。管理端路由 user_grant_get/save/reset/del/usage，用户端 docs 路由（登录后可见）。
- **依据**：2026-11-24 需求实现，9 组回归测试全通过
- **文件**：internal/app/usergrant/grant.go
- **文件**：internal/app/grantbridge.go
- **文件**：internal/app/auth.go
- **文件**：internal/app/logging.go
- **文件**：internal/httpsrv/adminusergrant.go
- **更新**：2026-11-23

## Api.call 已自动解包 data（前端禁止再取 .data）
- **结论**：**`Api.call()` 返回的已经是 `data` 本身，前端禁止再取 `.data`**（static/js/api.js 末尾 `return j.data ?? {}`）。写成 `const res = await Api.call(...); res.data.xxx` 会得到 `Cannot read properties of undefined (reading 'xxx')`。正确写法：`const d = await Api.call(...); d.xxx`。例外：用原生 `fetch` 的地方（api.js 内部的 getCsrf、debug-overlay.js、admin-logs.js 的 csrf 请求）必须自己取 `j.data.token`，那些是对的，不要一并改。
- **依据**：api.js:89 `return j.data ?? {}` —— Api.call 已解包，前端再用 res.data 必为 undefined
- **文件**：static/js/api.js
- **文件**：static/js/admin-user-grant.js
- **更新**：2026-11-23

## 用户额外额度改为多批次独立记账（2026-11-25）
- **结论**：额外额度从「一个用户一份」改为「多份、每份独立到期」。表 user_extra_grants（user_id 唯一键）已被 user_extra_grant_batches（user_id 普通索引）取代，老数据由 app.GrantBatchMigrateExtra 幂等搬迁（只搬新表里还没有该用户的记录，避免幽灵额度）。核心类型是 usergrant.GrantSet：Active(now) 过滤出「enabled && 未过期 && 未用尽」并按到期升序排列（= FIFO 扣减顺序，永不过期排最后）；TierMask 取各有效批次的并集；RemainingTokens 是各批剩余之和（任一不限量返回 -1）；Aggregate 产出「虚拟单份」让既有 20+ 处 a.UserGrant(uid) 调用点零改动。扣量 usergrant.Store.AddUsed 按 FIFO 分配到各批次（先到期的先扣，有限量批次扣满后溢出到下一批），不能简单对单行自增。路由：新增 user_grant_add（纯 INSERT 追加），user_grant_save/reset/del 改为必须传 batch_id 才能精确操作某一份，不传则作用于全部；batch_id 一律校验归属防越权。关键不变式：旧批到期只让旧批失效，绝不拖垮新批（TestBatchIndependence 钉死）；一批失效不参与档位并集也不影响其它批（TestUnionNotAllRequired）。
- **文件**：internal/app/usergrant/grantset.go
- **文件**：internal/app/usergrant/store.go
- **文件**：internal/app/usergrant/store_part2.go
- **文件**：internal/app/grantbridge.go
- **文件**：internal/httpsrv/adminusergrant.go
- **文件**：internal/app/migrate_part2.go
- **更新**：2026-11-25

## 弹窗「测试」按钮必须走线上同一管线（2026-11-26 重做）
- **结论**：**弹窗「测试」按钮曾另开影子管线，是「千奇百怪 bug」的根因，已收敛到 attempt 同一出口**。旧实现（internal/app/source_keytest.go 的 TestSourceKey）自己拼 BuildRequest+ForwardOnce，与线上真实转发有 5 处分叉：①绕过 sendAndRepair → 字段兼容/400 降级/思考纠偏全不生效 → 线上能通测试报 400；②没注入 _key_id → WorkBuddy/Kiro/Qoder/Qwen 的 token 续期回写失效；③不抢密钥独占租约 → 与线上并发撞上游限制；④响应只认 choices[0].message.content → Anthropic 的 content[] 与反代恒 SSE 全被判失败；⑤反代路由硬编码 trae_test_account → 其余 6 协议一律回「Trae 凭据不完整」。现统一走 app.TestSourceKey → AttemptOnce → sendAndRepair（source_test_pipeline.go / source_test_attempt.go / credential_check.go / response_normalize.go），非流式归一逻辑从 httpsrv 下沉为 app.NormalizeNonStream 供线上与测试共用。另有三个前端契约缺陷同批修复：普通源传 source_id 而后端读 id（必然 400）、pickModel 用 Math.random 导致同账号两次结论不一致（改固定取第一个启用模型）、结果 appendChild 到 4 列 grid 的第 3 行像没显示。副作用口径：写 request_logs 且 is_admin_test=1、client_key_id=NULL，**不调 BillingCharge（不扣任何用户钱包）**；request_logs.cost 列本就从未被写入，消费权威来源仍是 balance_logs。测试支持未保存配置（前端 SourceModalTestConfig.collect 上传弹窗当前配置，服务端拼内存态源）。
- **文件**：internal/app/source_test_pipeline.go
- **文件**：internal/app/credential_check.go
- **文件**：internal/app/response_normalize.go
- **文件**：internal/httpsrv/admin-source-key-test.go
- **文件**：internal/httpsrv/adminrelay-trae-test.go
- **文件**：static/js/source-modal-account-test.js
- **更新**：2026-11-26

## 用户端额度包展示（grants 路由 + 钱包页卡片）
- **结论**：**用户端「我的额度包」已上线（2026-11-26）**：原先后台只有管理员能看到额外额度批次，用户遇到「高级档突然不能用了」无从判断是耗尽/过期/被收回。现 route=`grants`（只读，登记在 userRoutes + userReadOnlyRoutes）返回 batches（复用管理端 grantBatchesView，剔除 remark）+ base_tiers/extra_tiers/effective_tiers/relay_allowed/server_now。前端 static/js/user-wallet-grants.js 挂在钱包页 #grants-box，不新增菜单项（用户查额度先看钱包）；生效中批次直出、失效批次折叠到 details。关键口径：effective = UserAllowedTierMask(level) | UserExtraTierMask(uid)，额度失效时 extra 变 0 自动回落。**注意**：会话存进程内存（internal/httpsrv/session.go 的 s.data map），无法从外部伪造 cookie 做端到端验证，改动涉及登录态时只能代码层验证或让用户在浏览器实测。
- **依据**：internal/httpsrv/userapi-grants.go、static/js/user-wallet-grants.js、internal/app/usergrant/grantset.go
- **文件**：internal/httpsrv/userapi-grants.go
- **文件**：static/js/user-wallet-grants.js
- **文件**：internal/app/usergrant/grantset.go
- **更新**：2026-11-26

## 请求日志判读陷阱（Trae 源指标 / upstream_error 语义 / 工具调用计数）
- **结论**：request_logs 有三处会让排查方向跑偏的陷阱，2026-11-27 已全部修复（提交 c929842）：① 此前 Trae 流式路径在 traeConv 分支 `continue`，绕过 collectFrameMetrics/scanChatFrames，导致 protocol_out=trae 的记录 finish_reason 恒 NULL、tool_calls_count 恒 0——判读时不能据此说「Trae 不调工具」，同客户端同模型换源对比（WorkBuddy 正常）才是有效对照；② tool_calls_count 原用 `+= len(calls)` 累加，而 OpenAI 流式 tool_calls 的 arguments 分片下发、每片带相同 index，于是出现 857/6159 这类虚高数字，真实调用数只有 1~2 个，正确语义是 max(index)+1；③ finishLog 原无条件 `ErrorBody: at.Body`，成功时 at.Body 就是正常 chat.completion，于是 payload 文件里 upstream_error 塞满成功响应（实测 36 条解压全是 finish_reason=tool_calls 的正常体），现改为成功写 NULL。结论：看日志时「upstream_error 有值」不等于上游报错（历史数据尤其如此），判断一次请求成败以 status/finish_reason 为准。
- **文件**：internal/app/response_part2.go
- **文件**：internal/app/response_part3.go
- **文件**：internal/httpsrv/chat_part2.go
- **更新**：2026-11-26

## Trae 零 token 根因：context_window 取错（max vs dev）
- **结论**：Trae 零 token 请求根因（2026-11-27 定位并修）：上游 context_window_tokens 返回 {dev:256000, max:1000000}，代码原取 max 填进 model_meta.context_window → 预算模块判定 56 万字符安全 → 原样发给上游 → 上游 400~800ms 返回 status 200 空流、不发 token_usage 事件 → prompt_tokens/completion_tokens 双 0（BillingCharge 见 cost<=0 直接 return，不计费也看不出失败）。真实可用上限是 dev=256000（当日 188 条按字符分档：<10万 0%失败、30-40万 50%、>50万 52.5%，分界正好在 25.6 万）。修复三处：①traeContextWindow 改取 dev；②DB 里 9 条 model_meta.context_window 1000000→256000；③api_sources id=66 配 context_budget_chars=1200000（TraeTrimMessages 的 budgetChars<=0 时完全不裁剪，之前是 0 所以这个为 Trae 定制的截断功能从未生效）、token_chars_ratio=1.75、context_mode=1。注意 messageChars 用 len(s) 算**字节**不是字符，中文 3 字节/字，配预算值必须按字节。另新增 response_state=zero_usage 状态（成功有内容但 token 全 0），此前只能落 ok 与正常请求无法区分；该列还受 settings.response_integrity 开关控制（默认 0 不写，已置 1）。param_profile 记录的是归一后 OpenAI 形状参数，私有协议源（trae/qoder）转换后上游并无 max_tokens/thinking，看到 maxtok 别误判为编造。
- **依据**：实测：188条Trae请求中38条零token；>50万字符失败率52.5%，分界落在dev=256000；真实字符/token比稳定1.75
- **文件**：internal/app/trae_rates_part2.go
- **文件**：internal/app/trae_part4.go
- **文件**：internal/app/trae_part5.go
- **文件**：internal/app/response_state.go
- **文件**：internal/app/param_profile.go
- **更新**：2026-11-27

## Trae 槽位选择与复读伪成功（2026-11-27 二次修正）
- **结论**：Trae 默认槽位必须是 solo_agent，不是 chat_v3：chat_v3 会把请求里最后一条 user 消息当待续写文本复读（HTTP 200 + 大量 output 事件 + 不发 token_usage + 正文 9.8 万字重复），靠状态码完全看不出问题。判定槽位可用不能只看「有 token 流」，必须看正文是否在干活。已新增 trae_echo.go 做复读检测（echoed_user_message），口径是回复里重复「最后一条 user 前 48 字符」3 次以上。
- **依据**：18:40 用真实凭据直连上游对照实测：solo_agent 1.8s 返回 tool_calls；chat_v3 11.6s 复读注入文本，连测三次稳定复现。提交 9de243c。
- **文件**：internal/app/traevault_part2.go
- **文件**：internal/app/trae_echo.go
- **文件**：internal/app/response_state.go
- **更新**：2026-11-27

## Trae 签到 9074 的真实语义与设备号口径
- **结论**：Trae 签到 9074「当前参与用户太多」是上游排队，不是设备号被拉黑、不是请求头/请求体问题（三条假设均被实测否掉：换 4 种设备号全 9074、补 Origin/Referer 仍 9074、{} 与 {"req_source":1} 结果一致）。设备号是名额唯一键且上游只认已登记的那个号：用聊天设备号查 status 得 did_checked_in:true，用另造 32 位派生号得 false；借已签到账号的设备号回 9095。因此签到必须用 traeDeviceID（聊天路径同源），不可另造派生号，换陌生号只会把 9074 换成 9004。三个业务码须分开报：9074 可稍后重试、9095 一设备一天一次换账号无效、1001 需重新导出凭据。
- **依据**：2026-11-27 真实凭据实测：换 4 种设备号全 9074、不带设备号 9004、已签到账号设备号借给别号回 9095；用聊天设备号查 status 得 did_checked_in:true，用派生号得 false。提交 20f194c。
- **文件**：internal/app/trae_checkin_device.go
- **文件**：internal/app/trae_account.go
- **更新**：2026-11-27

## 签到失败的指数退避（对齐官方插件）
- **结论**：签到「插件能签满、我们不能」的根因是重试节奏：官方 dsh-connect-trae 用指数退避（30s→60s→120s→…→30min 封顶，步长 30*2^(n-1)），本项目原为固定 30 分钟，导致 9074「没抢到名额」这类几分钟内就恢复的情况白等到名额被抢完。已改为指数退避（relayschedule.go 的 relayCheckinRetryDelay），新增 relay_account_state.checkin_failures 记连败次数，成功即清零；MaxShift 必须取 7（取 6 只能到 960 秒，够不到 1800 封顶）。插件 perAccountCheckinDevice 默认 false 与本站一致，设备号派生不是差距所在。
- **依据**：对照官方 dsh-connect-trae auto-checkin.ts：指数退避 30s→60s→…→30min 封顶（FIRST_ATTEMPT_SPREAD_MS 12e5、3e4*2^failures）；本项目原为固定 1800 秒。插件 perAccountCheckinDevice 默认 false，与本站一致，故差距在退避节奏而非设备号派生。提交 c156d05。
- **文件**：internal/app/relayschedule.go
- **文件**：internal/app/relaycron_part3.go
- **文件**：internal/app/relaystate_part2.go
- **更新**：2026-11-27

## 签到不执行的根因：cron 选源按 status 过滤
- **结论**：签到「不重试、文案不更新」的根因是 cron 选源 SQL 带了 `status = 1`：源停用后整批账号从不进入签到队列，所以 next_checkin_at 不推进、checkin_failures 恒为 0、界面永远显示上一次失败。判别方法：看 credits_at 是否也停滞（积分刷新与签到同在 RelayCronRun，一起停即证明任务没跑）。已改为选源不过滤 status（只保留 user_id IS NULL + 协议白名单），停用源仅跳过积分刷新、签到照做——status 是流量开关，签到是收益动作，必须解耦。前端此前丢弃了服务端下发的 next_at/message，现补显示「已连续失败 N 次 + 下次自动签到 HH:MM + 上游原话」。
- **依据**：实测：api_sources id=66（Trae）status=0，cron 选源 SQL 带 status=1 导致整批 Trae 账号从未入队；next_checkin_at 过期两小时未推进、credits_at 停在 19:36（TTL 5 分钟）、checkin_failures 恒 0。修复提交 de7c1bb：选源去掉 status 过滤，停用源只跳过积分刷新、签到照做；前端补齐 next_at/message/failures 显示。
- **文件**：internal/app/relaycron_part3.go
- **文件**：internal/httpsrv/adminrelaysources_part2.go
- **文件**：static/js/source-modal-account-device-checkin.js
- **更新**：2026-11-27

## 上下文超限处置只看 context_trim_accept（2026-11-29 解耦）
- **结论**：超限是「拒绝」还是「裁剪放行」只看 settings.context_trim_accept（默认 0=拒绝），与 context_guard_mode 完全无关——guard_mode 现在只决定预算怎么算（保护模式=窗口 60%）。此前写成「平衡/保护模式直接放行裁剪」，等于让开关不参与判定：用户历史被静默砍掉还照常扣费。判定顺序：密钥级 trim_accept 显式设了就以密钥为准，否则看全局。窗口未知时仍然放行（不知道上限就无从判断，拒绝等于一刀切掉所有未配窗口的渠道）。裁剪算法不是「按 user+assistant 成对删除」，而是 TraeTrimMessages 的保头保尾：保留首条 system、其余从尾部往前保留到预算、始终保留最新一条（否则当前问题被裁掉，表现为答非所问）。新增质量开关要同时登记 quality.go 的 QualityDefaults() 与 adminsettings.go 的 qualitySpec 表（不在 spec 里的键后台根本改不了）。
- **依据**：线上实测 request_logs 65037：prompt_chars 494037 / prompt_tokens 214005 → 1.97 字符/token，故 CJK 系数取 0.6 而非 1.0
- **文件**：internal/app/contextaccept.go
- **文件**：internal/app/contextmode.go
- **文件**：internal/app/contextbudget.go
- **文件**：internal/app/contexttrim_calc.go
- **文件**：internal/app/trae_part5.go
- **文件**：internal/httpsrv/adminsettings.go
- **更新**：2026-12-01

## Token Plan 合计池口径（2026-12-07 反转，2026-12-16 更新数值）：PlanBaseUnit 0.17400 与 PlanBasePrice 0.316 不可混用
- **结论**：Token Plan 2026-12-07 口径反转：24 个在售包改单一合计池（tokens_hit/miss/out 全 0），对比基准改官方峰价。**当前（2026-12-16）两个数不可混用**：PlanBaseUnit=0.17400（额度标定基准，internal/app/planbaseunit.go:63，官方原价 × 95%命中/4.4%未命中/0.6%输出），PlanBasePrice=0.316（EquivalentTokens 的分母，internal/app/usergrant/grant_parts.go:73，92/7/1 口径，旧值 0.2905/0.398 已作废），两者相差约 1.82 倍。合计池扣减必须逐项乘跨模型倍率（planBilledTokens）；锚模型倍率 1/1/1 时退化为 TokenPlanTokens，逐 token 相同。四档包倍率当前为 0.5217/0.6087/0.6522/0.6957（internal/app/planparams_const.go:31-34）。
- **依据**：代码事实：internal/app/planbaseunit.go:63 PlanBaseUnit=0.17400；internal/app/usergrant/grant_parts.go:73 PlanBasePrice=0.316（:171-178 记录旧值 0.398/0.2905 对应 90/8.5/1.5、93/6/1 口径）；billing_uncovered.go 的 planBilledTokens 逐项乘倍率；2026-12-16 按代码复核。
- **文件**：internal/app/planbaseunit.go
- **文件**：internal/app/planparams_const.go
- **文件**：internal/app/usergrant/grant_parts.go
- **文件**：internal/app/billing_uncovered.go
- **更新**：2026-12-07

## response_ms 只到上游响应头，流式慢要看 created_at-recv_at（2026-12-09）
- **结论**：request_logs.response_ms/resp_at 是拿到上游响应头的耗时，不是完整流式回答耗时；2026-12-09 Trae 正常响应头约2秒，但2k–6k token回答平均约51秒、6k以上约116秒。排查“慢”必须同时看完整时长与completion_tokens。超时口径（2026-12-09 最终实现）：流式响应头30秒；流式/非流式总上限均180秒；响应体60秒无新内容断开；非流式不套30秒响应头超时；无响应超时且有其它可用账号时，本次请求额外立即换号一轮（最多一轮），已输出内容后不重发。
- **依据**：生产 request_logs 24小时统计与 internal/app/upstream.go、upstream_part3.go、upstream_part4.go 代码复核。
- **文件**：internal/app/upstream.go
- **文件**：internal/app/upstream_part3.go
- **更新**：2026-12-09

## Trae 可以自动续期：旧版 ExchangeToken 实测有效（2026-12-11 纠正）
- **结论**：Trae token 过期不是死路：`POST {accountBase}/cloudide/api/v3/trae/oauth/ExchangeToken` 用 refreshToken 换新 token 实测对生产账号全部返回 200 并轮换 refreshToken；官方客户端虽已迁到 `/trae/api/v3/oauth/ExchangeToken`（强制 DeviceProof 六段换行签名），但旧版仍有效，故实现顺序为「先旧版→失败再新版」。旧代码读的响应字段 `ExpiredAt` 上游根本不返回，正确字段是 `TokenExpireAt`（毫秒），这是历史凭据 expiresAtMs 恒空、过期判定失效的根因；现在过期判定退一步读 JWT exp。入口收口在 `TraeResolveCredential`（转发/积分/签到/探活/后台全走它），实现见 trae_refresh.go + trae_refresh_contract.go。
- **依据**：2026-12-11 实测：生产库 4 个已过期账号（764/765/766/767）全部续期成功并恢复积分与签到；模拟过期凭据走通自动恢复路径；internal/app/trae_refresh.go、trae_refresh_contract.go、trae_resolve.go 单测覆盖过期判定与刷新令牌轮换。
- **文件**：internal/app/trae_refresh.go
- **文件**：internal/app/trae_refresh_contract.go
- **文件**：internal/app/trae_resolve.go
- **文件**：internal/app/trae.go
- **更新**：2026-12-11
