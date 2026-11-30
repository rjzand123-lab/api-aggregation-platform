# 05 · 协议转换与上下文保真审查

> 采集时间：2026-11-30 17:30 (Asia/Shanghai)
> **本阶段只读采集**

---

## 1. 支持的全部上游协议（10 种）

**源码**：`internal/app/upstream_part2.go:25-136` `BuildRequest` 的 switch

| # | 协议 | 行号 | 构造方式 |
|---|---|---|---|
| 1 | `openai` | :26 | `UpstreamNormalizeOpenAIBody` + `StripNullFields` |
| 2 | `anthropic` | :45 | `ChatRequestToAnthropic` |
| 3 | `workbuddy` | :59 | `WorkBuddyPrepareBody` |
| 4 | `trae` | :76 | `TraeBuildRequest`（私有 SSE） |
| 5 | `kiro` | :84 | `KiroBuildRequest`（AWS Event Stream） |
| 6 | `qoder` | :98 | `QoderBuildRequest`（COSY 签名 + Encode=1） |
| 7 | `qwen-code` | :106 | 原样透传 + Bearer |
| 8 | `iflow` | :114 | 原样透传 + 身份头 |
| 9 | `doubao` | :122 | `DoubaoBuildBody` |
| 10 | `gemini-cli` | :130 | `GeminiCLIConvert` |

**状态：已由源码确认**

---

## 2. 【重大发现 1】reasoning_content 被无条件删除

### 2.1 源码

`internal/app/upstream_part2.go:140-169` `UpstreamNormalizeOpenAIBody`：

```go
// 只做轻量清洗：去掉 assistant 的 reasoning_content、把 assistant 的 null content 改空串。
// 不预先把 developer 改写为 system——支持 developer 的上游能正确接收，不支持的由 400 兜底重试处理。
func (a *App) UpstreamNormalizeOpenAIBody(body map[string]any) map[string]any {
	out := copyMap(body)
	msgs, ok := out["messages"].([]any)
	if !ok {
		return out
	}
	cleaned := make([]any, 0, len(msgs))
	for _, m := range msgs {
		mm, ok := m.(map[string]any)
		if !ok {
			cleaned = append(cleaned, m)
			continue
		}
		if _, has := mm["reasoning_content"]; has {
			a.qualityStrippedCount++
			delete(mm, "reasoning_content")     // ★ 无条件删除
		}
		if role, _ := mm["role"].(string); role == "assistant" {
			if c, ok := mm["content"]; !ok || c == nil {
				mm["content"] = ""
			}
		}
		cleaned = append(cleaned, mm)
	}
	out["messages"] = cleaned
	return out
}
```

**状态：已由源码确认**

### 2.2 关键细节：这是原地修改

`copyMap(body)` 是**浅拷贝**——顶层 map 是新的，但 `messages` 数组里的
`map[string]any` 元素**仍是原 map 的引用**。

所以 `delete(mm, "reasoning_content")` **直接改掉了原消息对象**。

**这意味着（推测，尚未验证）**：
- 如果同一个 `body` 在后续被重用（如 failover 重试），已删除的字段**无法恢复**
- `qualityStrippedCount` 是 App 级计数器，并发下会累加

### 2.3 同类删除还有两处

| 位置 | 场景 |
|---|---|
| `upstream_part2.go:156-158` | OpenAI 协议主路径 |
| `trae_part3.go:51` | Trae 协议（注释「上游不认这个字段」） |
| `failover_part7.go:23-24` `sanitizeChatMessages` | 降级重试路径 |

**状态：已由源码确认**

### 2.4 这个删除是否合理？

**从「OpenAI 兼容性」角度**：多数上游不认 `reasoning_content`，传了可能 400。
所以删除是**有理由的**。

**但从「上下文保真」角度（推测，尚未验证）**：
`reasoning_content` 是**历史 assistant 消息的思考链**。删掉意味着：
- 模型看到的历史 assistant 回复**少了思考过程**
- 对于需要「接续上次推理」的任务，可能影响质量

