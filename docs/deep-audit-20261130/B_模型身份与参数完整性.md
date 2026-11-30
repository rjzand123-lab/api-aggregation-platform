# B · 模型身份真实性与请求参数完整性审计

审计对象：/www/wwwroot/api.yiqion.cn（aiapigo，Go 分支）
方式：只读代码审计，未修改任何业务代码、未重启服务。
所有行号基于本次检出快照。

---

## 1. 完整模型身份链

### 1.1 逐步链路（函数名 + 行号）

| 步骤 | 动作 | 位置 |
|---|---|---|
| ① | 客户端 body["model"] 读入 | `internal/httpsrv/chat.go:41` `clientModel, _ := body["model"].(string)` |
| ② | 建立不可变快照（深拷贝，保留客户端原名） | `internal/app/rawrequest.go:109-116` `NewRawRequest` → `CloneJSONMap` |
| ③ | 选源并**原地改写** body["model"] | `internal/httpsrv/chat_select.go:29/45/58/67/76`（auto/family/裸名/档位四条分支都写回） |
| ④ | 别名层：请求名 → 源内真名 | `internal/app/model_alias.go:120` `SourceRequestModelName`（真名优先 `SourceDeclaresRealModel` :99，其次 `SourceModelByAlias` :72） |
| ⑤ | 映射层：源内名 → 上游名 | `internal/app/sources_part2.go:155` `SourceMapModel`（:159 别名层，:164-167 model_map 精确键匹配） |
| ⑥ | 统一身份结构体 | `internal/app/model_identity_resolve.go:60` `ResolveModelIdentity`；`SourceModelID`=:64，`UpstreamModel`=:67，`CapabilityModelID`=:70-75 |
| ⑦ | 主源发送名写入 payload | `internal/app/prepare_part3.go:17` `out["model"] = SourceMapModel(src, model)` |
| ⑧ | 备源发送名写入 payload | `internal/app/attempt_build.go:120` `out["model"] = id.UpstreamModelNameOf()` |
| ⑨ | 最终 JSON 序列化 | `internal/app/upstream_part2.go:27-34`（openai）、:46-51（anthropic） |

### 1.2 能力查询身份 vs 发送上游身份

**结论：可能是两个不同字符串（已证实，且是设计如此）。**

- 能力查询：`internal/app/modelcap_for.go:42` → `ModelCapInt(intOf(src,"id"), SourceRequestModelName(src, model), column)`；
  预算入口 `internal/app/contextbudget_part2.go:26-27`，输出封顶 `internal/app/maxoutput_clamp.go:68,75`，思考模式 `internal/app/prepare_part3.go:162`。
- 发送上游：`internal/app/prepare_part3.go:17` 用 `SourceMapModel`（= 别名层 **+** model_map）。

**会产生不一致的具体条件（三个，全部已证实存在于代码路径）：**

1. **model_map 命中**（最普遍）：源配了 `model_map`，且键等于别名反查出的真名时，
   能力键 = `SourceModelID`（不含 map），发送名 = model_map 的值。
   代码自己的注释就承认了这点：`internal/app/model_identity_resolve.go:8-13`
   「能力查询用 B（SourceRequestModelName），发送上游用 C（SourceMapModel）…当 model_map 的键恰好等于别名反查出的真名时，B != C —— 能力配在 C 上就永远查不到」。
2. **model_map_capability 未配置**：`internal/app/model_identity_resolve.go:73-75` 仅在源显式配了覆盖表时才把 CapabilityModelID 改成别的名字；未配置时恒等于 SourceModelID。生产库实测（同文件 :15-17）源 66/73 的 model_map 键与别名真名**大小写不同**，靠 `utf8mb4_unicode_ci` 排序规则才碰巧命中 —— 这是数据巧合，不是设计保证。
3. **主链路根本没走 ResolveModelIdentity**：`internal/httpsrv/chat_prepare.go:32` 调的是 `PrepareUpstreamRequestEx`，它用 `SourceMapModel`（`prepare_part3.go:17`）；而 `ResolveModelIdentity` 只在 `attempt_build.go:68`（**备源**路径）被调用。主源与备源的身份口径不是同一条代码路径。

