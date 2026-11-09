# 反代提供方调研报告（AI 聚合网关 / 应用凭据反代）

> 调研时间：2026-11-09
> 调研对象：GitHub 上「借用第三方 AI 客户端凭据 → 转成 OpenAI/Anthropic/Gemini 兼容 API」的开源项目
> 服务对象：本项目（`aiapi.yiqit.top`）`common/relay.php` 的 `relay_protocols()` 扩展决策
> 调研方式：`git clone --depth 1`（关闭 TLS 校验）+ `codeload.github.com` tar 包 + `api.github.com`（限流前）
> **只读源码分析，未执行任何被调研项目的安装/运行脚本。**

---

## 0. 结论先行（TL;DR）

1. **反代的核心难点不是协议转换，是凭据获取。** 能纯服务端（Linux/无图形界面）拿到的只有少数几家：**Qwen Code（设备码）、Kiro Builder ID（AWS SSO OIDC 设备码）、iFlow（API Key 直填）、Grok（SSO cookie 粘贴）**。Gemini CLI / Antigravity / Codex / Kiro Social 走的是**桌面端回环回调**（`http://localhost:PORT/callback`），必须「桌面端登录导出 refresh_token」或「服务器上开端口 + 本地 SSH 转发完成一次授权」。
2. **Windsurf 那一类不可移植。** 它不发 HTTP 给云端，而是下载官方 Language Server 二进制、通过本机 gRPC 说话。PHP 侧无法复刻，直接放弃。
3. **协议只有三种形态**：OpenAI 兼容（`/chat/completions`）、Responses API（`/responses`）、厂商私有 JSON（Kiro 的 `generateAssistantResponse`、Gemini Code Assist 的 `v1internal:generateContent`）。私有 JSON 两家的请求体结构已在本报告里给出，属于可复刻范围。
4. **路由设计上我们有 3 个明显短板**：①坏源没有「带恢复时刻的冷却」，只能失败后切一次备源，下一轮还会再选它；②没有账号/渠道级并发槽与粘性会话（上游 prompt cache 与风控都按账号算）；③模型目录只有静态 `models` 声明，没有「上游探测 + 别名 + 按套餐过滤」。
5. 本项目已有的 `workbuddy` 骨架（`relay_protocols()` + `common/<name>-*.php` + `KEY_TYPE_RELAY` 权限隔离）**结构上完全够用**，新增提供方不需要动权限与分派骨架，只需按同一模式补文件。

---

## 1. 被调研项目清单

| 项目 | Star（量级） | 最后更新 | 语言 | 覆盖的「应用凭据」 | 备注 |
|---|---|---|---|---|---|
| `justlovemaki/AIClient2API`（原 AIClient-2-API） | ~8.9k | 2026-11-08 | JavaScript (Node) | Kiro、Gemini CLI、Antigravity、Qwen Code、iFlow、Codex(ChatGPT)、Grok CLI、Claude、OpenAI 自定义 | **本轮最重要样本**，8 家反代全在一处，含 OAuth 全流程与账号池 |
| `jwadow/kiro-gateway` | ~2.4k | 2026-05-18* | Python (FastAPI) | Kiro（AWS SSO OIDC / Kiro Desktop Auth） | Kiro 单一提供方做到极致：熔断、粘性、模型探测 |
| `dwgx/WindsurfAPI`（DevinAPI） | ~3.1k | 2026-11-08 | JavaScript (Node, 零依赖) | Windsurf / Devin | 依赖官方 LS 二进制 + gRPC，**不可 PHP 移植** |
| `Wei-Shaw/claude-relay-service` | 数千（API 限流未取到精确值） | 2026 年内（含 v1.1.249 安全修复） | Node.js + Redis | Claude OAuth / Console / Bedrock / CCR、Gemini、OpenAI、Grok、Droid | **路由/调度设计的最佳参考**，非「客户端反代」但调度模型成熟 |
| `xu-yuanhao/KiroProxy` | ~390 | 2026-05-11 | Python | Kiro | 同类，未深入 |
| `TsinHzl/kiro2cc-proxy` | ~340 | 2026-11-07 | Rust | Kiro → Claude Code / Codex | 同类，未深入 |
| `xllm-go/bypass` | ~1.2k | 2026-06-24 | Go | cursor、windsurf、qodo、blackbox、grok、bing 等逆向 | 逆向合集，风控对抗为主，未深入 |
| `d-kuro/kirocc` / `vagmr/kiro2api-rs` / `hj01857655/Kiro-Go` | 35–80 | 2026 年内 | Go / Rust | Kiro | 小型复刻，未深入 |
| `cubezhao/ai-tools-mng` | ~1.2k | 2026-10-23 | Rust (Tauri) | Augment、Antigravity、Windsurf、Cursor、Codex、Claude 账号管理 | **桌面端凭据管理器**，可作为「凭据获取方式」的旁证 |

