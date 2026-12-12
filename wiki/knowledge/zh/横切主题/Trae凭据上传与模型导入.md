---
kind: cross_cutting
name: Trae 凭据上传与模型导入
category: cross_cutting
scope:
    - 'static/js/source-modal-relay-trae*.js'
source_files:
    - static/js/source-modal-relay-trae.js
    - static/js/source-modal-relay-trae-cred.js
    - static/js/source-modal-relay-trae-models.js
    - yqapi/sources.html
---

## Trae 凭据上传与模型导入（`source-modal-relay-trae*.js`，2026-12-07 拆出两份）

API 源弹窗「反代接口 → Trae 协议」面板里，用户最关心的一步：
**选桌面端 `storage.json`（或同目录 `credential.json` / `models.json`）上传，
服务端解密 `dGMF` 信封并归一成最小凭据 JSON**，自动写进共享凭据框。

### 三份文件的职责

| 文件 | 职责 |
|---|---|
| `source-modal-relay-trae-cred.js` | 凭据：上传 `storage.json` → `trae_cred_parse`、粘贴解析、账号摘要提示、按 userId 覆盖同账号行 |
| `source-modal-relay-trae-models.js` | 模型列表（含档位）导入 + 诊断提示拼接 |
| `source-modal-relay-trae.js` | 总装：`topHtml`/`opsHtml`、依赖注入并绑定各分片、扫码登录、`showTip`/`showBill`/`needCred` |

拆分的理由是**凭据解析与模型导入是两条独立的用户动作**：前者产出「用哪个账号」，
后者产出「能用哪些模型」。此前塞在同一个 259 行文件里，改模型诊断必须翻过整段凭据逻辑。

### 依赖注入而不是读全局

沿用项目已有的 `RelayTraeOps.bind({ call, currentCred, ctx, needCred, showTip, showBill })`
做法：分片模块不直接引用总装里的闭包变量，由总装在 `bind` 时注入。
好处是分片可以被单独测试，也不会在加载阶段就去读还没定义的全局。

### 加载顺序

`yqapi/sources.html` 中 **cred → models → 总装**，都在 `-credits.js` 之后、
`source-modal-account-info-*` 之前。总装在 `bind` 里直接实例化前两份，
顺序反了面板会白屏（`RelayTraeCred is not defined`）。

### 安全约束（改动时必须保留）

- 不回显 token 原文，只显示账号 / 用户ID / 过期时间
- 上传的文件不落盘：前端 `FormData` 上传 → 服务端解密后仅返回归一凭据
- Trae token 是 JWT；官方 `ExchangeToken` 续期可用（2026-12-11 起由 `TraeResolveCredential` 自动续期并轮换 refreshToken，见「Trae 扫码登录与签到」）。只有凭据里没有 refreshToken 时才需重登录并重新上传

## 复核记录

- 2026-12-12：核对 `internal/app/trae.go`（`traeCredentialExpired` L75、`TraeCredentialError` L86 已纠正「官方不提供自动续期」）、`trae_refresh_contract.go`、`trae_refresh_all.go`、`trae_resolve.go` 等 5 个源文件。原写「官方不自动续期，过期只能重新登录」，实际 2026-12-11 已实现自动续期（`TraeResolveCredential` 先续期再判定，无 refreshToken 才算死路），已改。
