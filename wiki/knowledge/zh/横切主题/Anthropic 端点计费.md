---
kind: cross_cutting
name: Anthropic 端点计费
category: cross_cutting
scope:
    - 'internal/httpsrv/chat_part3.go'
    - 'internal/httpsrv/anthropicfail.go'
    - 'internal/httpsrv/anthropicbill.go'
source_files:
    - internal/httpsrv/anthropicbill.go
    - internal/httpsrv/chat_part3.go
    - internal/httpsrv/anthropicfail.go
    - internal/httpsrv/chat_part2.go
    - internal/app/logging_part3.go
    - internal/app/logging_cost.go
    - internal/app/response.go
    - internal/httpsrv/quota_fail_mark.go
---

## 结论

> **2026-12-10 关联变更**：`anthropicStream` 的失败收尾新增一步「按上游原文
> 补记额度冷却」（`httpsrv/quota_fail_mark.go`）。它只在上游失败时执行，
> **不影响计费**：失败路径本来就不计费，成功路径也不调用它。
> 动机见「额度耗尽按失败文本补记冷却」。

> **2026-12-04 双通道改造**：本卡片的计费链路说明仍然有效（算价 → 折扣 → 扣费），
> 但「扣到哪个口袋」已改为双通道分流（见「双通道计费体系」卡片）：
> `BillingCharge` 在算出 `charged` 后由 `PickBillingChannel` 决定走余额还是
> Token Plan。Anthropic 端点与 OpenAI 端点走的是同一条 `BillingCharge`，
> 因此这个改动对两者同时生效。
>
> 另：原卡片提到的「额度包消耗记账（usedExtra 时 GrantConsume）」已在余额
> 通道中移除——两条通道互斥，走余额时不动额度包。

> **2026-12-05 关联变更**：`BillingCharge` 的 Token Plan 分支改为按档位扣减
> （`GrantConsumeTier`）。Anthropic 端点走同一条 `BillingCharge`，
> 因此同样生效——日额度不会被 Anthropic 端点的初级档调用之外的请求消耗。

`/v1/messages`（Anthropic 协议）的**两条成功路径都必须扣费**，且计费出口
与 chat 端点共用同一个 `finishLog`：

| 路径 | 计费点 | usage 来源 |
|---|---|---|
| 非流式 | `anthropicWriteSuccess` 的 else 分支 | 上游 chat 响应体的 `usage` |
| 流式 | `anthropicStream` 收尾后 | `StreamOutcome.Usage`（管道从末帧采集） |
| 失败（流内错误 / 读流中断） | **不计费** | — |

### 缺陷历史（2026-12-03 修复）

改造前 Anthropic 端点整条成功路径都不调 `BillingCharge`：用户只要把 SDK 的
base_url 指到 `/v1/messages`，同样的模型、同样的上游账号，**一分钱不花**。
这不是理论风险，是直接的收入损失——所以它必须与 chat 端点走同一个出口，
而不是"再写一份计费调用"。

### 为什么必须复用 finishLog 而不是自己调 BillingCharge

`finishLog`（`chat_part2.go`）在调 `BillingCharge` 前做了三件事，任何一件漏掉
都会让账目与 chat 端点分叉：

1. `billModel = SourceRequestModelName(res.Source, model)` —— 按**源内真实模型名**
   计价，别名只对外展示。自己传 `model` 会让「同一真模型走不同别名」按两套价算。
2. `keyID = intOfAny(res.SourceKey, "id")` —— 贡献者用自己的上游账号时只收平台
   服务费（×0.1），不传就按全价扣。
3. `stream` 透传 —— 只有流式才允许把余额扣成负数（透支口径）。

因此 `anthropicbill.go` 只包一层变量 `anthropicBill` 指向 `finishLog`，
不复制逻辑。

### usage 口径

