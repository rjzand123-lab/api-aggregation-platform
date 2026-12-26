# 阶段 11：插件、SDK 与开放扩展 — 详细实施文档

> 依据：`docs/plan/aiapigo-implementation-plan.md` 3.17、第二章「模块化单体 + 受控插件机制」、第九章「阶段 11」、第十章。
> 前置：阶段 2（协议注册表）、阶段 3（供应商/渠道/账号接口）、阶段 6（计费与账本）、阶段 7（RBAC 与授权）、阶段 8（告警通道）、阶段 9（Worker 任务中心）、阶段 10（多实例、配置同步、健康检查）。
> 项目根：`/www/wwwroot/api.yiqion.cn`（Go 1.27，当前零外部依赖）。
> 性质：实施文档。

---

## 1. 目标与范围

### 1.1 目标

建立**受控的扩展机制**：内部适配器可注册；外部插件以独立进程运行，通过 HTTP（默认）/gRPC（可选，需依赖审批）与宿主通信；插件具备身份认证、权限范围、接口版本、超时、错误隔离、调用日志、能力声明、兼容性检查与禁用/卸载能力；**插件不能直接访问核心数据库，也不能绕过核心计费、安全和权限逻辑**。

### 1.2 范围（本阶段做）

| 编号 | 事项 | 对应计划任务 | 说明 |
|---|---|---|---|
| S11.1 | 内部适配器注册机制 | 1 | 现有协议/供应商/通知等扩展点在 `internal/ext` 统一接口下注册；内置实现与外部插件走同一调用契约 |
| S11.2 | 插件接口规范 | 2 | Manifest + 调用协议 v1 + 能力（capability）与动作（action）定义 |
| S11.3 | 插件版本 | 3 | `api_version` 主版本兼容、插件 SemVer、宿主版本约束；不兼容拒绝启用 |
| S11.4 | 插件认证 | 4 | 宿主机与插件双向认证：HTTPS + HMAC 签名（时间戳 + nonce + 请求摘要）或 mTLS；插件凭据加密存储、可轮换 |
| S11.5 | 插件权限 | 5 | Scope 白名单 + 管理端审批；按调用点强制校验；RBAC 权限键 `plugins.read/plugins.operate` |
| S11.6 | HTTP/gRPC 调用 | 6 | 默认 HTTP+JSON（标准库）；gRPC 作为可选传输，引入依赖需主代理批准 |
| S11.7 | 插件超时 | 7 | 按能力/动作配置连接、首字节、总时长；context 取消透传；超时计入熔断 |
| S11.8 | 插件错误隔离 | 8 | 并发隔离、熔断与半开、响应限制、panic 隔离、按调用点定义失败降级 |
| S11.9 | 插件日志 | 9 | `plugin_calls` 元数据日志 + 脱敏摘要；不默认记录请求/响应原文；保留期与清理任务 |
| S11.10 | 插件禁用/卸载 | 10 | 管理端即时启停、卸载清除凭据；禁用后调用立即拒绝（≤2s 多实例生效） |
| S11.11 | SDK 设计 | 11 | `sdk/go` 独立模块：插件服务端脚手架、签名校验、能力 handler、错误码 |
| S11.12 | 外部开发文档 | 12 | `docs/plugins/`：协议、Manifest、安全、SDK、兼容性、测试、发布约束 |
| S11.13 | 示例插件 | 13 | 至少两个外部示例：告警通知（notifier）、只读导出（exporter） |
| S11.14 | 插件兼容性测试 | 14 | 契约测试、版本矩阵、超时/错误/禁用/越权注入、SDK 自测 |

### 1.3 不在本阶段范围

- 插件市场/在线分发平台、插件计费分成（后续）。
- 动态加载 Go 原生 `plugin`（明确禁止）。
- 让插件直接操作核心数据库或接管主请求链路的全部逻辑；插件只能实现宿主暴露的受控能力。
- 自定义前端页面/脚本注入宿主管理端（后续单独评审）。

### 1.4 依赖

- 阶段 9：Worker 任务中心（插件健康检查、日志清理、告警任务）。
- 阶段 10：配置版本与跨实例失效（插件启停/凭据轮换多实例 ≤2s 生效）、健康检查模型。
- 阶段 6：计费上限与账本接口（计价插件结果必须经核心校验）。
- 阶段 7：RBAC 权限键与操作审计。
- 阶段 2/3：协议与供应商注册表、适配器接口（外部协议/供应商插件通过桥接实现同一接口）。
- 阶段 8：告警通道模型（notifier 插件作为通道之一）。

---

## 2. 现状审计结论（本阶段必须解决）

