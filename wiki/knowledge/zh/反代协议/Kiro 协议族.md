---
kind: module
name: Kiro 协议族
category: 反代协议
scope:
  - internal/app/kiro*.go
source_files:
  - internal/app/kiro_device.go
  - internal/app/kiro_device_part2.go
  - internal/app/kiro_device_part3.go
  - internal/app/kiro_messages.go
  - internal/app/kiro_upstream.go
  - internal/app/kiro_upstream_part2.go
  - internal/app/kiro_upstream_part3.go
  - internal/app/kiro_uuid_test.go
---

# Kiro 协议族

## 一句话

Kiro 走 **AWS SSO OIDC（Builder ID）设备码登录**（RFC 8628 变体），上游是私有 JSON + **AWS Event Stream 二进制帧**；但响应侧转换器已于 2026-12-07 整体删除，当前只在**请求侧**支持，响应侧明确返回「暂不支持」而不是空回复。

## 请求 / 响应形状（二进制帧，响应侧已下线）

- 登录三步：`POST /client/register`（每次新建公共客户端）→ `POST /device_authorization` → 管理员浏览器授权 → 前端**轮询** `POST /token` 换 accessToken（`kiro_device.go`）。
- 发起与轮询是两个独立请求，clientId/clientSecret 不共享内存，暂存 `settings` 表 `kiro_dev_<sha1(device_code)>`，10 分钟 TTL。
- 请求体映射：OpenAI messages → Kiro `conversationState` 的 history + currentMessage；user/assistant 必须交替、连续同角色合并；system 合并进首条 user；tools 为空时注入 `no_tool_available` 占位工具（`kiro_messages.go`）。
- 上游响应是 AWS Event Stream **二进制帧**，与文本 SSE 完全不同；旧的 `kiro_eventstream.go` / `kiro_stream.go` 因带越界 bug 且从未接线已删除，**不要按旧文件名复活**。

## 鉴权 / 凭据

- `KiroCred` 字段：`ClientID` / `ClientSecret` / `AccessToken` / `RefreshToken` / `ExpiresAtMs` / `ProfileArn` / `Region`（`kiro_upstream.go`）；AccessToken 约 1h，提前 `KiroRefreshAheadMs`（600000ms）续期。
- region 必须经 `kiroRegionValid` 校验，端点由 `KiroOIDCURL` 拼接；默认 `us-east-1`。

## 最容易改错的地方

- 响应侧不支持时要走 `ResponseSideUnsupportedMessage("kiro")`（`response_proto.go` / `internal/httpsrv/errcodes.go`）明确拒绝，**不能返回空 200**；判据与文案都在该函数，改渠道支持范围时同步改这里。
- 不要把 Kiro 当普通 OpenAI 源：选源 / 响应协议判断里 Kiro 需要单独分支（`credential_check.go`、`field_adapt.go`、`probe_relay.go` 都有 `case "kiro"`）。
- 恢复 Kiro 响应侧前，必须先修 `KiroToolSlotIndex` 的按值传 slice 越界，否则会在流中途 panic。

## 关联

- 反代协议概述与架构：见《反代协议》目录下《概述》《架构设计》

## 复核记录

- 2026-12-07（Go 去重批）：本文件涉及的源码仅发生「工具函数改调统一实现」的机械替换（Itoa / TruncRunes / BoolToIntVal / IntPtrOf / OrDefault / MaxInt），逻辑与行为未变；本卡结论已按代码复核。
- 2026-12-12：核对 `internal/app/kiro_upstream.go`（`KiroCred` L24、`kiroRegionValid` L92）、`internal/app/kiro_device*.go`（设备码三步登录、暂存 settings 10 分钟 TTL）、`internal/app/selector.go`（L70 响应侧不支持跳过 kiro）、`internal/app/response_proto.go`（`ResponseSideUnsupportedMessage` L57 / 501 `channel_protocol_unsupported`；`kiro_eventstream.go` 已删除、`kiro_stream*.go` 不存在）。结论与代码一致，未改动。
