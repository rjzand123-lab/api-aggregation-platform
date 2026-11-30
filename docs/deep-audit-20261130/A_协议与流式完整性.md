# A. 协议转换与流式响应完整性审计

仓库：/www/wwwroot/api.yiqion.cn（只读审计，未改动任何业务代码）
审计范围：internal/app 流式/聚合/归一 + internal/httpsrv 写回路径

---

## 1. SSE 帧解析

**结论：分片拼接正确（已证实）；空 data / 命名事件 / [DONE] 处理正确（已证实）；存在 1 处帧边界缺陷（高度怀疑）。**

### 1.1 tool_calls 按 index 拼接，id/name 不被空值覆盖 —— 已证实正确

- `internal/app/response_aggregate.go:137-166` `mergeToolCallDeltas`：`idx := intOf(m,"index")` 按 index 建槽；`if v := strOf(m,"id"); v != "" { cur["id"] = v }`（:149-151）只在非空时写，**不会用后续空值覆盖**；`curFn["arguments"] = strOf(curFn,"arguments") + strOf(fn,"arguments")`（:164）跨帧追加。
- `internal/app/anthropic_stream_out_part2.go:117-143`：`c.st.toolMap[ci]` 首帧开块后，后续帧只吐 `input_json_delta`（:139-143），不重复开块、不覆盖 id/name。
- `internal/app/trae_stream_part2.go:50-59`：id 为空时按 index 记忆并复用（`c.toolIDs[idx]`），避免多片各生成一个 id 导致 tool 结果配对失败。
- `internal/app/qoder_stream_part2.go:60-92`：注意 `slot["id"] = strAny(slot["id"]) + strAny(v)`（:80）、`fn["name"] = ... + ...`（:84）是**字符串拼接**；因首帧之后上游不再给 id/name，实际不会重复，但若上游重复下发会拼成 "call_abc,call_abc"（可能存在，未观察到实例）。

### 1.2 空 data 帧 / 命名事件 / [DONE] —— 已证实正确

- 非流式聚合：`internal/app/response_aggregate.go:43-51` 只认 `data:` 行，空 payload 与 `[DONE]` 直接 `continue`；心跳注释 `: heartbeat` 因不以 `data:` 开头被丢弃（:45-47）。
- 流式 chat 写回：`internal/app/response_part2.go:199-204` 明确丢弃非 `data:` 行（event:/id:/retry:/注释行）与空 data 帧；注释说明了原因（手机端 Flutter SSE 客户端不实现注释语法，会把 `: heartbeat` 当 JSON 解析导致整条流失败）。
- [DONE] 哨兵：`internal/app/stream_frames.go:54-56` 单独识别 `DoneSeen`；`internal/app/anthropic_stream_out.go:127-130` 遇 `[DONE]` 直接走 `finishMessage`；`internal/app/responses_stream.go:76-81` 遇 `[DONE]` 收尾并清空剩余缓冲。
- **Anthropic 帧解析只取第一行 data**（`anthropic_stream_out.go:116-123`）：`break` 在首个 `data:` 行后，若上游一帧内有多行 data（SSE 规范允许多行拼接），会丢后续行 —— 高度怀疑但主流上游不这么做。

### 1.3 帧边界缺陷 —— 高度怀疑

- `internal/app/response_part2.go:162` 出向转换器 `write(toClient.Feed(line + "\n"))`：按行喂入，用 `"\n"` 补换行还原帧边界；而 `AnthropicStreamConverter.Feed`/`ResponsesStreamConverter.Feed`（`anthropic_stream_out.go:63-76`、`responses_stream.go:61-85`）按 `"\n\n"` 切帧。上游若使用 `\r\n` 行尾，缓冲里变成 `\r\n\r\n`，**永远匹配不到 `\n\n`**（中间隔着 `\r`），整条流会零输出直到 Finish 兜底。
- 同类问题在 `internal/app/doubao_pipe.go:92-96` `writeConvFrames`：`if line == "" { continue }` 直接丢弃空行，而空行正是帧边界 —— 喂给 Anthropic/Responses 转换器后永远凑不出 `\n\n`。**这是确定的实现缺陷**（豆包 + Anthropic/Responses 客户端组合下，正文只能靠 Finish 一次性吐出，失去流式）。

## 2. reasoning / thinking 聚合

**结论：流式追加正确（已证实）；字段归一有静默丢失（已证实）；Kiro 的 reasoning 完全丢失（已证实，但该路径疑似未接线）。**