| 编号 | 问题 | 证据 | 本阶段处理 |
|---|---|---|---|
| A1 | 无插件机制，协议/供应商/通知/风控/导出全部硬编码在 `internal/app` 中 | `internal/app/upstream.go`（11 协议构建 switch）、`internal/app/selector.go`、`internal/app/risk`、通知缺失（阶段 8 前 `payload_alert` 恒 nil） | S11.1/S11.2：统一扩展点契约与注册表 |
| A2 | 无独立进程扩展能力，新增适配器需改核心代码并重新发版 | `internal/app/upstream.go:137-271`（阶段 2 前为 11 协议大 switch） | S11.2/S11.6：外部插件 HTTP 协议 |
| A3 | 无插件身份、权限、超时、错误隔离、调用日志、禁用卸载 | 全仓无 plugin 相关包/表 | S11.4~S11.10 |
| A4 | 无 SDK 与外部开发文档 | `docs/` 仅计划与运维类文档；`sdk/` 不存在 | S11.11~S11.13 |
| A5 | 无插件兼容性/契约测试 | 全仓无 | S11.14 |
| A6 | 安全边界：插件若拿到配置或数据库连接将可绕过计费与风控 | 当前单进程内所有逻辑共享 `App` | 设计约束：插件独立进程、不发放 DB 凭据、按最小数据范围调用、核心校验不可绕过 |

---

## 3. 任务清单（可交付 / 可验收）

| 任务 | 交付物 | 验收 | 依赖 |
|---|---|---|---|
| T11.1 | `internal/ext`：Extension、Capability 接口与注册表；内置实现登记为 `origin=internal` | 现有协议/供应商注册改为经 `ext` 查询；无行为变化；注册重复 panic | 阶段 2/3 |
| T11.2 | Manifest 规范与解析校验：`api_version`、`name`、`version`、`capabilities`、`scopes_requested`、`timeouts_ms`、`min_host_version` | 非法 manifest（缺字段、未知能力、版本非法、超时越界）被拒 | — |
| T11.3 | 版本兼容检查：宿主支持的 `api_version` 列表；SemVer 约束；不兼容插件不可启用 | 版本矩阵测试 | T11.2 |
| T11.4 | 插件凭据：生成、加密保存（复用 `crypt.go` AES-256-GCM）、轮换、HMAC 签名与校验（防重放 nonce） | 签名/篡改/过期/重放测试 | — |
| T11.5 | Scope 权限模型与调用点强制校验；管理端审批（manifest 请求 scope ∩ 管理员批准） | 越权调用被拒并有审计；scope 不可自扩 | 阶段 7 |
| T11.6 | HTTP 插件客户端（连接/首字节/总时长、响应大小、JSON 深度、并发信号量） | 超时/超大响应/慢插件/并发上限测试 | — |
| T11.7 | 熔断与错误隔离：连续失败打开、半开探测、按调用点 fail-open/fail-closed 策略 | 插件不可用不拖垮核心；策略表测试 | T11.6 |
| T11.8 | `plugin_calls` 日志与脱敏摘要、采样、保留期清理（Worker 任务） | 不出现密钥/用户内容原文；日志可查 | 阶段 9 |
| T11.9 | 管理端插件接口：`plugins`、`plugin_fetch_manifest`、`plugin_save`、`plugin_toggle`、`plugin_test`、`plugin_rotate_secret`、`plugin_uninstall`、`plugin_calls`；全部写操作有审计 | 路由登记到模块注册表；越权/RBAC 测试 | 阶段 9,11.9 |
| T11.10 | 外部调用点接入：notifier（告警）、exporter（导出）、risk.augment（风控增强）、billing.pricing（受限计价）、protocol/provider 桥接 | 每个调用点有失败降级与核心校验测试 | 阶段 2/3/6/8 |
| T11.11 | `sdk/go` 独立模块：`Serve`、manifest 声明、签名校验、handler 注册、请求 ID、优雅退出 | SDK 单测；示例插件构建运行 | — |
| T11.12 | 示例插件：`examples/plugins/notifier-webhook`、`examples/plugins/exporter-jsonl`（或等价） | 启动后完成一次真实调用；禁用后停止 | T11.11 |
| T11.13 | 外部开发文档 `docs/plugins/*` 与示例 docker/启动说明 | 文档链接检查通过；外部开发者按文档可跑通示例 | T11.11,T11.12 |
| T11.14 | 插件兼容性与安全测试集：契约测试套件（SDK + 示例 + 宿主） | 测试矩阵全部通过并纳入 CI/验收脚本 | T11.1~T11.13 |

---

## 4. 关键设计

### 4.1 设计原则与不可逾越的安全边界