另外两处不一致（已证实）：
- `SourceMapModel`（`sources_part2.go:164-167`）**只做 model_map 精确键匹配，没有大小写不敏感兜底**；
  而 `mapModelFromSourceModel`（`model_identity_resolve.go:93-100`）**有**兜底。
  → 同一个源，主源路径（走 SourceMapModel）和备源路径（走 mapModelFromSourceModel）可能得到不同的上游模型名。
- `ModelCapIntFor` 归一后查 model_meta（`modelcap_for.go:42`），而 `effortJSONCapability` 走 `ModelMetaAll` 同样用 `SourceRequestModelName`（`thinking_cap_cache.go:100`），两处一致；
  但 `relay_effort_probe.go:45`、`thinking_probe.go:59`、`probe_part2.go:33`、`probe_part3.go:111`、`contrib_verify.go:54`、`source_test_pipeline.go:99` 仍各自调 `SourceMapModel` —— 与 `model_identity_resolve.go:52-53` 注释「任何需要…的地方都必须调用它，不得自行调用 SourceMapModel」直接矛盾（**已证实**）。

### 1.3 身份链一个具体可复现示例

生产数据（来自 `modelcap_for.go:9-16` 与 `model_identity_resolve.go:15-17` 的实测记录）：

```
源 79 WorkBuddy
  api_sources.models        = ["deepseek-v4-flash"]
  api_sources.model_aliases = {"deepseek-v4-flash": "deepseek-flash"}
  model_meta 两行：deepseek-flash(context_window=NULL) / deepseek-v4-flash(context_window=1000000)
```

客户端请求 `{"model":"deepseek-flash","max_tokens":64,...}`：

1. `chat.go:41` 取到 clientModel = "deepseek-flash"；
2. `chat_select.go:58` 若 family 模式，`SelectFamilyModel` 返回的就是**别名** "deepseek-flash"，写回 body；
3. `prepare_part3.go:17` → `SourceMapModel(src,"deepseek-flash")`：
   `SourceDeclaresRealModel`(:99) 对 models 里的 "deepseek-v4-flash" 不匹配 → 走 `SourceModelByAlias`(:72) 命中 → mapped="deepseek-v4-flash"；
   model_map 未配 → 最终发送 **deepseek-v4-flash**；
4. `contextbudget_part2.go:26` → `ModelCapIntFor(src,"deepseek-flash","context_window")` → 归一到真名 → 读到 1000000（正确）。

→ 此例中两者**一致**（都归一到真名）。不一致发生在第 3 步 model_map 命中时：

```
源 66：models=["DeepSeek-V4-Flash"]，model_aliases={"DeepSeek-V4-Flash":"deepseek-flash"}
       model_map={"deepseek-v4-flash":"DeepSeek-V4-Flash-2026"}
客户端请求 deepseek-flash：
  能力键 = SourceModelID = "DeepSeek-V4-Flash"       → 查 model_meta 用这个名字
  发送名 = model_map["DeepSeek-V4-Flash"] 精确键未命中（键是小写）→ 回落 "DeepSeek-V4-Flash"
  若上游只认 "DeepSeek-V4-Flash-2026"，则该请求打的是错名字的模型，
  或（若把能力配在 -2026 行上）能力永远查不到 → 预算失效 → 上游静默截断。
```

**风险实质**：能力身份与发送身份是两套字符串运算，靠「数据碰巧相等」维系一致性；没有任何断言、测试或运行时校验强制二者对齐。

---

## 2. 别名同名跨源：调度后能力查询取哪一份 model_meta

**结论：不存在「A 源别名模型查了 B 源的能力配置」（已排除）；但存在「同一别名在多个源上各查各的，能力可以差一个数量级」（已证实）。**

