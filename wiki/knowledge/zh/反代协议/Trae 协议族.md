---
kind: module
name: Trae 协议族
category: 反代协议
scope:
  - internal/app/trae*.go
source_files:
    - internal/app/trae_profile.go
  - internal/app/trae.go
  - internal/app/trae_gateway.go
  - internal/app/trae_account.go
  - internal/app/trae_account_util.go
  - internal/app/trae_aggregate.go
  - internal/app/trae_aggregate.go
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
  - internal/app/trae.go
  - internal/app/trae.go
  - internal/app/trae.go
  - internal/app/trae.go
  - internal/app/trae_probe.go
  - internal/app/trae_probe.go
  - internal/app/trae_probe_packs.go
  - internal/app/trae_rates.go
  - internal/app/trae_rates.go
  - internal/app/trae_stream.go
  - internal/app/trae_stream.go
  - internal/app/trae_speed.go
  - internal/app/trae_test_account.go
  - internal/app/traevault.go
  - internal/app/traevault.go
---

# Trae 协议族

## 一句话

Trae（CN / 国际 / 企业三态）是**私有 SSE 协议**：上游恒为 `HTTP 200 + event: output/token_usage/error/done` 事件流，请求走 `/api/agent/v3/llm_utils_chat`，鉴权同时带 `Authorization: Cloud-IDE-JWT` 与 `x-ide-token`；token 是 JWT。**2026-12-11 纠正：它是可以自动续期的**——旧版 `ExchangeToken` 用 refreshToken 换新 token 实测对生产账号全部有效，过期不再等于作废（详见《Trae 扫码登录与签到》的「自动续期」一节）。扫码登录与签到的流程细节见同一张卡，本卡讲协议族全景与最容易改错的地方。

## 请求 / 响应形状（SSE，非流式必须自己聚合）

- 响应**永远是 SSE**，即使客户端要非流式；非流式必须由 `trae_aggregate.go` / `trae_aggregate.go` 把整段事件流聚合成 `chat.completion`，否则原始 `event:progress_notice` / `metadata` 帧会直接漏给客户端。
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
- **模型目录的真实来源就是倍率注册表**（`TraeProbeModels`）：`usage=chat_completion` 且 `config_switch≠false` 且 `is_invisible_to_user≠true` 的 `config_name` 才是用户可见聊天模型（2026-12-14 实测 153 条 config 只筛出 29 条，custom_model/summary/隐藏项全滤掉）。旧的「只给兜底名单补倍率」会在上游上新时漏模型。
- `deepseek-v4.1-flash` 是**独立于** `DeepSeek-V4-Flash` 的上游配置（倍率 0.06 vs 0.2）；v4-flash 已被标记 `config_switch=false`（不再对用户开放）。
- **2026-12-14 起彻底删除 `TraeFallbackModels()` 兜底名单**：注册表拉不到（凭据失效/版本号偏小被静默降级/账号无模型）就如实报错，不再用硬编码名单顶着。
- **目录必须查全部聊天槽位（10 个），不能只查 3 个**：`TraeCatalogFunctions` 覆盖 solo_agent/chat_v3/builder_v3/solo_work_lite/solo_agent_remote/solo_work_remote/solo_agent_lite/solo_coder/solo_design_lite/solo_design_remote。只查 3 个会漏掉 solo_coder 的 glm-5/kimi-k2.5/qwen-3.5/DeepSeek-V4-Flash 等（实测这些在聊天槽位可正常调用）。工具槽位（git_ai/code_reviewer/code_review_summary/multimodal/system_diagnosis）的模型（code-review-judge、deepseek-V3、multimodal_image_kimi-k2.5 等）在聊天槽位报 param invalid，不纳入目录。并集实测 38 个。
- **可见模型即使没有倍率/窗口也必须保留**：`TraeParseRates` 原先「rate/discount/activity 都空且 ctxWin=0 就 continue」会误删可见模型（glm-4.7-flash/mimo-v2.5/mimo-v2.5-pro 三个没有下发倍率）。现在只有不可见且无数据的条目才跳过。
- 复读是「伪成功」：HTTP 200、大量 output 事件、无 error、正文非空，唯一异常是逐字重复最后一条 user 文本且没有 token_usage，必须由 `trae_echo.go` 识别。
- 思考档位**必须在模型声明的 `options` 里**（`model_meta.effort_json`）：上游对不认识的档位静默忽略，不报错。所以「强制 light」只在声明含 light 时才成立，声明只有 high/extra_high 时低思考请求要落到 high，否则等于没发档位（实测 light 的思考 token 中位数反而高于 high）。解析与决策已拆成 `traeEffortDeclared` + `traeEffortPick`（`trae.go`），决策是纯函数、可脱库单测。