1. **默认不启用**：配置 `plugins.enabled=false`（或逐插件 `enabled`）；启用需管理员显式操作并写审计。
2. **独立进程**：插件通过 HTTP（默认，HTTPS）调用；宿主不向插件发放 MySQL/Redis 凭据；部署文档明确插件容器/进程不得挂载宿主配置与 `.keys/`。
3. **核心不可绕过**：
   - 计费：插件只能返回「价格组成/倍率建议」，最终金额由核心按上限、下限、阶段 6 的整数分规则计算并写账本；插件结果不能为负、不能超过配置封顶（默认 `max_multiplier=5`）；插件失败回退核心定价并告警。
   - 风控：`risk.augment` 只能返回额外拒绝/风险分/脱敏建议，不能返回「允许覆盖核心拒绝」；核心风控、黑名单、内容审核始终先执行且结果不可被插件改变。
   - 权限：宿主按 scope 白名单取数，插件无法读取未授权字段；所有插件调用记录包含调用者/请求 ID/插件 ID。
   - 协议/供应商：外部插件通过桥接实现阶段 2/3 的接口，但认证参数只按 scope 下发、仅在内存中保留、禁止落盘与日志；返回结果经宿主校验后进入统一流水线，计费/限流/审计仍在宿主完成。
4. **最小数据**：调用载荷按能力定义最小字段集；导出类只提供只读数据集且分页；默认不传用户名、邮箱、客户端 Key 明文、密码哈希；用户内容仅在必要能力中传递，并可按配置脱敏。
5. **默认 HTTP/JSON**：项目当前零外部依赖；gRPC 支持作为可选传输（`google.golang.org/grpc` 依赖需主代理批准后引入）；未批准前只实现 HTTP+JSON。
6. **不使用 Go 原生 `plugin`**（Windows/版本耦合/崩溃隔离差）。

### 4.2 扩展点与接口（`internal/ext`）

```go
package ext

type Origin string // "internal" | "external"

type Descriptor struct {
    Name        string
    Version     string
    APIVersion  string // 宿主调用协议版本，当前 "v1"
    Capabilities []Capability
}

type Capability struct {
    Type     string   // notifier | exporter | risk.augment | billing.pricing | protocol.adapter | provider.adapter | ops.action
    Actions  []string
    Scopes   []string
    TimeoutMS int
}

// 各能力有自己的强类型接口（宿主定义，插件通过 RPC 桥接实现）
type Notifier interface {
    Send(ctx context.Context, ev AlertEvent) error
}
type Exporter interface {
    Export(ctx context.Context, req ExportRequest) (ExportResult, error)
}
type RiskAugment interface {
    Evaluate(ctx context.Context, in RiskInput) (RiskVerdict, error) // 只能 deny / score / redact
}
type PricingPlugin interface {
    Quote(ctx context.Context, in PricingInput) (PricingQuote, error) // 核心再次校验与封顶
}
```

- 内部插件：编译进二进制，通过 `init()` 在单一登记文件注册（`internal/app/ext_internal.go`），`origin=internal`。
- 外部插件：`PluginBridge` 实现同一接口，将调用序列化为 HTTP 请求；注册时以 `ext.RegisterExternal(desc, bridge)` 加入同一注册表，管理端禁用时从可用集合移除。
- 调用方只依赖 `ext` 接口，不区分来源；外部插件不可用/禁用时，调用方按调用点降级策略处理。

### 4.3 插件 Manifest 与调用协议 v1

Manifest（插件通过 `GET <endpoint>/.well-known/aiapigo-plugin.json` 暴露；管理端保存时固定快照并校验）：

```json
{
  "api_version": "v1",
  "name": "example-notifier",
  "version": "1.0.0",
  "min_host_version": "1.0.0",
  "capabilities": [
    {
      "type": "notifier",
      "actions": ["send"],
      "endpoint": "/v1/send",
      "timeout_ms": 3000,
      "scopes_requested": ["alert.send"]
    }
  ]
}
```

- `api_version`：主版本必须为宿主支持的版本（当前仅 `v1`）；后续升级仅以主版本递增并在一段时间内双版本支持。
- `version`：插件 SemVer（`major.minor.patch`）；`min_host_version` 与宿主构建版本比对（阶段 1 构建身份）。
- 管理端保存时校验：名称 `^[a-z0-9][a-z0-9-]{1,63}$`；能力在允许列表；每个动作路径以 `/` 开头、不得含 `..`；`scopes_requested` ⊆ 宿主支持的 scope 集合且 ⊆ 管理员批准集合；`timeout_ms` 在宿主上下限内（默认 100ms~30s）；不合法直接拒绝登记。

调用请求（宿主 → 插件）：

