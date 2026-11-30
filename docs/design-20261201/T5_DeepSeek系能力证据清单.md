# T5 · DeepSeek 系上游模型能力证据清单

> 调研对象：别名 `deepseek-flash` 背后的 6 个上游源（79 / 66 / 72 / 73 / 75 / 298）
> 最后核验时间：**2026-11-30**（Asia/Shanghai）
> 调研性质：只读（读文件 + grep + 只读 SQL + 公开网页），未修改任何源码/配置/数据，未重启服务
> 可信度口径：**高** = 官方文档明确写出 / **中** = 实测或可靠二手来源 / **低** = 推测 / **待核实** = 证据不足，留空不填

## 0. 先给结论（三条最重要的事实）

1. **DeepSeek 官方已把 `deepseek-flash` 指向 DeepSeek-V4.1-Flash-1017**，且**旧的 `deepseek-v4-flash` 已退役**。官方原文：「The legacy names `deepseek-v4-flash` and `deepseek-v4-flash-vision-exp` are still accepted, but the corresponding models have been retired; their requests are served by DeepSeek-V4.1-Flash-1017 and billed at the Flash price.」
   出处：<https://api-docs.deepseek.com/>、<https://api-docs.deepseek.com/quick_start/pricing>（高）
2. **官方 V4.1-Flash-1017 的真实规格是「窗口 1M / 最大输出 384K / 默认开思考且可关闭」**，与 model_meta 里多数 `context_window` 为 NULL 或 128000 的配置**直接冲突**（详见各模型节）。
3. **这 6 个源目前全部按「DeepSeek Flash 峰谷价」计费，其中至少 4 个上游实际是免费或免费额度**（73 魔塔免费、75 麦块标注免费、298 tokenrouter 标注 Free、72 AMD 标注 Free）。这是**按付费价计费免费上游**的资损/合规问题，详见 §7。

## 1. 官方原厂基线（后续所有对比的锚点）

来源：<https://api-docs.deepseek.com/quick_start/pricing>、<https://api-docs.deepseek.com/guides/thinking_mode>、<https://api-docs.deepseek.com/guides/anthropic_api>（均为官方文档，可信度**高**）

| 项目 | 官方值 |
|---|---|
| 官方模型名 | `deepseek-flash` |
| 实际服务版本（MODEL VERSION） | **DeepSeek-V4.1-Flash-1017** |
| 上下文窗口（CONTEXT LENGTH） | **1M** |
| 最大输出（MAX OUTPUT） | **MAXIMUM: 384K** |
| 思考模式 | 同时支持 non-thinking 与 thinking，**thinking 为默认** |
| 关闭思考（OpenAI 格式） | `{"thinking": {"type": "disabled"}}`（需放 `extra_body`） |
| 关闭思考（Responses API） | `{"reasoning": {"effort": "none"}}`，`none` 即关闭 |
| 关闭思考（Anthropic 格式） | `thinking: {"type": "disabled"}`（`adaptive` 按 enabled 处理） |
| 思考强度字段 | OpenAI 格式 `reasoning_effort: low/high/max`；Anthropic 格式 `output_config.effort` |
| 强度映射 | minimal→low, low→low, medium→high, high→high, xhigh→high, max→max, ultra→max |
| 输入单价（1M，cache miss） | 高峰 $0.30 / 谷时 $0.15 |
| 输出单价（1M） | 高峰 $1.20 / 谷时 $0.60 |
| 缓存命中输入（1M） | 高峰 $0.006 / 谷时 $0.003 |
| 峰谷定义 | 谷价 = 峰价一半；高峰为 UTC 周一至周五 01:00–04:00 与 06:00-10:00（排除中国法定节假日） |
| 并发上限 | 2500 |
| 思考模式下不生效的参数 | `temperature` / `presence_penalty` / `frequency_penalty`（不报错但无效）；`top_p` 仅在思考模式生效且下界 0.95 |

## 2. 总览表

| # | 源 ID | 源名 | 上游真实模型名（库内） | 上下文窗口 | 最大输出 | 支持思考 | 可否关闭思考 | 可信度 |
|---|---|---|---|---|---|---|---|---|
| 1 | 79 | WorkBuddy | `deepseek-v4-flash` | **待核实** | **待核实** | 未知 | **待核实** | 低 |
| 2 | 66 | Trae（字节） | `DeepSeek-V4-Flash`（内部 ID） | 256000（dev 档，**中**） | **待核实** | 是（**中**） | 未知（无关闭档位） | 中 |
| 3 | 72 | AMD | `DeepSeek-V4.1-Flash` | **待核实** | **待核实** | 否（源级禁用，**中**） | 不适用 | 中 |
| 4 | 73 | 魔塔社区 | `deepseek-ai/DeepSeek-V4.1-Flash-1017` | 1M（**高**，模型卡） | ≥256K（**高**，模型卡给下限）；上限待核实 | 未知 | **待核实** | 高（窗口）/ 待核实（其余） |
| 5 | 75 | 麦块 | `deepseek-v4.1-flash-1017` | **待核实** | **待核实** | 未知 | **待核实** | 低 |
| 6 | 298 | tokenrouter | `deepseek/deepseek-v4.1-flash-1017-free` | **待核实** | **待核实** | 未知 | **待核实** | 低 |