- 追加而非覆盖：`response_aggregate.go:89` `reason.WriteString(strOf(delta,"reasoning_content"))`；`anthropic_stream_out_part2.go:77-88` 先 reasoning 后 content，thinking 与 text 分属不同 content block（互斥开块，切换必先 `content_block_stop`）；`responses_stream.go:170-192` `c.st.fullReason += delta`。
- **只认 `reasoning_content` 一个字段名**：全仓 grep `"reasoning_content"` 命中 20 处，全部为 OpenAI 风格；`reasoning` / `thinking` / `reasoning_details` 在出向转换里零命中（仅 `thinking_probe.go:166` 探测用）。上游若用 `delta.reasoning` 或 `delta.reasoning_details`，思考内容会被静默丢弃 —— 已证实（字段白名单问题）。
- reasoning 与 content 是否串流：`anthropic_stream_out_part2.go:77-104` 顺序固定且各自开块，**不会混入错误字段**（已证实）；`responses_stream.go:32-48` 先发 reasoning 事件再发 text 事件，同样分离。
- **Kiro 丢 reasoning**：`internal/app/kiro_stream.go:117-124` `KiroEventText` 只取 `content`，`KiroFrameEvent`（`kiro_eventstream.go:148-160`）只识别 assistantResponseEvent / toolUseEvent / messageMetadataEvent，没有 thinking 分支。

## 3. usage 统计

**结论：有 usage 时保留正确（已证实）；无 usage 时行为分三档（已证实），其中一档会让计费为 0。**

| 场景 | 行为 | 证据 |
|---|---|---|
| 上游给 OpenAI 形状 usage | 原样保留（prompt/completion/total/cached） | `response_aggregate.go:69-71`、`response.go:30-50` `ExtractUsageTokens` 兼容 prompt_tokens/input_tokens、prompt_cache_hit_tokens/cache_read_input_tokens |
| chat 流末帧 | 用累积 usage 合成末帧，cached>0 才带 details | `stream_frames.go:138-148` |
| Anthropic 出向 | 只在 message_delta 里写 input/output tokens | `anthropic_stream_out_part2.go:158-168` |
| Trae | 上游 token_usage 事件 → usage 帧 | `trae_stream.go:123-129`、`trae_stream_part2.go:115-130` |
| 豆包 | **本地估算**，Prompt 刻意留 0 | `doubao_stream_meta.go:39-46`、`:52-65`（CJK+ascii/4 加权） |
| Qoder | 取最后一次累计 usage | `qoder_stream_part2.go:21-45` |
| Gemini | usageMetadata → usage | `geminicli_convert_part4.go:123-134` |

- **reasoning_tokens 全链路没有任何读取**：`ExtractUsageTokens`（`response.go:30-50`）只取 prompt/completion/total/cached，`completion_tokens_details.reasoning_tokens` 未被解析，也不参与计费。已证实。
- **Kiro 无 usage 采集**：`kiro_stream.go` 全文件无 Usage 字段，`kiro_stream_part2.go:44-130` 非流式也不产出 usage → 该协议 token 恒为 0。

## 4. finish_reason 透传与中断判定

**结论：finish_reason 会被网关改写（已证实）；「上游 200 但流空」被兜底成 finish_reason=stop 的伪成功（已证实，部分有缓解）。**

- 改写：`anthropic_stream_out_part3.go:7-16` 未知 finish_reason 一律 `end_turn`（null 被消除）；`trae_stream_part2.go:100-106` 有工具调用时把上游的 `stop` 改写成 `tool_calls`；`kiro_stream.go:154-157`、`kiro_stream_part2.go:114-117` 按「有没有工具」自行决定 stop/tool_calls。
- **长度截断信号丢失（重要）**：`response_part2.go:243-246` —— 只要没见到 finish_reason（`!frSeen`）就补 `ChatFinalChunk`，而该函数硬编码 `"finish_reason": "stop"`（`stream_frames.go:134`）。上游因 max_tokens 截断、或流被中途掐断却没发 finish_reason 时，客户端收到的是**正常 stop**。
- 上游 200 但流空：`response_part2.go:26-27` 在读到任何字节前就 `WriteHeader(200)` 并 Flush，空流也返回 200 + 合成 stop 帧。缓解措施是 `internal/httpsrv/chat_part4.go:170-181` 的 `zeroUsage`/`NoContent` 判定 → `response_state.go:92-126` 落 `empty_no_content` / `zero_usage`，**但只影响日志与后台筛选，客户端仍看到成功**。且该判定受开关 `response_integrity`（`chat_part4.go:162-164`，默认 0）控制，默认完全不记录。
- 流内错误处理正确（已证实）：`response_part2.go:229`/`:57-60` 采集 `ErrMsg` → `chat_write.go:97-100` → `streamfail.go:40-42` 判失败、写协议合法错误帧、不扣费。
- 读流错误：`response_part2.go:217-219` 只把 `sc.Err()` 存入 `out.Err`，随后仍走 `:243-246` 补正常 stop 末帧；客户端已经收到的半截内容会被当作完整回答。
- 停滞检测存在：`upstream_part3.go:126` 60s 无字节即报错（缓解假死）。

