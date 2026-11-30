# T6 · 非 DeepSeek 系上游模型能力证据清单

> 调研对象：被错误绑定进 `deepseek-flash` 别名组的 4 个**非 DeepSeek** 上游模型。
> 仓库：`/www/wwwroot/api.yiqion.cn`（分支 `go`）｜只读调研，未改动任何源码/配置/数据库。
> 最后核验时间：**2026-11-30**（北京时间）。凡标注「待核实」的项，均为本次未取得官方依据，**未填任何猜测数值**。

## 0. 证据等级与判定口径

| 档位 | 定义 |
|---|---|
| **高** | 厂商官方文档/官方 API 明确写出该字段与数值 |
| **中** | 实测、官方 API 返回的元数据、或可靠二手来源（知名社区仓库、被官方人员回应的 issue） |
| **低** | 推测 / 仅本平台自配、无外部依据 |

**硬规则**：模型名相似 ≠ 能力相同；查不到就留空写「待核实」。本报告不含任何基于模型名推断出的数字。

---

## 1. 源 76 · 讯飞 · `spark-x2.6`

**厂商归属**：科大讯飞（iFlytek）自研「星火」系列，承载于**讯飞星辰 MaaS 平台**。官方原文：「星火模型是科大讯飞自研的大语言模型系列」。
**上游真实模型名**：`spark-x2.6`（官方 modelId 与库内 `models` 字段一致，非本平台改名）。
**base_url**：`https://maas-api.cn-huabei-1.xf-yun.com/v2/chat/completions`（官方 Chat 端点，完全一致）。

| 项 | 结论 | 证据 | 可信度 |
|---|---|---|---|
| 官方文档 URL | https://maas.xfyun.cn/doc/guide/2%E3%80%81%E6%A8%A1%E5%9E%8B%E4%BB%8B%E7%BB%8D/2.1.1%20Spark-X2.6.html ｜ https://maas.xfyun.cn/doc/guide/3%E3%80%81API%20%E6%8E%A5%E5%8F%A3/3.1%20%E6%98%9F%E7%81%AB%E6%A8%A1%E5%9E%8B%20API/3.1.1%20Chat.html | — | 高 |
| 上下文窗口 | **1M（1,048,576 tokens）** | 模型介绍页：「上下文长度拓展至 1M」；快速调用表：`Spark-X2.6 / spark-x2.6 / 1M / 2026-10-20` | 高 |
| 最大输入 token | **待核实**（官方只给「上下文 1M」，未单列输入上限） | Chat 页仅说明 `max_completion_tokens`「实际上限受模型上下文长度和最大输出长度限制」，未给数 | 待核实 |
| 最大输出 token | **待核实**（官方未公布具体数值） | 同上；`max_tokens` 已废弃，旧值域「< 256K」不能当作输出上限 | 待核实 |
| 是否支持思考 | **支持** | Chat 页 `thinking` 对象；响应含 `reasoning_content` 与 `usage.completion_tokens_details.reasoning_tokens` | 高 |
| 是否支持关闭思考 | **支持（可强制关闭）** | `thinking.type` 取值 `enabled / disabled / auto`，**默认 `enabled`**；`disabled` = 强制关闭 | 高 |
| 思考参数形态 | Chat：`"thinking": {"type": "enabled"\|"disabled"\|"auto"}`（`auto` 为讯飞扩展取值）；Responses：`"reasoning": "low"\|{"effort":"none"\|"low"\|"medium"\|"high"\|"max"}`，其中 `none` 官方定义为「关闭思考」 | Chat 页 §1 请求参数；Responses 页 §reasoning.effort | 高 |
| 其他能力 | 工具调用（`tools`，最多 128 个，支持 `function` 与内置 `web_search`）；`temperature`/`top_p` 固定值 1 / 0.95 不可调；输入输出均为**文本**（无视觉） | 模型介绍表「输入模态 文本 / 输出模态 文本」 | 高 |
| 架构 | 293B-A30B MoE，国产算力训练 | 模型介绍页 | 高 |

**当前 price_rules（查库）**：**无该模型的专属规则**，命中全站默认 `*` 规则 → 输入 **1.0** / 输出 **2.0** / 缓存命中 **0.1**（元/百万 tokens，无峰谷）。
**费率依据**：**无官方依据**。讯飞官方后付费价格页本次未能取得（`maas.xfyun.cn` 主站对抓取返回 403 / 超时），文档站内仅有套餐（Codingplan/Tokenplan）计价，与后付费 API 计费口径不同，**不可直接换算**。
**可信度**：能力=高；费率=**低（平台默认价兜底，非厂商价）**。