- 能力查询恒带源 id 维度：`modelcap_for.go:42` `a.ModelCapInt(intOf(src,"id"), ...)`；
  `contextmode.go:10-35` SQL 为 `WHERE source_id = ? AND model_id = ?`；`modelmeta.go:52-55` 的 `ModelMetaAll` 是 `map[sourceID]map[modelID]`。
  → 查询键始终是 (本次选中的 sourceID, 归一后的模型名)，不会跨源串读。**已排除跨源串读**。
- 但「同名别名 = 一个故障转移组」（`model_alias.go:10-18` 的设计意图），各源的能力配置彼此独立：
  `maxoutput_clamp.go:58-91` `MaxOutputLimit` 按 (src, model) 取上限，
  探不到时回落到 `CtxFallbackMaxOutput = 8192`（`contextbudget.go:57`）。
  → **A 源该模型 max_output=65536、B 源探测失败 → B 源被硬压到 8192**。用户请求同一个别名 "deepseek-flash"，落到 B 源时输出能力只剩 1/8，且 `prepare_part3.go:88` / `attempt_build.go:93` 都会无条件调用 `ClampMaxOutput`。
  这正是「同一模型行为不一致」的直接机制，且**不报错、不提示**（`maxoutput_clamp.go:123-126` 未改动时返回 (0,"")，日志里只有 `chat_prepare.go:48-50` 在真正 clamp 时才写 `max_output_clamped`）。
- 另一条跨源不一致：备源重建时用 `id.CapabilityModelID`（`attempt_build.go:93,97`），而主源用 `model` 原值（`chat_prepare.go:48,56`）——两条路径的入参不同名，虽然 `ModelCapIntFor` 内部会归一，但 `CapabilityModelID` 可能已被 `model_map_capability` 覆盖（`model_identity_resolve.go:73-75`），而主源路径**永远不会**应用这个覆盖 → **同一个源，主源与备源的能力查询键可能不同**（已证实）。

---

## 3. 参数映射：白名单重建请求体的位置与逐字段检查

### 3.1 以「白名单重建」方式构造上游请求体的代码位置（已证实）

| 位置 | 白名单内容 | 后果 |
|---|---|---|
| `internal/app/responses.go:107-115` | `temperature, top_p, stream, tools, tool_choice, stop, thinking, reasoning_effort, parallel_tool_calls, stream_options, metadata, store` | /v1/responses 入口即丢弃其余全部字段 |
| `internal/app/responses.go:116-120` | `max_output_tokens → max_tokens` | 三字段归一 |
| `internal/httpsrv/chat_part4.go:14-52` | `model, stream, max_tokens, temperature, top_p` + messages | **Anthropic 客户端入口丢弃 tools / tool_choice / stop_sequences / top_k / thinking / metadata / system 的块结构** |
| `internal/app/anthropic_part2.go:68-101` | `model, max_tokens, messages, system, stream, temperature, top_p, stop, tools, tool_choice` | chat → anthropic 上游只带这 10 个 |
| `internal/app/trae_part4.go:68-105` | `app_id, function, model_name, messages, stream, max_tokens, tools, tool_choice, custom_model` | Trae 私有载荷 |
| `internal/app/qoder_part2.go:59-66,145-150` | `enable_thinking, max_tokens, temperature, reasoning_effort, tools, tool_choice` | Qoder 私有载荷 |
| `internal/app/geminicli_part3.go:143-168` | `temperature, topP, maxOutputTokens, stopSequences` | Gemini generationConfig |
| `internal/app/kiro_upstream_part2.go:29-47` | `conversationState / currentMessage / modelId / tools` | Kiro 私有载荷 |

注意：`BuildRequest` 的 openai 分支（`upstream_part2.go:27`）与 anthropic 分支（:46）**不是白名单**，而是「保留原 body + 清洗」，因此 OpenAI 兼容源不会因白名单丢字段。

### 3.2 逐字段表（OpenAI 兼容源，即主流量路径）