## 5. 协议转换语义保真

**结论：存在确定性丢字段（已证实），其中 Anthropic 请求侧最严重。**

- **Anthropic → chat（`internal/httpsrv/chat_part4.go:14-52`）**：白名单只搬 model/stream/max_tokens/temperature/top_p + messages/system。
  - **tools / tool_choice 完全丢弃**（:14-52 无任何 tools 处理）→ Anthropic 客户端带工具调用时，工具定义不会发往上游。
  - **tool_use / tool_result 块被压成纯文本**：`app.AnthropicTextOf`（`internal/app/anthropic.go:30-51`）只取 `text` 字段，tool_use 块的 `id/name/input`、tool_result 块的 `tool_use_id` 全部丢失。
  - **多模态图片丢失**：`AnthropicTextOf` 不处理 `image` 块，base64 图片被静默丢弃（全仓 `anthropic.go` 无 image 处理）。
  - `system` 支持字符串与块数组（`anthropic_count.go:49-65`），这部分保真。
- chat → Anthropic 上游（`internal/app/anthropic.go:82-158`）：system/developer 合并进顶层 system（:89-91、:132-139）、连续 tool_result 并入同一条 user 消息（:140-153）、assistant 的 reasoning_content → thinking 块（:101-105），**这部分正确**；但 content 仍走 `AnthropicTextOf`，**image_url 块同样丢失**（`anthropic.go` 无 image 分支）。
- Responses → chat（`internal/app/responses.go:17-84`）：content 块数组只拼 `text`（:50-57），`input_image` / `input_file` 静默丢弃；developer 降级 system（:41-43）正确；参数透传为白名单（:107-115），未知字段静默丢弃。
- chat → Responses 出向（`internal/app/response_part3.go:110-177`、`responses_stream_part2.go:10-49`）：**tool_calls 完全不转换** —— 非流式 `ChatToResponses` 只输出 reasoning 项与 message 项，流式 `handleDelta` 只处理 content / reasoning_content（:24-48），tool_calls 分支零命中。Responses 客户端拿到的是「没有工具调用」的完成响应。
- 字段白名单导致静默丢弃：`internal/app/upstream_fields.go:54-95` `StripUnsupportedFields` 会删除 thinking / preserve_thinking / reasoning / enable_thinking / return_reasoning / include_reasoning 等（:66-73），这是**上游 400 后**的降级路径，会丢失思考开关语义；`trae_part3.go:51`、`failover_part7.go:23-26`、`upstream_part2.go:156-159` 三处 `delete(mm,"reasoning_content")` 是发给上游的历史消息清洗，属预期行为。

## 6. 响应截断 / 过滤 / 重写

**结论：存在三类网关侧改写（已证实）。**

1. **max_tokens 封顶**：`internal/app/maxoutput_clamp.go:100-127` 把 max_tokens / max_completion_tokens / max_output_tokens 三字段压到上游上限；上限来源 `maxoutput_clamp.go:66-92`：探测值 → 窗口/4（夹在 `CtxFallbackMaxOutput=8192` 与 `CtxMaxOutputCap=65536` 之间，`contextbudget.go:45/57`）→ 兜底 **8192**。客户端请求 32k 输出但源未探测到上限时，实际只给 8192 并返回 `finish_reason=length` —— 这是「回答被腰斩」的确定性来源。
2. **上下文裁剪**：`internal/app/contexttrim.go:78-103`，默认超限**直接 400**（`CtxTrimAllowed` 未开时），开了「接受降智」才裁剪放行（:82-93）→ 历史消息被截掉会直接造成降智。
3. **内容重写**：`internal/app/trae_stream.go:60-68` 用正则删除模型自造的 `<|FunctionCallBegin|>` 标记；`trae_stream_part2.go:107-111` 在上游报错但已有内容时，向正文追加 `"\n\n[上游提示] " + lastErr`（**网关自己往回答里插入文本**）；`kiro_stream.go:119-121` 用「与上一帧完全相同」判重，逐字重复的合法输出会被吞（如连续两行相同的 `}`、重复的分隔线）。
4. 复读熔断：`response_part2.go:153-160`、`:206-213` → `repetition.go:32-41`（窗口 400、单元 2-40、连续 6 次），命中即截断并把 `FinishRsn` 置 `repetition`；默认按密钥关闭（`response.go:136-142`）。