> 说明：表中「待核实」= 该上游没有任何公开官方文档写明该项，且无实测数据支撑，**按任务要求留空不猜**。

## 3. 逐模型证据

### 3.1 源 79 · WorkBuddy · `deepseek-v4-flash`

| 项目 | 值 | 依据 / 出处 | 可信度 |
|---|---|---|---|
| 上游官方模型名 | `deepseek-v4-flash`（私有协议，非 OpenAI 标准） | 库 `api_sources.models`；`model_aliases`：`deepseek-v4-flash → deepseek-flash` | 高（库内事实） |
| 官方文档 URL | 无。上游为腾讯 CodeBuddy 反代私有协议 `https://copilot.tencent.com/v2/chat/completions`，**无公开 API 文档** | <https://copilot.tencent.com/docs>（仅有产品文档，无模型能力/定价） | 高（确认无文档） |
| 上下文窗口 | **待核实** | 无官方依据 | — |
| 最大输入 token | **待核实** | 无官方依据 | — |
| 最大输出 token | **待核实** | 无官方依据 | — |
| 是否支持思考 | 未知 | 无官方依据。库内 `supports_reasoning=1` 属**配置非证据** | — |
| 是否支持关闭思考 | **待核实** | 无官方依据 | — |
| 思考参数字段形态 | `reasoning_effort`（字符串档位 low/medium/high/xhigh/max） | 代码 `internal/app/workbuddy_probe_effort.go:46` 探测候选；上游**不声明**支持哪些档位，靠哨兵拒绝法实测 | 中 |
| price_rules 费率 | 见 §7（全局规则 id=114：峰 2.0/8.0/0.04，谷 1.0/4.0/0.02 元/百万 token） | 只读 SQL `price_rules` | 高 |
| 费率依据 | 无官方价目页 | — | 待核实 |
| 数据可信度 | **低** | — | — |

**补充实测（中可信度，来自本仓库审计）**：
- 源 79 存在**上游静默截断**：`prompt_chars` 从 433,400 涨到 615,111（+42%），`prompt_tokens` 却恒卡在 ~319,8xx，网关无感知（HTTP 200 且 prompt_tokens>0）。见 `docs/上下文审计报告-20261130.md:250-267`。
- 源 79 **不遵守 `max_tokens`**：兜底 8192 并不真正限制输出，实际输出可达 24010。见 `docs/模型降智专项根因审计报告.md:237`。
- 结论：源 79 的「窗口/输出上限」**不能采信任何配置值**，只能实测二分；本次只读调研不执行探测。

### 3.2 源 66 · Trae（字节 Trae CN）· `DeepSeek-V4-Flash`

| 项目 | 值 | 依据 / 出处 | 可信度 |
|---|---|---|---|
| 上游官方模型名 | 内部 ID `DeepSeek-V4-Flash`；**IDE 界面显示名为 `DeepSeek-V4.1-Flash`** | 代码 `internal/app/trae_rates_part2.go:76-77` 注释：「例：IDE 显示 DeepSeek-V4.1-Flash，但内部 ID 是 DeepSeek-V4-Flash」 | 中 |
| 官方文档 URL | <https://docs.trae.cn/ide_trae-built-in-models>（内置模型列表，写明 `DeepSeek-V4.1-Flash`）；<https://docs.trae.cn/ide/models>（自定义模型与思考强度配置） | 官方文档 | 高 |
| 上下文窗口 | **256000**（dev 档）。上游原始形状 `context_window_tokens: {dev: 256000, max: 1000000}` | 代码 `trae_rates_part2.go:107-130`，2026-11-27 修正为取 dev。**实测佐证**：按 prompt 字符分档，`>50 万字符` 零 token 占比 52.5%，分界正好落在 256000 附近 | 中（实测 + 内部修正） |
| 最大输入 token | 同窗口 256000（无独立输入限制文档） | 同上 | 中 |
| 最大输出 token | **待核实** | 无官方依据 | — |
| 是否支持思考 | 是 | Trae 官方文档提供「轻 / 高 / 极高」三档思考强度（<https://docs.trae.cn/ide_trae-built-in-models>）；库内 `effort_json` 记 `options:["high","extra_high"]`、`chat_v3.support_thinking=true` | 中 |
| 是否支持关闭思考 | **未知（倾向「否」）** | 网关侧 `traeEffortLevel` 只映射到 `light/high/extra_high` 三档，**没有关闭值**（`internal/app/trae.go:164-172`）。Trae 客户端 UI 有「关闭」选项，但那是 IDE 侧配置，**网关协议层能否表达关闭无官方依据** | 低（倾向性判断） |
| 思考参数字段形态 | 挂在 `custom_model.reasoning_effort_level`（字符串 `light/high/extra_high`），且 `config_source` 必须为数字 1 | 代码 `internal/app/trae_part4.go:110-131` | 中 |
| price_rules 费率 | 见 §7（全局规则 id=114） | 只读 SQL | 高 |
| 费率依据 | **无**。Trae 是订阅制 IDE，无按 token 价目页 | <https://www.trae.cn/>（无定价页） | 待核实 |
| 数据可信度 | **中** | — | — |

