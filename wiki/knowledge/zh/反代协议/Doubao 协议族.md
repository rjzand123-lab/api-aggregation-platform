---
kind: module
name: Doubao 协议族
category: 反代协议
scope:
  - internal/app/doubao*.go
source_files:
  - internal/app/doubao.go
  - internal/app/doubao_abogus.go
  - internal/app/doubao_block.go
  - internal/app/doubao_body.go
  - internal/app/doubao_body_model.go
  - internal/app/doubao_body_option.go
  - internal/app/doubao_body_prompt.go
  - internal/app/doubao_body_test.go
  - internal/app/doubao_catalog.go
  - internal/app/doubao_catalog_fetch.go
  - internal/app/doubao_catalog_fetch_test.go
  - internal/app/doubao_credits.go
  - internal/app/doubao_credits_test.go
  - internal/app/doubao_catalog_test.go
  - internal/app/doubao_cookie.go
  - internal/app/doubao_frame.go
  - internal/app/doubao_normalize.go
  - internal/app/doubao_pipe.go
  - internal/app/doubao_stream.go
  - internal/app/doubao_stream_meta.go
  - internal/app/doubao_test.go
---

# Doubao 协议族

## 一句话

豆包（字节跳动）上游**不是标准 SSE**，而是 `id: / event: / data:` 三行一帧、空行分隔的文本帧流，且**恒为流式**；认证是**纯 cookie**（不需要 a_bogus 签名），每轮只发一条 message，整段对话历史必须由网关自己压平进一个文本块。

## 请求 / 响应形状（三行帧，不能复用通用 SSE）

- 帧边界是 `
?

?
`，`data` 可多行；必须自己切帧并**保留未成帧的尾巴**（网络读边界与帧边界不对齐），见 `doubao_frame.go`。
- 用只认 `data:` 的通用 SSE 解析器会**静默丢掉全部内容**：HTTP 200、指标正常、客户端空回复，无可查错误。
- 首字在 `STREAM_MSG_NOTIFY`（不是 chunk）；结束只认 `SSE_REPLY_END`，读到 EOF 却没见到它 = 截断，必须报错；上游**不给 token 用量**，usage 只能本地估算（`doubao_stream.go` / `doubao_stream_meta.go`）。
- 非流式由 `doubao_normalize.go` 的 `DoubaoCompletionFromFrames` 聚合；`doubao_pipe.go` 负责按帧分派，避免把 event 行当无 data 事件发出去。
- 块结构靠 `block_type` / `parent_id` 区分：10000 文本、10040 思考容器、10000 且 parent 在 thinkingIds 集合内是思考正文、2074 生图；`thinkingIds` 必须**跨帧保持**（`doubao_block.go`）。

## 凭据（cookie）

- `DoubaoCredential` 字段：`Cookie` / `UserAgent` / `Referer` / `SecChUa` / `Query` / `MsToken`；既接受 JSON 也接受浏览器里直接复制的裸 Cookie 头（`doubao.go`）。
- 核心 cookie 缺一即判会话不可用：`sessionid`、`sessionid_ss`、`sid_tt`、`uid_tt`；其余反爬项缺失不阻断（`doubao_cookie.go`）。

## 最容易改错的地方

- 请求体有**硬上限 262144 UTF-8 字节**，必须本地先量；超限时上游回 710020202，与「会话失效」同一个码，事后无法区分（`doubao_body.go`）。
- 豆包**不做历史回填**，每轮只发一条 message；历史必须由 `doubao_body_prompt.go` 压平成带角色前缀的纯文本，tool 结果写成 `[tool result]` 围栏。
- `summary` 是**累积快照**而非增量，直接拼会整段重复，必须只取新增尾部（`doubao_block.go`）。
- 710022004 是人机验证风控，重试只会更严，必须原样上报并提示去过滑块。

## 模型清单与档位（2026-12-13 更新）

