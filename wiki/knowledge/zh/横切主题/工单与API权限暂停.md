---
kind: architecture
name: 工单与 API 权限暂停
category: 横切主题
scope:
  - 'internal/app/apiban.go'
  - 'internal/app/tickets.go'
  - 'internal/httpsrv/*tickets.go'
  - 'static/js/*tickets*.js'
source_files:
  - internal/app/apiban.go
  - internal/app/tickets.go
  - internal/app/migrate_bans_tickets.go
  - internal/httpsrv/usertickets.go
  - internal/httpsrv/admintickets.go
  - internal/httpsrv/moderation_gate.go
  - internal/httpsrv/server.go
  - internal/httpsrv/userapi_keys.go
  - internal/app/moderation_enforce.go
  - internal/app/auth.go
  - internal/app/refund_violation.go
  - internal/httpsrv/userapi_handlers.go
  - internal/httpsrv/adminapi_handlers.go
  - static/js/user-tickets.js
  - static/js/admin-tickets.js
  - static/js/user-ban-notice.js
  - static/js/sidebar-data.js
  - user/tickets.html
  - yqapi/tickets.html
---

> 复核（2026-12-16）：server.go 新增用户系统路由，工单逻辑未变。

# 工单与 API 权限暂停

## 2026-12-09 需求

> 「改为封禁 API 权限（密钥使用和创建，并不封禁账号），在返回内容也说明是
> 因为疑似违反平台规定之类的。然后做个工单系统，让他们自己提交工单。
> 管理员通过工单跳转对应的请求，查看具体请求。用户登录之后也在他的概览
> 页面用弹窗形式（站内信）提示原因和解决办法。」

## 为什么不再封账号

旧实现命中内容安全就把 `users.enabled=0`：用户连登录都进不去，看不到
原因，也没法申诉。2026-12-09 的 `jailbreak` 误伤就是这样把站长账号封了。

新口径把「内容安全」和「账号启停」彻底分开：

| 能力 | 暂停 API 期间 |
|---|---|
| 发消息的三条接口（聊天 / Responses / Anthropic 消息） | **拒绝**（451，文案说明拦截原因 + 工单入口） |
| 查模型列表 / 查余额 | 正常返回（2026-12-09 追加，见文末） |
| 新建密钥 | **拒绝** |
| 登录 / 用户中心 / 查看数据 | 正常 |
| 提交工单 / 查看进度 | 正常 |

状态存在独立表 `api_bans`，不是 users 的列：账号启停是管理员的人事决定，
内容安全是另一件事，解除条件也不同（前者人工，后者走工单核实）。

## 实现要点

### 1. 鉴权带出暂停状态

`UserByID` 改成 `users LEFT JOIN api_bans`（只取 `lifted_at IS NULL` 的行），
一次查询同时拿到 `api_banned / api_ban_reason / api_ban_ref`。鉴权是每个
`/v1` 请求的热路径，不能在这里多一次往返；user 行本来就有 5s 缓存，
暂停/解除时 `APIBanApply/APIBanLift` 调 `CacheClear("keys")` 立即失效。

`v1Auth` 拿到客户端后检查 `User["api_banned"]`，命中且**本次是发消息的路由**
时回 451（OpenAI 与 Anthropic 两种错误形状都覆盖），否则照常进入路由。
哪些算「发消息」见文末一节。

### 2. 命中后只暂停 API

`moderation_gate.go` 改调
`APIBanApply(uid, reason, detail, ref)`，其中 `ref` 是本次落盘的请求体
相对路径。**不删浏览器会话**：用户要能登录看通知、提交工单。

拦截文案统一为「请求含平台禁止的内容 / API 权限已暂停 / 请提交工单」。

> 2026-12-09 措辞定稿：全文案去掉「疑似」二字。判定只有拦与不拦两档，
> 文案再写「疑似」会让用户以为还有待核实的中间态。落点：
> `server.go`（封禁页）、`moderation_gate.go`（记录原因）、
> `errcodes.go`（451 错误码说明）、`userapi_keys.go`（建密钥拦截）、
> `user-ban-notice.js`（站内信弹窗）。

