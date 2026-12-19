---
kind: bugfix
name: WorkBuddy 渠道校验（11-128）拦截与提示词指纹改写
category: 反代协议
scope:
  - internal/app/workbuddy*.go
source_files:
  - internal/app/workbuddy_gatephrase.go
  - internal/app/workbuddy_gateextras.go
  - internal/app/workbuddy.go
  - internal/app/workbuddy.go
  - internal/app/workbuddy_effort_alias.go
  - internal/app/workbuddy.go
  - internal/app/param_hint.go
  - internal/app/upstream_reject_test.go
---

## 结论

WorkBuddy 上游（copilot.tencent.com）对 **system / assistant 消息的提示词做大小写不敏感的
子串匹配**，命中「已知第三方 agent 的系统提示」就整条请求回 **HTTP 400 + 业务码 11-128**
（`Illegal API invocation from an unapproved channel`）。网关侧必须**在转发前把这张清单里的
句子改写成同义说法**，否则某些客户端的会话会**每一步都 400**。

2026-12-06 修复：此前只抹 `DeepSeek Harness` 这一个二元组，DSH 新版提示词里那段
「@ 路径说明」没被处理 → 同一份请求 400，而改写那一段后立刻 200。

## 别被 displayTips 带偏

上游随错误回来的 `displayTips` 写的是「这次调用没通过渠道校验，可能不是官方客户端发出的」——
**这句是误导**。实测：同一账号、同一模型、同一套请求头，只换 system 提示词的开头，
结果就在 400/200 之间切换。与账号、额度、UA、设备号、IP 全都无关，换账号/换区域结果一样。

## 实测证据（2026-12-06，本机源 79，账号 796/793 直打上游）

| 试验 | 结果 |
|---|---|
| system 只放 `You are an AI agent powered by DeepSeek Harness.` | **400** |
| system 只放 `You are a coding agent powered by the <model> model.` | 200（单句不拦） |
| 把线上被拒的真实请求原样重放 | **400** |
| 同一条请求，只改掉「@ 路径说明」那一段（10 处） | 200 |
| 只改身份那句（`coding agent powered by`） | **仍 400** |

结论：**不是某一句被拉黑，而是一组句子**——单句可能过，凑齐了就拒。所以「抹掉某个关键词」
这种修法注定被下一版 prompt 绕过，必须按表逐条改写。

## 修法与热加载

- 默认表在 `workbuddy_gatephrase.go`：固定句式表 + 第三方 CLI 自述句的形状正则
  （grok / claude / codex 这类客户端会自报身份）。
- **上游加词条不必发版、不必重启**：往 settings 写一行
  `gateway.fingerprints.workbuddy`（JSON，见下），额外规则排在默认表**前面**生效，
  settings 的 5s 缓存写完立即失效；坏行只跳过，坏 JSON 退回默认表。
  ```json
  {"phrases":[["改前","改后"]],
   "patterns":[{"re":"正则","to":"改后"}]}
  ```
- 应用点在 `WorkBuddyPrepareBody`：**只改 system / assistant**（上游只扫这两个 role），
  user / tool 是调用方原话，不篡改；`developer` 先转成 `system` 再处理。
- 表之后还有一道兜底：任何**未登记**的 `DeepSeek Harness` 二元组也一并抹掉。
- 只做**措辞替换，不插不可见字符**：上游会把不可见字符先归一化再匹配，零宽字符不可靠。
- 表必须**幂等**：每行的「改后」都不含任何一行的「改前」片段，重复处理不会越改越乱。
- 同义句的多个宿主版本都要覆盖（例如 `paths the user …` 与 `paths that the user …`），
  少写一行就等于没修。

## 兜不住的时候会怎样

单靠改写必然会有「上游新增词条、网关还不知道」的时刻。这一层的兜底不在改写表，
而在**换源**：这类 400 会被判成策略拒绝，停掉本源剩余账号、交给其它上游重试
（判据与代价见「上游策略拒绝与换源判定」）。两边都失败时，对外文案由
`paramHintFor` 单独识别，直接说「被上游渠道校验拦截」，**不会**再让调用方去
「检查 messages/tools」。

## 排查清单

1. 先看 `request_logs.upstream_error`：`unapproved channel` / `illegal api invocation` 才是这道门。
   同一个业务码 11-128 还用于「缺会话 id」「首条不是 system」两道门，**判据要 code + msg 两半都要**
   （`isChannelGateBody`）。
2. 从 `runtime/logs/payload/` 取被拒请求的**发出体**，直接在 system 里二分：先原样重放确认能复现，
   再按段落改写，直到 200。**先按段删，不要逐字符猜**（实测一次就能定位到「@ 路径说明」那段）。
3. 别去查账号、额度、UA、设备号——方向是错的。

## 关联

- 表来源：本机参照实现 `dsh-connect-workbuddy@5.35.0` 的 `CHANNEL_GATE_PHRASES` /
  `CHANNEL_GATE_PATTERNS`（唯一会跟着上游变化的活样本，上游加词条时先看那份清单）
- 出站身份头与设备号派生：`workbuddy.go` / `workbuddy.go`
- 出站思考档位换名（xhigh → max）：`workbuddy_effort_alias.go`
- 拒绝后的换源判定：见「上游策略拒绝与换源判定」

## 复核记录

- 2026-12-12：核对 `internal/app/workbuddy_gatephrase.go`（固定句式表 + 形状正则）、`internal/app/workbuddy_gateextras.go`（settings 热加载 `gateway.fingerprints.workbuddy`）、`internal/app/workbuddy.go`（只改 system/assistant、developer 先转 system）、`internal/app/param_hint.go` / `upstream_reject_test.go`（11-128 识别）。结论与代码一致，未改动。
- 2026-12-19：WorkBuddy 客户端版本从 5.7 系列升到 5.8.3（UA 与归属头同步），对话头集合未变；拦截规则与校验口径未变。
- 2026-12-19：模型目录读取改用插件国区复合 UA 并按 cli 清单过滤（`workbuddy_probe.go`），不改对话请求头与拦截规则。