\* `kiro-gateway` 的 `pushed_at` 取自 GitHub API，与其 README 内容（含 2026 年新模型）不一致，仅作参考。

**克隆/抓取失败记录（不再重试）**：`LeenHawk/gemini-balance`（仓库不存在）→ 未调研；`raw.githubusercontent.com` 与 `github.com` HTML 页面在本机被网关拦截（返回项目自身 404 页），故 star 精确值部分缺失，已标注量级。

---

## 2. ★ 凭据获取方式：能否「纯服务端」拿到（最关键决策表）

判定口径：**服务端可获取** = 运维只在一台无桌面的 Linux 上操作（浏览器可在自己电脑上）即可完成，且不需要把桌面客户端的本地文件拷过来。

| 应用 | 凭据形态 | 认证流程类型 | 纯服务端可获取？ | 落地难度 | 说明 |
|---|---|---|---|---|---|
| **Qoder**（已落地） | PAT | 静态令牌 | ✅ | — | 项目内已打通（PAT→jobToken→模型目录） |
| **Qwen Code** | OAuth access/refresh token | **设备码**（device_code + PKCE） | ✅ **可以** | 低 | 无回环回调，纯轮询；最适合服务端 |
| **Kiro（Builder ID / 企业 IdC）** | AWS SSO OIDC：`clientId` + `clientSecret` + `refreshToken` | **设备码**（`registerClient`→`startDeviceAuthorization`→轮询 `createToken`） | ✅ **可以** | 中 | 需指定 region；`profileArn` 缺失会 403，需 `ListAvailableProfiles` 自举 |
| **iFlow（API Key 模式）** | `apiKey` | 静态令牌 | ✅ 可以 | 低 | 直接填 key，跳过 OAuth |
| **Grok** | `sso` cookie（浏览器导出）或 OAuth token | Cookie 粘贴 / OAuth 回环 | 🟡 半可以 | 低 | SSO cookie 可从任意浏览器复制粘贴，**无需服务器登录** |
| **iFlow（OAuth 模式）** | access/refresh token | 回环 `http://localhost:{port}/oauth2callback` | 🟡 需端口转发 | 中 | 端口随机，授权时需 `ssh -L` |
| **Kiro（Social / Kiro IDE 账号）** | `refreshToken` + `profileArn` | 回环 `127.0.0.1:19876-19880` | ❌ 需桌面导出 | 中 | 只能在装了 Kiro IDE 的机器登录后导出 `~/.kiro/oauth_creds.json` |
| **Gemini CLI** | Google `refresh_token` + `project_id` | Google OAuth 回环 `localhost:8085` | ❌ 需桌面导出 / 端口转发 | 中 | 本项目用 `google-auth-library` 那套 desktop client；桌面登录一次后把 `oauth_creds.json` 贴进来最省事 |
| **Antigravity** | Google `refresh_token`（+ 探测出的 `projectId`/`tierId`） | Google OAuth 回环 `localhost:8085` | ❌ 需桌面导出 / 端口转发 | 中 | 与 Gemini CLI 同源，但套餐（tier）决定可见模型 |
| **Codex（ChatGPT 订阅）** | OpenAI `refresh_token`（`auth.json`） | 回环 `http://localhost:1455/auth/callback` | ❌ 需桌面导出 / 端口转发 | 中 | 从 `~/.codex/auth.json` 导出最稳 |
| **Windsurf / Devin** | `CODEIUM_AUTH_TOKEN` / API Key | **需官方 Language Server 二进制 + 本机 gRPC** | ❌ **不可行** | 极高 | 从 `windsurf.com/show-auth-token` 取 token，但推理必须经 LS 进程，PHP 无法复刻 |
| **Cursor** | 依赖 IDE 本地会话/私有 gRPC | — | ❌ 不可行 | 极高 | 本轮未取到可用的纯 HTTP 凭据方案 |
| **Claude（Claude Code 订阅）** | OAuth refresh token | 回环 | ❌ 需导出 | 中 | `claude-relay-service` 的做法，属另一条线（Anthropic 协议） |