**这直接对应您提的场景 B**：

> 「Token 数量没有超限，但模型回答明显变差。可能是 reasoning_content、
> 工具调用历史或多模态内容在转换时丢失。」

**需要外部审查判断**：这是合理清洗，还是上下文丢失？

### 2.5 生产数据可验证性

`request_logs.reasoning_content_stripped` 列记录了每次被剥掉的条数。
（见 07 文档生产快照）

---

## 3. 【重大发现 2】Responses API → Chat 转换丢失多模态内容

### 3.1 源码

`internal/app/responses.go:20-84` `ResponsesInputToMessages`：

```go
case []any:
	texts := make([]string, 0, len(c))
	for _, part := range c {
		if pm, ok := part.(map[string]any); ok {
			if t := strOf(pm, "text"); t != "" {     // ★ 只取 text
				texts = append(texts, t)
			}
		}
	}
	content = strings.Join(texts, "\n")
```

**`content` 数组里的 `image_url` / `input_image` / `input_audio` 全部被丢弃。**

**状态：已由源码确认**

### 3.2 同时发生的角色转换

```go
if role == "developer" {
	role = "system"      // ★ developer → system
}
```

**状态：已由源码确认**

注意：OpenAI 协议主路径的注释明确说**不**改写 developer：

> 「不预先把 developer 改写为 system——支持 developer 的上游能正确接收，
> 不支持的由 400 兜底重试处理。」

但 Responses 转换路径**却做了**这个改写。**两条路径口径不一致。**

### 3.3 影响（推测，尚未验证）

使用 `/v1/responses` 端点的客户端（如某些 Agent 框架）：

| 内容 | 经过网关后 |
|---|---|
| 文本 | ✅ 保留（但多段 text 被 `\n` 拼接） |
| **图片** | ❌ **完全丢弃** |
| **音频** | ❌ **完全丢弃** |
| `developer` 角色 | ❌ 变成 `system` |
| 消息内的 `type` 等元数据 | ❌ 丢弃（只保留 role + content 字符串） |

**这足以解释「模型没看到图片」类问题。**

### 3.4 参数丢失

`ResponsesToChatRequest`（`responses.go:107-125`）只透传白名单参数：

```go
for _, k := range []string{
	"temperature", "top_p", "stream", "tools", "tool_choice", "stop",
	"thinking", "reasoning_effort", "parallel_tool_calls", "stream_options",
	"metadata", "store",
} {
```

**未在列表中的参数全部丢弃**（如 `truncation`、`include`、`text`、`reasoning` 等 Responses 专有字段）。

**状态：已由源码确认**

---

## 4. 多模态字段的处理现状（全协议）

```bash
$ grep -rn "image_url|input_audio|video_url|\"audio\"" internal/app/ --include=*.go | grep -v _test
internal/app/geminicli_convert.go:54:  if typ != "image_url" && typ != "input_image" {
internal/app/geminicli_convert.go:58:  switch v := item["image_url"].(type) {
internal/app/qoder_part2.go:133:    "image_urls":       nil,
internal/app/protocol_validate.go:42: "text": true, "image_url": true, "input_image": true,
internal/app/protocol_validate.go:43: "image": true, "audio": true, "input_audio": true, "file": true,
```

**状态：已由实际执行确认**

### 4.1 逐协议多模态处理

| 协议 | 多模态处理 | 结论 |
|---|---|---|
| `openai` | 无专门处理 | **原样透传**（不丢） |
| `anthropic` | `ChatRequestToAnthropic`（需查） | 待核实 |
| `workbuddy` | `WorkBuddyPrepareBody` | 待核实 |
| `trae` | 私有格式 | 待核实 |
| `kiro` | 私有格式 | 待核实 |
| `qoder` | `image_urls` 字段 | 有处理 |
| `qwen-code` | 原样透传 | 不丢 |
| `iflow` | 原样透传 | 不丢 |
| `doubao` | `DoubaoBuildBody` | 待核实 |
| `gemini-cli` | **有转换**（:54-58） | 有处理 |