- **清单来源（2026-12-14 改）**：`brief_list` 已不再返回 `coco_deep_thinking` 菜单（8 个 entry 全是 `coco_instruction`/`coco_record_web_old`，`item_list` 全空），改用**聊天页 SSR**：`GET https://www.doubao.com/chat/`（带 Cookie），HTML 里 `actionBarBriefList.rawResponse` 内嵌的就是原 `brief_list` 完整响应，结构与解析器完全一致。`DoubaoFetchCatalog` 已改为优先走这条路，失败才回落静态表（`DoubaoCatalogModels`，20 个）。
- 提取 `rawResponse` 必须**按大括号配对扫描**，不能用正则：这段 JSON 约 150KB、含大量转义斜杠，正则会在第一个内层大括号处截断。
- `probe_relay.go` 的 doubao 分支此前是「不假装能拉，让管理员手填」，已改为真拉；这是后台「获取模型列表」按钮返回「请手动填写模型 key」的直接原因。
- 每个条目带 `DefaultEffort`：该模型在上游菜单里的默认档位（`reasoning_effort_config.default_level`）。未显式指定档位时用这个值，**不是无脑 5**。
- 档位取值：3=低 4=中 5=高 6=极高 7=最高 **8=自动**。「自动」「豆包 2.1 Lite」的默认档是 8；硬发 5 会让上游的自动选档失效，且客户端看不到任何报错。
- 任务模式判据仍是 `person-` 前缀 + 白名单（5/9/seed-lite-7b）。按 2026-11-30 菜单实测，18 个模型的场景归属与该判据**完全一致**，故未改为按 `conversation_mode_list` 判定。
- 上游改名过一次：`3` 从「豆包 2.1 Turbo」改为「**专家**」。

## 思考档位与关闭（2026-12-13 实测）

- 上游档位只有 **3低 4中 5高 6极高 7最高**，没有 8；网关对外四档映射到它够用。
- **关闭思考**：`need_deep_think=0`（实测 0 与 2 都不产生 thinking_block，3 产生）。客户端传 none/off/disabled/false/0 时 `doubaoThinkOff` 判定并置 0，`ext.use_deep_think` 同步写字符串 "0"。
- 修复前客户端要关闭、实际仍发 3，用户点了关闭还在思考且无任何报错。
- `conversation_mode` 发数字（任务 "2"/对话 "1"）实测可用，未改成 chat/office 字符串。

## 积分与倍率（2026-12-13 实测）

- **额度优先于积分（2026-12-13 修正）**：用户网页上看到的余额是**额度**，不是积分。`RelayAccountCredits` 的 doubao 分支已改为额度为主显示、积分只在 >0 时作补充，避免「有额度却显示 0」的误判。
- 额度 `POST /alice/commerce/sale/subscription/quota/summary/`，**product_line 必须是 `membership`**：只有它返回 `quota_remaining_amount`、`quota_blance_usage`（明细：套餐/赠送各自 total/used）与 `switch_data.show_consumption`，传 `doubao` 会缺这些。无会员时上游仍回 200 且 `hasActiveSubscription=false`，属正常状态不是失败。
- 额度金额是**带千分位的字符串**（如 `"2,342"`），解析前必须去逗号，否则 ParseFloat 失败静默变 0。
- **活动赠送额度（2026-12-14 新增显示）**：同一响应里的 `incentive_quota_section.window_limit_groups[]`，`feature_group="doubao_activity_reward_quota"`，`window_limits[].total_amount` 就是签到攒下的额度，`end_time` 是毫秒时间戳（到期日）。
  实测它与 `quota_blance_usage` 里「赠送」那一栏**是同一笔钱**（都是 200），所以文案只在「活动额度 > 赠送栏」时才单独加一段，否则同一笔显示两遍；到期日始终补在末尾。
  当前输出形如：`剩余额度 2342（套餐 2142 + 赠送 200），活动额度 01-12 到期`。
   **额度包明细（2026-12-14 方案 A 新增）**：`doubaoParseQuotaBody` 现在把 `quota_blance_usage` 各分类
   （套餐/赠送）按 `{name, capacity, remain, end_time}` 填进 `Packages` 返回，由 RelayAccountCredits
   一并缓存到 `relay_account_state.credits_packages`，前端账号行据此逐条列出「额度包：套餐 剩 X / 赠送
   剩 Y 到期 MM-DD」。防重复口径不变：活动赠送若已被「赠送」栏包含就不重复列，否则补齐一条「活动赠送」。