> **实操建议**：优先做 **Qwen Code（设备码）+ Kiro Builder ID（设备码）** 两家——它们对「无桌面服务器」最友好，凭据可以完全由后台一次性生成并加密落库，无需用户碰任何本地文件。Gemini CLI / Antigravity / Codex 作为第二梯队，凭据表单明确写「粘贴 `oauth_creds.json` 内容」，并在帮助文案里给一条 SSH 端口转发命令。

---

## 3. 逐提供方技术明细

### 3.1 Kiro（AWS CodeWhisperer / Amazon Q Developer）

| 项 | 内容 |
|---|---|
| 应用名 | Kiro IDE / Kiro CLI（Amazon Q Developer） |
| 凭据形态 | ① Social：`refreshToken` + `accessToken` + `profileArn`（Kiro 桌面登录签发，非 AWS 签发）；② AWS SSO OIDC：`clientId` + `clientSecret` + `refreshToken`（Builder ID / 企业 IdC） |
| 刷新端点 | Social：`POST https://prod.{region}.auth.desktop.kiro.dev/refreshToken`；OIDC：`POST https://oidc.{region}.amazonaws.com/token`（`grant_type=refresh_token`） |
| 设备码端点 | `oidc.{region}.amazonaws.com`：`registerClient` → `startDeviceAuthorization` → `createToken`（纯服务端） |
| 推理端点 | 新运行时：`POST https://runtime.{region}.kiro.dev/generateAssistantResponse`；旧：`https://q.{region}.amazonaws.com/generateAssistantResponse`、`https://codewhisperer.{region}.amazonaws.com/generateAssistantResponse` |
| 协议 | **私有 JSON + AWS Event Stream 二进制帧**（非 OpenAI）。请求体形状：`{ conversationState: { chatTriggerType: "MANUAL", currentMessage: { userInputMessage: { content, modelId, origin: "AI_EDITOR", userInputMessageContext: { tools } } }, history } , profileArn }` |
| 必备请求头 | `Authorization: Bearer <accessToken>`、`Content-Type: application/json`、`amz-sdk-invocation-id: <uuid>`、`amz-sdk-request: attempt=1; max=1`、伪装 UA：`aws-sdk-js/1.0.34 ... api/codewhispererstreaming#1.0.34 m/E KiroIDE-{version}-{machineId}`（或 `aws-sdk-rust/... app/AmazonQ-For-CLI`） |
| 流式 | ✅ AWS Event Stream（按 `:event-type` 分发：`assistantResponseEvent` / `toolUseEvent` / `messageMetadataEvent` 等） |
| 工具调用 | ✅ 但有坑：**`tools` 为空数组会直接报 API 错误**，实现里注入了 `no_tool_available` 占位工具；工具名 >64 字符需截断+哈希 |
| 视觉 | ✅ `image` part 直接透传 |
| 模型目录 | 两派做法：AIClient2API 用**硬编码列表 + 名字映射**（`claude-sonnet-4-5` → 上游 `claude-sonnet-4.5`）；kiro-gateway 用**上游 `/ListAvailableModels` 按账号探测 + 1h 缓存 + 静态 `FALLBACK_MODELS` 兜底 + 别名 `MODEL_ALIASES`** |
| 已知坑 | ①`profileArn` 缺失 → 403 `AccessDeniedException`，需 `POST https://codewhisperer.{region}.amazonaws.com/ListAvailableProfiles` 自举；②**路径大小写敏感**（`ListAvailableProfiles` 小写会返回 `UnknownOperationException`）；③Builder ID（无 profile）必须路由到 `codewhisperer.*` 端点；④硬编码客户端版本（`KIRO_VERSION=0.11.63`）一旦升级可能被 AWS 拒；⑤免费档 Opus 已下架；⑥请求需串行节流队列，防并发触发风控 |