---

## 字段保留三段对照表（上游 → 聚合 → 客户端）

| 字段 | 上游→聚合 | 聚合→客户端 | 结论 |
|---|---|---|---|
| content 正文 | 保留（SSE 追加） | 保留 | ✅ |
| reasoning_content | 保留 | Anthropic→thinking / Responses→reasoning 项 | ✅ |
| reasoning / thinking / reasoning_details | **丢弃** | — | ❌ 字段名白名单 |
| tool_calls.arguments 分片 | 按 index 追加 | Anthropic→input_json_delta；**Responses 丢** | ⚠️ |
| tool_calls.id/name | 非空才写，不覆盖 | Trae 缺 id 时补生成 | ✅ |
| finish_reason | 采集 | **未知值→end_turn；缺失→stop** | ⚠️ 改写 |
| usage.prompt/completion/total | 保留 | 保留 | ✅ |
| usage.cached_tokens | 保留 | Anthropic 仅 cached>0 时输出 | ✅ |
| usage.reasoning_tokens | **从不读取** | — | ❌ |
| Anthropic 请求 tools/tool_choice | **整段丢弃** | — | ❌ |
| Anthropic image 块 | **丢弃** | — | ❌ |
| Responses input_image | **丢弃** | — | ❌ |
| Kiro reasoning | **无解析分支** | — | ❌ |

---

## 对模型输出质量的真实影响

1. **确定性「降智」来源（按影响排序）**
   - Anthropic 客户端走 /v1/messages 时 **tools 被整段丢弃**（chat_part4.go:14-52）→ 模型完全看不到工具定义，表现为「不会用工具、乱编答案」。
   - **max_tokens 兜底 8192**（maxoutput_clamp.go:91 + contextbudget.go:57）→ 长回答被截断，且客户端可能看到 stop 而非 length。
   - **上下文裁剪**（contexttrim.go:78-103）→ 历史被删，模型失忆。
   - Responses 出向 **tool_calls 全丢**（response_part3.go:110-177）→ Responses 客户端永远看不到工具调用。

2. **感知为「变笨」但实为协议丢字段**
   - 只认 `reasoning_content`，`reasoning`/`reasoning_details` 上游的思考被吞 → 多轮对话里模型的推理上下文缺失。
   - 图片被静默丢弃 → 多模态任务直接答非所问。
   - Kiro 无 reasoning 分支、无 usage。

3. **感知为「回答不完整 / 突然结束」**
   - 空流 / 中途断流被补 `finish_reason=stop`（response_part2.go:243-246 + stream_frames.go:134）。
   - 豆包 + Anthropic/Responses 组合下空行被丢（doubao_pipe.go:92-96），流式退化。
   - `\r\n` 行尾上游导致出向转换器永远凑不出帧（response_part2.go:162）。

4. **感知为「回答被篡改」**
   - Trae 报错时网关往正文追加 `[上游提示]`（trae_stream_part2.go:107-111）。
   - Kiro 逐字判重吞掉合法重复（kiro_stream.go:119-121）。

## 最可能造成用户感知降智的点

1. `internal/httpsrv/chat_part4.go:14-52` —— Anthropic 入口不转 tools/tool_choice/tool_result/图片，**单点影响最大**。
2. `internal/app/maxoutput_clamp.go:91` + `internal/app/contextbudget.go:57` —— 8192 输出兜底 + 1/4 窗口推导。
3. `internal/app/contexttrim.go:82-93` —— 开「接受降智」后静默裁剪历史。
4. `internal/app/response_part3.go:110-177` / `responses_stream_part2.go:10-49` —— Responses 出向丢 tool_calls。
5. `internal/app/response_part2.go:243-246` —— 断流补 stop，掩盖截断。