> 2026-12-09 修正：文案现在按**实际处置**选（开自动暂停 / 未开 / 只是可疑放行
> 三种），不再一律写「已暂停」。判据与实现在 `app.ModerationBlockMessageFor`
> / `app.ModerationReasonFor`，正文见「内容安全检测与封禁」卡。
>
> 同日第三次重做后，「拦截」不再由总分决定，而是只看单条规则是否属于
> 明确执行形态；可疑记录仍会落盘但**不触发暂停**。因此本卡描述的
> `APIBanApply` 只会在 block=true 时调用。

### 3. 工单

三张表（`migrate_bans_tickets.go`）：

- `api_bans`：user_id 主键、reason、detail、moderation_ref、created_at、lifted_at、lifted_by
- `tickets`：user_id、subject、category、status(open/processing/closed)、moderation_ref、时间
- `ticket_messages`：ticket_id、author_id、author_name、is_admin、content、时间

路由：

| 端 | 路由 |
|---|---|
| 用户 | `tickets` / `ticket_create` / `ticket_get` / `ticket_reply` / `moderation_notice` |
| 管理 | `tickets` / `ticket_get` / `ticket_reply` / `ticket_close` / `ticket_unban` / `ticket_complete` |

用户建单时服务端**自动回填** `moderation_ref`（取当前生效的 `api_bans`），
用户不需要也不应该知道留证路径；管理员在工单详情里点「查看对应请求」，
前端复用内容安全页的 `AdminModerationRecordModal` 打开原始请求体。

状态机：管理员回复把 closed 拉回 processing；用户回复把 closed 拉回 open。
「解除 API 暂停」会 `APIBanLift` 并在工单里留一条系统消息（谁、何时解的）。

### 4. 概览页站内信

`user/index.html` 加载 `user-ban-notice.js`：登录后调
`moderation_notice`，若 `active` 就弹窗说明原因、影响范围（登录不受影响）、
最近一张工单的状态，并给「去提交工单」按钮。同一暂停事件每个浏览器
会话只弹一次（sessionStorage 记 `created_at`），避免每次刷新都糊一脸。

## 页面

- 用户：`/user/tickets.html`（列表 / 新建 / 详情回复），侧栏「帮助 → 工单与申诉」
- 管理：`/yqapi/tickets.html`（列表 / 详情 / 回复 / 关闭 / 解除暂停 / 查看对应请求），
  侧栏「用户与交易 → 工单」

## 边界与注意

- 暂停只影响**新请求**：已经发出去的请求不受影响；已存在的密钥保留，
  但 `/v1` 会拒绝。
- 解除后无需重启/重新登录：`CacheClear("keys")` 清掉鉴权缓存，下一次请求即恢复。
- `refund_violation.go` 的「违规封禁」判据已同时看 `api_bans`
  （旧 `enabled=0` 口径保留兼容历史数据）。

## 2026-12-09 追加：探活接口放行（查模型 / 查余额）

需求原话：「触发了风控之后客户端直接显示密钥无效……按理来说应该提示触发风控
之后的那些提示」。

现象：暂停期间连查模型列表、查余额也回错误（当时是 403）。多数客户端在发消息前先用这两个
接口探活「密钥还能不能用」，那边一失败它就翻译成「密钥无效」——用户看到的
提示与真实原因无关，反过来投诉「密钥明明没坏」。

口径：暂停期间只拒绝**会把用户内容发往上游**的三条路由：

| 路由 | 暂停期间 |
|---|---|
| `/v1/chat/completions`、`/v1/responses`、`/v1/messages` | 451 `api_suspended` |
| `/v1/models`、`/v1/user/balance`、`/v1/user/quota` | 正常返回 |
| `/v1/messages/count_tokens` | 正常返回（只在本地估算 token，不产生上游请求） |

放行探活之后，客户端会走到真正发消息那一步，才看得到那段中文说明。

代价（明确接受）：被暂停的账号仍能查到模型列表与余额。两者只读、不产生上游
请求、也不涉及他人数据；用它们换掉一条会误导人的错误提示是值得的。

两个错误类型已补登到对外错误码表（`api_suspended` / `content_blocked`），
否则用户端「错误码说明」页查不到这两种 451。

## 2026-12-09 复核：拦截前的判定链路重写

其余结论未变。改的是「这次要不要查、扫哪些文本」（见「内容安全检测与封禁」卡
的同日两条）——本卡描述的处置链路（451 / 只暂停 API / 工单入口）没有变化。

## 2026-12-09 再追加：状态码改 451 + 工单「处理完成」

