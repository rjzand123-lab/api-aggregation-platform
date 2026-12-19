---
kind: bugfix
name: Anthropic 接口工具调用全链路（tools 与工具块双向转换）
category: 横切主题
scope:
  - internal/httpsrv/anthropic_to_chat.go
  - internal/app/anthropic_request_in.go
  - internal/app/anthropic*.go
source_files:
  - internal/httpsrv/anthropic_to_chat.go
  - internal/httpsrv/chat.go
  - internal/app/anthropic_request_in.go
  - internal/app/anthropic.go
  - internal/app/anthropic.go
  - internal/app/anthropic_stream_out.go
  - internal/app/anthropic_stream_out.go
  - internal/app/anthropic_stream_out.go
---

## 结论

2026-12-05 修复：**`/v1/messages` 的入向转换完全没搬 `tools` / `tool_choice`，
也没处理 content 块里的 `tool_use` / `tool_result`**。表现是「Anthropic 接口
用不了」——客户端带工具调，模型回答「我没有 bash 工具」，agent 循环第一轮
就结束；多轮对话里历史工具调用全部退化成空文本。

出向（chat → Anthropic SSE）一直是完整的（`anthropic_stream_out*.go` 有
`tool_use` 块与 `input_json_delta`）。**缺的只有入向**，所以现象看起来
像「偶尔能回点东西但干不了活」。

## 三处具体缺陷

| 位置 | 缺陷 | 后果 |
|---|---|---|
| `AnthropicToChat` | 只搬 model/stream/max_tokens/temperature/top_p | 上游收不到 tools，模型说「没有这个工具」 |
| `AnthropicToChat` | content 块只取 `text`，`tool_use`/`tool_result` 被丢 | 多轮历史里工具调用与结果全消失 |
| 消息组装 | 为承载 `tool_result` 的 user 消息也生成空消息 | `role=user, content=""` → 上游 **HTTP 400**（讯飞 spark 实测） |

## 修法（两份实现必须对称）

出向 `chat → anthropic`（`anthropic.go`）与入向 `anthropic → chat`
（`anthropic_request_in.go`）是一对，只做一半等于没做。入向要处理：

| Anthropic | chat | 注意 |
|---|---|---|
| `tools[].input_schema` | `tools[].function.parameters` | 字段名不同，不转换上游按「无参数」处理 |
| `tool_choice: {type:"any"}` | `"required"` | `any` 在 OpenAI 里叫 `required` |
| `tool_choice: {type:"tool",name}` | `{type:"function",function:{name}}` | 形状完全不同 |
| `content[].tool_use` | `assistant.tool_calls[]` | `input` 是对象，chat 侧要**字符串化**成 arguments |
| `content[].tool_result` | 独立的 `role=tool` 消息 | Anthropic 把它放在 user 消息里，chat 侧是独立消息 |
| `content[].thinking` | **丢弃** | 思考产物回灌没有意义（与 responses 对 reasoning 的处理一致） |

## 空消息陷阱（实测 400 的直接原因）

Anthropic 的多轮工具对话长这样：

```json
{"role":"assistant","content":[{"type":"tool_use",...}]}
{"role":"user","content":[{"type":"tool_result",...}]}
```

第二条消息**只有 tool_result 块、没有正文**。若照常生成一条 chat 消息，
就是 `{"role":"user","content":""}` —— 上游直接拒绝：

```
讯飞 spark：HTTP 400 请求参数不被接受
```

正确判据：**有正文或有 tool_calls 才保留消息**；只有 tool_result 的那条不保留，
只把它的块转成紧随其后的 `role=tool` 消息。

## 排查清单

「某条协议用不了」时按顺序查：

1. `request_logs.protocol_in` 是 `anthropic` 还是 `chat`（区分协议，不要混查）
2. 载荷文件里 `tools` 有没有真的发出去（没有 → 入向转换漏了）
3. 载荷里有没有 `content:""` 的空消息（有 → 上游必 400）
4. 多轮场景要单独验：单轮能通不代表多轮能通（工具块转换只在多轮出现）

## 关联

- 出向 Anthropic 流式实现：`anthropic_stream_out.go`（`tool_use` 块 + `input_json_delta`）
- Responses 协议的同源缺陷见「Responses 协议工具调用丢失」
- 收尾补帧的通用约束见「流式收尾与断连判定」

## 复核记录
- 2026-12-12：核对 `internal/httpsrv/anthropic_to_chat.go`（AnthropicToChat L26、tools L39、tool_choice L41）、`internal/app/anthropic_request_in.go`（AnthropicToolsToChat L89、AnthropicToolChoiceToChat L116、tool_use/tool_result L71/73）、`anthropic_stream_out*.go`（tool_use 块 + input_json_delta）等 3 个文件。入向 tools/tool_choice/tool_use/tool_result 转换已实现且与出向对称、「只有 tool_result 的 user 消息不保留、转 role=tool」判据（anthropic_to_chat.go:72）、thinking 丢弃均与代码一致。结论与代码一致，未改动。

- 2026-12-07：`internal/app/anthropic_stream_out.go` —— 订正注释/接入新实现；本卡结论已按代码复核。

> **2026-12-19 已复核**：本轮修复 Trae 流内限流被报成 502 涉及本卡引用的源文件；已按当前代码复核，结论未变。