### 3.2 Gemini CLI

| 项 | 内容 |
|---|---|
| 凭据形态 | Google OAuth `refresh_token` + `access_token` + `project_id`（文件 `~/.gemini/oauth_creds.json`） |
| OAuth 客户端 | 硬编码 Gemini CLI desktop client（`681255809395-...apps.googleusercontent.com`），scope：`cloud-platform`、`userinfo.email` |
| 刷新端点 | `https://oauth2.googleapis.com/token`（`google-auth-library` 内部完成） |
| 推理端点 | `POST https://cloudcode-pa.googleapis.com/v1internal:generateContent`、`:streamGenerateContent` |
| 协议 | **私有 JSON**：`{ model, project, request: <Gemini 原生 contents> }`；响应包在 `response` 字段内 |
| 请求头 | `x-goog-api-client` / `User-Agent`：`google-genai-sdk/1.41.0 gl-node/v22.19.0`（须与 CLI 版本匹配） |
| 项目发现 | `loadCodeAssist`（带 token）→ 取 `cloudaicompanionProject` |
| 流式/工具/视觉 | ✅ / ✅ / ✅ |
| 模型目录 | 硬编码列表 + `anti-` 前缀「防截断」变体（`anti-gemini-3-...`） |
| 已知坑 | ①回环回调 8085；②工具 schema 必须清理（`cleanJsonSchemaProperties`，Gemini 不接受部分 JSON Schema 关键字）；③免费额度按项目算，超限 429 需长冷却；④thinking 参数需按模型代次归一化 |

### 3.3 Antigravity（Google 桌面 IDE）

| 项 | 内容 |
|---|---|
| 凭据形态 | 同 Gemini CLI 的 Google OAuth，但另需探测 `projectId` 与 `tierId` |
| 推理端点 | `POST https://daily-cloudcode-pa.googleapis.com/v1internal:generateContent`，失败降级 `https://cloudcode-pa.googleapis.com` |
| 协议 | 私有 JSON（同上 `v1internal`），工具配置需 `normalizeAntigravityToolConfig` |
| 模型目录 | 上游探测 + **按 `tierId` 过滤**：免费档有一份「已退役模型」表（`isAntigravityModelRetired`） |
| 已知坑 | ①**双配额族**：Gemini 模型与第三方（Claude/GPT）配额本独立，Gemini 限流不应影响 Claude 请求——实现里按 `quotaExhaustionByFamily` 分别冷却；②免费模型会下架，需按 tier 动态过滤；③daily 端点优先、prod 兜底 |

### 3.4 Qwen Code（阿里通义 CLI）