**命名陷阱（必须记录）**：Trae 的内部 ID 叫 `DeepSeek-V4-Flash`，但 Trae 官方内置模型列表里**没有** `DeepSeek-V4-Flash`，只有 `DeepSeek-V4.1-Flash`。即 **ID 与显示名不是同一代**，不能拿 ID 当模型版本证据。

### 3.3 源 72 · AMD · `DeepSeek-V4.1-Flash`

| 项目 | 值 | 依据 / 出处 | 可信度 |
|---|---|---|---|
| 上游官方模型名 | 网关内写 `DeepSeek-V4.1-Flash`；**AMD 平台实际提供的是 `DeepSeek-V4.1-Flash-1017`** | <https://developer.amd.com.cn/radeon/tokenfactory> 公开页列出：「DeepSeek-V4.1-Flash-1017 — served by the AMD GPU Cloud」，标签 **Free / VLM (Vision)** | 中（平台页可访问，但名称与库内不一致） |
| 官方文档 URL | <https://developer.amd.com.cn/radeon/tokenfactory>（Token Factory 模型清单）；详细规格页需登录（`/radeon/api/v1/models` 返回 401 Login required） | — | 中 |
| 上下文窗口 | **待核实** | 模型清单页不列窗口；库内 `1048576` 属配置非证据 | — |
| 最大输入 token | **待核实** | 同上 | — |
| 最大输出 token | **待核实** | 同上 | — |
| 是否支持思考 | **否（网关已判定不可发 thinking）** | 源级 `thinking_mode=2`（ThinkingModeOff，「从不发送」）。触发原因见 `internal/app/prepare_part3.go:96-99`：**2026-11-23 AMD 源实测连续 3 次 400**，上游返回 `"thinking" is not supported on /v1/chat/completions and was not applied.` | 中（实测） |
| 是否支持关闭思考 | 不适用（上游根本不接受 thinking 字段） | 同上 | 中 |
| 思考参数字段形态 | 无可用形态（`thinking` 被上游拒绝）。`reasoning_effort` 是否可用**未验证** | 同上 | 待核实 |
| price_rules 费率 | 见 §7（全局规则 id=114） | 只读 SQL | 高 |
| 费率依据 | AMD Radeon Cloud 标注 **Free**（免费额度制），**无按 token 价目页** | <https://developer.amd.com.cn/radeon/tokenfactory> | 中 |
| 数据可信度 | **中** | — | — |

**注意**：AMD 页面写的是 `DeepSeek-V4.1-Flash-1017`，网关库内写 `DeepSeek-V4.1-Flash`（缺 `-1017` 后缀）。二者**是否为同一权重无法从公开文档确认**，按名称差异记为「名称不一致，待核实」。

### 3.4 源 73 · 魔塔社区 · `deepseek-ai/DeepSeek-V4.1-Flash-1017`

