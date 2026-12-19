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
**选桌面端 `storage.json`（或同目录 `credential.json` / `models.json`；均为用户本机文件，不在本仓库）上传，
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
- 2026-12-15：核对三份文件与 `yqapi/sources.html`，结论全部成立，未改正文。实测行数 131 / 76 / 112（合计 319），职责划分与「依赖注入而不是读全局」的描述一致：`source-modal-relay-trae.js` 的 `bind` 里 `RelayTraeCred.create(...)` / `RelayTraeModels.create(...)` 是直接实例化、没有 `typeof` 兜底，所以「顺序反了面板会白屏」仍是硬约束。加载顺序实测为 `-credits.js`（87 行）→ `-cred.js`（88）→ `-models.js`（89）→ 总装（90），且都在 `source-modal-account-info-*`（91-99）之前。自 2026-12-12 建卡以来这三份文件没有任何提交，后端侧的 Trae 改动（模型目录、额度包解析）未触及本卡 range。
  **一处已知缺口（本轮新增记录）**：2026-12-15 起 `TraeCreditsResult` 多了 `Packages`（`internal/app/trae_probe_packs.go` 解析 `user_entitlement_pack_list`），额度包明细走的是**账号行**（`source-modal-account-info-sync.js` 读 `row.__credit.packages` → `RelayPkgList`）与列表页；而本面板顶部那行积分提示（`source-modal-relay-trae-credits.js` 的 `relay-trae-bill-tip`）只拼 `剩余 / 总额 / 已用` 三个数，不显示额度包构成。两处口径不同不是 bug 而是分工（顶部是「快速看一眼余额」），但改 Trae 积分展示时要清楚它们不是同一个渲染点。