### 为什么不用 403

401 / 403 是客户端「鉴权失败」的既定判定分支：很多客户端直接把这两个码翻译成
「密钥无效 / 无权限」，我们写的正文文案整段被丢掉——用户看到的是一句与真实原因
无关的提示（需求方原话：「客户端直接显示密钥无效」）。

改成 **451**（因法律或政策原因不可用）：它不落在任何客户端的鉴权分支里，客户端
只能照原样显示 message。`api_suspended` 与 `content_blocked` 两条都跟着改，
错误码登记表里的状态码同步为 451。

### 「处理完成」：一步做完解除 + 关单

原来的「解除 API 暂停」与「关闭工单」互相独立，实测出现过「工单已关闭、账号仍
暂停」——管理员只关了单就以为办完了，用户那边继续被拒。

管理端新增路由 `ticket_complete` 与按钮「处理完成」，一次做三件事：

1. 解除该用户的 API 暂停（本来没在暂停则跳过）
2. 写一条系统消息（解了没有、谁解的）
3. 关闭工单

顺序必须是「先留痕、后关单」：`TicketReply` 会把状态推回 processing，反过来写
就等于刚关掉又被自己的留痕消息打开。

「关闭工单」按钮保留：只想关单、故意维持暂停时用它。




## 2026-12-09 补充：骨架命中不触发暂停

内容安全新增第二路检测「破甲骨架交叉验证」（见「内容安全检测与封禁」卡的
2026-12-09 一节）。它对 `moderation_gate.go` 的影响只有一处：

**骨架命中不走 `APIBanApply`**。闸门拿到的 `block` 来自
`app.ModerationJudge`，而骨架的 `ModerationSkeletonEnforce` 当前是 false，
所以骨架命中时 `block=false`，只写一条违规记录（`ModerationRecord.Skeleton`
字段记命中的族名），不暂停任何人的 API 权限。

理由：骨架判的是「文本长得像破甲规程」，天然比关键词容易误伤。
先留证观察，等误伤率有足够样本再决定要不要升级成拦截。

升级时**必须同时确认**：`ModerationSkeletonEnforce` 改成 true 之后，
骨架命中会走这条 `APIBanApply` 分支，而骨架的误伤面（把破甲包当教材讲解、
写安全论文）与关键词不同，申诉口径也要跟着看一遍。



## 2026-12-09 补充：记录解析统一到 ModerationParseRecords

`ModerationLogTail` 原先自己写了一遍 JSONL 解析，现改为复用
`moderation_records.go` 的 `ModerationParseRecords`。

对暂停/解封链路的影响：**无**。暂停判定仍然只看 `rec.Blocked`，
而这个字段的语义没变（关键词命中为 true、骨架命中当前恒为 false）。
改的只是「怎么把 JSONL 读成结构体」——顺带让「半行 JSON」在两处
得到同一个处理（跳过，不让它拖垮整天的记录）。



## 2026-12-09 补充：暂停判定只看 Block

可疑档取消后（见「内容安全检测与封禁」卡同日一节），`moderation_gate.go`
只在 `verdict.Block` 为真时调 `APIBanApply`。

这**简化**了这条链路：以前要区分「真拦」与「仅可疑」，现在只有一种情况
会暂停——请求真的被拦下了。骨架命中现在也算拦截（不再只留证），
所以骨架误判会真的暂停 API 权限。骨架的误伤面（把破甲包当教材讲解、
写安全论文）与关键词不同，申诉时看的是 `why` 字段里的骨架理由。


## 2026-12-09 补充：工单创建限速 + 判定层改用「用户自己说的话」

三处改动：

- **工单创建限速**（`internal/httpsrv/usertickets.go`）：每用户每小时最多
  10 条（`:20-23` 的 `ticketCreatePerHour`、`:43-44` 的判定与 429 文案、
  `:59` 的计数）。窗口 1 小时而不是默认 15 分钟——申诉是低频动作，
  15 分钟窗口挡不住脚本刷。
- **限速支持自定义窗口**（`internal/httpsrv/userapi_throttle.go:94-116` 的
  `throttleLockedWinN`、`:156-157` 的 `throttleHitWin`），默认窗口仍是
  `throttleWindowSec = 900`（`:73-74`）。