| 项目 | 值 | 依据 / 出处 | 可信度 |
|---|---|---|---|
| 上游官方模型名 | `deepseek-ai/DeepSeek-V4.1-Flash-1017`。`deepseek-ai/` 是 **ModelScope 上 DeepSeek 官方组织的命名空间**，不是魔塔自造 | <https://modelscope.cn/models/deepseek-ai/DeepSeek-V4.1-Flash-1017>（模型卡：484.6B 参数，MIT，image-text-to-text，last_updated 2026-11-10） | 高 |
| 官方文档 URL | 模型卡 <https://modelscope.cn/models/deepseek-ai/DeepSeek-V4.1-Flash-1017>；API-Inference 说明 <https://modelscope.cn/docs/model-service/API-Inference/intro> | 官方文档 | 高 |
| 上下文窗口 | **1M tokens** | 模型卡「Recommended sampling parameters」表：`context_window = 1M tokens` | **高** |
| 最大输入 token | 1M（同窗口，模型卡未单列输入上限） | 同上 | 高 |
| 最大输出 token | **≥ 256K**（模型卡只给下限 `max_tokens ≥ 256K`，**未给上限**） | 同上 | 高（下限）/ 上限待核实 |
| 是否支持思考 | 未知（**模型本身支持**，但魔塔 API-Inference 是否透传无文档） | 模型卡提到 `encoding.py` 覆盖「thinking mode, numeric reasoning effort」；但 API-Inference 文档未列参数白名单 | 待核实 |
| 是否支持关闭思考 | **待核实** | 无官方依据 | — |
| 思考参数字段形态 | 模型卡提及 `numeric reasoning effort`（**数值型**，与官方 API 的字符串 `low/high/max` 不同）；具体字段名待核实 | 模型卡 Prompt Encoding 段 | 中（仅知是数值型） |
| price_rules 费率 | 见 §7（全局规则 id=114） | 只读 SQL | 高 |
| 费率依据 | **魔塔 API-Inference 本身免费**：「API-Inference is provided free of charge to registered ModelScope users」「non-commercial, non-profit」 | <https://modelscope.cn/docs/model-service/API-Inference/limits> | 高 |
| 数据可信度 | 窗口/输出下限 **高**；思考能力 **待核实** | — | — |

**中转性质提醒（重要）**：魔塔是**托管/聚合平台**。其 API-Inference 明确声明「free of charge」「non-commercial, non-profit」，并「根据平台压力进行动态的速率限制调整」「请勿用于需要高并发以及 SLA 保障的线上任务」。因此**模型能力受平台自身限制**，不能等同于 DeepSeek 官方 API 的 1M/384K 能力。

### 3.5 源 75 · 麦块 · `deepseek-v4.1-flash-1017`

| 项目 | 值 | 依据 / 出处 | 可信度 |
|---|---|---|---|
| 上游官方模型名 | `deepseek-v4.1-flash-1017` | 官网模型表格逐字列出该 ID：<https://www.minekuai.cn/> | 高 |
| 官方文档 URL | <https://www.minekuai.cn/>（首页含模型与单价表）；无独立 API 文档站 | — | 中 |
| 上下文窗口 | **待核实** | 官网不列窗口；库内 `128000` 属配置，与官方 1M 冲突且**无依据** | — |
| 最大输入 token | **待核实** | 同上 | — |
| 最大输出 token | **待核实** | 同上 | — |
| 是否支持思考 | 未知 | 无官方依据 | — |
| 是否支持关闭思考 | **待核实** | 无官方依据 | — |
| 思考参数字段形态 | **待核实** | 无官方依据 | — |
| price_rules 费率 | 见 §7（全局规则 id=114） | 只读 SQL | 高 |
| 费率依据 | 官网模型表：**「DeepSeek V4.1 Flash 1017（临时部署测试 后续可能调整）… 输入 免费 / 输出 免费」** | <https://www.minekuai.cn/> | 高 |
| 数据可信度 | 价格 **高**；能力项 **待核实** | — | — |

**关键提醒**：麦块官网对该模型的说明含「**临时部署测试 后续可能调整**」，即**该模型随时可能下架或变更**。且官网声明「DeepSeek、GLM 由麦块本地部署」——是**自托管**，能力上限由麦块自己的硬件与配置决定，与官方 1M/384K 无必然关系。

### 3.6 源 298 · tokenrouter · `deepseek/deepseek-v4.1-flash-1017-free`

| 项目 | 值 | 依据 / 出处 | 可信度 |
|---|---|---|---|
| 上游官方模型名 | `deepseek/deepseek-v4.1-flash-1017-free`（`deepseek/` 为 tokenrouter 的供应商命名空间） | <https://tokenrouter.com/models> | 高 |
| 官方文档 URL | 模型详情页 <https://tokenrouter.com/models/deepseek/deepseek-v4.1-flash-1017-free>；平台文档 <https://tokenrouter.com/docs/tokenrouter-feature-guide/> | — | 高 |
| 上下文窗口 | **待核实** | 详情页不列窗口 | — |
| 最大输入 token | **待核实** | 同上 | — |
| 最大输出 token | **待核实** | 同上 | — |
| 是否支持思考 | 未知 | 无官方依据 | — |
| 是否支持关闭思考 | **待核实** | 无官方依据 | — |
| 思考参数字段形态 | **待核实** | 无官方依据 | — |
| price_rules 费率 | 见 §7（全局规则 id=114） | 只读 SQL | 高 |
| 费率依据 | 详情页：**Input Price `$0.0000` / Output Price `$0.0000`**，标签 **「Free Self-hosted Inference」** | <https://tokenrouter.com/models/deepseek/deepseek-v4.1-flash-1017-free> | **高** |
| 数据可信度 | 价格 **高**；能力项 **待核实** | — | — |

