---
kind: cross_cutting
name: Trae 扫码登录与签到
category: cross_cutting
scope:
    - 'internal/app/trae_*.go'
    - 'internal/httpsrv/admin-trae-login*.go'
source_files:
    - internal/app/trae_profile.go
    - internal/app/trae_refresh.go
    - internal/app/trae_refresh_contract.go
    - internal/app/trae_resolve.go
    - internal/app/trae_identity_fill.go
    - internal/app/trae_refresh_all.go
    - internal/app/trae_login.go
    - internal/app/trae_device.go
    - internal/app/trae_device_info.go
    - internal/app/trae_login_flow.go
    - internal/app/trae_login_poll.go
    - internal/app/trae_login_callback.go
    - internal/app/trae_login_region.go
    - internal/app/trae_account.go
    - internal/app/trae_account_util.go
    - internal/app/trae_checkin.go
    - internal/app/trae_claim.go
    - internal/app/relaycron.go
    - internal/app/relaycron_state.go
    - internal/app/relaycron_collect.go
    - internal/app/relaycron_credits.go
    - internal/app/relaycron_checkin.go
    - internal/httpsrv/admin-trae-login.go
    - internal/httpsrv/admin-trae-login-util.go
    - internal/app/relaydevice_trae.go
---

> 2026-12-19（二）：`relaycron_checkin.go` / `relaycron_credits.go` 在签到或定时刷新拿到余额 > 0 时调用 `RelayCreditsClearQuotaLock` 解除残留额度冷却。

> 2026-12-19：`relaycron_credits.go` 抽出 `relayCreditsSnapshot` 供实时复核复用，行为不变。

## Trae 扫码登录与签到（2026-12-06 拆分后整理）

> 2026-12-06 把原本 706 行的 `trae_login.go`、254 行的 `trae_account.go`、
> 291 行的 `relaycron.go`、257 行的 `admin-trae-login.go` 按职责拆分，
> 全部降到 200 行以内。**搬迁函数与原实现逐字一致**（用
> `git show d6a9cc0:<file>` 提取原函数体 diff 为空验证）。

### 文件分工

| 文件 | 职责 |
|---|---|
| `trae_login.go` | 类型与常量（`traeLoginState` / `traeLoginRegion`） |
| `trae_device.go` | 设备身份纯计算：机器码 / 16 位数字号 / ECDSA 密钥对 / PKCE |
| `trae_device_info.go` | DeviceInfo 组装（**安全相关**，字段名须逐字对齐官方） |
| `trae_login_flow.go` | 发起登录（`TraeLoginStart` / `TraeIDEVersion`） |
| `trae_login_poll.go` | 轮询登录状态 |
| `trae_login_callback.go` | 回调处理与换 token |
| `trae_account_util.go` | 基址 / 网关域名白名单 / 数值归一 / 错误构造 |
| `trae_checkin.go` | 签到状态查询 |
| `trae_claim.go` | 签到领取（含 9074/9095 换号重试） |
| `relaycron_state.go` | 账号状态行同步（首次发现建行 vs 每次同步纠偏） |
| `admin-trae-login-util.go` | `writeHTML` / 回调 HTML / `publicBaseURL` / `isPrivateHost` |

### 三条安全边界（改动时必读）

1. **`TraeGatewayAllowed`**：凭据里的账号网关必须是官方域名，否则拒绝。
   这是防 SSRF / 防凭据外泄的闸门，**不得放宽**。
2. **`isPrivateHost`**：内网地址判定，用于 `publicBaseURL` 防止回调地址被指到内网。
   50 行纯判定函数，逐字搬迁未改。
3. **`traeBuildDeviceInfo`**：DeviceInfo 字段名必须逐字对齐官方 `i()`，
   差一个字段或大小写会被服务端一致性校验拒绝。取值原则是**不编造**：
   取不到的系统信息留空（官方 `?? ""` 也是空），不填占位值。

> **2026-12-06 删除 `traeSignDeviceProof`，2026-12-11 重写并启用**：那次删除的
> 理由是「全仓库无调用点」。2026-12-11 实现了自动续期，签名重新需要，按官方
> 契约重写为 `trae_refresh_contract.go` 的 `traeSignDeviceProof`，并有了真实
> 调用点（新版 ExchangeToken 契约）。
>
> **教训**：删「无调用点的安全代码」是对的，但当时的判断前提是「刷新 token
> 流程至今未实现」——而这句话本身是错的（见下）。**没有调用点不等于不需要**，
> 也可能是「本该实现的功能一直缺着」。

### 自动续期（2026-12-11 新增，推翻旧结论）

**旧结论「Trae 官方不提供自动续期、过期只能重新登录」已被实测推翻。**

| 项 | 事实 |
|---|---|
| 旧版契约 | `POST {accountBase}/cloudide/api/v3/trae/oauth/ExchangeToken`，body `{ClientID, RefreshToken, ClientSecret:"-", UserID:""}`；**实测对生产账号全部 200** |
| 新版契约 | `/trae/api/v3/oauth/ExchangeToken`，强制 `DeviceProof`；签名消息是**六段换行拼接**（用空格会被回 20403，与密钥错表现相同） |
| 采用顺序 | **先旧版 → 失败再新版**（与官方客户端相反：旧版覆盖面更广，一条请求即可） |
| 过期字段 | 响应里是 `TokenExpireAt`（毫秒）。旧代码读的 `ExpiredAt` 上游**根本不返回** → 历史凭据 `expiresAtMs` 恒空 → 过期判定从未生效 |
| 刷新令牌 | **每次续期都会轮换**，必须写回；不写回则下次用旧值被拒（10101/20101） |