- 非流式：解析**上游 chat 响应体**的 `usage`，用 `app.ExtractUsageTokens`。
  不能从转换后的 Anthropic 体重取——转换会把 `prompt_tokens` 改名成
  `input_tokens`，且缓存字段可能被丢掉，两边会算出两个不同的数。
- 流式：`StreamOutcome.Usage`，由 `app.collectFrameMetrics` 从末帧采集
  （chat 帧的 `usage`，或 Anthropic `message_delta` 的 `usage`）。
- **上游没给 usage 时按零用量照记**，与 chat 端点一致：零用量不是"不调用计费"，
  而是"这次没有量"。若改成直接 return，上游漏报 usage 就等于免费。

### 为什么计费放在响应之后

与 `finishLog` 的既有约定一致：响应字节已经写给客户端，扣费/写日志失败都不能
再改变客户端看到的东西。所以调用点都排在 `WriteJSONRaw` / 流式收尾**之后**。

## 测试

`internal/httpsrv/anthropicbill_test.go`（`.gitignore` 忽略 `_test.go`，本地跑）：

- 非流式成功计费一次，usage 取自上游响应体，`stream=false`
- 流式成功计费一次，usage 取自末帧，`stream=true`
- 流式失败（读流中断）**一次都不调用**
- 无 usage 的成功响应仍走计费（零用量）

## 关联

- 计费实现与折扣/额度包口径见 `internal/app/logging_part3.go` 的 `BillingCharge`
- 流式透支限制器见「流式透支掐断与余额下限」
- 失败错误形状见「上游错误码与对外错误契约」
> **2026-12-06**：额度扣减入口改为 `consumeTokenPlan`，Anthropic 端点经
> 同一 `BillingCharge` 路径自动继承「按实际源档位扣包 + 未覆盖部分明确结算」。

## 复核记录
- 2026-12-12：核对 `internal/httpsrv/anthropicbill.go`（anthropicBill L17→finishLog）、`anthropicfail.go`（anthropicStream L102、计费 L134）、`chat_part3.go`（anthropicWriteSuccess L12、非流式计费 L34）、`chat_part2.go`（finishLog L164）、`app/response.go`（ExtractUsageTokens L30）、`app/logging_part3.go`（BillingCharge L23）、`billingchannel.go`（PickBillingChannel）等 7 个源文件。两条成功路径必计费、失败不计费、usage 取上游/末帧、计费在响应后、复用 finishLog 不做第二份等断言全部与代码一致；「quota_fail_mark.go 失败路径补记冷却不影响计费」也确认。结论与代码一致，未改动。

- 2026-12-10 复核：/v1/messages 在选源后新增同一道 dsh 会话头闸门（400 session_id_required）；计费与流式收尾逻辑未变。

- 2026-12-09：response.go 新增首字节时间戳、chat_part2.go 把日志耗时改为端到端；属统计口径修正，不改变计费与 Anthropic 端点换算。

- 2026-12-07（Go 去重批）：本文件涉及的源码仅发生「工具函数改调统一实现」的机械替换（Itoa / TruncRunes / BoolToIntVal / IntPtrOf / OrDefault / MaxInt），逻辑与行为未变；本卡结论已按代码复核。

- 2026-12-07：`internal/app/response.go` 删除零引用 `PipeStream` / `PipeStreamProto`（通用转发助手，已被各协议专用实现取代）；计费口径本身未变。
- 2026-12-07：`internal/httpsrv/chat_part2.go` —— 删除零引用符号/订正注释；本卡结论已按代码复核。
- 2026-12-07：`internal/app/response.go` —— 订正注释/接入新实现；本卡结论已按代码复核。
- 2026-12-07：`internal/httpsrv/anthropicfail.go` —— 订正注释/接入新实现；本卡结论已按代码复核。
- 2026-12-07：`internal/httpsrv/chat_part3.go` —— 订正注释/接入新实现；本卡结论已按代码复核。
- 2026-12-09：同日改的是该端点上游的检测判定（扫描范围，见「内容安全检测与封禁」卡），`moderationCheck` 的调用签名与位置未变，本卡结论不变。
- 2026-12-07：`internal/app/response.go` —— 订正注释/接入新实现；本卡结论已按代码复核。
- 2026-12-07：`internal/httpsrv/anthropicfail.go` —— 订正注释/接入新实现；本卡结论已按代码复核。