---

## 2. 源 77 · moss · `nex-n2.6-2026-11-05`

**厂商归属**：**模思智能（MOSS / 上海模思智能）**，官方站点 `mosi.cn` / 开放平台 `platform.moss.cn`（同站别名 `platform.mosi.cn`，产品 API 域 `api.mosi.cn`）。与讯飞、DeepSeek 均无关。
**上游真实模型名**：`nex-n2.6`（稳定别名），`nex-n2.6-2026-11-05` 是其**最新日期快照**——库内值合法且就是官方快照 ID。

| 项 | 结论 | 证据 | 可信度 |
|---|---|---|---|
| 官方文档 URL | https://platform.moss.cn/docs/models/nex-n2.6 ｜ https://platform.moss.cn/docs/reference/chat-completions ｜ https://platform.moss.cn/pricing | — | 高 |
| 上下文窗口 | **待核实**（官方模型页与 API 参考页均未公布上下文长度数值） | 已通读 `/docs/models/nex-n2.6`、`/docs/reference/chat-completions`、`/docs/errors-and-limits/limits`，无 context/window 字段 | 待核实 |
| 最大输入 token | **待核实**（同上，官方未公布） | 同上 | 待核实 |
| 最大输出 token | **131,072**（参数上限）；**生产默认 8,192** | 模型页：「输出预算：生产默认 8192，参数上限 131072 Token」；API 页：`max_tokens`「生产默认 8192，参数上限 131072」 | 高 |
| 是否支持思考 | **支持** | `thinking.type` 字段存在；响应含 `completion_tokens_details.reasoning_tokens` 与 `reasoning_content` | 高 |
| 是否支持关闭思考 | **不支持**（官方明确拒绝） | API 页原文：「`thinking.type` 可设为 `enabled`，设为 `disabled` 会返回 HTTP 400，错误码 `invalid_field_value`」；参数表：「可传 `enabled`。**当前不支持 `disabled`**」 | 高 |
| 思考参数形态 | `"thinking": {"type": "enabled"}`（唯一合法值；无 effort 档位公开） | 同上 | 高 |
| 多模态 | 输入：文本 + 图片（`image_url`）+ 视频（`video_url`，MP4/WebM）；输出：文本。媒体编码后请求体 ≤ 10 MiB。**不支持** `file`/`file_id` | 模型页「模态支持」 | 高 |
| 工具调用 | 仅支持**客户端执行**的 function 工具（无服务端托管工具） | API 页 `tools` 说明 | 高 |
| 并发限制 | 每用户该模型 10 个并发 | 模型页「调用限额」 | 高 |

**官方价格（六折活动价 / 原价，元/百万 tokens）**：输入未命中缓存 **0.48 / 0.80**；输入命中缓存 **0.138 / 0.23**；输出 **1.68 / 2.80**。
来源：https://platform.moss.cn/pricing 与 `/docs/models/nex-n2.6`（两处一致）。

**当前 price_rules（查库）**：命中专属规则 id=238 `nex-n2.6-2026-11-05` → 输入 **2.0**（谷 1.0）/ 输出 **8.0**（谷 4.0）/ 缓存 **0.04**（谷 0.02），`remark = "DeepSeek Flash 峰谷价"`。
**费率依据**：**错误依据**。该费率是 DeepSeek Flash 的峰谷价，与 moss 官方价（0.48 / 0.138 / 1.68）无关：输入贵 **4.2 倍**、输出贵 **4.8 倍**、缓存命中贵 **0.29 倍**。
**可信度**：能力=高；费率=**高（已证实为错误套用）**。

---

## 3. 源 11 · openruter · `openrouter/free`

**厂商归属**：**OpenRouter**（第三方模型聚合/路由服务，本身不训练模型）。**注意：这不是一个模型，而是一个路由器**。
**官方定义**：`openrouter/free` = **Free Models Router**，「a router that selects free models at random from the models available on OpenRouter. The router intelligently filters for models that support the features your request needs, such as image understanding, tool calling, and structured outputs.」
即：**每次请求实际落到哪个底层模型不确定**，只保证「是免费模型且满足本次请求所需特性」。