| 字段 | 网关是否修改 | 是否传上游 | 依据 |
|---|---|---|---|
| temperature | **仅 ds_opt 自动分支会注入 0.1** | 是 | `prepare_part3.go:148-150`（仅当 body 无该键时才写，不覆盖显式值） |
| top_p | 不改 | 是 | 无处理代码 |
| top_k | 不改 | 是 | 无处理代码；但 Anthropic 入口直接丢弃（`chat_part4.go:22-30` 无 top_k） |
| max_tokens | **三重钳制** | 是 | `field_codecs.go:85-86`（65536）→ `prepare_part2.go:87-95`（65536）→ `maxoutput_clamp.go:118-121`（源探测值/窗口/4/8192） |
| max_completion_tokens | 同上，可能被**改名**为 max_tokens | 是 | `field_codecs.go:88-95` 按 form 改名 |
| max_output_tokens | 同上 | 是 | 同上 |
| reasoning_effort | **可能被改值或删除** | 是 | `prepare_part2.go:48-70`：非法值直接 `delete`（:69）；别名映射 max→xhigh 等（:63-67）；反代另走 `relay_effort_normalize.go:37-55` 就近归一 |
| reasoning | 可能被删除 | 是 | 在 `upstream_fields.go:72` 的 nonStandardFields 中，400 后被剥离 |
| thinking | **可能被删除或改写** | 是 | `prepare_part3.go:106-110`（thinking_mode=2 时 clearThinkFields 清 9 个字段，见 `thinking_render.go:149-159`）；`field_adapt.go:96` 按 form 重渲染 |
| frequency_penalty | 不改 | 是 | 无处理代码 |
| presence_penalty | 不改 | 是 | 无处理代码 |
| stop | **可能被改写形态** | 是 | `field_codecs.go:145-168`：string → 数组或 stop_sequences |
| seed | 不改 | 是 | 无处理代码 |
| logprobs | 不改 | 是 | 无处理代码 |
| response_format | 不改 | 是 | `field_semantic.go:36` 声明了 SemOutputFormat，但 `field_adapt.go:134-140` 的 `allFieldCodecs()` **只有 thinking/maxTokens/stop 三个**，response_format 与 tool_choice 的 codec 从未实现 |
| tools | **可能被整体删除** | 是 | `prepare_part3.go:54-60`：`NormalizeTools` 返回 nil 就 `delete(out,"tools")` |
| tool_choice | 不改（OpenAI 源） | 是 | 但 SemToolChoice 同样无 codec |
| parallel_tool_calls | 不改 | 是 | `upstream_fields.go:49` 明确「故意不收」 |
| stream | 强制覆盖 | 是 | `upstream_part2.go:29` `payload["stream"]=true`（当 stream 参数为真） |
| stream_options | 不改 | 是 | `upstream_fields.go:50` 明确「故意不收」 |
| n | 不改 | 是 | 无处理代码 |
| user | 不改 | 是 | 无处理代码 |
| metadata | 不改 | 是 | `upstream_fields.go:47` 明确「故意不收」 |
| service_tier | **会被删除** | 条件性 | `upstream_fields.go:73` 在 nonStandardFields 里，400 后被剥离并记入 Redis（:106-124），后续同源**预剥离**（:151-170） |
| 未知参数 | 保留 | 是 | 无白名单，原样透传 |

### 3.3 显式传 null 是否被当成「未传」

**是，被强制当成未传（已证实）。**
- `upstream_part3.go:34-44` `StripNullFields`：在**序列化前唯一出口**（`upstream_part2.go:33,50`）删除所有顶层 null。
- 注释明确：:29-33「「没有这个参数」的规范表达是字段缺失，不是 null。顶层 null 一律等价于「没传」」。
- 后果：客户端显式写 `"temperature": null`（部分 SDK 表示「用上游默认」）与完全不写**语义相同**。对 OpenAI 语义而言二者等价，**风险低**；但对把 null 当作「显式重置」的客户端，语义被改变。
- 附带影响：`prepare_part3.go:148` 的 `if _, ok := body["temperature"]; !ok` 在 StripNullFields 之前执行，因此**null 值会让该判断认为「键存在」而不注入 0.1**，但随后 null 又被删掉 → 实际发送的 body 里 temperature 缺失且未注入默认值。这是一处顺序依赖的**潜在不一致**（可能存在）。