```
POST <endpoint><action-path>  (HTTPS，默认；仅测试环境允许 http://127.0.0.1)
Headers:
  Content-Type: application/json
  X-Aiapigo-Plugin: <name>
  X-Aiapigo-API-Version: v1
  X-Aiapigo-Call-ID: <uuid>            // 日志对齐
  X-Aiapigo-Request-ID: <宿主请求 ID>
  X-Aiapigo-Timestamp: <unix秒>
  X-Aiapigo-Nonce: <16B hex>
  X-Aiapigo-Signature: hex(HMAC-SHA256(plugin_secret, timestamp+"\n"+nonce+"\n"+call_id+"\n"+sha256(body)))
Body: {"api_version":"v1","call_id":"...","capability":"notifier","action":"send","deadline_ms":3000,"payload":{...}}
Response: {"ok":true,"result":{...}} 或 {"ok":false,"error":{"code":"...","message":"...","retryable":true}}
```

- 插件验签：校验时间窗（默认 ±5 分钟）、nonce 去重（插件侧或宿主记录）、body 哈希；宿主侧对插件回调（若未来开放）同样使用请求签名 + 插件 token。
- 响应校验：HTTP 200 且 `ok=true` 才视为成功；`error.retryable` 决定是否允许重试；响应体上限 256KB（导出一类的流式/分页结果另行定义）、JSON 深度上限 16、未知字段忽略。
- 超时：`deadline_ms` 取该能力配置与宿主全局上限的较小值；宿主用 `context.WithTimeout`，超时取消请求并记 `timeout`；连接/首字节/总时长都受控。

### 4.4 数据表（`migrate_plugins.go` 新增）

`plugins`：

| 列 | 说明 |
|---|---|
| `id` | PK |
| `name` | 唯一，插件名 |
| `version` / `api_version` | 保存时快照 |
| `endpoint` | 基地址（HTTPS；校验规则见 4.6） |
| `transport` | `http` / `grpc`（v1 默认 http） |
| `secret_ciphertext` | 插件共享密钥密文（AES-256-GCM，复用 `crypt.go`）；仅生成/轮换时显示一次 |
| `key_id` | 密钥版本，轮换时递增 |
| `manifest_json` | Manifest 快照 |
| `scopes_approved_json` | 管理员批准的 scope 集合 |
| `enabled` | 启停 |
| `health_status` / `last_health_at` / `last_error` | 健康状态（健康任务刷新） |
| `created_at` / `updated_at` / `disabled_at` | 时间 |

`plugin_calls`（调用日志，保留 30 天，由 Worker 清理）：

| 列 | 说明 |
|---|---|
| `id` | PK |
| `plugin_id` / `plugin_name` | 插件 |
| `capability` / `action` | 调用点 |
| `call_id` / `request_id` | 对齐宿主请求 |
| `status` | `ok` / `error` / `timeout` / `rejected`（熔断/越权）/ `canceled` |
| `duration_ms` | 耗时 |
| `error_code` / `error_summary` | 截断、脱敏 |
| `bytes_in` / `bytes_out` | 载荷大小 |
| `created_at` | 时间；索引 `(plugin_id, created_at)`、`(request_id)` |

- 不存请求/响应原文；排障所需的摘要字段显式脱敏后写入（如告警级别、事件类型、导出条数）。
- 可选管理端调试模式（默认关闭）：记录截断后的载荷摘要 30 分钟，需管理员显式开启并写审计，脱敏规则强制生效（密钥字段名/模式一律打码）。

### 4.5 Scope 定义（初版）

| Scope | 允许的能力/数据 | 典型用途 |
|---|---|---|
| `alert.send` | 接收告警事件摘要（级别、类型、时间、对象 ID、脱敏消息） | 通知插件 |
| `export.read` | 通过导出任务读取指定只读数据集（分页；不含 Key 明文/密码哈希/凭据） | 数据导出 |
| `risk.augment` | 提交风控输入的最小特征（用户 ID、IP、模型、内容摘要；原文按配置）并返回附加判定 | 风控扩展 |
| `billing.pricing` | 接收计费输入（模型、token 用量、渠道、用户等级）并返回价格组成建议 | 自定义计价 |
| `provider.credential.use` | 接收某供应商凭据（内存中短时使用，禁止持久化/记录）并完成上游请求构建/调用 | 新供应商协议 |
| `protocol.convert` | 接收标准化请求/响应摘要并返回转换结果（不含凭据） | 新协议适配 |
| `ops.action` | 接收运维动作参数并返回建议/执行结果（仅限白名单动作） | 运营自动化 |