**「-free」后缀查证结论（任务重点）**：
- `-free` **确实是免费模型**，不是名字里的装饰。官方页面写死 `$0.0000`，并标注 **Free Self-hosted Inference**。
- 页面同时明示限制：「Free compute capacity is limited. Service stability and concurrency are not guaranteed.」→ **稳定性与并发无保障**，不可作为 SLA 源。
- 同站另有**付费版** `deepseek/deepseek-v4.1-flash`：Input `$0.3000` / Output `$1.2000` / Cache Read `$0.0060` —— 与 **DeepSeek 官方 peak 价完全一致**（官方 $0.30 / $1.20 / $0.006），说明 tokenrouter 付费版是转发官方、免费版是自托管。
- **免费模型不应按付费价计费**：当前网关却按 2.0/8.0 元计费（见 §7），属明确错配。

## 4. 关键差异对照：`-1017` 后缀到底是不是同一个模型

任务特别要求查证源 73 与源 75（都带 `V4.1-Flash-1017`）是否同一模型的命名空间版本。结论如下：

| 对比 | 模型 ID 是否同一 | 服务提供方 | 是否可视为「同一模型」 |
|---|---|---|---|
| 73 魔塔 `deepseek-ai/DeepSeek-V4.1-Flash-1017` | **是**（`deepseek-ai/` 是 DeepSeek 官方组织命名空间，魔塔只是托管方） | 魔塔 API-Inference（免费、动态限流） | **模型同、服务不同** |
| 75 麦块 `deepseek-v4.1-flash-1017` | **是**（同一模型 ID，仅少了命名空间前缀） | 麦块**本地部署**（自托管） | **模型同、服务不同** |
| 298 tokenrouter `deepseek/deepseek-v4.1-flash-1017-free` | **是**（`deepseek/` 是 tokenrouter 供应商前缀） | tokenrouter **自托管** | **模型同、服务不同** |

**判定依据**：三者的模型标识都指向 DeepSeek 官方发布的 `DeepSeek-V4.1-Flash-1017`（官方文档 `MODEL VERSION` 字段与模型卡均确认该版本名）。因此**模型权重层面是同一个**。

**但这不等于能力相同**（这是本报告最关键的区分）：
- **窗口/输出/思考开关由各托管方自行裁剪**，不是模型固有属性。官方 1M/384K 是**官方 API 的**规格，自托管方完全可能只开 128K（麦块库内配的就是 128000）。
- 魔塔明确「动态限流、不保证 SLA」；tokenrouter 免费版明确「stability and concurrency are not guaranteed」；麦块标注「临时部署测试，后续可能调整」。
- 因此：**「同一个模型」只能用于「输出质量/风格相近」的推断，绝不能用于推断窗口、输出上限或思考参数。**

## 5. 关于「不能靠模型名猜能力」的具体踩坑点

1. **`deepseek-v4-flash` ≠ DeepSeek-V4-Flash**：官方已宣布该名退役，现在指向 V4.1-Flash-1017（官方文档，高）。源 79 用这个名字，但它是私有反代，实际服务哪个版本**无文档可查**。
2. **Trae 的 ID 与显示名跨代**：内部 ID `DeepSeek-V4-Flash`，官方文档显示名 `DeepSeek-V4.1-Flash`（中）。
3. **AMD 名称缺 `-1017`**：库内 `DeepSeek-V4.1-Flash`，平台页 `DeepSeek-V4.1-Flash-1017`（中）。
4. **魔塔命名空间易误读**：`deepseek-ai/` 是 DeepSeek 官方组织，不是魔塔自造模型；但**服务是魔塔的**，能力受魔塔限制。
5. **`-free` 后缀是真实免费标识**（高），不能当普通名字处理，更不能按付费价计费。

## 6. model_meta 现有配置与证据的冲突（不要信任现有值）

| 源 | model_meta 现有值 | 独立查证结论 | 冲突 |
|---|---|---|---|
| 79 | `context_window=1000000`, `max_output=50000`, `supports_reasoning=1`, `supports_tools=1` | 无官方依据；实测上游静默截断于 ~319,8xx tokens，且不遵守 max_tokens | **严重冲突**，1M 与 50000 均不可采信 |
| 66 | `context_window=256000` | 与代码取 dev 档一致（中） | 一致（可信度中） |
| 72 | `context_window=1048576`, `input_budget_tokens=1900000` | 无官方依据；且 `input_budget_tokens` 1900000 > `context_window` 1048576，**自相矛盾** | **内部矛盾** |
| 73 | `context_window=1048576`, `max_output_tokens=943718` | 窗口 1M 与模型卡一致（**高**）；943718 无依据（模型卡只给 `max_tokens ≥ 256K`） | 窗口一致；输出上限**无依据** |
| 75 | `context_window=128000`, `input_budget_tokens=972800` | 无官方依据；972800 > 128000 **自相矛盾**；且与官方 1M 差 8 倍 | **内部矛盾 + 与官方冲突** |
| 298 | `context_window=NULL`, `input_budget_tokens=1900000` | 无官方依据 | 无窗口却有大预算，**自相矛盾** |

