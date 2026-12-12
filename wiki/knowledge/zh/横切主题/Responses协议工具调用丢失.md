---
kind: bugfix
name: Responses 协议工具调用丢失（agent 只回两三句话就结束）
category: 横切主题
scope:
  - internal/app/responses_stream*.go
  - internal/app/responses_toolitems.go
  - internal/app/response_part3.go
source_files:
  - internal/app/responses_stream.go
  - internal/app/responses_stream_part2.go
  - internal/app/responses_stream_emit.go
  - internal/app/responses_stream_finish.go
  - internal/app/responses_stream_items.go
  - internal/app/responses_stream_tool.go
  - internal/app/responses_toolitems.go
  - internal/app/response_part3.go
  - internal/app/response_part2.go
    - internal/app/responses_content.go
---

## 结论

2026-12-05 修复：**Responses 协议转换器完全丢弃 `tool_calls`**，导致
`/v1/responses` 的 agent 客户端拿不到任何工具调用，表现为「模型只回两三句话
就自动结束」，而网关侧日志一切正常（HTTP 200、`completion_tokens` 有值、
`finish_reason` 甚至可能是 `stop`）。

## 现象与误判路径

免费用户（key 266，user 22）反馈「直接调免费渠道、或领了每日免费额度后调，
都只回两三句话就结束」。查 `request_logs` 时容易先怀疑计费/额度：

| 误判方向 | 为什么不是它 |
|---|---|
| 每日免费额度用尽 | `user_extra_grants` 里当天批次 `TokenUsed` 远小于 `FreeDailyTokens` |
| 免费模型不扣钱导致被掐 | 免费模型走 `cost <= 0` 早退，根本到不了扣费分支 |
| `max_tokens` 被压小 | `parameter_profile` 显示 `maxtok:65536`，且封顶只降不升 |

真正的证据在 `protocol_in` 列：该 key 的 21 条请求全是 **`responses`**，
而其余用户是 `chat`。**只有 Responses 客户端受影响**，chat 客户端正常。

## 根因

`responses_stream.go` 的 `handleDelta` 只认两个字段：

```go
textDelta, _ := delta["content"].(string)
reasonDelta, _ := delta["reasoning_content"].(string)
```

`delta.tool_calls` 被整段丢弃。而 Responses 协议里工具调用是**一等输出项**：

```
response.output_item.added            {item:{type:"function_call", call_id, name}}
response.function_call_arguments.delta {delta:"{\"a\":"}
response.function_call_arguments.done  {arguments:"{...}"}
response.output_item.done             {item:{type:"function_call", arguments:"{...}"}}
```

客户端（pi-ai / OpenAI SDK 的 Responses 解析器）靠 `output_item.added` 建槽、
靠 `function_call_arguments.delta` 攒参数、靠 `output_item.done` 收尾。
这些事件全被吞掉后，客户端只看到一条 `output_text` 消息 —— agent 循环
无工具可执行，于是本轮直接收尾。**服务端完全静默**，这是最难查的一类缺陷。

非流式路径 `response_part3.go` 的 `ChatToResponses` 有同一个缺陷：
`message.tool_calls` 没被转成 `function_call` 项。

## 修法

| 位置 | 改动 |
|---|---|
| `responses_stream_tool.go`（新增） | 按 `index` 归并分片，产出 added / arguments.delta / arguments.done / output_item.done |
| `responses_stream_part2.go` | `handleDelta` 接入 `toolDelta`；`finish` 把工具项并进 `response.completed.output` |
| `responses_toolitems.go`（新增） | 非流式：`chatToolCallItems` 把 `message.tool_calls` 转 `function_call` 项 |

## 三条必须守住的不变式

1. **分片不重复建项**：同一 `index` 的 arguments 是分多帧下发的，
   必须按 index 归并；每帧新建一项会让客户端看到 N 个残缺调用
   （与 `tool_calls_count` 曾把参数分片数成 857 个调用是同一类错误）
2. **工具项必须进 `response.completed.output`**：客户端用它补齐/校验工具调用，
   只在增量事件里出现是不够的
3. **文本项与工具项的 `output_index` 不能撞**：message 项恒为 0（历史契约），
   工具项从 `toolBaseIndex`(=10) 起编号。收尾事件里的 message 下标要在
   追加工具项**之前**取（`msgIdx`），否则 message 的 done 事件会发成工具项

## 排查清单

线上再出现「agent 只回几句话就结束」时按顺序查：

1. `request_logs.protocol_in` 是不是 `responses`（是 → 本卡片；否 → 别的路径）
2. 该条日志 `tool_calls_count` 是否 > 0 而客户端却没执行任何工具
   （网关记到了上游的工具调用，说明转换层丢了）
3. 客户端侧有没有收到 `response.output_item.added`（type=function_call）
4. 非流式（`stream:false`）要单独验：两条路径是两份实现，只修一条会漏

## 关联

- 流式收尾与断连判定的通用约束见「流式收尾与断连判定」
- 参数档案 `parameter_profile` 的读法见 `param_profile.go` 注释：
  它记录的是「打算向上游请求什么」，不是客户端收到什么

## 复核记录
- 2026-12-12：核对 `internal/app/responses_stream_tool.go`（toolBaseIndex L88、added/delta/done 事件 L76-142）、`responses_stream_part2.go`（handleDelta L10→toolDelta L40）、`responses_toolitems.go`（chatToolCallItems L22）等 3 个文件。三条不变式（toolBaseIndex=10 起编号、工具项进 response.completed.output、msgIdx 在追加前取）与代码一致。结论与代码一致，未改动。

- 2026-12-07：`internal/app/response_part3.go` —— 删除零引用符号/订正注释；本卡结论已按代码复核。
- 2026-12-07：`internal/app/response_part2.go` —— 删除零引用符号/订正注释；本卡结论已按代码复核。
- 2026-12-07：`internal/app/response_part2.go` —— 订正注释/接入新实现；本卡结论已按代码复核。
- 2026-12-07（去重/拆分批）：本卡涉及的 `responses_stream*.go` / `responses_toolitems.go` / `response_part2.go` / `response_part3.go` 本轮仅发生「工具函数改调 `app.Itoa` / `app.TruncRunes` 等统一实现」的机械替换与注释订正；`handleDelta` 的 `toolDelta` 归并、`toolBaseIndex`(=10) 起编号、工具项并入 `response.completed.output` 三条不变式与代码一致。描述仍准确。