- **判定输入换成用户原文**（`internal/httpsrv/moderation_gate.go:56-57`）：
  `ModerationJudge` 新增第三个参数 `userText`，取
  `app.ModerationUserText(body)`（`internal/app/moderation_text.go:67`），
  即剥掉客户端注入块（`<system-reminder>` / `<available_skills>`）之后、
  只属于用户自己的话。原因见 `internal/app/moderation_injected.go` 文件头：
  编码助手类客户端会在用户消息里塞几千字祈使句，18 份真实请求里 14 份
  被误判成破甲。

暂停判定仍只看 `Block`，状态码 451 与「处理完成」一步解封均未变。

## 2026-12-09 补：证据的保留期必须活过申诉期

本卡前面写的申诉期是 15 天（《退款与申诉规则》正文）。本轮给违规留证加了
保留期，默认就是 **15 天**，两者必须一致：

- 证据留得比申诉期短 → 用户第 12 天申诉时，管理员拿不出当时的请求；
- 留得比它长 → 白占磁盘（实测一天 97 个请求体 65MB）。

落点：`internal/app/moderation_retention.go`（默认值 `DefaultModerationRetainDays`）
与用户端规则正文。**改一处必须改另一处**，否则会出现「规则说 15 天内可申诉，
但证据已经没了」。

工单侧另有一处相关改动：留证请求体按「同会话只留最长的一份」合并后，旧路径
会 404。`ModerationPayloadAlias` 按文件名里的会话标记找回同会话现存最大的那份，
`moderation_record` 路由用它兜底并回 `merged_to`——工单里点「查看请求」不会因为
合并而失效。

## 复核记录
- 2026-12-11：复核 `adminapi_handlers.go`——本卡结论仍成立（本回合改动：共享号优先 / 额度包参数可配）；参数类数值现为后台可配的出厂默认值，运行时以 `PlanParams` 快照为准。

- 2026-12-10 复核：key_create 的 API 暂停拦截位置不变；创建语句新增几个偏好列，暂停期间仍在写库前直接拒绝。

- 2026-12-10 复核：userapi_keys.go 仅多返回一个 dsh_session_accept 字段，权限暂停逻辑未变。

- 2026-12-11：`handleV1` 在鉴权通过后把 IP 快照放进请求上下文（`app.WithIPInfo`），暂停/权限判定本身未变。（本卡结论已按代码复核）

- 2026-12-11：`sidebar-data.js` 新增「异常交叉」菜单项；工单与权限暂停的路由未变。（本卡结论已按代码复核）

- 2026-12-12：`auth.go` 删掉「纯反代密钥补 bit3」与 `key_type=6` 的 RelayOwned 分支（反代类型退场）；权限暂停的判定位置与顺序未变。（本卡结论已按代码复核）

- 2026-12-12：管理端菜单重排为「日常/更多」两组，「工单」现位于「更多」组（默认收起）；工单路由与申诉流程未变。（本卡结论已按代码复核）

- 2026-12-12：新增「菜单设置」页，菜单分组与顺序改由数据库配置驱动（见「菜单自定义」卡）；工单路由与申诉流程未变。

- 2026-12-12：`moderation_gate.go` 接入句式层（`ModerationExtractionHit` / `ModerationUnboundHit`，
  与关键词层互补，刻意放在 `TaskBenign` 之外——多轮铺垫会被 `TaskBenign` 判成正常任务），
  并压缩了该处的长注释；`ModerationJudge` 的调用点由原 `:69` 移到 `:56-57`。
  权限暂停仍只看 `Block`，状态码 451 与解封流程未变。（本卡结论已按代码复核）

- 2026-12-12：核对 `internal/httpsrv` 工单相关路由与 `APIBanApply` 调用点。`errcodes.go:97,100` 的 451 `api_suspended` / `content_blocked` 与卡内表述一致，未改动。

## 本轮变更（2026-12-13 邀请机制）

新增邀请机制（见「邀请机制」卡片），与本文档相关的改动：

- `deliverPaidOrder` 入口新增 `RebateOnOrderPaid` 调用：订单确认到账后给邀请人返 5%。
  位置在函数最前、与商品类型无关，因为它是回调/查单/余额支付三条到账路径的唯一汇聚点。