## 2026-12-08 补充：本端点也挂了内容安全检测

`handleAnthropicMessages` 在 `anthropicPrepare` 之前调用
`s.moderationCheck(w, r, chatBody, src, c, tierOfSrc(src))`。

必须挂的理由：三条数据面入口（`/v1/chat/completions`、`/v1/responses`、
`/v1/messages`）走的是各自独立的选源与预处理函数，只挂一条的话
**换个端点就能绕过检测**。

用 `chatBody`（`AnthropicToChat` 转换之后）而不是原始 body：
`ModerationText` 认的是统一的 `messages` 结构，Anthropic 的 content 分块
在转换后才是那个形状。计费口径本身未变。

## 2026-12-09 补充：/v1/messages 补采样校验与输出封顶

`internal/httpsrv/chat_part3.go` 本轮两处改动，**计费口径未变**：

- `:124-126` 在 `AnthropicToChat` 之后、发上游之前调
  `app.ValidateSamplingParams(chatBody)`：temperature 0~2、top_p 0~1，
  类型只认 JSON 数字（不做字符串宽容解析）。改前这两项原样搬给上游，
  客户端发 `-1` / `"0.5"` 只能等上游回 400，用户看到的是「上游报错」
  而不是「你哪个参数传错了」。与 `/v1/chat/completions` 同一份实现
  （见「采样参数范围校验」卡）。
- 输出封顶与上下文预算：上限未知时按 `app.CtxMaxOutputCap` 兜底，
  负数 `max_tokens` 直接删字段（见 `internal/app/maxoutput_clamp.go:111-150`）。

计费仍在响应之后按 usage 走 `finishLog`，与本次改动无关。

- 2026-12-13：`anthropicfail.go` 的 `anthropicFail` 与 `anthropicStream` 新增「上游排队」改判（429 + Retry-After + type=upstream_queued）；计费口径未变，失败仍不扣费。

- 2026-12-09：本卡引用的源码有改动，已按代码复核。改动内容：`failover_keys.go` 在账号层补「是否新会话」复查（开关 `account_session_guard`，默认关闭，关闭时行为不变）；`chat_part3.go` 把会话身份计算移到协议转换与选源之前（开关 `messages_bound_priority`）。本卡结论未因此改变。

- 2026-12-11：`chat_part2.go` 新增 `ipInfoOf(res)`，`logFailure` / `finishLog` 的 `LogParams` 多带一个 `IPInfo`；Anthropic 路径经同一函数写日志，计费口径未变。（本卡结论已按代码复核）

> 2026-12-15：`chat_part2.go` 的 `LogParams.Chars` 改取裁剪前字符数（`qualityMeta.PromptChars`）；Anthropic 路径仍传空 `qualityMeta`，计费口径未变，本卡结论不变。

- 2026-12-15：本轮改动仅压缩注释、等待期保活接线（stream_prelude.go）与失败收尾判据调整，未改变本卡结论；已按代码复核。
- 2026-12-15：本卡所引源文件随「上下文裁剪改自动学习」有改动（请求路径不再按估算提前裁剪；超限时裁一次重试并自动学习容量）。本卡其余结论未变。

> 2026-12-16 复核：本轮改动（请求日志先占位后回填 + 按量付费档位百分比）已核对，本卡结论未受影响。
> 日志占位口径见[请求日志先占位后回填](请求日志先占位后回填.md)，定价口径见[商品定价与计费口径](商品定价与计费口径.md)。
