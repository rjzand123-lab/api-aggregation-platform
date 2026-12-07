---
kind: cross_cutting
name: Trae 扫码登录与签到
category: cross_cutting
scope:
    - 'internal/app/trae_*.go'
    - 'internal/httpsrv/admin-trae-login*.go'
source_files:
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
    - internal/app/relaycron_part3.go
    - internal/app/relaycron_state.go
    - internal/app/relaycron_collect.go
    - internal/app/relaycron_credits.go
    - internal/app/relaycron_checkin.go
    - internal/httpsrv/admin-trae-login.go
    - internal/httpsrv/admin-trae-login-util.go
    - internal/app/relaydevice_trae.go
---

## Trae 扫码登录与签到（2026-12-06 拆分后整理）

> 2026-12-06 把原本 706 行的 `trae_login.go`、254 行的 `trae_account.go`、
> 291 行的 `relaycron_part3.go`、257 行的 `admin-trae-login.go` 按职责拆分，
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

> **2026-12-06 删除 `traeSignDeviceProof`**：它是 ECDSA-P256-SHA256 的
> DeviceProof 签名函数，但全仓库**无任何调用点**。首次换 token 走 AuthCode
> 不需要签名，「刷新 token」流程至今未实现（`traeLoginState.PrivateKeyPEM`
> 只被写进凭据当 `devicePrivate` 存着，从未用于签名）。
> 删除理由：安全相关代码留着却没人调用，最容易演变成「有人以为它在生效」。
> 将来若实现刷新 token，按官方 `LBe()` 重写并端到端验证，比复活死代码安全。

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

- 2026-12-07（Go 去重批）：本文件涉及的源码仅发生「工具函数改调统一实现」的机械替换（Itoa / TruncRunes / BoolToIntVal / IntPtrOf / OrDefault / MaxInt），逻辑与行为未变；本卡结论已按代码复核。

- 2026-12-07：`internal/app/trae_claim.go` 删除零引用 `TraeClaimCheckin`（带账号维度的 `TraeClaimCheckinKeyed` 才是活入口）；签到流程未变。
- 2026-12-07：`internal/app/relaycron_part3.go` —— 订正注释/接入新实现；本卡结论已按代码复核。
- 2026-12-07：`internal/app/trae_login_flow.go` —— 订正注释/接入新实现；本卡结论已按代码复核。
- 2026-12-07：`internal/httpsrv/admin-trae-login-util.go` —— 订正注释/接入新实现；本卡结论已按代码复核。
- 2026-12-07：`internal/httpsrv/admin-trae-login.go` —— 订正注释/接入新实现；本卡结论已按代码复核。
