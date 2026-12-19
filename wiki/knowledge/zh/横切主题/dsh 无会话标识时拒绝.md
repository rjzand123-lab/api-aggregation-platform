---
kind: knowledge
name: dsh 无会话标识时拒绝
category: 横切主题
scope: 项目
source_files:
  - internal/app/dshsession.go
  - internal/httpsrv/chat.go
  - internal/httpsrv/chat.go
  - internal/httpsrv/dshsession_gate.go
  - internal/httpsrv/keyfields.go
  - internal/httpsrv/userapi_keylimit.go
---

# dsh 无会话标识时拒绝

## 要解决的问题

dsh 每个请求都带 `User-Agent: deepseek-harness/<版本> (+URL)`，这个产品名由 dsh 强制写入、无法关闭。
但它**默认不发** `X-Session-Id`，网关只能退回「system + 首条 user」的内容指纹。
长对话里首条 user 会被裁剪或改写，指纹随之漂移，同一段对话在多个账号之间来回跳。
反代渠道本身禁止第三方转发，多账号切换是最明显的风控特征，触发后表现为限流、冷却、回答波动。

## 判定规则

四个条件同时成立才拒绝：

0. **该渠道开启了会话粘性**（`SessionAffinityEnabled(src)`，源级三态覆盖全局 `key_session_affinity`）——前置条件，粘性关闭的渠道本来就随机选号，拦了没意义
1. UA 含 `deepseek-harness`（不区分大小写）
2. 没带 `X-Session-Id` / `X-Conversation-Id` / `X-Chat-Id` 任意一个
3. 该密钥没有明确接受随机分配

内容指纹**不参与判断**——它总能算出来，但正是它会漂移。

## 三态开关（client_keys.dsh_session_accept）

- `-1` 跟随全局 `settings.dsh_session_enforce`（默认）
- `0` 明确拒绝：没带会话标识就报错
- `1` 接受随机分配：放行，走内容指纹兜底

## 密钥显式拒绝优先于全局关闭

`DSHSessionKeyRefuses` 单独回答「用户有没有明确说不」。
全局开关关掉时，密钥显式 `0` 仍然要拦——否则「关全局」会把已经表态拒绝的用户一起放开，等于替他改了主意。

## 为什么不用 trim_accept 那个开关

`trim_accept` 的语义是「超长时允许裁剪历史」，与「允许随机分配账号」是两件事。
共用会让用户勾一个开关改变两个行为，属于隐式耦合。

## 三条数据面入口都要挂

`/v1/chat/completions`、`/v1/responses` 走 `chat.go`；`/v1/messages` 走 `chat.go`。
三条入口各自独立选源与预处理，只挂一条的话换个端点就能绕过。
位置都在**选源之后、预处理之前**：选源后才有本次密钥行，预处理前 body 还没被改写。

## 对外错误码

`session_id_required`（400），已登记在 `errcodes.go`。文案给三条出路：加请求头、装插件、开密钥开关。

## 验证要点

- dsh UA + 无会话头 → 400 `session_id_required`
- 普通 UA → 不受影响
- 密钥勾选接受 → 200
- 密钥信息有 10s（进程内）/ 15s（Redis）缓存；直接改库不刷新缓存，验证时要走 API 保存或换新密钥

## 后台全局开关

`dsh_session_enforce`，缺省 1。大面积误拦时关掉即可全局放开，但密钥显式拒绝的仍会拦。

## 用户可自助的两条路

1. 请求头加 `X-Session-Id`（支持自定义头的客户端，零安装）
2. 接入指南「会话粘性」一节的安装命令（dsh 用户）
3. 密钥页「接受随机分配账号」（接受同对话可能切号）

## 复核记录

- 2026-12-12：核对 `internal/app/dshsession.go`、`internal/httpsrv/dshsession_gate.go`、`chat.go`、`chat.go`、`keyfields.go`、`userapi_keylimit.go` 等 6 个源文件。`NeedSessionIDForSource`（dshsession.go:91）、`dshSessionRequired` 三入口（chat.go:85、internal/httpsrv/chat.go:114）、`session_id_required`（400）等断言与代码一致；client_keys.dsh_session_accept 三态、密钥显式拒绝优先均确认。结论与代码一致，未改动。

- 2026-12-15：本轮改动仅压缩注释、等待期保活接线（stream_prelude.go）与失败收尾判据调整，未改变本卡结论；已按代码复核。

> 2026-12-16 复核：本轮改动（请求日志先占位后回填 + 按量付费档位百分比）已核对，本卡结论未受影响。
> 日志占位口径见[请求日志先占位后回填](请求日志先占位后回填.md)，定价口径见[商品定价与计费口径](商品定价与计费口径.md)。

> **2026-12-19 已复核**：本轮修复 Trae 流内限流被报成 502 涉及本卡引用的源文件；已按当前代码复核，结论未变。
