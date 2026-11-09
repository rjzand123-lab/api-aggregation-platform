# Trae 反代移植方案（未实现，待凭据）

> 状态：**只做到「可移植性分析」，没有写实现代码。**
> 原因：Trae 的凭据必须从桌面客户端导出，服务端无法自行获取；在没有真实凭据的情况下
> 写 1000+ 行没人验证过的 PHP，只会变成维护负担。等拿到凭据再按本文实施。
>
> 参考实现（本机，Node，已验证可用）：
> `/root/.dsh/profiles/web/node_modules/dsh-workbuddy-trae-qoder-connect/lib/providers/trae/index.js`
> 导出脚本：同目录 `scripts/export-trae-plain.mjs`

---

## 1. 结论先行

| 项 | 结论 |
|---|---|
| 服务器是否需要装 Trae | **不需要** |
| 凭据怎么来 | 在 Windows/macOS 上装 Trae 登录一次，跑导出脚本，把生成的 JSON 复制到服务器 |
| 凭据会长久有效吗 | **不会**。token 是 JWT，过期后必须回桌面端重新导出（参考实现里有 `jwtExpirySeconds` 判断，过期会直接报错提示重跑导出） |
| 网络可达性 | ✅ **已实测可达**：`trae-api-cn.mchost.guru` 返回 401（要鉴权，说明域名通）、`api.trae.cn` 返回 404（通） |
| 协议复杂度 | 中高。私有 JSON 请求体 + SSE 响应 + 工具调用格式转换 |

## 2. 凭据形态

导出脚本读的是桌面端本地文件：

- Windows：`%APPDATA%\<产品目录>\User\globalStorage\storage.json`
- macOS：`~/Library/Application Support/<产品目录>/User/globalStorage/storage.json`

里面的 `iCubeAuthInfo://icube.cloudide` 条目是 `dGMF` 前缀的 byteCrypto 信封，
解密算法纯 JS（`scripts/trae-vault.mjs` 的 `unseal()`），产物是一份明文快照：

```
~/.dsh/trae-cn/{credential.json,models.json}     ← cn 产品（当前唯一在用的）
~/.dsh/connect-auth/trae.json                    ← 插件真正读的凭据
```

我们需要的最小凭据字段（从 `defaultCredentialPath()` 与 `chatStream` 反推）：

```json
{
  "token": "<Cloud-IDE-JWT 的裸 token>",
  "deviceId": "<设备号，随请求头发送>",
  "appId": "<客户端 app_id>",
  "appVersionCode": "<版本号，上游按它判断客户端类型>",
  "gateway": "https://trae-api-cn.mchost.guru"
}
```

⚠️ 两个产品（Trae CN IDE / 已并入的 SOLO）的 token **互不通用**，拿错产品会换到
`4001/4023` 这类指不到根因的错误。当前只支持 **cn**。

## 3. 推理端点与请求头

```
POST {gateway}/api/agent/v3/llm_utils_chat
Authorization: Cloud-IDE-JWT <token>
x-ide-token: <token>
x-device-id: <deviceId>          # 有才带
Content-Type: application/json
```

注意：**不是** OpenAI 的 `/v1/chat/completions`，是 Trae 自己的 agent 接口。

请求体（参考实现 `chatStream`，逐字段照抄客户端抓包）：

```json
{
  "app_id": "<credential.appId>",
  "app_version_code": "<credential.appVersionCode>",
  "function": "<function 名>",
  "model_name": "<模型>",
  "messages": [...],
  "stream": true,
  "max_tokens": 123,
  "tools": [...],          // 有工具才带
  "tool_choice": "...",
  "custom_model": { ... }  // 带档位才带；config_source 必须是数字 1（字符串会被部分接受，档位失效）
}
```

## 4. 响应与转换

上游是 **SSE 事件流**（参考实现 `translate()`）：
- 按事件类型分发，正文增量 → `chat.completion.chunk`
- `finish_reason`：有工具调用时从 `stop` 改写为 `tool_calls`
- 上游可能先发 `error` 事件再发 `done`，也可能只发 `error` 就断流——**必须记下
  lastErrorHint，在没有 done 的兜底收尾时补一句**，否则客户端会把"说一半"当完整回答
- 工具调用：上游 `function_call` 形状 → 下游 OpenAI `function` 形状
- 正文清洗：**没带 tools 时**模型会自造 Trae 原生标记
  （`<|FunctionCallBegin|>…<|FunctionCallEnd|>`）漏进正文，需要 `sanitizeAgentResidue`

## 5. 移植到本项目的文件清单（预估）

沿用 `relay_protocols()` 架构，与 Kiro 同构：

| 文件 | 职责 | 预估行数 |
|---|---|---|
| `common/trae-auth.php` | 凭据解析/序列化、JWT 过期判定 | ~100 |
| `common/trae-upstream.php` | 私有 JSON 请求体构造（含 custom_model） | ~180 |
| `common/trae-stream.php` | SSE 事件 → OpenAI chunk、工具调用转换、正文清洗 | ~200（需拆） |
| `common/trae-catalog.php` | 模型目录（来自导出的 models.json 或静态兜底） | ~80 |
| `common/relay.php` | 登记 `'trae'`（auth=creds_json） | +8 |
| `common/proxy-upstream.php` / `proxy-stream-pipe.php` / `probe-source.php` | 分派分支 | 各 +5 |
| `api/admin-routes/trae.php` | `trae_creds_check` / `trae_probe` | ~90 |

前端不用改：面板的「粘贴凭据 JSON」模式（`source-modal-relay-creds-20261109.js`）
已经支持这类协议，只需在 `RelayCreds.META` 里加一项。

## 6. 拿到凭据后要先验证的三件事

1. ~~网关可达性~~ **已实测**（2026-11-09）：`trae-api-cn.mchost.guru` → HTTP 401、
   `api.trae.cn` → HTTP 404，两个域名都通，说明网络不是障碍，唯一缺的就是凭据。
2. **凭据有效性**：用 `/api/ide/v1/batch_get_detail_param` 打一枪（轻量、不烧额度），
   能拿到 200 与模型目录说明 token 有效。
3. **真实推理**：`/api/agent/v3/llm_utils_chat` 发 `hi`，看 SSE 能否解出正文。

## 7. 已知风险

- token 会过期，且**不能自动续期**（参考实现明确要求回桌面端重跑导出）。
  这意味着这个渠道本质上是「定期手工维护」的，不适合作为稳定主力。
- 上游按 `app_version_code` / `deviceId` 识别客户端，硬编码版本号一旦升级可能被拒。
- 工具调用格式与正文清洗逻辑较复杂，出问题时表现为"模型输出怪标记"或"空回合"，
  不是简单的报错，排查成本高。