| 项 | 结论 | 证据 | 可信度 |
|---|---|---|---|
| 官方文档 URL | https://openrouter.ai/docs/guides/routing/routers/free-router ｜ https://openrouter.ai/api/v1/models（含 `openrouter/free` 记录） ｜ https://openrouter.ai/api/v1/models/openrouter/free/endpoints | — | 高 |
| 上下文窗口 | **200,000**（路由器自身声明值） | `GET /api/v1/models` 中 `{"id":"openrouter/free","context_length":200000}` | 中（官方 API 元数据，但为路由器聚合口径） |
| 最大输入 token | **待核实**（路由器未声明；实际取决于被选中的底层模型） | `top_provider.context_length` 与 `max_completion_tokens` 均为 `null` | 待核实 |
| 最大输出 token | **待核实**（同上，`max_completion_tokens: null`） | 同上 | 待核实 |
| 是否支持思考 | **不确定/不稳定**（取决于被路由到的底层模型） | 路由器 `supported_parameters` 声明含 `reasoning`、`reasoning_effort`、`include_reasoning`——这是**路由器可透传的参数名**，不代表每次命中的底层模型都支持思考 | 低 |
| 是否支持关闭思考 | **待核实**（无官方依据说明可对路由器统一关闭思考） | 同上；路由器未承诺 `reasoning` 语义一致性 | 待核实 |
| 思考参数形态 | 透传字段名：`reasoning`、`reasoning_effort`、`include_reasoning`（OpenRouter 统一 schema） | `supported_parameters` 数组 | 中（字段名）/ 低（行为） |
| 计费 | 官方 `pricing`: `{"prompt":"0","completion":"0"}` | `GET /api/v1/models` | 高 |
| 关键风险 | **模型身份不可预知**：官方文档明确「随机选择」+「按特性过滤」，同一别名连续请求可能命中不同厂商、不同上下文、不同思考能力的模型 | free-router 文档正文 | 高 |

**当前 price_rules（查库）**：**无专属规则**，命中全站默认 `*` → 输入 **1.0** / 输出 **2.0** / 缓存 **0.1**。
**费率依据**：**与上游矛盾**。上游对用户是 **0 元**（免费池），平台却按 1.0/2.0 计费；且计费代码的家族价表（`internal/app/billing_part2.go:39-61`）无任何 `openrouter` 规则，故不会被家族价纠正。
**可信度**：能力=中/待核实；费率=**高（已证实为默认价兜底，且上游实为免费）**。

---

## 4. 源 299 · qoder · `dfmodel`

**厂商归属**：**Qoder（阿里 / 阿里巴巴旗下 AI 编码平台，qoder.com / qoder.com.cn）**。上游 base_url `gateway.qoder.com.cn/algo/api/v2/...` 属 Qoder 网关，协议为私有 `qoder`（COSY 签名 + `Encode=1`），非标准 OpenAI。
**`dfmodel` 是什么**：Qoder 的**内部路由代号（slot id）**，不是公开模型名。

| 项 | 结论 | 证据 | 可信度 |
|---|---|---|---|
| 官方文档 URL | https://docs.qoder.com/account/enterprise/models （官方模型族清单）｜ https://docs.qoder.com/account/pricing | — | 高 |
| 官方是否出现 `dfmodel` | **否**。Qoder 官方文档只列**模型族**（Cantus / Qwen Max / Qwen Plus / Kimi / Kimi Code / GLM / DeepSeek Pro / **DeepSeek Flash** / MiniMax），不暴露内部 slot id | 上列官方页 | 高 |
| `dfmodel` 对应的真实模型 | **DeepSeek Flash 模型族**（据社区映射：`qoder/deepseek-flash` → 内部路由 `dfmodel`） | GitHub `magpie-community/plugins` issue **#134**（Qoder 代理插件维护者 yetone 回复「这个值得做」，并给出 `dfmodel` ↔ `qoder/deepseek-flash` 映射表）；issue **#484** 亦把 `dfmodel`/`qfmodel` 列为免费档 slot | **中**（可靠二手，非官方） |
| 上下文窗口 | **待核实**。库内 `model_meta.context_window = 180000`，但**无官方依据**，属平台自配 | 本平台 `model_meta`（source_id=299, model_id=dfmodel） | 低 |
| 最大输入 token | **待核实** | 无 | 待核实 |
| 最大输出 token | **待核实** | 无 | 待核实 |
| 是否支持思考 | **待核实**（Qoder 私有协议有 `enable_thinking` / `reasoning_effort` 字段，见 `internal/app/qoder_part2.go:55-74`，但官方无公开文档） | 仅本平台代码痕迹 | 低 |
| 是否支持关闭思考 | **待核实**（代码里默认 `enable_thinking=false`，属实现约定，非厂商文档） | `internal/app/qoder_part2.go:55` | 低 |
| 思考参数形态 | 私有协议内 `params["enable_thinking"]`（bool）+ `params["reasoning_effort"]`（字符串），封装在 `chat_context.modelConfig.is_reasoning` | `internal/app/qoder_part2.go:55-86` | 低（无官方依据） |
| 协议/鉴权 | COSY 签名 + `Encode=1` 编码，响应流解析 `content`/`reasoning_content` | `internal/app/qoder_sign.go`、`qoder_stream_part2.go` | 高（本地实现事实） |