**共性缺陷**：多个源的 `input_budget_tokens` 大于 `context_window`，这在逻辑上不可能同时成立，说明这两个字段的录入来源不一致（一个来自探测、一个来自手填）。建议统一为「`input_budget_tokens ≤ context_window - max_output`」。

## 7. 费率现状与依据（任务重点：免费源被按付费价计费）

### 7.1 price_rules 现状（只读 SQL 结果）

表内 **没有任何 `source_id` 绑定行**，全部 14 条 DeepSeek 相关规则都是 `source_id = NULL` 的**全局规则**。与本组相关的关键行：

| id | source_id | model | 输入 | 输出 | 缓存 | 谷时输入 | 谷时输出 | remark |
|---|---|---|---|---|---|---|---|---|
| 114 | NULL | `deepseek-flash` | 2.000000 | 8.000000 | 0.040000 | 1.000000 | 4.000000 | DeepSeek Flash 峰谷价 |
| 239 | NULL | `DeepSeek-V4.1-Flash` | 2.000000 | 8.000000 | 0.040000 | 1.000000 | 4.000000 | DeepSeek Flash 峰谷价 |
| 242 | NULL | `deepseek-ai/DeepSeek-V4.1-Flash-1017` | 2.000000 | 8.000000 | 0.040000 | 1.000000 | 4.000000 | DeepSeek Flash 峰谷价 |
| 245 | NULL | `deepseek-v4-flash` | 2.000000 | 8.000000 | 0.040000 | 1.000000 | 4.000000 | DeepSeek Flash 峰谷价 |
| 267 | NULL | `deepseek-v4.1-flash-1017` | 2.000000 | 8.000000 | 0.040000 | 1.000000 | 4.000000 | DeepSeek Flash 峰谷价 |

**单价单位**：**元 / 每百万 token**。依据：表结构注释 `元/千token` 已过时，实际代码以 `BillingTokensPerUnit = 1000000`（`internal/app/billing.go:18`）为除数，且管理端校验文案为「元/百万 token」（`internal/httpsrv/adminprices.go:82-85`）。

### 7.2 这 6 个源实际命中哪条规则

计费键归一逻辑（`internal/app/billing_part2.go:11-31`）：去掉最后一个 `/` 之前的前缀 → 小写 → 匹配 `^deepseek-(?:v4(?:\.\d+)?-)?flash(?:-[a-z0-9][a-z0-9.\-]*)?$` → 归一为 `deepseek-flash`。

| 源 | 上游模型名 | 归一后计费键 | 命中规则 | 实际费率（元/百万） |
|---|---|---|---|---|
| 79 | `deepseek-v4-flash` | `deepseek-flash` | id=114 | 峰 2/8/0.04 · 谷 1/4/0.02 |
| 66 | `DeepSeek-V4-Flash` | `deepseek-flash` | id=114 | 峰 2/8/0.04 · 谷 1/4/0.02 |
| 72 | `DeepSeek-V4.1-Flash` | `deepseek-flash` | id=114 | 峰 2/8/0.04 · 谷 1/4/0.02 |
| 73 | `deepseek-ai/DeepSeek-V4.1-Flash-1017` | `deepseek-flash` | id=114 | 峰 2/8/0.04 · 谷 1/4/0.02 |
| 75 | `deepseek-v4.1-flash-1017` | `deepseek-flash` | id=114 | 峰 2/8/0.04 · 谷 1/4/0.02 |
| 298 | `deepseek/deepseek-v4.1-flash-1017-free` | `deepseek-flash` | id=114 | 峰 2/8/0.04 · 谷 1/4/0.02 |

> 注意：`-free` 后缀**不影响**归一结果（正则的尾段 `(?:-[a-z0-9][a-z0-9.\-]*)?` 会吞掉 `-free`），所以免费模型与付费模型走同一条费率。

### 7.3 费率数值与官方价的对应关系（高可信度，非猜测）

官方 peak 价（USD/1M）：input $0.30、output $1.20、cache hit $0.006。
库内高峰价（元/1M）：input 2.0、output 8.0、cache 0.04。

三项比值**完全一致**：
- 2.0 ÷ 0.30 = **6.667**
- 8.0 ÷ 1.20 = **6.667**
- 0.04 ÷ 0.006 = **6.667**

谷时同样一致：1.0 ÷ 0.15 = 6.667；4.0 ÷ 0.60 = 6.667；0.02 ÷ 0.003 = 6.667。