## 关联

- 登录 / 签到流程细节：见《Trae 扫码登录与签到》
- 字段适配与思考意图：见《字段适配流水线与思考意图》

## 复核记录

- 2026-12-09：登记 `internal/app/trae_speed.go` 的低思考档位偏好；本次通用上游超时改动不改变 Trae 私有协议、凭据或 SSE 转换。
- 2026-12-11（思考档位 bug 修复）：`traeForcedLight` 改为必须命中模型声明的 `available` 才返回 light，声明不含 light 时交回正常映射（`low` → 声明最低档 `high`）。这是对 2026-12-09「实际接受范围大于 IDE 快照、可直接发 light」结论的订正：实测 `light` 思考 token 中位数 181 高于 `high` 的 166，且 `bogus_level` 同样不报错，证明上游对未知档位静默忽略。
- 2026-12-07（Go 去重批）：本文件涉及的源码仅发生「工具函数改调统一实现」的机械替换（Itoa / TruncRunes / BoolToIntVal / IntPtrOf / OrDefault / MaxInt），逻辑与行为未变；本卡结论已按代码复核。

- 2026-12-11（自动续期）：`internal/app/trae.go` 的 `TraeCredentialError` 不再断言「官方不提供自动续期」，改为按「有没有 refreshToken」区分两种过期文案；过期判定改为先看 `expiresAtMs`、缺失则读 JWT 的 `exp`。**本卡上一条「token 不能自动续期」的结论已被推翻并就地订正**，其余（必需字段、网关白名单、身份头）全部未变。
- 2026-12-11（缓存字段）：`internal/app/trae_stream.go` 与 `trae_aggregate.go` 的 `token_usage` 解析改为共用 `usageOfMap`，补上 `cache_read_input_tokens` 等缓存字段。**协议层结论不变**（上游仍是 HTTP 200 + SSE、鉴权头不变、槽位白名单不变），只是此前漏解析了缓存字段。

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

### 官方客户端的「轻/高/极高」与「极长 1M」在协议层是什么（2026-12-11 核对插件 v4.19.18 + 实测）

**思考档位**：

- 目录字段是 `reasoning_effort_config = {default_level, options, support_thinking}`。
  实测 `deepseek-v4.1-flash` 在 `solo_agent` 下是
  `default_level=high, options=[light, high, extra_high]`；
  `DeepSeek-V4-Flash` 是 `[high, extra_high]`。与桌面版显示的「轻/高/极高」一致。
- 官方插件把档位放在请求体**顶层 `reasoning_effort`**（`prepareSoloBody`），
  值就是 `light` / `high` / `extra_high`；它**不发** `custom_model.reasoning_effort_level`。
  插件只在模型声明的 `options` 包含该值时才发，否则**删除该字段**（不猜默认值）。
