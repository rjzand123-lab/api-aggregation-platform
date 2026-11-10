---
kind: card
name: Anthropic协议适配层
category: 协议
scope: module
source_files:
  - common/anthropic.php
  - common/anthropic-count.php
  - common/anthropic-error.php
  - common/anthropic-request.php
  - common/anthropic-response.php
  - common/anthropic-stream-in.php
  - common/anthropic-stream-out.php
  - common/anthropic-tools.php
  - common/anthropic-upstream.php
---

# Anthropic协议适配层

## 模块定位
让聚合站同时支持 Anthropic Messages API：**中心格式是 OpenAI chat**，双向桥接（见 `common/anthropic.php` 头注释）——
- 客户端 Anthropic → `anthropic-request.php` → chat → 主干 → `anthropic-stream-out`/`anthropic-response` → 客户端；
- chat 客户端 → `chat_request_to_anthropic` → Anthropic 上游 → `anthropic-response`/`anthropic-stream-in` → chat → 客户端。

所有转换函数集中在 `common/anthropic*.php` 一组文件按方向拆分，`anthropic.php` 仅是聚合入口（require_once 全部 8 个文件）。

## 关键设计/机制

### 入站：Anthropic 请求 → chat（anthropic-request.php）
- `ANTHROPIC_UNSUPPORTED_BLOCKS`（image/document/pdf/search_result/code_execution_result/web_search_tool_result）在转换前 `anthropic_unsupported_guard` **明确 400 `unsupported_content_type`，绝不静默丢弃**（第一版不支持图片/PDF/附件）。
- `anthropic_collect_blocks` 按类型分拣一条消息的所有块：text→正文、thinking/redacted_thinking→reasoning、tool_use→chat tool_calls（arguments 为 JSON 字符串）、tool_result→role=tool 消息。
- `anthropic_message_to_chat`：一条 Anthropic user 消息可展开成多条 chat 消息（tool_result 必须独立 role=tool 且紧跟 assistant tool_calls 之后）；空 content 的 assistant 消息被过滤。
- `anthropic_request_to_chat`：system（字符串或 block 数组，cache_control 忽略）→ system 消息；`stop_sequences`→`stop`；`tools` 经 `anthropic_tools_to_chat` 转换，`tool_choice` 同步转换。

### 工具形状转换（anthropic-tools.php）
- `anthropic_tools_to_chat`：Anthropic `[{name,description,input_schema}]` → chat `function` 数组；`input_schema` 缺失时补**合法的空对象 schema**（`{type:'object',properties:{}}`），否则上游直接 400 "invalid arguments"；最后过 `normalize_tools()`（proxy.php）修 JSON Schema 空对象。
- `anthropic_tool_choice_to_chat`：字符串 `none/any/auto` → `none/required/auto`；`{type:'tool',name}` → `{type:'function',function:{name}}`。

### 出口：chat 响应 → Anthropic（anthropic-response.php / anthropic-upstream.php）
- 停止原因双向映射：finish `tool_calls/function_call`→`tool_use`、`length`→`max_tokens`、默认`end_turn`；反向 `tool_use`→`tool_calls`、`max_tokens`→`length`、`stop_sequence`→`stop`、`refusal`→`content_filter`、默认`stop`。
- usage 双向换算：chat `prompt_tokens_details.cached_tokens` ↔ Anthropic `cache_read_input_tokens`；total_tokens 汇总含 `cache_creation_input_tokens`。
- `chat_response_to_anthropic` 产出 `{type:'message', role:'assistant', content:块数组, stop_reason, stop_sequence, usage}`，id 用 `anthropic_new_id`（`msg_`+16 位 hex）。
- `chat_request_to_anthropic`（anthropic-upstream.php）：只带 Anthropic 认的字段（model/max_tokens/messages/system/stream/temperature/top_p/stop_sequences/tools/tool_choice），OpenAI 专有参数丢弃；`max_tokens` 默认 4096；system/developer→system 文本（多条合并）；tool 结果并入 user 消息；assistant 空内容补 `' '`（Anthropic 拒绝空 content）；thinking 内容→`thinking` 块。
- 上游头：`x-api-key` + `anthropic-version: 2023-06-01`（`ANTHROPIC_VERSION` 常量，官方固定值）——Anthropic **不接受** `Authorization: Bearer` 官方写法。`upstream_is_anthropic` 以源 `protocol` 字段判定（列缺失按 openai）。
- `anthropic_body_to_chat`：非流式上游原始响应→chat 形状 JSON（错误体映射为 OpenAI 错误）；非 Anthropic 形状（已是 chat）原样返回，绝不吞内容。

### 流式双向转换（两个状态机）
- **进**（anthropic-stream-in.php）：Anthropic SSE → chat SSE。`message_start`→先发 role 帧建壳；`content_block_start` 的 tool_use 用 `toolMap` 映射 tool_calls 序号；`content_block_delta` 中 text_delta→content、thinking_delta→reasoning_content、input_json_delta→tool_calls 的 arguments 增量；`message_delta` 只收集 stop_reason 与输出 token；`message_stop`→末帧（finish_reason+usage）+ `[DONE]`；`error` 事件写入 `$streamErr` 终止接收（HTTP 已是 200，靠中断让上层按失败处理）。`anthropic_stream_to_chat` 返回回调，内部按 `\n\n` 拆帧。
- **出**（anthropic-stream-out.php）：chat SSE → Anthropic 事件流 `content_block_start/delta/stop → message_delta → message_stop`。`message_start` **懒发**（首个有效增量到达才声明，附带 ping）；thinking/text/tool_use 各自开块（自动闭合上一块）；tool_calls 首现开 `tool_use` 块、其后逐段吐 `partial_json`；`[DONE]` 触发 `anthropic_out_finish` 补齐完整事件序列（空响应也有）；**复用 `responses_emit()`**（event+data 双行帧并 flush），避免重复实现缓冲刷新。

### 错误成形（anthropic-error.php）
- 客户端侧 `Anthropic 客户端必须收到 {type:'error',error:{...}}`，否则 Claude Code 一类工具把错误显示成 "API Error"。`anthropic_client_mode()` 静态标志当前请求协议；`anthropic_error_type` 映射：401→authentication_error、403→permission_error、404→not_found_error、429→rate_limit_error、≥500→api_error、默认 invalid_request_error。
- `client_api_error` 按协议分发：Anthropic 走 `anthropic_api_error`，chat/responses 走原 `api_error`；`client_upstream_error` 把上游失败错误体按客户端协议成形。

### token 估算（anthropic-count.php）
- `/v1/messages/count_tokens` **本地估算不转发上游**（只是客户端预检，避免白打计费请求）：`anthropic_estimate_tokens` 按字符近似——CJK 约 1 字/token、其余约 4 字符/token；汇总 system+消息文本+工具定义 JSON，应答只回 `input_tokens`（最少 1）。

## 与外部的关系
- 入站转换在 v1/index.php 识别 Anthropic 协议客户端时调用；出站转换挂在 `proxy-upstream.php`（`upstream_build_request`/`upstream_response_to_chat`）与 `proxy-stream-pipe.php`（`stream_client_converter`）上，让主干/计量/日志完全不感知协议。
- 依赖 `common/proxy.php` 的 `normalize_tools`/`fix_schema_types` 修 schema；依赖 `common/functions.php` 的 `api_error`/`json_out`。
- 与 Responses 协议（`responses.php`）平行：同为「客户端协议 ↔ 内部 chat」转换层，`anthropic-stream-out.php` 甚至直接复用 `responses_emit()` 做事件输出。