**当前 price_rules（查库）**：**无专属规则**，命中全站默认 `*` → 输入 **1.0** / 输出 **2.0** / 缓存 **0.1**。
**费率依据**：**无官方依据**。Qoder 官方按订阅 Credits 计费（Free/Lite 10USD/Pro 20USD/Pro+ 60USD/Ultra 200USD；Enterprise $40/seat/mo），**不提供 per-token 单价**，无法折算成元/百万 tokens。
**可信度**：身份=中（社区映射）；能力/费率=**低 / 待核实**。

---

## 5. 四模型横向对照（仅列已证实项）

| 项 | 76 spark-x2.6 | 77 nex-n2.6-2026-11-05 | 11 openrouter/free | 299 dfmodel |
|---|---|---|---|---|
| 厂商 | 科大讯飞 | 模思智能 MOSS | OpenRouter（聚合路由） | 阿里 Qoder |
| 是单一模型？ | 是 | 是 | **否，是随机路由器** | 否，是内部 slot（族） |
| 上下文 | **1M**（官方） | 待核实 | 200K（路由器声明） | 待核实（库内 180K 无依据） |
| 最大输出 | 待核实 | **131,072**（默认 8192） | 待核实 | 待核实 |
| 支持思考 | 是 | 是 | 不确定 | 待核实 |
| **能关闭思考** | **能**（`thinking.type=disabled`） | **不能**（`disabled` → HTTP 400） | 待核实 | 待核实 |
| 输入模态 | 文本 | 文本+图+视频 | 随底层模型 | 待核实 |
| 上游真实单价 | 未取得 | 0.48 / 0.138 / 1.68 | **0（免费）** | 订阅制，无 token 价 |
| 库内计费 | 1.0 / 2.0 / 0.1（默认） | 2.0 / 8.0 / 0.04（**DeepSeek 价**） | 1.0 / 2.0 / 0.1（默认） | 1.0 / 2.0 / 0.1（默认） |
| 计费是否合理 | 无依据 | **错 4.2–4.8 倍** | **对免费池收费** | 无依据 |