### 3.4 默认值是否覆盖客户端显式值

- temperature：**不覆盖**（`prepare_part3.go:148` 有 `!ok` 判断）。
- thinking：**会覆盖**。`prepare_part3.go:106-107` 当 `effectiveThinkingMode(src,model)==ThinkingModeOff` 时无条件 `clearThinkFields(out)`，删掉客户端显式传的 thinking / reasoning_effort / enable_thinking 等 9 个字段（`thinking_render.go:149-159`）。注释 :92-93 明确「是源级的能力声明…必须无条件生效」。→ **客户端显式要求思考强度会被源级配置静默抹掉**。
- max_tokens：**会覆盖**（只降不升，`maxoutput_clamp.go:118`）。

---

## 4. 静默模型替换 / 不支持时回落 / 故障转移换能力不同的模型

**结论：显式模型不会被静默替换（已排除）；但存在 4 条「换成能力不同模型」的路径（已证实 2 条、高度怀疑 2 条）。**

### 4.1 已排除：显式模型的静默替换
- `failover_part2.go:12`「allowModelSwitch 仅 auto 模式为 true：显式指定模型时绝不偷换模型」；
- `chat.go:51` `isAuto := bare == "" || strings.EqualFold(bare,"auto")`，只有 auto 才为 true；
- `failover_part3.go:30-41` 同源换模型被 `if allowModelSwitch` 包住；
- `model_identity.go:113-118` `ModelIdentityMaySwitch` 同样只在 autoMode 返回 true。

### 4.2 已证实：故障转移跨源换「能力不同」的同名模型
- `failover_raw.go:117-146`：备源用 `BuildAttemptRequest` 从原始请求重建，**能力按备源重算**（这是 2026-11-30 的修复，方向正确）；
- 但「同名别名」跨源时，各源 `max_output_tokens` / `context_window` 配置互相独立（见第 2 节），
  `maxoutput_clamp.go:58-91` 在探测不到时回落到 8192 → 切源后输出上限从 65536 变成 8192；
- `contextbudget_part2.go:52-54` 窗口为 NULL 时 `return out`（Tokens=nil），`contexttrim.go:71-75` 于是「原样放行」→ 切到一个窗口未知的源时，**上下文保护整体失效**（这正是 `modelcap_for.go:18-20` 记录的生产事故：433,400 与 615,111 字符的 prompt_tokens 都卡在 319,8xx 的静默截断）。

### 4.3 已证实：降级重试会删字段（等价于换语义）
- `failover_degrade.go:71-77`：400 后 `StripUnsupportedFields` 剥离 8 类字段（`upstream_fields.go:54-74`，含 `thinking`/`reasoning`/`service_tier`），成功则 `markUnsupportedFields` 记住，后续同源**预剥离**（`failover_attempt_part2.go:21`）。
- 后果：一次 400 之后，该源**永久（TTL 1h）**不再收到这些字段，且没有任何日志字段记录「本次请求丢了什么」（`quality_fields.go` 的 parameter_profile 只记 `think:0/1`，不记被剥离项）。→ 静默的「思考能力降级」。

### 4.4 高度怀疑：Anthropic 客户端请求 tools 被整体丢弃
- `internal/httpsrv/chat_part4.go:14-52` `AnthropicToChat` **只搬 model/stream/max_tokens/temperature/top_p + messages 文本**，完全不含 `tools` / `tool_choice` / `stop_sequences` / `top_k` / `metadata` / `system` 的块结构。
- 与它对照，`internal/app/anthropic_part2.go:91-99`（反向：chat → anthropic）**有**完整的 tools 转换。
- 因此：Anthropic 客户端带 tools 调 /v1/messages，网关侧 tools 直接消失，上游按纯文本回答 → 客户端 agent 循环空转。这属于「任务形态被改变」的严重静默降级，**高度怀疑为线上「模型变傻」的直接成因之一**（无法从代码单独验证线上是否命中，需结合 request_logs 的 tools_count 字段比对）。

