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
| `trae_device_info.go` | DeviceInfo 组装与 DeviceProof 签名（**安全相关**） |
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
3. **`traeSignDeviceProof`**：DeviceProof 签名，必须与官方 `LBe()` 完全一致。
   注意：**当前全仓库无调用点**（只有注释引用），属死代码候选，
   删除需单独确认——它可能留给「刷新 token」路径使用。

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