**关键**：`protocol_validate.go:42-43` 只做**白名单校验**（判断 content part 类型是否合法），
**不是转换**。

### 4.2 ⚠️ 重要区分

**「原样透传」不等于「安全」**：

- OpenAI 协议原样透传 → 上游收到 `image_url`，**但网关的 token 估算把它算成 0**
  （见 04 文档第 2 节）→ 预算判定失效
- 上游可能因为「超限」而静默截断

**所以多模态问题有两条独立路径**：
1. **Responses 端点**：内容被**真的丢弃**（`responses.go`）
2. **Chat 端点**：内容**保留但估算为 0**（`contextbudget.go`）

---

## 5. 字段处理全表

| 字段 | 是否保留 | 位置 | 说明 |
|---|---|---|---|
| `reasoning_content` | **❌ 删除** | `upstream_part2.go:156` | OpenAI 协议 |
| `reasoning` | 待核实 | — | — |
| `tool_calls` | ✅ 保留 | — | 估算时计入 |
| `tool_call_id` | ✅ 保留 | — | — |
| `system` | ✅ 保留 | — | 裁剪时必留 |
| `developer` | ⚠️ **Responses 路径改 system** | `responses.go:41` | Chat 路径不改 |
| `cache_control` | 待核实 | — | Anthropic 专有 |
| `image_url` | ⚠️ **Chat 保留 / Responses 丢弃** | 见上 | — |
| `input_audio` | ⚠️ **Chat 保留 / Responses 丢弃** | 见上 | — |
| `audio` | 待核实 | — | — |
| `video` | 待核实 | — | — |
| `function_call` | 待核实 | — | 旧版字段 |
| `refusal` | 待核实 | — | — |

**状态：标注「待核实」的项需在第二阶段继续采集**

---

## 6. 流式 vs 非流式差异

| 项目 | 流式 | 非流式 |
|---|---|---|
| 响应转换 | `PipeStreamRep` / 各协议 `*_stream.go` | `WriteChatResponse` |
| `reasoning_content` 输出 | 各协议有专门处理（如 `trae_stream_part2.go:15`） | 由 `response_aggregate.go:101` 聚合 |
| 错误处理 | `streamFailed(outcome)` | `at.OK` 判断 |
| usage 采集 | `outcome.Usage` | `at.Body` 解析 |

**状态：已由源码确认（部分）**

---

## 7. 小结：协议层可能导致「降智」的原因

| # | 原因 | 证据强度 | 对应您的场景 |
|---|---|---|---|
| 1 | `reasoning_content` 无条件删除（原地改） | 已由源码确认 | 场景 B |
| 2 | Responses 路径**丢弃图片/音频** | 已由源码确认 | 场景 B/D |
| 3 | Responses 路径 `developer`→`system` | 已由源码确认 | 场景 B |
| 4 | Responses 参数白名单外全部丢弃 | 已由源码确认 | 场景 C |
| 5 | Chat 路径多模态 token 估算为 0 | 已由源码确认 | 场景 D |
| 6 | 多段 text 被 `\n` 拼接（丢分段结构） | 已由源码确认 | 场景 B |

**其中 #2 和 #5 是最能直接解释「模型看不到内容」的。**

---

## 8. 待第二阶段核实

| 项目 | 方法 |
|---|---|
| `anthropic` 协议的 `cache_control` 是否保留 | 读 `ChatRequestToAnthropic` |
| `workbuddy` / `doubao` / `trae` 的多模态处理 | 读各 `*BuildBody` |
| 生产库中 `reasoning_content_stripped > 0` 的请求占比 | SQL |
| 是否有客户端实际使用 `/v1/responses` | 查 `protocol_in` 列 |