- **但「发了」不等于「效果可测」**：在有额度账号上对同一道难题各采样 5 次，
  顶层 `light` 中位 7074 / `extra_high` 5898，`custom_model` 两种分别 5691 / 8815，
  无单调关系；简单题上各档也都在几十到几百 token 波动。上游对**不认识的档位值、
  `model_name=__max`、`v2_max_mode_enabled` 等额外字段一律静默忽略（仍 200）**，
  所以「请求成功」完全不能证明字段生效。结论：档位字段按官方形态发即可，
  但不要承诺它会改变思考深度；此前用「思考 token 中位数」判断生效与否的方法不可靠
  （题目难度带来的方差远大于档位差异）。

**上下文「极长 / 1M」**：

- 目录里每个模型有两档容量：`context_window_tokens = {dev, max}`，
  以及 `model_detail_list[]` 两个变体：`<config>__dev`（如 prompt_max=168000）
  与 `<config>__max`（prompt_max=936000、max_tokens=64000）。
  桌面版的「极长」对应 `__max` 这一档（实测 DeepSeek-V4-Flash：dev 200K / max 1M）。
- **但它不是靠聊天请求里的某个开关打开的**：官方插件在 solo 聊天链路里**完全不发**
  `__dev` / `__max` / `max_mode` / `v2_max_mode_enabled`；`v2_max_mode_enabled`
  只出现在 **raw chat** 通道的 `extra_info` 里（`traeRawChatExtraInfo`），
  与 `/api/agent/v3/llm_utils_chat` 不是同一条链路。
- 插件文档明确写：请求体里既没有窗口字段也没有 `max_mode`，把本地预算拉到 1M
  **不会让上游按 1M 服务**；`__max` 只用于「告诉 DSH 这个模型最多能放多少」，
  属于**客户端侧的压缩阈值**，不是上游开关。
- 实测在 `llm_utils_chat` 里额外加 `model_name=<config>__max`、
  `v2_max_mode_enabled=true`、`extra_info.v2_max_mode_enabled` 均被静默忽略（200，
  provider 与 prompt 计数无变化）。**因此目前无法通过这条链路真正开启 1M 上游窗口**；
  长上下文仍受 `__dev` 档（约 100K~170K prompt）限制。

**缓存**：插件 CHANGELOG 4.6.4 记录的事实与我们的实测一致——`metadata` 事件里
`prompt_cache_pool_record` 非空才代表挂了前缀缓存池；实测 CN/AI 双区、4 账号、
7 模型、4 种 function **100% 为 null**。我们在账号 766/823 上复测同样为 `null`，
管线名 `llm_raw_chat_v2`。即：不是插件或本网关漏字段，是上游改走
`llm_raw_chat_v2` + 火山方舟 `ep-…` 端点后**不再分配缓存池**。
（历史上 issue #10 曾实测到 `cache_read_input_tokens` 5248/9216，说明更早的管线有池。）

- 2026-12-11（档位四档 + 上下文闸门）：`internal/app/trae.go` 的 `traeEffortLevel` 补齐本站四档映射（off/low/high/max → light/light/high/extra_high），`trae_speed.go` 的 `traeLightPreference` 把 off/none 也纳入低档意图。协议层结论不变（仍是 config_name 选模型、SSE 事件形状不变）。另新增 `contextgate.go` 的上下文付费闸门（免费 256K / 付费 500K~1M），与本卡讨论的 Trae 协议字段无关，闸门在协议转换之前生效。
- 2026-12-14（源 66 数据层）：`api_sources.models` 改为 `["deepseek-v4.1-flash"]`、别名保持 `DeepSeek-flash`（对外名不变）、`model_map` 改 `deepseek-v4.1-flash→deepseek-v4.1-flash`；`model_meta` 补 4.1 能力行（倍率 0.06 / 窗口 350000）；`abilities` 重建该源（`route_use_abilities=1` 时缺索引会静默不选中）。旧值备份在 `/tmp/source66_backup_20261214.txt`。
- 2026-12-14（模型列表修复）：看「Trae 获取模型列表」只有一份内置名单，与倍率注册表里现存的 29 个真实可见模型不符——账号 766 真机上 `deepseek-v4.1-flash` 明明可用，榜单却停在 `DeepSeek-V4-Flash`。改 `TraeProbeModels` 为真实目录优先（`trae_rates.go` 新增 `Selected` 可见性判据），兜底名单拆出独立 4.1 条目。上游实测 4.1 倍率 0.06、窗口 350K、`switch=true`；v4-flash 已 `switch=false`。
- 2026-12-12：核对 `internal/app/trae.go`（`traeRequiredFields` L39 = `token/gateway/appId`；文件头已注明可自动续期）、`internal/app/trae_gateway.go`（`traeAllowedGateways` L15 / `traeGatewayAllowed` L44）、`internal/app/trae_identity.go` / `trae.go`（身份头与 UA：Go 默认 UA 触发 4011，L173-174）、`internal/app/trae_rates.go`（`batch_get_detail_param`、function 取 6）、`internal/app/trae_echo.go`（复读识别）。协议层结论与代码一致，未改动。