- 新 scope 必须走代码评审并在 `internal/ext/scopes.go` 登记白名单；管理端只能批准插件 manifest 请求的子集，且默认不勾选。
- 每次调用前按「插件已启用 + 能力存在 + action 已声明 + scope 已批准」四项校验；任一失败记 `rejected` 并返回拒绝，不调用外部。

### 4.6 插件生命周期与管理端

1. **注册**：管理员填名称与 endpoint → 宿主拉取 manifest（或管理员粘贴 manifest）→ 校验（4.3）+ endpoint 安全校验（仅 https；禁止 userinfo、localhost/link-local/元数据地址 169.254.169.254；私网地址需显式 `allow_private=true`；解析后校验实际 IP 防 DNS 重绑定）→ 生成共享密钥（显示一次）+ `key_id=1` → 保存 `enabled=0`。
2. **审批与启用**：管理员选择批准 scope（默认空，从请求集合勾选）；启用前必须通过 `plugin_test`：健康探测 + 每个启用能力的契约冒烟调用（使用宿主合成的无敏感测试载荷）。
3. **健康检查**：阶段 9 Worker 任务 `plugin_health`（默认每 60s）探测各启用插件（manifest 中的健康路径或 scope 允许的 ping 动作），连续失败标记 `unhealthy` 并按调用点策略降级；`unhealthy` 不自动禁用，但触发告警。
4. **调用**：按调用点走 `PluginBridge`，带 scope/超时/熔断/日志。
5. **禁用**：管理端 `plugin_toggle(enabled=false)` → 写库 + bump 插件状态版本（Redis）→ 各实例 ≤2s 停止调用；进行中请求按 context 完成或取消；禁用不删除配置。
6. **轮换密钥**：`plugin_rotate_secret` 支持新旧密钥并存窗口（插件需同时接受旧 key 直到窗口结束；默认 24h），窗口后旧 key 失效；期间调用使用新 key。
7. **卸载**：`plugin_uninstall` 先禁用，再删除凭据与记录（审计保留），保留历史 `plugin_calls`（按保留期清理）。卸载操作需二次确认。
8. **多实例一致性**：启用状态/凭据/scope 变更写库后 bump `plugin:ver`（Redis），各 API/Worker 实例轮询（阶段 10 缓存机制）≤2s 生效。

### 4.7 调用点与失败降级策略

| 调用点 | 触发 | 超时默认 | 失败策略 | 核心保障 |
|---|---|---|---|---|
| notifier `send` | 阶段 8/9 告警任务异步发送 | 3s | fail-open：告警保留在事件源，按 Worker 重试/其它通道兜底 | 告警事件不可丢；重复发送可接受（幂等键：事件 ID + 通道） |
| exporter | 管理端手动的导出任务（Worker 执行） | 30s/批 | 任务失败可重试；结果文件不放插件侧持久化 | 只读数据；不含敏感字段；审计导出操作 |
| risk.augment | 请求前（可选启用） | 200ms | 默认 fail-open（核心风控仍生效，告警记录）；可配置 fail-closed | 只能追加拒绝；核心规则不可绕过 |
| billing.pricing | 计费计算 | 100ms | 失败回退核心定价并告警；绝不默认免费 | 核心上下限校验与整数分规则；账本由核心写 |
| protocol/provider.adapter | 请求流水线（对外部协议/供应商） | 按阶段 2/4 超时 | 失败按现有 failover 切源；无备源则请求失败 | 计费/限流/审计/上下文预算仍由宿主执行 |
| ops.action | 管理端运维操作 | 5s | 操作失败返回明确错误；不自动重试非幂等动作 | RBAC + 审计 + 参数校验 |

- 熔断：同一插件连续失败 5 次/30s 打开 30s，半开单探针成功恢复；熔断期间直接返回 `rejected`，不发起网络请求；熔断状态变化打点并告警。
- 并发隔离：每个插件全局并发上限（默认 16）与每能力上限（默认 8），超出排队或拒绝（不阻塞核心请求线程池）；排队时间计入超时。
- 隔离保证：所有外部调用发生在独立 goroutine + context 中，panic 由宿主 recover；外部调用不持有数据库事务与锁。

### 4.8 SDK（`sdk/go`，独立 Go 模块）

```go
// sdk/go/plugin
srv := plugin.New(plugin.Manifest{...})       // 校验 manifest
srv.Handle("notifier", "send", func(ctx context.Context, raw json.RawMessage) (any, error) { ... })
srv.Handle("exporter", "export", ...)
srv.Signature(plugin.HMACVerifier{SecretProvider: ...}) // 验签 + 时间窗 + nonce
srv.ListenAndServe(":9443", tlsCfg)           // 优雅关闭、请求体限制、panic 隔离
```

