---
kind: module
name: Qoder 协议族
category: 反代协议
scope:
  - internal/app/qoder*.go
source_files:
  - internal/app/qoder.go
  - internal/app/qoder_account.go
  - internal/app/qoder_account.go
  - internal/app/qoder_account.go
  - internal/app/qoder.go
  - internal/app/qoder.go
  - internal/app/qoder.go
  - internal/app/qoder_sign.go
  - internal/app/qoder_sign.go
  - internal/app/qoder_sign.go
  - internal/app/qoder_stream.go
  - internal/app/qoder_stream.go
  - internal/app/qoder_stream_usage_test.go
  - internal/app/qoder_toolindex.go
  - internal/app/qoder_toolindex_test.go
---

# Qoder 协议族

## 一句话

Qoder（阿里 Qoder CN）有**两套平面不能混**：推理平面 `gateway.qoder.com.cn` 用 COSY 签名 + `Encode=1` 请求体编码；OpenAPI 平面 `openapi.qoder.com.cn` 用普通 Bearer 做 PAT 交换 / token 刷新 / userinfo。凭据是 `jt-` token 或 `pt-` PAT。

## 请求 / 响应形状（SSE 双层信封）

- 响应 `data:` 是双层信封：`{"statusCodeValue":200,"body":"{\"choices\":[...]}"}`，内层 `body` 是**字符串**，里面才是 OpenAI chunk；流末内层为 `"[DONE]"`（`qoder_stream.go`）。
- 业务错误可能藏在 HTTP 200 信封里，非流式也必须让客户端看见，不能伪装成空回复（`qoder_stream.go`）。
- 两平面契约不同：`Cosy-Version` 网关与 OpenAPI 现统一为 `1.1.108`（对齐 dsh-provider-qoder 插件 `qoder/1.1.108`）；客户端类型仍不同（见下）。
- COSY 请求头必须带齐：`Cosy-Business-Product: cli`、`Cosy-Business-Type: agent`、`Cosy-Scene: assistant`、`Cosy-Machineos`、`Login-Version: v2`；模型请求额外带 `Cosy-MachineHostname`，非模型请求带 `Cosy-Clientip`（值为 machineID）。缺业务头会被上游判为非客户端流量回 403（`qoder_sign.go`）。
- 签名身份块 `info` 只放 `uid` + `security_oauth_token`（与插件一致），不再带空 `name`/`aid`/`email`；模型目录/对话请求还需带与载荷一致的 `X-Request-Id` / `X-Session-ID`。

## 鉴权 / 凭据

- `QoderCredential` 字段：`Token` / `RefreshToken` / `UID` / `MachineID` / `ExpiresAtMs` / `PAT`（`qoder_sign.go`）。裸 `jt-` token 可用但**无法自动续期**，`pt-` PAT 走 exchange 换 token。
- COSY 签名：临时 AES key = uuid 去横线前 16 字符（同时作 key/iv）→ `info` = base64(AES-128-CBC(userInfo)) → `cosyKey` = base64(RSA-PKCS1v15(aesKey)) → `sig` = md5(payloadB64 + 换行 + cosyKey + 换行 + ts + 换行 + body + 换行 + sigPath)。
- `sigPath` = pathname 去掉前导 `/algo`，**不含 query**；算错是 401 而不是 404。
- `Encode=1` 请求体：标准 base64 → 自定义字母表重映射 → 三段块旋转。

## 最容易改错的地方

- `tool_calls[].index` 由对端完全控制：旧实现直接当切片下标，`-1` 越界 panic、`1000000` 循环 append 约 200MB、`1000000000` 直接 OOM。现在只接受 0..64，越界按到达顺序分配（`qoder_toolindex.go`）。
- 账号侧 `Cosy-ClientType` 必须是 **10**（App 主包常量），不是网关的 5；用 5 查 `/sash/api/v1/me/campaigns` 会稳定回「无活动」，把有奖励账号误判成没活动（`qoder_account.go`）。
- 额度有两条来源：先 `/sash/api/v2/me/usage`（Bearer，字段全），失败才回落 `/api/v2/quota/usage`（COSY 签名）；只读 userQuota 会得 0/0 被当成「不限量」。
- 流式 usage 可能是**累积值不是增量**，必须「取最新」而不是相加，否则用量翻好几倍（`qoder_stream.go`）。
- 签到是**真领取** `POST /sash/api/v1/me/campaigns/<id>/claim`，路径由活动页 JS 动态拼，静态搜 `/sash/` 搜不到不代表没有接口。

## 关联

- 流式管道边界与凭据脱敏：见《流式管道边界与凭据脱敏》

## 复核记录

- 2026-12-07（Go 去重批）：本文件涉及的源码仅发生「工具函数改调统一实现」的机械替换（Itoa / TruncRunes / BoolToIntVal / IntPtrOf / OrDefault / MaxInt），逻辑与行为未变；本卡结论已按代码复核。
- 2026-12-19：对齐 dsh-provider-qoder 插件（1.1.108）的 COSY 头与签名身份内容：补业务头/场景头/机器头，去掉多余 `Cosy-Bodyhash`/`Cosy-Bodylength`/`Cosy-Sigpath`/`Cosy-Clientip: 127.0.0.1` 与空组织头，版本号 1.1.38/1.0.1 → 1.1.108；对话与目录请求补 `X-Request-Id`/`X-Session-ID`，business 块 version 对齐 1.1.108 并补 model_key。
- 2026-12-12：核对 `internal/app/qoder_sign.go`（双平面 `gateway.qoder.com.cn` L32 / `openapi.qoder.com.cn` L34；`QoderCredential` L68；`QoderCosyClientType="5"` L40）、`internal/app/qoder_account.go`（`QoderOpenAPIAccountClientType="10"` L33、签到 campaign claim）、`internal/app/qoder_toolindex.go`（index 0..64 越界防护）。结论与代码一致，未改动。

> **2026-12-19 复核（停用仍签到 + 账号级固定出口）**：本轮新增账号专属代理出口（按账号分配 mihomo 出口节点、专属本地监听端口）与停用账号仍进签到列表并继续自动签到的逻辑；本卡结论未受影响。