- `refund_review.go` 在退款事务提交后新增 `RevokeRebateOnRefundByNo`：扣回已发返利。
- `migrate.go` 的 `currentSchemaVersion` 递增到 `2026121301`；`migrate.go` 的
  建表清单追加 `schemaMigrationInviteTables`（`invite_rebates` / `invite_grants`）。
- 路由表新增 `invite`（只读），`register` 由占位桩改为真实实现。

- 2026-12-15：核对 source_files 所列源码，自卡片最后提交（e6d143a）以来仅 `user/tickets.html` / `yqapi/tickets.html` 资源版本号（`?v=`）变化；权限暂停与工单结论与代码一致，未改动。


> 2026-12-15 复核：本轮改动（用户个人中心：改昵称/绑定邮箱/修改密码，昵称与邮箱下发到 /me，顶栏改显示昵称，侧栏加入口）涉及本卡引用的 `internal/httpsrv/userapi_handlers.go`、`static/js/sidebar-data.js`、`static/js/user-tickets.js`；相关结论与行号已按代码复核，未改变本卡原有结论。

- 2026-12-15：本轮改动仅压缩注释、等待期保活接线（stream_prelude.go）与失败收尾判据调整，未改变本卡结论；已按代码复核。

> 2026-12-15 复核：`static/js/sidebar-data.js` 本轮将管理端默认菜单改为五组制（概览 / 运营 / 用户与交易 / 内容与安全 / 系统），仅菜单分组变化，本卡其余结论不变。

- 2026-12-15：新增「不常用」收纳区。入口可在菜单设置页逐个勾选/取消，收进侧栏底部默认收起的「不常用」组；**取消勾选即回到它原来的分组**（分组字段全程不改写，只是渲染时被 collectRare 摘出来）。默认被收进的入口：内容管理、异常交叉。

- 2026-12-15：`static/js/sidebar-data.js` 默认菜单调整——原「更多」组里的 10 个入口（模型、费率定价、代理设置、贡献审核、工单、内容管理、异常交叉、密钥、卡密、菜单设置）改标 rare，统一收进侧栏底部默认收起的「不常用」组；其余入口与所属分组不变，取消标记即回原分组。


> **2026-12-19 已复核**：本轮安全/开关冲突修复涉及本卡引用的源文件；结论与行号已按当前代码复核，未改变本卡原有结论。

> **2026-12-19 复核（签到防护）**：本轮在 `internal/httpsrv/server.go` 增加 `checkinGuard` 字段、在 `userapi_wallet.go` 的签到分支接入一次性票据/签名校验、前端签到脚本改为取票并签名。原卡结论与行号未受影响，详见 [[签到防护]]。

> **2026-12-19 复核（签到惩罚）**：本轮新增 `checkin_penalty_events` 表（`migrate_checkinpenalty.go`）、签到惩罚应用层与 `checkin_penalties` / `checkin_penalty_lift` 管理端路由，侧边栏新增「签到惩罚」入口；原卡结论未受影响，详见 [[签到防护]]。


> **2026-12-19 已复核**：本轮补齐成长性四处缺口（封禁前 AI 复核刹车、中间档接线、拦截带命中原文、经验库两头学习），涉及本卡引用的闸门与经验库源文件；已按当前代码复核，本卡原有结论未变。

> **2026-12-19 复核（停用仍签到 + 账号级固定出口）**：本轮新增账号专属代理出口（按账号分配 mihomo 出口节点、专属本地监听端口）与停用账号仍进签到列表并继续自动签到的逻辑；本卡结论未受影响。

> **2026-12-19 复核（WorkBuddy 模型探针与测速）**：本轮改动 `adminapi_handlers.go、userapi_handlers.go`（模型条目补 `promos`/`busy_level` 字段；新增 WorkBuddy 可用性探针与输出测速 `wb_model_probe`/`wb_model_tps` 路由及前端按钮）；本卡结论未受影响。

> **2026-12-20 复核**：`server.go` 增加 `/api/v1/apps/` 分发路由；工单与 API 权限暂停结论不变。
\n\n> **2026-12-20 复核（认证接口路径去 .php）**：`server.go` 将 `/api/v1/apps/self.php` 路由改为 `/api/v1/apps/self`（并保留 `.php` 兼容）；本卡结论不变。

> **2026-12-20 复核（老账号补邮箱）**：`userapi_handlers.go` 仅新增两条补邮箱路由登记；工单与权限暂停结论不变。