### 4.5 高度怀疑：Kiro 有硬编码模型名改写表
- `kiro_upstream.go:131-148` `KiroMapModel` 有 9 条硬编码映射（如 `claude-sonnet-4-5 → claude-sonnet-4.5`、`deepseek-v3.2 → deepseek-3.2`、`qwen3-coder → qwen3-coder-next`）。
- 这条改写**发生在 `SourceMapModel` 之后**（`kiro_upstream_part2.go:23`），因此能力查询用的名字与实际上游收到的名字**又多了一层不受 model_map_capability 控制的改写**。
- `qwen3-coder → qwen3-coder-next` 是**换模型而非改格式**，若该映射过期，用户请求的模型与实到的模型不同且无任何日志提示。

---

## 5. response.model 是否被网关覆盖成客户端请求名

**结论：未发现系统性覆盖（未发现问题）；但存在 3 处「用客户端别名填充」的兜底路径（已证实），其中 2 处会掩盖真实上游模型。**

- OpenAI 兼容非流式：**原样透传**上游 body（`response.go:83-86` `default: w.WriteHeader(r.HTTP); w.Write(r.Body)`），model 字段来自上游，未被改。**未发现问题**。
- OpenAI 兼容流式：chat 客户端逐行转发原始 `data:` 帧（`response_part2.go:217-218` `writeSSELine(w, flusher, line)`），model 来自上游。**未发现问题**。
- **兜底路径 1**：上游流以 `[DONE]` 收尾但缺 finish_reason 帧时，网关合成末帧，
  `response_part2.go:147` → `ChatFinalChunk(&meta,&out.Usage)` → `stream_frames.go:120,129` 用 `meta.Model`；
  `meta.Model` 来自上游帧（`stream_frames.go:70-73`）。上游没发 model 时 `model=""` → **末帧 model 为空串**，与首帧不一致（潜在客户端兼容问题，非掩盖）。
- **兜底路径 2（会掩盖）**：私有协议源的流式转换器用 `modelHint` 填充，
  而 `modelHint` 实参是 **`model`（客户端请求名）**，不是上游名：
  `internal/httpsrv/chat_write.go:80-81` `app.PipeStreamRep(..., model, ...)` → `response.go:140` → `response_part2.go:36,45,52,60` → 传给 `NewTraeStreamConverter`/`NewDoubaoStreamConverter`/`NewGeminiStreamConverter`/`NewAnthropicStreamConverter`；
  `anthropic_stream_out.go:48-54` 注释直言「modelHint 上游模型名：chunk 未带 model 字段时用作兜底（**客户端会显示这个值**）」，
  但实参 `model` 是 `chat.go:45` 选源返回的**客户端请求名**（family 模式下就是别名）。
  → 对 Trae/豆包/Gemini/Qoder 这类「上游帧不带 model」的源，客户端看到的 model **恒为别名**，真实上游模型不可见。**已证实**。
- **兜底路径 3（会掩盖）**：非流式私有协议聚合 `response_normalize.go:38-55` 把 `model` 直接透传给聚合器：
  `TraeCompletionFromSSE(string(body), model)` → `trae_aggregate_part2.go:155` `"model": modelHint`；
  `GeminiCompletionFromJSON(string(body), model)` → `geminicli_convert_part5.go:104`；
  `DoubaoCompletionFromFrames(string(body), model)` → `doubao_normalize.go:87`；
  `chat_write.go:112` 传入的同样是客户端 `model`。**已证实**。