- 积分：`POST /commerce/benefit_supply/credit/get_credit_num_optional_tasks`，body `{need_tasks:true}`，取 `data.credit_info.total_credit_num`。**没有 /alice 前缀**，与额度不是同一组上游；实测账号普遍为 0。
- Bot 额度 `/alice/bot/get_bot_create_quota` 实测能通，暂未接入。
- 倍率：上游把价格倍率写在 `tag_list[].text` 文案里（`0.65x`、`限时优惠 0.01x`、`新上线 0.80x`），无独立数字字段。`doubaoTagMultiplier` 从文案解析；无数字的标签（「小额免费」）返回 nil，前端显示「—」，不编值。
- 签到：`POST /alice/ug/campaign/landing/checkin`，body `{"scene":"pc_incentive_task_mvp_v3","biz_params":{},"AgwCommonParam":{}}`，返回 `checked_in/reward_amount=200/idempotent`。**2026-12-13 已接入并实测签到成功**（`reward_code:"quota_grant"`，奖励是额度不是积分）。
- **设备号陷阱（2026-12-13 实测，最容易踩）**：URL 参数 `device_id/tea_uuid/web_id` 不能写死，必须取 LARK JWT（`LARK_SUITE_ACCESS_TOKEN`）里 `session_extra.web_device_id`。写死成别人设备号会让活动类接口（v3/detail、checkin）一律返回 `campaign not found`，而对话接口不校验——所以只在签到/活动时暴露，极具迷惑性。

## 关联

- 流式管道边界与凭据脱敏：见《流式管道边界与凭据脱敏》

## 复核记录

- 2026-12-07（Go 去重批）：本文件涉及的源码仅发生「工具函数改调统一实现」的机械替换（Itoa / TruncRunes / BoolToIntVal / IntPtrOf / OrDefault / MaxInt），逻辑与行为未变；本卡结论已按代码复核。

- 2026-12-13（第三批）：**签到打通**。根因是写死的设备号导致活动接口按「别人的设备」隔离；改为从 LARK JWT 现算设备号后签到成功（200 额度）。`AgwCommonParam` 传 `{}` 即可。
- 2026-12-13（第二批）：补「关闭思考」`need_deep_think=0`、积分查询、倍率解析三件，均已实测。签到因缺 scene/AgwCommonParam 未接入。
- 2026-12-13：`doubao_catalog.go` 补 18 个模型（新增 GLM 5.4 / MiMo V2.6 Pro·Flash / Qwen 4 Max / Qwen 3.8 Max·Flash）、`3` 改名「专家」；`doubao_body_model.go` + `doubao_body_option.go` 支持档位 8（自动）并按模型默认档回落。结论已按代码复核。
- 2026-12-07：`internal/app/doubao_pipe.go` —— 订正注释/接入新实现；本卡结论已按代码复核。
- 2026-12-15：复核 `internal/app/doubao*.go`（20 个文件）自 2026-12-14 `3eede8a`（额度包明细方案 A）以来**零 diff**：`doubaoParseQuotaBody` 仍是把 `quota_blance_usage` 各分类按 `{name, capacity, remain}` 填进 `Packages`、活动赠送只在超出「赠送」栏时补一条并带 `end_time`（`doubao_credits.go:181-227`）。额度优先于积分、product_line=membership、千分位字符串去逗号、设备号取自 LARK JWT 等断言未变。

