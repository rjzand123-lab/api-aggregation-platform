---
kind: card
name: Responses协议转换
category: 协议
scope: module
source_files:
  - common/responses.php
---

# Responses协议转换

## 模块定位
把 OpenAI Responses 协议（`POST /v1/responses`）在聚合站内部转成 chat/completions 主干格式：请求侧 `responses_request_to_chat` 把 responses 请求体转上游 chat 请求体；响应侧非流式 `responses_chat_to_response`、流式 `responses_stream()` 把上游 chat 响应/SSE 重组为 responses 事件流。转换以「内部 chat」为中间格式，与 Anthropic 适配层平行。

## 关键设计/机制

### 请求转换（responses_request_to_chat）
- **instructions → system 消息**（字符串非空时）；`input` 支持三种形态：字符串直接作 user 消息；数组项兼容标准格式 `{type:'message',role,content}` 与简化格式 `{role,content}`（无 type 字段）；数组内字符串项直接作 user 消息。
- 角色归一：`developer` → `system`（Chat API 无 developer 角色）；content 为 parts 数组时拼接 `input_text/output_text` 的 text；**空 content 的 assistant 消息被过滤**（上游 API 不接受）。
- 通用参数透传列表：`temperature/top_p/max_output_tokens/max_completion_tokens/stream/tools/tool_choice/stop/thinking/reasoning_effort/parallel_tool_calls/stream_options/metadata/store`；其中 `max_output_tokens`、`max_completion_tokens` 归一为 chat 的 `max_tokens`（含官方思考模式配置 thinking/reasoning_effort）。
- 空 messages 兜底：`input` 为空但有 tools 时注入 `{role:'system',content:'工具注册初始化'}`；两者皆空则 400 `invalid_request_error`（注意：源码中该路径残留多条 `error_log('[DEBUG responses] …')` 调试输出，生产建议移除）。

### 非流式响应（responses_chat_to_response）
- id 用 `resp_`+16 位 hex；`message.reasoning_content`（DeepSeek 等上游思考内容）→ 独立 `reasoning` 输出项（`summary: [{type:'summary_text', text}]`，id `rsn_` 前缀）；正文 → `message` 输出项（`content: [{type:'output_text', text, annotations:[]}]`，id `msg_` 前缀，`status:'completed'`）。
- 顶层：`object:'response'`、`status:'completed'`、`created_at`、`output` 数组；usage 从 chat 的 `prompt_tokens/completion_tokens/total_tokens` 直映射。

### 流式响应（responses_stream）
- 事件序列（`responses_emit` 输出 `event:`+`data:` 双行帧并 flush）：
  1. 首个有效帧到达时：`response.created`（status in_progress）→ `response.output_item.added`（message 壳）→ `response.content_part.added`（output_text 空壳）；
  2. 每段思考增量：首次先补发 `response.output_item.added`（reasoning 输出项），随后 `response.reasoning_summary_text.delta`；
  3. 每段正文：`response.output_text.delta`（带递增 `sequence_number`）；
  4. `[DONE]` 收尾：`response.output_text.done` → `response.content_part.done` → `response.output_item.done` → `response.completed` → `response.done`（reasoning 内容在收尾时以 summary_text 完整回填 `response.completed`/`response.done` 的 output 数组），最后 `data: [DONE]`。
- 内部按 `\n\n` 拆帧、只认 `data:` 行；非 `[DONE]` 帧取 `choices[0].delta` 的 `content`/`reasoning_content` 分发；`started/tailSent` 保证 created 只发一次、收尾只发一次（`tailSent` 防重复补事件）。
- 转换器以回调形式被 `proxy-stream-pipe.php` 的 `stream_client_converter` 挂在出口（outProtocol='responses' 时启用），usage/复读检测仍在 chat 帧上统一做。

## 与外部的关系
- v1/index.php 识别客户端请求为 responses 协议时：请求经 `responses_request_to_chat` 进路由/转发主干，出口按 outProtocol='responses' 挂 `responses_stream()`（流式）或 `responses_chat_to_response`（非流式）。
- 错误路径走 `client_api_error`/`client_upstream_error`（common/anthropic-error.php），与 chat 客户端共用。
- `responses_emit` 被 `anthropic-stream-out.php` 复用为通用事件输出原语，说明 responses 与 anthropic 两个协议适配层共享同一套事件基建。