- Anthropic 客户端出向：`response_part4.go:71` `"model": strOf(chat,"model")` 取上游 chat body 的 model，未改；流式 `anthropic_stream_out.go:135-137` 优先用上游帧的 model，兜底才用 modelHint。**部分掩盖**（同上）。
- Responses 客户端出向：非流式 `response_part3.go:173` 取 `strOf(chat,"model")`；**流式恒为空串**（`responses_stream.go:133` `"model": ""`，注释 :122-124 说明「PHP 的 responses_response_obj() 不填 model…保持一致」）。**未掩盖但字段缺失**。

**结论细化**：网关没有主动把 response.model 改成客户端请求名的逻辑；掩盖发生在「私有协议源的聚合/流式转换用客户端名做 modelHint 兜底」这条路径上，影响面 = 全部 7 类反代协议源（workbuddy/trae/qoder/gemini-cli/kiro/iflow/doubao），而 `relayProtoPassthrough`（`field_adapt.go:26-32`）恰好把这几类源全部排除在字段适配之外。

---

## 参数丢失风险 Top 3

1. **Anthropic 客户端入口丢 tools（最高危）**
   `internal/httpsrv/chat_part4.go:14-52` 的 `AnthropicToChat` 白名单只有 model/stream/max_tokens/temperature/top_p。
   客户端用 Claude Code / Cline 等 Anthropic 协议工具调用 → 网关侧 tools 消失 → 上游纯文本回答 → agent 循环空转，
   且 `param_profile` 只记 `tools:none`（`param_profile.go:90-92`），事后看日志像是「客户端本来就没传工具」。

2. **max_tokens 被 8192 兜底硬压**
   `maxoutput_clamp.go:86-91`：探测不到 `max_output_tokens` 且无 `context_window` 时返回 `CtxFallbackMaxOutput=8192`（`contextbudget.go:57`），
   随后 `maxoutput_clamp.go:118-121` 把客户端要的 65536 直接改成 8192。
   对窗口未配置的源（`modelcap_for.go:22` 记录生产有 30 个模型行窗口失效），这会同时造成
   ① 输出被截短（体感「回答变浅」）② `contextbudget_part2.go:52` 预算失效（不判定超限）→ 上游静默截断输入。

3. **源级 thinking_mode=2 静默清空全部思考控制**
   `prepare_part3.go:106-107` + `thinking_render.go:149-159`：一次 `clearThinkFields` 删掉
   `thinking / reasoning_effort / reasoning / enable_thinking / preserve_thinking / thinking_token_budget / thinking_budget / return_reasoning / include_reasoning` 共 9 个字段，
   无论客户端显式传了什么、无论 `intent` 是否非零（该分支在 `intent.IsZero()` 判断**之前**）。
   对「需要高强度思考」的编码任务，等于把模型强制压到源默认档，且 `ParamProfile` 只会写 `think:0`。

---

## 附：与「降智」直接相关的可疑点汇总

| # | 机制 | 位置 | 状态 |
|---|---|---|---|
| 1 | Anthropic 入口丢 tools | chat_part4.go:14-52 | 高度怀疑 |
| 2 | max_tokens 兜底 8192 | maxoutput_clamp.go:86-91 | 已证实 |
| 3 | thinking_mode=2 清 9 字段 | prepare_part3.go:106-107 | 已证实 |
| 4 | 400 后永久预剥离字段 | failover_degrade.go:71-77 + upstream_fields.go:151-170 | 已证实 |
| 5 | 能力键 vs 发送名两套运算 | modelcap_for.go:42 vs prepare_part3.go:17 | 已证实（设计缺陷） |
| 6 | 主源/备源身份口径不同 | prepare_part3.go:17 vs attempt_build.go:68,120 | 已证实 |
| 7 | Kiro 硬编码改模型名 | kiro_upstream.go:131-148 | 高度怀疑 |
| 8 | 私有协议源 response.model 用别名兜底 | chat_write.go:80-81,112 | 已证实（掩盖） |
| 9 | reasoning_effort 非法值直接删除 | prepare_part2.go:69 | 已证实 |
| 10 | SemOutputFormat/SemToolChoice 无 codec | field_adapt.go:134-140 vs field_semantic.go:34-42 | 已证实（声明未实现） |