> 2026-12-15：`TraeCreditsResult` 新增 `Packages`（额度包明细）；`TraeFetchCredits` 从 `user_entitlement_pack_list` 解析额度包（`trae_probe_packs.go`），积分合计与协议字段不变，本卡结论不变。

> 2026-12-15（复核数量）：`internal/app/trae*.go`（33 个源文件）自 `1812367` 起**零 diff**；上一批 `2184657`（删除全部反代渠道内置模型名单）已把 `TraeProbeModels` 收敛成「只认倍率注册表里 `Selected` 的可见模型、拉不到就如实报错」（`trae_probe.go:62-84`、`trae_rates.go:45-51`），与正文「模型目录的真实来源就是倍率注册表」「2026-12-14 起彻底删除兜底名单」两条一致。SSE 事件形状、`config_name` 选模型、鉴权三件套等协议层结论未变。

- 2026-12-19：Trae 对话请求头对齐当前客户端公开参数（`x-app-id` / 版本号 / 追踪头 / 设备类型与系统版本头），凭据缺 `appVersionCode` 时默认构建号改用现役值；接口地址与请求体字段未变。

> 2026-12-19（每账号完整设备参数）：新增 `internal/app/trae_profile.go`，按账号稳定派生设备档案（设备类型/品牌/CPU/系统/型号/设备名）；聊天、模型目录、额度、倍率、签到统一走 `traeIdentityHeaders` 携带同一套设备参数；聊天设备号默认改用登录设备号（后台覆盖档优先，无合法设备号时回退账号派生）；重新扫码/更新凭据后清除该账号旧设备覆盖档；登录与续期的 DeviceInfo 写入同一档案，UA 统一 `Trae/<构建号>`；后台 `relay_device_get` 对 Trae 额外返回实际发送参数（白名单，不含 token/私钥），设备弹窗逐项展示并折叠登录设备信息。本卡其余结论不变。

> 2026-12-20（顶层思考字段补发）：抓包确认改动前 `TraeBuildRequest` 只写 `custom_model.reasoning_effort_level`，请求体顶层没有官方插件使用的 `reasoning_effort`。本次在顶层补发同值的 `reasoning_effort`（`light` / `high` / `extra_high`），保留 `custom_model` 作兼容；档位声明解析、模型选择与档位是否改变思考深度均未改。

> **2026-12-19 复核（停用仍签到 + 账号级固定出口）**：本轮新增账号专属代理出口（按账号分配 mihomo 出口节点、专属本地监听端口）与停用账号仍进签到列表并继续自动签到的逻辑；本卡结论未受影响。


> 2026-12-20 复核：Trae 流内限流补 3004/4011/4017 文案识别，限流冷却为 1080 秒（官方插件未知限流兜底）；管理端单次测试命中限流标 429 并写明不切换账号；Trae 开发角色消息改 system。本卡其余结论不变。