| 项 | 内容 |
|---|---|
| 凭据形态 | OAuth `access_token` + `refresh_token` + `expires_in`（`~/.qwen/oauth_creds.json`） |
| 客户端 | `client_id = f0304373b74a44d2b584a3fb70ca9e56`，scope `openid profile email model.completion` |
| 认证端点 | 设备码：`POST https://chat.qwen.ai/api/v1/oauth2/device/code`；换 token：`POST https://chat.qwen.ai/api/v1/oauth2/token`（`grant_type=urn:ietf:params:oauth:grant-type:device_code` + `code_verifier` PKCE） |
| 推理端点 | `https://dashscope.aliyuncs.com/compatible-mode/v1/chat/completions`（**标准 OpenAI 兼容**） |
| 流式/工具/视觉 | ✅ / ✅ / ✅（`vision-model`） |
| 模型目录 | 固定列表：`coder-model`、`vision-model`、`qwen3-coder-plus`、`qwen3-coder-flash` |
| 已知坑 | ①**60 rpm / 凭据** 的硬限流（实现里自建滑动窗口，超限直接 429）；②设备码轮询要处理 `authorization_pending`/`slow_down`；③token 有效期短（30s 缓冲内提前刷新） |

### 3.5 iFlow（心流）

| 项 | 内容 |
|---|---|
| 凭据形态 | OAuth（`client_id=10009311001` + 内嵌 secret）或 直接 `apiKey` |
| 认证端点 | `https://iflow.cn/oauth`（授权页）、`POST https://iflow.cn/oauth/token`、`GET https://iflow.cn/api/oauth/getUserInfo` |
| 回环回调 | `http://localhost:{随机端口}/oauth2callback` |
| 推理端点 | `POST https://apis.iflow.cn/v1/chat/completions`（**OpenAI 兼容**） |
| 请求头 | `User-Agent: iFlow-Cli` |
| 模型目录 | 固定列表：`iflow-rome-30ba3b`、`qwen3-coder-plus`、`qwen3-max`、`qwen3-vl-plus`、`glm-*`、`deepseek-r1` 等 |
| 已知坑 | ①client_secret 内嵌在开源代码里，属「公开的桌面客户端密钥」，上游随时可能收紧；②`glm-*`/`deepseek-r1` 需注入 thinking 参数前缀判断 |

### 3.6 Codex（ChatGPT 订阅）

| 项 | 内容 |
|---|---|
| 凭据形态 | OpenAI OAuth：`access_token` + `refresh_token` + `id_token`（`~/.codex/auth.json`） |
| 认证端点 | `https://auth.openai.com/oauth/authorize`、`POST https://auth.openai.com/oauth/token`；回环 `http://localhost:1455/auth/callback` |
| 推理端点 | `POST https://chatgpt.com/backend-api/codex/responses`（**Responses API**，非 chat/completions） |
| 请求头 | `originator: codex-tui`、`user-agent: codex-tui/{ver} (Windows 10.0.26100; x86_64) ...`、`x-codex-beta-features: powershell_utf8`、`host: chatgpt.com` |
| 流式/工具/视觉 | ✅ / ✅ / ✅（含 `gpt-image-2` 图像生成） |
| 模型目录 | 固定列表 `gpt-5.x-sol/terra/luna` + 每个模型的 `-fast` 变体 |
| 额度查询 | `GET https://chatgpt.com/backend-api/wham/usage`、`POST .../rate-limit-reset-credits/consume` |
| 已知坑 | ①必须 Responses 协议（chat 形状要转换）；②Cloudflare 风控对 UA/originator 敏感；③用量与重置券按账号，需单独记账；④图片请求有「复杂度」特判，失败要降 effort 重试 |

### 3.7 Grok（xAI）

