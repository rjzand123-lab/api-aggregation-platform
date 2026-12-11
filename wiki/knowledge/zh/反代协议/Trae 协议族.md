---
kind: module
name: Trae 协议族
category: 反代协议
scope:
  - internal/app/trae*.go
source_files:
  - internal/app/trae.go
  - internal/app/trae_gateway.go
  - internal/app/trae_account.go
  - internal/app/trae_account_util.go
  - internal/app/trae_aggregate.go
  - internal/app/trae_aggregate_part2.go
  - internal/app/trae_checkin.go
  - internal/app/trae_checkin_device.go
  - internal/app/trae_claim.go
  - internal/app/trae_device.go
  - internal/app/trae_device_info.go
  - internal/app/trae_echo.go
  - internal/app/trae_identity.go
  - internal/app/trae_login.go
  - internal/app/trae_login_callback.go
  - internal/app/trae_login_flow.go
  - internal/app/trae_login_poll.go
  - internal/app/trae_login_region.go
  - internal/app/trae_part2.go
  - internal/app/trae_part3.go
  - internal/app/trae_part4.go
  - internal/app/trae_part5.go
  - internal/app/trae_probe.go
  - internal/app/trae_probe_part2.go
  - internal/app/trae_rates.go
  - internal/app/trae_rates_part2.go
  - internal/app/trae_stream.go
  - internal/app/trae_stream_part2.go
  - internal/app/trae_speed.go
  - internal/app/trae_test_account.go
  - internal/app/traevault.go
  - internal/app/traevault_part2.go
---

# Trae 协议族

## 一句话

Trae（CN / 国际 / 企业三态）是**私有 SSE 协议**：上游恒为 `HTTP 200 + event: output/token_usage/error/done` 事件流，请求走 `/api/agent/v3/llm_utils_chat`，鉴权同时带 `Authorization: Cloud-IDE-JWT` 与 `x-ide-token`；token 是 JWT。**2026-12-11 纠正：它是可以自动续期的**——旧版 `ExchangeToken` 用 refreshToken 换新 token 实测对生产账号全部有效，过期不再等于作废（详见《Trae 扫码登录与签到》的「自动续期」一节）。扫码登录与签到的流程细节见同一张卡，本卡讲协议族全景与最容易改错的地方。

## 请求 / 响应形状（SSE，非流式必须自己聚合）

- 响应**永远是 SSE**，即使客户端要非流式；非流式必须由 `trae_aggregate.go` / `trae_aggregate_part2.go` 把整段事件流聚合成 `chat.completion`，否则原始 `event:progress_notice` / `metadata` 帧会直接漏给客户端。
- `tool_calls` 内层字段名是 `function_call`，且**分片下发**：id/name 只在首片，后续片只有 index + arguments；首片缺 id 时 `trae_stream.go` 会生成并记忆，否则下游 tool/result 配对失败。
- 有工具调用时上游仍报 `finish_reason:"stop"`，必须改写成 `tool_calls`；没带 tools 时模型会漏 `<|FunctionCallBegin|>` 标记进正文，须清洗。
- 上游可能只发 `error` 就断流，需保留 lastErrorHint 并在收尾补可见提示。
- 登录是**轮询**：`GET authorization` → 浏览器扫码 → `POST /trae/api/v3/oauth/ExchangeToken`。

## 凭据与设备身份

- 必需字段 `token` / `gateway` / `appId`（`trae.go` 的 `traeRequiredFields`）；网关有白名单 `traeAllowedGateways`，防止被篡改凭据把网关指向内网。
- refreshToken **绑定签发时的设备**，所以 device_id / machine_id / ECDSA 密钥对必须由我们生成并持久化；私钥存 `relay_account_state`（MySQL，走 `KeyEncrypt`），登录中间态（PKCE verifier）才放 Redis 短 TTL（见 `trae_login.go`）。
- 签到设备号必须是**16 位纯数字**，其它形状上游回 9004；失败要换号并落库（`trae_checkin_device.go` / `trae_claim.go`）。

## 最容易改错的地方

- `appVersionCode` 必须取凭据里的 **buildId**（`trae_identity.go` 的 `traeDefaultVersionCode`）。用编造的日期值会让上游静默降级到 gemini-2.5-flash：回答又短又呆、reasoning_content 全空，看起来像模型不存在，其实是客户端身份被判旧。
- 老 appId `6e6f6b6d6a6b6f6e`（ASCII "nokmjkon"）已被注销，任何请求回 2001，表现为「HTTP 200 但无内容」，极易误判成账号失效。
- 倍率注册表 `batch_get_detail_param` 三个头缺一不可；`X-Ide-Version-Code` 用小值只回 6.5KB 空壳（静默降级）；function 要分批，实测 12 个会超时（`trae_rates.go` 取 6）。
- 探测 / 目录查询的 function 槽位必须与聊天一致（chat_v3），曾因用 solo_agent 导致目录永远查不到而聊天却正常。
- 复读是「伪成功」：HTTP 200、大量 output 事件、无 error、正文非空，唯一异常是逐字重复最后一条 user 文本且没有 token_usage，必须由 `trae_echo.go` 识别。
- 思考档位**必须在模型声明的 `options` 里**（`model_meta.effort_json`）：上游对不认识的档位静默忽略，不报错。所以「强制 light」只在声明含 light 时才成立，声明只有 high/extra_high 时低思考请求要落到 high，否则等于没发档位（实测 light 的思考 token 中位数反而高于 high）。解析与决策已拆成 `traeEffortDeclared` + `traeEffortPick`（`trae_part2.go`），决策是纯函数、可脱库单测。

