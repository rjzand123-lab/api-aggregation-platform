---
basis: 源码逐行核对（2026-12-26）
kind: business_term
name: API Key 访问控制与并发/TPM 限流
status: pending_verification
source_files:
    - internal/app/keyaccess.go
    - internal/app/migrate_keyaccess.go
    - internal/app/concurrency.go
    - internal/app/tpm.go
    - internal/httpsrv/keyaccess_fields.go
    - internal/httpsrv/keyaccess_routes.go
    - internal/httpsrv/v1access.go
    - internal/httpsrv/v1limits.go
---

## 阶段 7：API Key 访问控制与并发/TPM 限流

2026-12-26 阶段 7 落地。`client_keys` 新增 6 列（`ip_whitelist`/`ip_blacklist`/`allowed_models`/`allowed_sources`/`max_concurrent`/`tpm_limit`），默认空/0 = 不限，存量 Key 行为不变。

### 访问控制判定（`internal/app/keyaccess.go`）

- 纯函数、不做 I/O：`KeyAccessIP`（黑名单优先，白名单非空须命中；支持单 IP 与 CIDR；IP 解析失败时黑名单不误伤、白名单非空即拒）、`KeyAccessModel`（`allowed_models` 空则回退 `key_tiers` 既有语义；非空严格匹配，认原始名与去档位裸名）、`KeyAccessSource`（`allowed_sources` 空=不限，项为 `api_sources.id` 十进制串）、`KeyAccessSourceAllowedID`（选源层布尔包装）。
- `KeyAccessCheck` 顺序固定：IP 黑 → IP 白 → 模型 → 源；返回原因码（空串=放行）。
- 原因码常量：`KeyAccessIPBlocked="ip_blocked"`、`KeyAccessIPNotAllowed="ip_not_allowed"`、`KeyAccessModelForbidden="model_forbidden"`、`KeyAccessSourceForbidden="source_forbidden"`，对外即 `error.type`（登记见 `internal/httpsrv/errcodes.go` 403）。
- `KeyAccessList` 支持 JSON 数组与逗号/中文逗号/分号/空白分隔混写，去重复用 `uniqueStrings`。
- 迁移 `internal/app/migrate_keyaccess.go`：6 列均 `NOT NULL DEFAULT`（文本空串、整数 0）。

### 并发上限（`internal/app/concurrency.go`）

- 进程内 CAS 计数（键语义 `conc:key:<id>`），非 Redis、非 chan 信号量：上限每次现读 `client_keys.max_concurrent`，改完立即生效；`Acquire` / `AcquireKey` 返回幂等 `release`，超限返回无操作 release。
- `ConcurrencyLimitOf(c)` 导出给 httpsrv；`ConcurrencyInUse` 只读；`ResetConcurrency` 仅测试用。对外 `CodeConcurrencyLimit="concurrency_limit_exceeded"`（429）。

### TPM 上限（`internal/app/tpm.go`）

- Redis 分钟桶 `tpm:key:<id>:<minute>`（`200601021504`），TTL 120 秒，`INCRBY` 首次设 TTL；与 RPM 独立互不替代。
- `TPMExceeded(c)` 请求前只读判断（达上限 429，返回等待秒数）；`TPMAdd(keyID, startedAt, tokens)` 用量回写时累加，`startedAt` 取**请求开始时刻**；`TPMLimitOf` 导出。`tpm_limit=0` 不限，无兜底默认值；Redis 不可用放行（与 RPM 同策略）。对外 `CodeTPMLimit="tpm_limit_exceeded"`（429）。

### HTTP 层

- `internal/httpsrv/v1access.go`：`v1AccessIPDeny` / `v1AccessModelDeny` / `v1AccessSourceDeny` 写 403（`writeV1AccessError` / `writeV1AccessErrorShape` 按协议形状，`v1AccessMessage` 出文案与 type）。
- `internal/httpsrv/v1limits.go`：`v1ConcurrencyGate`（占名额并登记 release）/ `v1ConcurrencyRelease`（幂等）/ `v1TPMGate` / `v1TPMRecordUsage`（取 `v1RequestStartOf`）/ `v1InitReqStart` / `v1InitConcState`。
- `internal/httpsrv/keyaccess_fields.go`：`parseKeyAccessLimits`（并发/TPM 必须非负整数）、`normalizeKeyAccessList`、`keyAccessColumns`、`keyAccessInsertArgs` / `keyAccessUpdateSet` / `keyAccessPayload` / `mergeKeyAccessFields`。
- `internal/httpsrv/keyaccess_routes.go`：用户端 `userKeysKeyAccessGet/Update`（`WHERE id=? AND user_id=?`，改完 `CacheClear("keys")`）、管理端 `adminKeyAccessGet/Update`（`WHERE id=?`）；未提交字段保持原值。
- 路由：管理端 `key_access_get`/`key_access_update`（`adminkeys.go` 分发，`adminapi_handlers.go` 注册）；用户端同名路由在 `userapi_handlers.go` / `userapi_keys.go`。

```mermaid
flowchart TD
    A[/v1 请求] --> B[v1Auth 鉴权]
    B --> C[v1AccessIPDeny 黑→白]
    C --> D{路由}
    D --> E[v1ConcurrencyGate max_concurrent]
    E --> F[v1TPMGate tpm_limit]
    F --> G[模型/源访问控制]
    G --> H[上游调用]
    H --> I[v1TPMRecordUsage 回写]
    I --> J[defer v1ConcurrencyRelease]
```

源码：[keyaccess.go](file://internal/app/keyaccess.go)、[migrate_keyaccess.go](file://internal/app/migrate_keyaccess.go)、[concurrency.go](file://internal/app/concurrency.go)、[tpm.go](file://internal/app/tpm.go)、[keyaccess_fields.go](file://internal/httpsrv/keyaccess_fields.go)、[keyaccess_routes.go](file://internal/httpsrv/keyaccess_routes.go)、[v1access.go](file://internal/httpsrv/v1access.go)、[v1limits.go](file://internal/httpsrv/v1limits.go)