| 项 | 内容 |
|---|---|
| 凭据形态 | ① xAI OAuth（`refresh_token`，回环 `http://127.0.0.1:56121/callback`）；② **grok.com `sso` cookie**（浏览器复制） |
| 刷新端点 | `POST https://auth.x.ai/oauth/token` |
| 推理端点 | `POST https://api.x.ai/v1/responses`（**Responses API**）；图像/视频另有 `images/*`、`videos/*` 端点 |
| 计费/订阅 | `https://cli-chat-proxy.grok.com/v1/billing?format=credits`、`https://grok.com/rest/subscriptions` |
| 模型目录 | 固定列表，含 `grok-imagine-image(-pro)`、`grok-imagine-video` 等媒体模型 |
| 已知坑 | ①客户端版本号硬编码（`0.2.87`）；②cookie 模式会随网页登录态失效；③媒体模型走不同 endpoint 分支 |

### 3.8 Windsurf / Devin（不可移植，仅记录）

| 项 | 内容 |
|---|---|
| 凭据形态 | `CODEIUM_AUTH_TOKEN`（从 `windsurf.com/show-auth-token` 复制）或 `CODEIUM_API_KEY` |
| 上游 | 官方 **Language Server 二进制**（`install-ls.sh` 从 `https://windsurf-stable.codeium.com/api/versions` 下载）→ 本机 gRPC → `https://server.self-serve.windsurf.com`（Cascade）+ Devin Connect（纯 HTTP 新路径） |
| 协议 | gRPC（`/exa.language_server_pb.LanguageServerService/RawGetChatMessage`、`StartCascade`/`SendUserCascadeMessage` 轮询）、Devin Connect 为 Connect-RPC |
| 为什么不可移植 | 必须运行官方 LS 进程；需要 `node:sqlite`（Node 22.13+）；工具描述要做「指纹中和」才不被上游 `permission_denied` |
| 值得抄的点 | ①**身份中和**：剥掉上游 Windsurf 身份再返回；②**粘性会话**：prompt cache 按账号隔离，换号会整段重写上下文（成本约 5.6 倍）；③按 caller 复用 cascade |

---

## 4. 路由设计对比（借鉴重点）

### 4.1 他们的共同做法

**AIClient2API（provider-pool-manager）** 是「打分函数 + 链路回退」的代表：候选节点先过硬过滤（健康、未禁用、非待刷新、未被本次请求排除、支持该模型、Antigravity 按配额族过滤），再用一个复合分数排序 —— `基础分`（LRU：最近使用时间越小越优先；刚体检过的节点给 `-1e14` 的强偏移）+ `usageCount*10000`（用得多降权）+ `相对序号*1000`（打破平局实现轮询）+ `activeCount*5000`（并发负载降权），同分用 UUID 保证确定性。失败处理分三档：累计错误（10 秒窗口内计数达阈值→不健康）、立即不健康（401/403 这类确定性错误）、**带恢复时刻的不健康**（429/额度耗尽 → 记 `scheduledRecoveryTime`，到点自动恢复，恢复前不参与选择）。上层还有两级回退：`fallbackChain`（同协议类型链，跨类型要校验协议前缀与模型支持）与 `modelFallbackMapping`（跨协议模型映射，如 `claude-kiro-oauth` → `claude-custom`）。并发用 `acquireSlot`（`concurrencyLimit`/`queueLimit` + 队列超时），并有 `_buildHealthCheckRequests` 按提供方生成各自的探活体。

**kiro-gateway（account_manager）** 是「熔断器 + 粘性」的代表：全局粘性游标（所有模型共用一个当前账号）+ **指数退避熔断**（`60s * 2^(failures-1)`，上限 1 天）+ **半开探测（10% 概率试探"死"账号）** + 本次失败循环内排除已试账号 + 单账号特殊处理（跳过熔断，直接把上游真实错误暴露给用户，避免"账号不可用"掩盖 403 详情）+ 按账号 TTL 1h 刷新模型列表。