**结论**：price_rules 里的 `deepseek-flash` 就是**按 6.667 汇率从 DeepSeek 官方 Flash 峰谷价换算**而来（可信度**高**）。费率依据 URL：<https://api-docs.deepseek.com/quick_start/pricing>。

### 7.4 问题清单（资损 / 合规）

| 源 | 上游实际价格 | 网关计费 | 问题 |
|---|---|---|---|
| 73 魔塔 | **免费**（官方文档明确 free of charge） | 2/8 元/百万 | **按付费价计费免费上游** |
| 75 麦块 | **免费**（官网表格写死「输入 免费 / 输出 免费」） | 2/8 元/百万 | **按付费价计费免费上游** |
| 298 tokenrouter | **$0.0000**（Free Self-hosted Inference） | 2/8 元/百万 | **按付费价计费免费上游** |
| 72 AMD | **Free**（Radeon Cloud 免费额度） | 2/8 元/百万 | **按付费价计费免费上游**（但 AMD 有额度耗尽风险，需确认是否应计费） |
| 66 Trae | 订阅制，无按 token 价 | 2/8 元/百万 | 无官方价目可对照，**待核实** |
| 79 WorkBuddy | 私有反代，无官方价目 | 2/8 元/百万 | 无官方价目可对照，**待核实** |

**建议**（不在本次只读范围，供决策参考）：
- 为 73 / 75 / 298 增加 `source_id` 绑定的 0 元规则，或置 `model_meta.is_free = 1` 并让计费链路尊重该标志（当前 `is_free` 全为 0）。
- 72 AMD 需先确认其免费额度是否会耗尽，再决定是否计费。
- 注意 `pricegroup.go` 的历史事故：一次「管理模型」保存曾把 `deepseek-flash` 等十来个模型定价全删（`internal/app/pricegroup.go:96-103` 注释），改动费率前务必备份。

## 8. 本组模型的异构性分析（任务要求的额外产出）

### 8.1 可以视为「同一模型」的

**73 / 75 / 298 —— 模型权重同一，服务不同。**
依据：三者模型标识都指向 DeepSeek 官方 `DeepSeek-V4.1-Flash-1017`（官方文档 MODEL VERSION 字段 + 模型卡，可信度高）。`deepseek-ai/`、`deepseek/` 都是命名空间前缀，不是不同模型。

**但「同一模型」的边界仅限于「输出质量/风格」**：窗口、输出上限、思考开关、并发、稳定性由各自托管方独立裁剪，**不可互推**。

### 8.2 不能视为同一模型的

| 源 | 判定 | 依据 |
|---|---|---|
| **72 AMD** | **不能确认同一** | 平台页写 `DeepSeek-V4.1-Flash-1017`，库内写 `DeepSeek-V4.1-Flash`（缺后缀）。且 AMD 明确 **Free**、标签为 **VLM (Vision)**，thinking 被拒（实测 400）。服务形态与官方差异大。 |
| **66 Trae** | **不能确认同一** | 内部 ID 是 `DeepSeek-V4-Flash`（上一代名），显示名是 `DeepSeek-V4.1-Flash`。Trae 是订阅制 IDE 反代，**窗口被砍到 dev=256000**（实测），与官方 1M 差 4 倍。 |
| **79 WorkBuddy** | **不能确认同一** | 私有协议反代，模型名 `deepseek-v4-flash` 对应官方**已退役**版本。实测上游静默截断于 ~319,8xx tokens、不遵守 max_tokens。**任何能力项都无官方依据**。 |

### 8.3 关键结论（给设计决策用）

1. **「6 个源 = 10 个模型」这个说法不成立**：本次 6 个源里，**没有任何一个**能确认是 DeepSeek 原版 V4-Flash。3 个（73/75/298）确认指向 V4.1-Flash-1017；3 个（72/66/79）指向 V4.1 家族但**无法确认具体版本或能力**。
2. **别名 `deepseek-flash` 聚合的是「同一模型家族的不同托管实例」**，不是同一个可互换的服务。failover 时**必须按源分别记录能力**，不能用一份 `context_window` 通吃。
3. **能力数据必须逐源独立采集**：窗口实测值跨度从 256000（Trae）到 1M（魔塔/官方），输出上限从「无文档」到 384K，思考能力从「默认开且可关」到「上游直接拒绝」。**任何跨源复制都是错的**。
4. **优先修「免费源按付费价计费」**（73/75/298/72），这是明确的资损/合规问题，且证据充分（官方页写死 0 价）。

## 9. 待核实清单（本次无法闭合，留给后续）