## 关联

- 登录 / 签到流程细节：见《Trae 扫码登录与签到》
- 字段适配与思考意图：见《字段适配流水线与思考意图》

## 复核记录

- 2026-12-09：登记 `internal/app/trae_speed.go` 的低思考档位偏好；本次通用上游超时改动不改变 Trae 私有协议、凭据或 SSE 转换。
- 2026-12-11（思考档位 bug 修复）：`traeForcedLight` 改为必须命中模型声明的 `available` 才返回 light，声明不含 light 时交回正常映射（`low` → 声明最低档 `high`）。这是对 2026-12-09「实际接受范围大于 IDE 快照、可直接发 light」结论的订正：实测 `light` 思考 token 中位数 181 高于 `high` 的 166，且 `bogus_level` 同样不报错，证明上游对未知档位静默忽略。
- 2026-12-07（Go 去重批）：本文件涉及的源码仅发生「工具函数改调统一实现」的机械替换（Itoa / TruncRunes / BoolToIntVal / IntPtrOf / OrDefault / MaxInt），逻辑与行为未变；本卡结论已按代码复核。

- 2026-12-11（自动续期）：`internal/app/trae.go` 的 `TraeCredentialError` 不再断言「官方不提供自动续期」，改为按「有没有 refreshToken」区分两种过期文案；过期判定改为先看 `expiresAtMs`、缺失则读 JWT 的 `exp`。**本卡上一条「token 不能自动续期」的结论已被推翻并就地订正**，其余（必需字段、网关白名单、身份头）全部未变。
- 2026-12-11（缓存字段）：`internal/app/trae_stream.go` 与 `trae_aggregate_part2.go` 的 `token_usage` 解析改为共用 `usageOfMap`，补上 `cache_read_input_tokens` 等缓存字段。**协议层结论不变**（上游仍是 HTTP 200 + SSE、鉴权头不变、槽位白名单不变），只是此前漏解析了缓存字段。

### 选模型靠顶层 `config_name`（2026-12-11 实测纠正）

**此前本项目一直只发 `model_name`，这是错的**，也是「选了模型但回答没变」的根因。

| 请求体字段形态 | 结果 |
|---|---|
| 只发 `model_name=DeepSeek-V4-Flash` | 上游**静默忽略**，落到该 function 的默认管线（`provider=ep-20261202171509-c84zk`） |
| 只发 `config_name=DeepSeek-V4-Flash` | ✅ `provider=ali-deepseek-v4-flash` |
| 只发 `config_name=glm-5` | ✅ `provider=glm-5` |
| `model_name` + `config_name` 并存 | ❌ **4023 model is unknown** |
| `model` + `config_name`（同值） | ✅ 正常（与官方客户端一致） |

要点：

- `config_name` 必须**逐字等于**该 function 目录 `config_info_list[].config_name`，**大小写敏感**
  （全小写 `deepseek-v4-flash` 不在 roster 里，真实名是 `DeepSeek-V4-Flash`）。
- `custom_model` **不负责选模型**，它只是思考档位等附加参数的容器。
  实测「只发 custom_model」「model+custom_model 但不发顶层 config_name」都仍落默认管线。
- 模型还必须属于请求的 `function` 的 roster，否则 `4001 param is invalid`
  （`kimi-k2.8-preview` 只在 `solo_agent`/`solo_agent_remote`/`chat_v3`，不在 `solo_work_lite`）。
- 顶层 `model_name` 的真正语义是「内部模型变体名」（目录里形如 `<config>__dev`），
  常规请求应**完全省略**。实测填 `<config>__max` 会 4023，不要用。

### 缓存字段：上游给，但恒为 0（2026-12-11 实测）

`token_usage` 事件实际带 `cache_read_input_tokens` / `cache_creation_input_tokens`
/ `reasoning_tokens`，此前解析器只取三个基础字段（已修，见下条复核记录）。

但**把字段接进来之后读数仍恒为 0**：4 万 token 相同前缀连续请求（含固定
`session_id`、`system` role、多模型）均不命中；同账号 WB 侧命中率 98.3%。
结论：Trae 通道确实不命中前缀缓存。另实测 `/api/v1/commercial/get_session_usage`
系列路径全部 **404**，`/trae/api/v1/pay/get_session_usage` 回 **403 路由已封禁**，
用量接口只有积分字段——**不存在「另调接口拿缓存」这条路**。

### 思考档位：即使路由修正后仍不生效（2026-12-11 实测）

`config_name` 生效后重测，四档思考 token 中位数：不传 134 / light 120 /
high 118 / extra_high 122——**无显著差异**（样本离散度很小，不是噪声）。
说明档位是上游侧限制，不是我们的下发问题。代码侧已修掉「绕过声明硬发 light」
的 bug（见复核记录），但不要把「修了 bug」误当成「档位会分级」。