**claude-relay-service** 是「业务级调度」的代表：分层取号（专属绑定账号 → 账号分组 → 公共池），每层都过一串状态校验（`isActive`、`status ∈ {active,error,blocked,temp_error,overloaded,unauthorized,quota_exceeded}`、`schedulable`、订阅过期、配额、**模型族限流**（five_hour / seven_day 两套窗口，带 `rateLimitEndAt`）、并发 `maxConcurrentTasks`），选中后写 **Redis 粘性会话映射（TTL 1h）**，并区分「专属账号不可用时**必须报错**，不能静默回退公共池」（否则「把 Key 限定到某账号」的语义被破坏）。

**WindsurfAPI** 则把「账号池 = 轮询 + 限流隔离 + 故障转移 + 熔断」与「身份中和」并列为两大子系统。

### 4.2 与本项目的差异

本项目现在的模型是：**源级 `priority` 升序 + `model_meta` 的 `is_free`/`speed_ms` 标签排序 + `abilities` 倒排索引（模型→源 id）加速候选筛选 + 失败后「只切一次备源」**（`proxy-failover.php`：源内密钥随机起始、流式 429 等到 deadline、`excludeId` 换下一个源）。它有三个结构性差别：

1. **失败状态是「请求级」而不是「节点级」。** 我们靠 `excludeId` 在单次请求内换源，源没有「冷却到某个时刻」的持久状态；下一轮请求仍会优先选中同一个坏源，反复撞 429/403。他们是把 `recovery_at` 写进节点状态，到点自动复活。
2. **排序维度是「模型标签」，不是「节点负载」。** 我们用 `speed_ms`（模型级测速）决定快慢，但同一模型下多个渠道账号的**当前并发、最近失败、最近使用**没有参与排序；他们用 LRU + 活跃数 + 用量做同层轮询，天然做负载均衡。
3. **回退是「换一个源」，不是「链路」。** 我们单次备源切换后即放弃；他们是「类型链 + 模型映射链」两段式，且跨类型要校验协议前缀与模型能力（避免把 Claude 请求回退到只能跑 GPT 的通道）。

### 4.3 值得抄的 3 个点（按性价比排序）

| 优先级 | 借鉴点 | 具体做法 | 对本项目的落点 |
|---|---|---|---|
| **P0** | **带恢复时刻的冷却（冷却表）** | 429/额度类错误 → 写 `cooldown_until = now + TTL`（429 用 `Retry-After`，额度类用上游给的 reset 时间），403/401 → 立即不健康并触发一次凭据刷新；选源时过滤未到期的源；到期自动复活 + 小概率半开探测 | `source_keys`/`sources` 增加 `cooldown_until`、`error_count`、`last_error_at`；`source-selector.php` 在 abilities 索引命中后加一层冷却过滤；`proxy-failover.php` 失败回写 |
| **P1** | **账号级并发槽 + 粘性会话** | 每源/每凭据维护 `active_count` 与 `max_concurrency`；同 `(user, model, conversation)` 在 TTL（1h）内固定到同一凭据，减少上游 prompt cache 击穿与风控 | 反代源尤其需要（Kiro/Antigravity 免费档对同账号并发敏感）；可用 `source_keys` 上的短 TTL 计数或文件锁实现，无需引入 Redis |
| **P2** | **模型目录 = 上游探测 + 静态兜底 + 别名/隐藏 + 按套餐过滤** | 探测失败或为空时回退到 `model_catalog` 静态表；维护 `alias`（`claude-sonnet-4-5` ↔ `claude-sonnet-4.5`）与 `hidden`（不展示但仍可调用）；按 `tierId`/订阅档过滤退役模型 | 现有 `probe-source.php` + `model_catalog` 已具备骨架，补 `alias`/`hidden` 两列与一次「探测失败不覆盖已有目录」的保护 |

> 另外两条小技巧成本极低、收益明确：①**单账号跳过熔断**（只有一个凭据时不要屏蔽它，直接把上游错误暴露给用户，排障快得多）；②**确定性 tiebreak**（同分用 id 排序，避免 usort 不稳定导致同一模型在源之间抖动）。

---