- 提供：Manifest 生成/校验、签名验证中间件、nonce 去重（内存/可插拔）、请求解析、错误码映射、请求 ID 透传、健康端点 `/-/health`、优雅关闭、结构化日志（脱敏辅助函数）。
- 认证密钥通过环境变量或文件注入（0600），SDK 不负责密钥持久化。
- SDK 与宿主共享 API 版本契约测试（同一套 JSON 样本），避免两端漂移。
- 示例插件使用 SDK，提供 Dockerfile 与运行说明；默认本地 127.0.0.1 + 自签 TLS 用于演示，生产要求可信证书或 mTLS。

### 4.9 外部开发文档（`docs/plugins/`）

- `README.md`：概念、安全边界、适用/不适用场景。
- `protocol.md`：调用协议 v1、签名算法、错误码、超时与重试语义、分页/流式约定。
- `manifest.md`：字段定义、版本与兼容规则。
- `security.md`：scope 说明、凭据处理、日志脱敏、网络要求、审计。
- `sdk.md`：Go SDK 使用与构建示例。
- `compatibility.md`：宿主版本矩阵、API 版本升级策略、契约测试运行方法。
- `testing.md`：如何在本地用宿主测试模式联调（不连生产库）。

---

## 5. 流程改造点与现有代码边界

| 现有位置 | 改造 | 边界 |
|---|---|---|
| `internal/app/upstream.go` 等协议构建/响应解析 | 经阶段 2 注册表调用；外部协议插件通过 `PluginBridge` 注册为 adaptor | 宿主流水线、计费、限流、错误映射不变；插件只做参数构建/响应转换 |
| `internal/app/selector.go`、供应商/账号相关代码 | 外部供应商插件实现阶段 3 接口；宿主仍负责选源、粘性、冷却、租约 | 不把核心调度交给插件 |
| `internal/app/risk` / `risk_preflight.go` | 新增 `risk.augment` 调用点（核心判定之后） | 只能追加 deny，不能覆盖核心 allow/deny |
| 计费入口（阶段 6 `billing*`） | 新增受限 `billing.pricing` 调用点 | 核心规则与账本写入不可变；插件输出经上下限校验 |
| 阶段 8 告警通道 | notifier 作为通道之一接入 `alert_dispatch` Worker 任务 | 通道失败不影响其他通道；去重键保持 |
| 阶段 9 管理端模块注册表 | 新增 `plugins` 域模块，权限键 `plugins.read`/`plugins.operate`，写操作审计 | 路由命名沿用 snake_case；不新增二级分发 |
| 阶段 9 Worker 注册表 | 新增 `plugin_health`、`plugin_calls_cleanup`、`plugin_secret_rotate`（到期清理旧 key） | 复用现有任务框架与超时/重试 |
| 配置 schema（阶段 9） | 新增分组 `plugins`：总开关、默认超时、并发上限、响应大小、熔断参数 | 全部有默认值与范围校验 |
| `internal/redisclient`（阶段 10） | 可选：nonce/熔断共享状态（v1 可进程内） | 多实例熔断状态可接受非全局一致，记录说明 |

**明确不做**：不把插件目录挂载到宿主进程内、不向插件传 `a.Cfg`/`a.DB`/`a.Redis`、不提供任意 SQL/内部函数调用接口、不允许插件注册新的管理端 HTTP 路由到宿主（避免前端绕过权限与审计）。

---

## 6. 测试清单与验收标准

### 6.1 单元测试

- Manifest 解析/校验：合法、缺字段、未知能力、非法版本、非法 endpoint、scope 超集、timeout 越界、`..` 路径。
- 签名：正确签名通过；篡改 body/timestamp/nonce 失败；过期时间窗失败；nonce 重放失败。
- 凭据：加密写入后不可见明文；轮换窗口新旧 key 均通过、窗口后旧 key 失败；卸载后凭据清零。
- 客户端：连接/首字节/总时长超时；响应超限截断并报错；非 JSON/畸形 JSON；大响应拒绝；并发上限排队/拒绝。
- 熔断：连续失败打开、半开探测、成功关闭；不同插件互不影响。
- 调用点安全：`billing.pricing` 返回负数/超上限/非整数被核心拒绝或封顶；`risk.augment` 返回 allow 不能覆盖核心 deny；导出数据集不含敏感字段。
- 权限：未批准 scope、未声明 action、禁用插件、未知插件 → 拒绝且记 `rejected`。
- 管理端接口：鉴权、RBAC（无 `plugins.operate` 拒绝）、CSRF、审计覆盖、敏感密钥仅创建/轮换响应出现一次。

### 6.2 集成与契约测试