> 数据来源：`api_sources`（id=76/77/11/299）、`model_meta`、`price_rules`（生产库只读查询，2026-11-30）；`price_rules` 匹配逻辑见 [billing_part2.go](internal/app/billing_part2.go#L114-L181) 与 [billing.go](internal/app/billing.go#L170-L176)。

---

## 6. 异构性结论

### 6.1 能否视为 `deepseek-flash` 的等价替代品？

**不能，一个都不能。** 判定依据不是「名字像不像」，而是三项硬证据：

1. **身份不同厂商**：讯飞（星火自研 293B-A30B MoE）、模思 MOSS（Nex-N2.6）、OpenRouter（**路由到任意免费模型的中间层**）、阿里 Qoder（内部 slot）。四者与 DeepSeek 无任何股权/技术/权重关系。
2. **能力边界不同且多数未知**：上下文从 200K 到 1M 跨度 5 倍；最大输出已知 131,072 与「待核实」并存；思考开关能力**互相冲突**（讯飞能关、moss 明确不能关、另两个待核实）。
3. **计费口径不可通约**：DeepSeek Flash 是峰谷 per-token 价；讯飞/Qoder 是订阅套餐或积分制；OpenRouter 免费池**上游 0 元**。把它们塞进同一个 per-token 价格规则里，数学上就没有正确解。

其中 `openrouter/free` **连「一个模型」都不是**——它是「随机挑选免费模型」的路由器，同一个别名在两次请求间可能命中不同厂商、不同上下文、不同思考能力的后端。把它当 DeepSeek 的等价替代，等价于宣称「任意免费模型都等于 DeepSeek Flash」。

### 6.2 绑进同一别名组会造成什么问题

**（1）用户预期角度 —— 静默降级/漂移**
- 用户请求 `deepseek-flash`，期待的是同一个模型的稳定行为；实际可能拿到 moss、讯飞星火、Qoder 内部 slot，甚至 OpenRouter 随机免费模型。
- `openrouter/free` 会**每次换后端**：同一段提示词两次调用可能一次有思考、一次没有；一次 200K 上下文、一次更小。用户侧表现为「时好时坏、无法复现」。
- 讯飞的 `temperature`/`top_p` **被固定为 1 / 0.95 且官方建议不要传**，客户端传参将被静默忽略——参数语义与 DeepSeek 不一致。

**（2）计费角度 —— 定价与成本双向错配**
- **超收**：moss 官方输出价 1.68 元/百万，平台按 **8.0** 计费（贵 4.8 倍）；输入 0.48 → **2.0**（贵 4.2 倍）。用户为「DeepSeek 的价」买了「moss 的服务」，且平台实际付给 moss 的成本远低于向用户收取的金额。
- **错收**：`openrouter/free` 上游 **0 元**，平台按 1.0/2.0 收费——对免费资源收费，且无任何官方价可背书。
- **无依据兜底**：`spark-x2.6` 与 `dfmodel` 直接吃全站默认 `*`（1.0/2.0/0.1），与厂商实际计价模式（订阅/积分）无关。
- **峰谷规则串味**：`price_rules` 里 `nex-n2.6-2026-11-05` 的 `remark` 直接写着「DeepSeek Flash 峰谷价」，说明这条费率是**按 DeepSeek 的峰谷模型复制的**，而 moss 官方定价并无峰谷概念。

**（3）能力角度 —— 预算与协议双失效**
- **上下文预算失真**：`model_meta` 中 76/77 的 `context_window` 为 NULL，11 为 200,000，299 为 180,000（无官方依据）。而讯飞官方是 **1M**。裁剪器按错误的窗口切历史，会把本可容纳的长上下文提前截断——这正是「降智」的典型来源。
- **思考链路不可控**：moss **无法关闭思考**（`thinking.type=disabled` → HTTP 400 `invalid_field_value`）。若上层统一按「关闭思考」下发，对 moss 会直接报错或被迫走兜底分支；而讯飞支持 `disabled`、Qoder 走私有 `enable_thinking`，三者参数形态互不兼容（`thinking.type` / `thinking.type` / `params.enable_thinking`）。
- **协议层风险**：Qoder 走私有 COSY 签名 + `Encode=1`，请求体是编码后的裸字节（落盘不可读），故障排查与裁剪核对能力显著弱于标准 OpenAI 协议源。

### 6.3 建议（仅结论，不含实施）

- `deepseek-flash` 别名组**应只保留真正的 DeepSeek Flash 系上游**；上述 4 个源应从该组移出，各自独立别名。
- 若要保留其作为「兜底/低价档」，必须**单独建别名 + 单独费率 + 单独能力声明**，且 `openrouter/free` 因身份不可预知，**不宜作为任何需要能力稳定性的别名的成员**。
- 4 个源的 `context_window` / `max_output_tokens` / `supports_reasoning` / 思考开关能力，在拿到官方依据前**必须保持 NULL/待核实**，不得用同组 DeepSeek 的值填充。

---

## 7. 待核实清单（本次未取得官方依据，按优先级）

| # | 待核实项 | 建议获取途径 |
|---|---|---|
| 1 | `spark-x2.6` 最大输出 token 与最大输入 token | 讯飞 MaaS 控制台「模型广场」详情页，或工单 |
| 2 | `spark-x2.6` 后付费官方单价（元/百万 tokens） | 讯飞星辰 MaaS 模型广场计费页（本次主站 403） |
| 3 | `nex-n2.6` 上下文窗口 | 向 MOSS 官方确认；文档站无此字段 |
| 4 | `dfmodel` 对应真实模型与上下文/输出上限 | Qoder 官方未公开 slot 映射；需官方或实测 |
| 5 | `openrouter/free` 的输出上限与思考可控性 | 本质不可确定（随机路由），建议直接判为「不适合做能力等价物」 |

> 说明：第 5 项即使继续查证也不会得到稳定答案——官方文档已明确其「随机选择」语义，这是设计而非信息缺失。
