---
kind: module
name: Doubao 协议族
category: 反代协议
scope:
  - internal/app/doubao*.go
source_files:
  - internal/app/doubao.go
  - internal/app/doubao_block.go
  - internal/app/doubao_body.go
  - internal/app/doubao_body_model.go
  - internal/app/doubao_body_option.go
  - internal/app/doubao_body_prompt.go
  - internal/app/doubao_body_test.go
  - internal/app/doubao_catalog.go
  - internal/app/doubao_catalog_fetch.go
  - internal/app/doubao_catalog_fetch_test.go
  - internal/app/doubao_catalog_test.go
  - internal/app/doubao_cookie.go
  - internal/app/doubao_frame.go
  - internal/app/doubao_normalize.go
  - internal/app/doubao_pipe.go
  - internal/app/doubao_stream.go
  - internal/app/doubao_stream_meta.go
  - internal/app/doubao_test.go
---

# Doubao 协议族

## 一句话

豆包（字节跳动）上游**不是标准 SSE**，而是 `id: / event: / data:` 三行一帧、空行分隔的文本帧流，且**恒为流式**；认证是**纯 cookie**（不需要 a_bogus 签名），每轮只发一条 message，整段对话历史必须由网关自己压平进一个文本块。

## 请求 / 响应形状（三行帧，不能复用通用 SSE）

- 帧边界是 `
?

?
`，`data` 可多行；必须自己切帧并**保留未成帧的尾巴**（网络读边界与帧边界不对齐），见 `doubao_frame.go`。
- 用只认 `data:` 的通用 SSE 解析器会**静默丢掉全部内容**：HTTP 200、指标正常、客户端空回复，无可查错误。
- 首字在 `STREAM_MSG_NOTIFY`（不是 chunk）；结束只认 `SSE_REPLY_END`，读到 EOF 却没见到它 = 截断，必须报错；上游**不给 token 用量**，usage 只能本地估算（`doubao_stream.go` / `doubao_stream_meta.go`）。