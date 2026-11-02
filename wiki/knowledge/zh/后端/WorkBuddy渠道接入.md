---
kind: card
name: WorkBuddy渠道接入
category: 架构
scope: module
source_files:
  - common/workbuddy-auth.php
  - common/workbuddy-refresh.php
  - common/workbuddy-upstream.php
  - common/workbuddy-catalog.php
  - common/proxy-upstream.php
  - common/proxy-request.php
  - common/probe-source.php
  - common/migrate.php
---

# WorkBuddy渠道接入

## 模块定位

把腾讯 CodeBuddy / WorkBuddy 的私有上游作为 `protocol=workbuddy` 的第四种渠道接入（另有 `openai` / `anthropic`）。上游本身已是 **OpenAI chat 形状**（`POST /v2/chat/completions`，标准 SSE 带 `usage`），所以**不需要做协议翻译**，接入成本集中在两件事：**官方客户端身份头**与**token 生命周期管理**。

## 关键设计/机制

### 为什么不是简单换个 Authorization 头
上游校验的是一整块「官方客户端身份」，共 16 个头（`X-Product`、`X-IDE-Type`、`X-User-Id`、`X-Domain`、UA 等），单个 `Bearer` 远不够。凭据也不是单个 key，而是一个 JSON：`{accessToken, refreshToken, uid, domain, expiresAtMs}`，因此 `source_keys.key_value` 必须能放 ~4.3KB 密文（见 migrate 步骤 29）。

### token 自动续期（workbuddy-refresh.php / workbuddy-auth.php）
- `workbuddy_needs_refresh()`：距 `expiresAtMs` 不足 `WORKBUDDY_REFRESH_AHEAD=86400`（1 天）即提前刷新，不等过期。
- 刷新 `POST {chat_base}/v2/plugin/auth/token/refresh`，正常返回 `code=0` + `expiresIn` / `refreshExpiresIn`。
- **并发防护**：Redis 短锁 `wb_refresh_lock:<key_id>`（TTL 20s），避免同一凭据被多请求同时轮换导致 refreshToken 失效。
- 新 token 用 `key_encrypt()` **回写 source_keys**，不回写就等于每次请求都要刷新。
- **401 兜底**：上游提前作废 token 时，`forward_request()` 刷新一次并用新凭据重试一次（仅在 `http==401` 且未向客户端输出内容时，流式中断重试会产生两段回复）。

### 请求体适配与指纹（workbuddy-upstream.php）
- `workbuddy_prepare_body()`：强制 `stream=true`、`developer` role → `system`、剥离客户端指纹字段。
- `workbuddy_strip_fingerprint()` 对应上游插件里的 `normalizeHarnessFingerprint`：上游会抽样请求，发现非官方客户端特征（如 `DeepSeek Harness`）返回 400 / 错误码 11128。
- ⚠️ **该逻辑本质是绕过厂商风控**，仅适用于自用；对外转售违反服务条款，存在封号风险，启用前需明确知情。

### 模型目录（workbuddy-catalog.php）
- 上游没有 `/models` 路径，走 `GET {chat_base}/console/enterprises/personal/models`，解析 `data.models[]`（实测 33 个模型：`auto`/`hy3`/`glm-5.3`/`kimi-k2.5`/`deepseek-v4.1-flash` 等）。
- 视觉能力**不靠关键词猜**，直接读 `supportsImages === true` 或 `input_modalities` 含 `image`。
- `workbuddy_catalog_get()` 自带 CR/LF 过滤，不复用 `merge_extra_headers()`——后者在 `proxy-upstream.php` 里，直接引用会造成循环 require。

### 域名分派易错点
- `domain` 为空或未知时**必须默认国内** `https://copilot.tencent.com`（origin `https://www.codebuddy.cn`）；只有显式 `workbuddy.ai` 才走国际站。早期实现把空值当国际站，是错的。

## 与外部的关系

- 被 `proxy-upstream.php` 的 `upstream_build_request()` 在 `protocol=workbuddy` 分支调用，被 `probe-source.php` 的 `source_probe_models()` 分派模型拉取。
- **所有相关文件按需加载**（`require_once` 在分支内，而非文件顶层）：`proxy-upstream.php` 是所有渠道必由之路，顶层 require 一旦失败（权限位/缺失/语法错）会把 OpenAI、Anthropic 一起拖成 500——2026-11-02 因新文件权限 600 已实际发生一次全站 500。
- 仅管理端可建此协议的源（`api/admin-routes/source-manage.php` 白名单），用户自接源不开放该协议。
- 上游 `GET /v3/config` 不可用（返回 `code=12403 check ua`），不要拿它做探活。