- 契约套件（宿主 + SDK）：对每个内置示例插件跑：健康探测、成功调用、错误返回、超时（插件 sleep > timeout）、超大响应、非 200、断连。
- 示例 notifier 端到端：触发告警 → 插件收到事件 → 插件侧记录可见；宿主 `plugin_calls` 有成功日志；重复事件按幂等键不重复送达（可接受重试）。
- 示例 exporter：导出任务生成文件/流（不落敏感数据），审计有记录；插件失败时任务可重试。
- 禁用/卸载：调用中被禁用 → 后续 ≤2s 拒绝；卸载后调用立即拒绝、凭据删除、历史日志按策略保留。
- 多实例：在阶段 10 双实例环境验证插件启用/禁用/轮换在另一节点 ≤2s 生效。
- 安全测试：
  - 插件进程被 `kill -9` 或返回 500：核心 `/v1/chat/completions` 在配置策略下不受影响（或按 fail-closed 明确失败），熔断生效，无 goroutine/连接泄漏。
  - 插件返回恶意 JSON（超深嵌套、超大字符串、NaN）不导致宿主 panic/内存暴涨。
  - SSRF：`endpoint` 指向 `http://`、`169.254.169.254`、`localhost`（未显式允许）、含 userinfo 的 URL 被拒。
  - 篡改签名/重放请求被拒。
  - 日志与 `plugin_calls` 中不出现插件密钥、上游凭据、用户内容原文（按配置验证）。
  - 越权读取：导出 scope 无法取到 `client_keys` 明文、密码哈希、`.keys` 内容。
- 兼容性矩阵：`api_version` 不匹配拒绝、`min_host_version` 过高拒绝、插件 SemVer 升级（patch/minor）兼容、major 不兼容拒绝；SDK 生成的 manifest 通过宿主校验。

### 6.3 性能与稳定性

- 插件关闭时：零额外开销（调用点直接走核心路径，无每请求外部探测）。
- 插件开启且健康时：notifier 异步不进入主请求延迟；risk 调用点 P99 增加 ≤ 300ms（含 200ms 超时上限）；protocol/provider 插件在 mock 上游下延迟增加可量化并记录基线。
- 插件超时/不可用：主请求 P99 不超过无插件基线 + 配置的最坏超时上限；熔断打开后无额外延迟。
- 24h 稳定性：插件长期运行无连接/内存泄漏（宿主侧与示例插件侧）。

### 6.4 验收清单

- [ ] 统一扩展注册表可用，内置适配器经注册表查询，行为无回归。
- [ ] 插件全生命周期（注册→审批→测试→启用→调用→健康→轮换→禁用→卸载）在管理端完成，有权限与审计。
- [ ] 调用协议 v1、签名与防重放、scope 校验、超时、熔断、响应限制、日志全部实现并有测试。
- [ ] 计费/风控/权限边界测试通过：插件无法绕过核心规则、无法获取 DB 凭据、无法读取未授权数据。
- [ ] SDK、两个示例插件、外部开发文档可让新开发者按文档完成一次联调。
- [ ] 性能与稳定性验收达标。
- [ ] `go test ./...` 全绿；新增测试全部运行并记录命令与结果；知识库与文档同步。

---

## 7. 风险与回滚

| 风险 | 影响 | 缓解 |
|---|---|---|
| 插件被攻破/恶意 | 数据泄露、绕过规则 | 独立进程无 DB 凭据；最小 scope；仅 HTTPS + 签名；响应/超时限制；审计；默认关闭；网络隔离建议 |
| 协议/供应商插件进入主链路增加延迟与故障面 | 请求延迟上升、上游失败放大 | 每个调用点超时上限（总预算内）；熔断；failover 切回内置适配器；压测基线门禁 |
| 计价插件产生错误金额 | 账务损失 | 插件只给建议；核心上下限（非负、封顶倍率）+ 整数分；默认关闭；开启需审批与审计；对账任务可发现差异 |
| 风控插件误判/漏判 | 体验或安全风险 | 只能追加拒绝；核心规则独立；fail-open 默认 + 告警；可按插件切 fail-closed |
| 导出功能泄露敏感数据 | 隐私/合规 | 数据集白名单与字段投影；禁止 Key 明文/密码哈希/凭据；导出需权限与审计；文件加密/限时下载（由任务侧实现） |
| 命名/scope 变更不兼容 | 升级后插件失效 | API `v1` 稳定承诺；scope 只增不删；版本矩阵与契约测试；变更走 ADR |
| 外部依赖（gRPC）引入风险 | 构建体积/漏洞面 | 默认仅 HTTP；gRPC 需审批并锁定版本与审计依赖 |
| Redis 不可用影响插件状态同步 | 禁用不生效或误拒绝 | 状态本地缓存短 TTL + 轮询 DB 兜底；Redis 故障时按最后已知状态 + 告警，必要时关闭插件总开关 |
| 插件日志写入过量 | DB 压力 | 采样、摘要而非原文、30 天清理、写入上限 |