- 2026-12-19（签到签名）：签到领取接口要求页面安全 SDK 的 `a_bogus` 签名，缺失即 `710010702`（实测与开源 LAVARONG/DoubaoWork2API 一致）。新增 `doubao_abogus.go` 纯 Go 实现（SM3 + 非标准 RC4 + 字母表 base64，参数 page_id=26930 / aid=497858），与 Python 参考实现逐字节对照通过；签到请求改为活动页形态：UA 带 `SamanthaDoubao` 且加 `SamanExplorer`、query 固定顺序（`aid=497858`、`web_platform=desktop`、`doubao_pc_version=5.76.40`、`pc_version=2.38.7`、`runtime=web`、`web_tab_id` 每次新、`msToken` 在签名内）、请求体 `{"scene":"pc_incentive_task_mvp_v3"}`，签名放在 query 末尾。`710010702` 不再标 unsupported（补签名后应消失；再出现说明算法升级），保留 failed 并带错误码。
- 2026-12-19（签到修复）：对照 DoubaoWork-Daily 等开源实现，签到请求单独走电脑版身份——UA 必须带 `SamanthaDoubao`（活动页以它判是否电脑版，缺了提示「仅支持在豆包电脑版参与」）、query 改电脑版口径（`aid=1044603`、`client_platform=pc_client`、`web_platform/doubao_device_platform=desktop`、`pc_version=2.33.5`、`runtime_version=3.42.2`），请求体带按设备现算的 `AgwCommonParam`（明文 JSON 字符串，`Agw-Js-Conv: str`）。聊天/菜单仍走网页身份，不受影响。另：`710010702` 改为 `unsupported`（活动页要官方 SDK 现场签名，纯接口复现不了，且失败会消耗当天额度，不再当天重试）；签到失败文案补带原始错误码。
- 2026-12-19（身份对齐）：对照 4 个开源实现（dsh-connect-doubao、doubao-2api、doubao-free-api、doubaowebapi）后修正——网页登录的 Cookie 必须配**网页身份**：默认 UA 去桌面 `SamanthaDoubao` 后缀、Referer 改 `https://www.doubao.com/chat/`、默认 query 改网页口径（`aid=497858`、`pc_version/doubao_pc_version=3.46.7`、`web_platform=browser`，补 region/sys_region/tz_name、去桌面 runtime/channel/client_platform）；凭据带网页指纹时整套替换默认 query（不再混搭），设备参数补 `fp=verify_<设备号>`；有 `passport_csrf_token` 时补 `x-tt-passport-csrf-token` 头。接口地址与请求体字段未变。
- 2026-12-19：修 `doubao_pipe.go` 读取循环：原来用 `SSEError() != ""` 判断「出错即停」，而 `SSEError()` 在未见 `SSE_REPLY_END` 时就报截断，导致第一段内容到达即中断读取、所有流式请求都被判「流被截断」。改为只认 `conv.errMsg != ""`（真正的 STREAM_ERROR 帧）；补 `TestDoubaoPipe_ReadsToEndAfterFirstContent`。实测同源同账号小/大上下文均正常收到结束标记。
- 2026-12-12：核对 `internal/app/doubao_stream.go`（`STREAM_MSG_NOTIFY` L118 / `SSE_REPLY_END` L114）、`internal/app/doubao_stream_meta.go`（截断必报错）、`internal/app/doubao_cookie.go`（核心 cookie `sessionid/sessionid_ss/sid_tt/uid_tt` L13）、`internal/app/doubao.go`（`DoubaoMaxBodyBytes=262144` L37 / 710020202）、`internal/app/doubao_normalize.go`（710022004 人机验证）、`internal/app/doubao_block.go`（`thinkingIds` 跨帧保持）。结论与代码一致，未改动。

> **2026-12-19 复核（停用仍签到 + 账号级固定出口）**：本轮新增账号专属代理出口（按账号分配 mihomo 出口节点、专属本地监听端口）与停用账号仍进签到列表并继续自动签到的逻辑；本卡结论未受影响。

> **2026-12-21 复核（思考档位扩展）**：`doubao_body_model.go` 的档位名映射把 `minimal` 与 `low` 同落 3；本卡结论不受影响。