| 编号 | 待核实项 | 阻塞原因 | 建议核实手段 |
|---|---|---|---|
| U1 | 源 79 的真实窗口与输出上限 | 私有协议，无文档 | 复用 `WorkBuddyPrepareBody` 做二分探测（需授权） |
| U2 | 源 79 是否支持关闭思考 | 同上 | 哨兵拒绝法探测 `thinking:{"type":"disabled"}` |
| U3 | 源 66 Trae 的最大输出 token | 无文档 | 读 Trae 倍率注册表 `batch_get_detail_param` 返回的字段 |
| U4 | 源 72 AMD 的窗口/输出/是否接受 `reasoning_effort` | 详细页需登录 | 登录后读 `/radeon/api/v1/models`，或实测 |
| U5 | 源 73 魔塔 API-Inference 是否透传 thinking 参数、数值型 effort 的字段名 | 无参数白名单文档 | 实测对比带/不带 thinking 的响应 |
| U6 | 源 75 麦块的真实窗口（库内 128000 无依据） | 无文档 | 实测二分；注意「临时部署，后续可能调整」 |
| U7 | 源 298 tokenrouter 免费版的窗口/并发/是否透传 thinking | 详情页不列 | 实测；注意官方声明「不保证稳定性与并发」 |
| U8 | 源 66 Trae 与 79 WorkBuddy 的上游真实成本 | 订阅制/私有协议，无按 token 价目 | 商务确认 |

## 10. 引用来源汇总

**官方文档（可信度高）**
- <https://api-docs.deepseek.com/quick_start/pricing> —— 模型规格（1M / 384K）、思考模式、峰谷价
- <https://api-docs.deepseek.com/> —— `deepseek-flash` 当前由 DeepSeek-V4.1-Flash-1017 服务；`deepseek-v4-flash` 已退役
- <https://api-docs.deepseek.com/guides/thinking_mode> —— thinking 开关与 `reasoning_effort` 映射表
- <https://api-docs.deepseek.com/guides/anthropic_api> —— Anthropic 格式的 thinking 支持（enabled/disabled）
- <https://api-docs.deepseek.com/quick_start/rate_limit> —— 并发 2500
- <https://modelscope.cn/models/deepseek-ai/DeepSeek-V4.1-Flash-1017> —— 模型卡：context_window 1M、max_tokens ≥ 256K、484.6B、MIT
- <https://modelscope.cn/docs/model-service/API-Inference/intro> —— API-Inference 免费
- <https://modelscope.cn/docs/model-service/API-Inference/limits> —— 免费、非商业化、动态限流、不保证 SLA
- <https://docs.trae.cn/ide_trae-built-in-models> —— Trae 内置模型含 DeepSeek-V4.1-Flash；三档思考强度
- <https://docs.trae.cn/ide/models> —— Trae 自定义模型的高级配置（上下文窗口/思考模式）
- <https://www.minekuai.cn/> —— 麦块模型表：deepseek-v4.1-flash-1017 输入/输出均免费，标注「临时部署测试」
- <https://tokenrouter.com/models> 与 <https://tokenrouter.com/models/deepseek/deepseek-v4.1-flash-1017-free> —— `-free` 模型 $0.0000，Free Self-hosted Inference
- <https://developer.amd.com.cn/radeon/tokenfactory> —— AMD 提供 DeepSeek-V4.1-Flash-1017，标签 Free / VLM

**本仓库内部证据（可信度中）**
- `internal/app/trae_rates_part2.go:107-130` —— Trae 窗口取 dev=256000 的实测依据
- `internal/app/trae_part4.go:110-131`、`internal/app/trae.go:164-172` —— Trae 思考档位 light/high/extra_high
- `internal/app/prepare_part3.go:96-99` —— AMD 源 thinking_mode=2 的 400 实测来源
- `internal/app/workbuddy_probe_effort.go:1-46` —— WorkBuddy 档位靠哨兵拒绝法实测
- `internal/app/billing.go:18,170-176` —— 单价分母 1000000；flash/pro 归一正则
- `internal/app/billing_part2.go:11-31,115-135` —— 计费键归一与规则匹配
- `internal/app/pricegroup.go:96-103` —— 历史「一次保存删掉十余个模型定价」事故记录
- `docs/上下文审计报告-20261130.md:250-267` —— 源 79 静默截断
- `docs/模型降智专项根因审计报告.md:237` —— 源 79 不遵守 max_tokens

**无官方依据项（明确标注）**
- 源 79 WorkBuddy 的全部能力项（窗口/输出/思考/关闭思考）
- 源 66 Trae 的最大输出 token、是否可关闭思考、费率
- 源 72 AMD 的窗口/最大输出
- 源 75 麦块的窗口/最大输出/思考能力
- 源 298 tokenrouter 的窗口/最大输出/思考能力
- 源 73 魔塔的思考参数透传与数值 effort 字段名

---

*本报告为只读调研产出，未修改任何源码、配置或数据，未重启服务。数据库凭据按任务要求未写入本文档。*