## 5. 对本项目落地的建议

### 5.1 建议的提供方实现顺序

| 顺序 | protocol 标识 | 理由 | 预估工作量 |
|---|---|---|---|
| 1 | `qwen-code` | 设备码认证，纯服务端；推理是标准 OpenAI 兼容，改动最小 | 小 |
| 2 | `kiro` | 设备码（Builder ID）+ 私有 JSON，需写 Event Stream 解析；模型目录可先静态 | 大 |
| 3 | `gemini-cli` | 凭据靠粘贴 JSON；推理为私有 JSON + `loadCodeAssist` 项目发现 | 中 |
| 4 | `antigravity` | 与 gemini-cli 共用大部分代码，加 tier/配额族过滤 | 中（建立在 3 之上） |
| 5 | `codex` | Responses 协议转换 + UA/originator 伪装；额度需单独记账 | 中 |
| 6 | `iflow` | 与 qwen-code 同构（OpenAI 兼容），只差 OAuth 回环 | 小 |

### 5.2 登记表扩展建议

现有 `relay_protocols()` 只有 `name / note / default_url / credential` 四个键，后台卡片据此自动生成。建议**只做加法**（老代码不受影响）：

```php
'qwen-code' => [
    'name'        => 'Qwen Code',
    'note'        => '通义 Qwen Code CLI 通道，设备码登录，OpenAI 兼容上游',
    'default_url' => 'https://dashscope.aliyuncs.com/compatible-mode/v1/chat/completions',
    'credential'  => '粘贴 Qwen Code 凭据 JSON（access_token / refresh_token / expiry_date）',
    // 新增（可选键，缺省按旧行为处理）
    'auth'        => 'device_code',            // device_code | oauth_loopback | paste_json | pat | cookie
    'caps'        => ['stream' => true, 'tools' => true, 'vision' => true],
    'catalog'     => 'static',                 // static | probe
],
```

对应的实现文件沿用 WorkBuddy 的命名：`common/<name>-auth.php`（凭据规范化/刷新）、`common/<name>-upstream.php`（请求头/请求体/响应归一）、`common/<name>-catalog.php`（模型目录），并在 `common/proxy-upstream.php` 的分派里加一支分支。权限侧不用改：`relay_is_relay_protocol()` 会自动把这些协议纳入 `KEY_TYPE_RELAY` 隔离。

### 5.3 风控与合规提醒

- 这类项目普遍**硬编码官方桌面客户端的 `client_id` / `client_secret` / 客户端版本号**，上游一旦轮换即刻失效，必须把版本号做成配置项而非常量。
- 多个项目在 README 明确提示「使用本项目可能违反上游服务条款」「账号封禁风险自负」，本报告仅作技术可行性分析。
- `claude-relay-service` 曾出现管理员认证绕过漏洞（v1.1.248 及以下），说明**反代类项目自身的安全面**同样是风险点；本项目在接入新协议时，凭据仍应走现有 AES 加密 + `KEY_TYPE_RELAY` 隔离，不新增明文落地路径。

---

## 6. 未调研 / 待补

| 项 | 状态 | 说明 |
|---|---|---|
| `gemini-balance` | 未调研 | 仓库路径不存在（`LeenHawk/gemini-balance` 无法解析），未找到正确 owner |
| `cursor-api` 系列 | 未调研 | GitHub 搜索命中被限流；已知多为私有 gRPC/本地会话，服务端可行性低 |
| `xu-yuanhao/KiroProxy`、`TsinHzl/kiro2cc-proxy`、`xllm-go/bypass` | 仅取元数据 | 与 Kiro/Windsurf 主样本能力重叠，未深入源码 |
| `one-api` 反代插件生态 | 未调研 | 本轮时间用尽 |
| star 精确值 | 部分缺失 | `api.github.com` 触发限流（60 次/小时），`github.com` HTML 被本机网关拦截；表中已标注量级 |