**入口收口**：所有链路（转发 / 积分 / 签到 / 探活 / 后台）都走
`TraeResolveCredential(plain, keyID)`，不要直接调 `TraeParseCredential`——
后者不续期，漏一处就是「某条链路还在用过期 token」。

**过期判定的兜底**：`traeCredentialExpired` 先看 `expiresAtMs`，没有则读
JWT 的 `exp`。两者都拿不到时**判定为「未过期」**（交上游裁决）——若返回
「需要续期」，每个请求都会触发一次续期请求，既慢又吃风控。

**无过期信息时 `TraeNeedsRefresh` 必须返回 false**，这是硬约束，有单测钉住。

### 账号昵称（2026-12-11 新增）

两处来源，按权威性：

1. **扫码回调的 `userInfo`**：JSON 字符串，经**两层** URL 编码（只解一层得
   乱码，实测过「昵称变成乱码」），字段 `UserID` / `ScreenName`。
2. **`POST {accountBase}/cloudide/api/v3/trae/GetUserInfo`**：body
   `{ReqSource:"IDE", IDEVersion}` + header `X-Cloudide-Token`，
   返回 `Result.UserID` / `Result.ScreenName`。
   **新版路径 `/trae/api/v3/oauth/GetUserInfo` 是 404**，只有旧版存在。

`TraeFillIdentity` 只在字段为空时写，已有值一律不动（上传凭据的 userId 更权威）。
`userId` 优先从 JWT 的 `data.id` 白嫖，不发请求。

### 签到换号重试（9074/9095）

只有「号已用过」（9074/9095）才换新号重试；1001（认证失败）/ 9004（参数错）
换号也没用，直接返回失败。换号成功后把新号**写回设备覆盖档**
（`traePersistCheckinDevice`），否则下次又拿当天已用过的号去撞，
每次都要先失败一轮。

### RelayCronRun 的两个阶段

`RelayCronRun` 原本 206 行单函数，按阶段抽出：

1. **收集阶段**：遍历源与账号，同步状态行（`relayCronSyncAccountState`），
   生成 `creditTasks` / `checkinTasks` 两类任务
2. **执行阶段**：分别跑积分刷新与签到

关键约束：**源已停用时只跳过积分刷新，签到照做**——积分是展示用，
签到是收益动作，停了就是真金白银的损失。

## 复核记录
- 2026-12-12：核对 `internal/app/trae_refresh.go`、`trae_refresh_contract.go`（traeSignDeviceProof 已启用、六段换行签名消息）、`trae_resolve.go`（TraeResolveCredential L24 收口）、`trae.go`（traeCredentialExpired L75、TraeCredentialError L86）、`trae_claim.go`（9074/9095 换号重试）等 5 个源文件。自动续期（旧版先试→新版带 DeviceProof、TokenExpireAt 毫秒、refreshToken 轮换写回、无过期信息判未过期）、签到换号重试、三条安全边界（TraeGatewayAllowed/isPrivateHost/traeBuildDeviceInfo）等断言全部与代码一致。结论与代码一致，未改动。

- 2026-12-07（Go 去重批）：本文件涉及的源码仅发生「工具函数改调统一实现」的机械替换（Itoa / TruncRunes / BoolToIntVal / IntPtrOf / OrDefault / MaxInt），逻辑与行为未变；本卡结论已按代码复核。

- 2026-12-07：`internal/app/trae_claim.go` 删除零引用 `TraeClaimCheckin`（带账号维度的 `TraeClaimCheckinKeyed` 才是活入口）；签到流程未变。
- 2026-12-07：`internal/app/relaycron.go` —— 订正注释/接入新实现；本卡结论已按代码复核。
- 2026-12-07：`internal/app/trae_login_flow.go` —— 订正注释/接入新实现；本卡结论已按代码复核。
- 2026-12-07：`internal/httpsrv/admin-trae-login-util.go` —— 订正注释/接入新实现；本卡结论已按代码复核。
- 2026-12-07：`internal/httpsrv/admin-trae-login.go` —— 订正注释/接入新实现；本卡结论已按代码复核。


> **2026-12-19 已复核**：本轮安全/开关冲突修复涉及本卡引用的源文件；结论与行号已按当前代码复核，未改变本卡原有结论。

> 2026-12-19（每账号完整设备参数）：新增 `internal/app/trae_profile.go`，按账号稳定派生设备档案（设备类型/品牌/CPU/系统/型号/设备名）；聊天、模型目录、额度、倍率、签到统一走 `traeIdentityHeaders` 携带同一套设备参数；聊天设备号默认改用登录设备号（后台覆盖档优先，无合法设备号时回退账号派生）；重新扫码/更新凭据后清除该账号旧设备覆盖档；登录与续期的 DeviceInfo 写入同一档案，UA 统一 `Trae/<构建号>`；后台 `relay_device_get` 对 Trae 额外返回实际发送参数（白名单，不含 token/私钥），设备弹窗逐项展示并折叠登录设备信息。本卡其余结论不变。

> **2026-12-19 复核（停用仍签到 + 账号级固定出口）**：本轮新增账号专属代理出口（按账号分配 mihomo 出口节点、专属本地监听端口）与停用账号仍进签到列表并继续自动签到的逻辑；本卡结论未受影响。