**回滚方法**：`plugins.enabled=false` 总开关立即让所有外部调用点退回核心路径（运行期配置，阶段 9/10 生效 ≤2s）；单个插件禁用不改代码；回退二进制时新增表保留、旧版本忽略；插件在独立进程，停止其进程不影响宿主。

---

## 8. 预计改动文件清单

**新增**
- `internal/ext/`：`extension.go`、`registry.go`、`manifest.go`、`scopes.go`、`signing.go`、`client.go`、`bridge.go`、`breaker.go`、`calls.go`、`*_test.go`
- `internal/app/plugin_store.go`、`plugin_service.go`、`plugin_hooks.go`、`plugin_tasks.go`、`migrate_plugins.go` 及测试
- `internal/httpsrv/adminplugins.go`（路由登记到阶段 9 注册表）
- `sdk/go/`：`go.mod`、`plugin/`（serve、verify、manifest、errors、log）、`internal/`、`*_test.go`
- `examples/plugins/notifier-webhook/`、`examples/plugins/exporter-jsonl/`（含 `go.mod`/`main.go`/`Dockerfile`/`README.md`）
- `docs/plugins/{README,protocol,manifest,security,sdk,compatibility,testing}.md`
- `scripts/plugin-contract-test.sh`（运行契约套件）

**修改**
- `internal/app/upstream.go`、协议/供应商注册（接入 `ext` 查询与外部桥接）
- `internal/app/risk_preflight.go`/`internal/risk`（risk.augment 调用点）
- 计费入口（阶段 6 文件）增加受限 pricing 调用点与上下限校验
- 阶段 8 告警发送（notifier 通道接入）
- 阶段 9 `worker_tasks.go`（注册 `plugin_health`、`plugin_calls_cleanup`）
- 阶段 9 管理端路由注册表与权限/菜单（新增 plugins 模块）
- 阶段 9 配置 schema（plugins 分组）
- `go.mod`（若批准 gRPC；未批准不改）

**删除**
- 无（本阶段为新增能力；若阶段 2/3 留有内联硬编码适配分派，按阶段 2/3 计划迁移后删除，不重复处理）

---

## 9. 完成定义（DoD）

1. 扩展注册表与插件协议 v1 落地；内置与外部插件走同一调用契约，插件禁用后核心能力不受影响。
2. 插件认证、scope、版本兼容、超时、熔断、响应限制、调用日志、禁用/卸载、密钥轮换全部可用并有自动化测试。
3. 安全边界经测试验证：插件无法直接访问 DB、无法绕过核心计费/风控/权限、无法读取未授权数据；管理端操作有 RBAC 与审计。
4. SDK、两个示例插件与外部开发文档完成，外部开发者可按文档跑通联调。
5. 所有测试（含兼容性、安全、性能）运行通过并记录命令与结果；阶段验收清单逐项通过并由主代理评审。

## 10. 本地实施与证据

2026-12-26，见 [ADR 0011](../../adr/0011-extensions.md) 和 [外部开发指南](../../plugins/README.md)。实现 HTTP v1、SDK、HMAC、审批、AES-GCM、限流和熔断。协议中心通过泛型注册表查询，外部调用遵守独立的 HTTP 契约。后台新增九条 API，使用既有冒号式权限。每次调用查库复核启用状态。

- 数据库版本 `2026122604` 新增插件、调用、导出队列和报价表。新增通知、导出、调用日志清理三项 Worker，当前共 40 项。触发型导出每批最多 100 行，按请求 ID 去重由接收端负责。
- SDK 与宿主分别运行 `go test ./...`。宿主 Windows 通过 1003 项、跳过 136 项。签名篡改、过期与重放、TLS 契约、版本、权限、熔断、大小与嵌套限制和倍率边界均有自动化检查。
- 真实供应商凭据、外部协议转换与运维动作尚未接入。生产 TLS 代理、插件隔离网络、多副本防重放及真实账本插件联调待验收。停用插件并移除部署选择器即可回到核心路径。旧二进制回滚前检查迁移版本兼容性。

Alpine 快照验证两个示例均能真实启动、完成签名调用并响应 SIGTERM。`TestPluginDB` 完成加密、禁用、越权、轮换和卸载验证。`TestAdminWriteAuditDB` 逐条检查 189 项写操作及敏感读。复验 40 个任务、强杀 36.25 秒恢复、健康及就绪接口，快照退出 0。外部模型目录更新待重试。
