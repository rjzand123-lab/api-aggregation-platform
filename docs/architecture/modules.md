# 模块边界与依赖规则

> 对应阶段 1 任务 1（模块边界规范）。规则服务于渐进式重构：**约束新增与修改代码，不强制搬迁历史文件**。
> 当前检查脚本：`scripts/check-modules.sh`（已接入 `scripts/build.sh` 第 3 步静态检查）。
> 阶段 2A 起新增协议中心包 `internal/proto` 与 `internal/proto/adapters`；其边界规则与当前检查脚本的覆盖缺口见第 1、2、3 节。
> 阶段 3 起新增模型中心相关文件（业务逻辑与存储集中在 `internal/app`，后台路由在 `internal/httpsrv`，未新增顶层包）；文件职责与不变式见第 6 节，设计口径见 [model-center.md](model-center.md)。
> 阶段 4（智能调度与会话管理）**实施中**：业务逻辑与存储仍集中在 `internal/app`，未新增顶层包；文件职责、不变式与落盘状态见第 7 节，设计口径见 [dispatch-session.md](dispatch-session.md)，决策见 [ADR 0004](../adr/0004-phase4-dispatch-session.md)。

## 1. 分层与依赖规则

目标分层（渐进）：

| 层/包 | 定位 | 允许依赖 | 禁止依赖 |
|---|---|---|---|
| `cmd/aiapigo` | 进程组装根 | 任意 `internal/*` 包 | — |
| `internal/httpsrv` | HTTP 接入层：解析、鉴权、会话/CSRF、协议转换、响应成型 | `internal/app` 及所有支撑包、`install`、`observability` | —（只受限下述被依赖方规则与循环依赖） |
| `internal/app`（含子包） | 业务域：选源、协议适配、计费、用户/订单等 | `config`、`mydb`、`redisclient`、`risk`、`password`、`observability`、`proto`、`app` 自身子域 | **`httpsrv`**、**`install`** |
| `internal/config` | 配置加载与校验 | 标准库 | **`app`**、**`httpsrv`**、**`install`** |
| `internal/mydb` | MySQL 驱动/连接池 | 标准库 | **`app`**、**`httpsrv`**、**`install`** |
| `internal/redisclient` | Redis 客户端 | 标准库 | **`app`**、**`httpsrv`**、**`install`** |
| `internal/risk` | 内容风控支撑 | 标准库（及明确的底层包） | **`app`**、**`httpsrv`**、**`install`** |
| `internal/password` | 密码哈希算法 | 标准库 | **`app`**、**`httpsrv`**、**`install`** |
| `internal/observability` | 统一日志 / Request ID 横切工具 | 标准库 | **`app`**、**`httpsrv`**、**`install`** |
| `internal/proto` | 协议中心纯数据/接口层：统一请求/响应/流式/错误结构、校验、协议能力注册表（唯一协议清单来源） | 标准库 | **`app`**、**`httpsrv`**、**`install`**（目标规则，当前脚本未覆盖，见第 3 节） |
| `internal/proto/adapters` | 入站协议适配器（`openai-chat`、`openai-responses`、`anthropic-messages`）与通用 SSE 编解码 | `proto`、标准库 | **`app`**、**`httpsrv`**、**`install`**（目标规则，当前脚本未覆盖，见第 3 节） |
| `internal/install` | 全新安装组装 | `config`、`mydb`、`password`、`app`（**唯一已登记例外**，见第 4 节） | **`httpsrv`** |

附加不变式：

1. **`httpsrv` 可依赖 `app`，`app` 不得依赖 `httpsrv`**（HTTP 接入层只能在上层，业务核心不感知 HTTP）。
2. **底层/支撑包不得反向依赖业务层或接入层**（`config`、`mydb`、`redisclient`、`risk`、`password`、`observability`）。
3. **任意 `internal` 包之间不得形成 import 环**（脚本对所有内部包做 DFS 环检测，包括 `internal/app/usergrant` 这类子包）。
4. **业务域目标方向**：`httpsrv` 只做解析、鉴权、协议转换与响应输出，不新增业务规则；业务逻辑放 `internal/app`。`app` 内部按域拆子包（当前已有 `app/usergrant`），域间通过明确接口/导出函数调用；数据访问统一走 `mydb`，不新增绕过封装的物理连接。
5. **不新增外部依赖**：`go.mod` 保持只有 `aiapigo`；这是构建与离线部署的硬约束（由 `build.sh` 第 2 步检查）。
6. **协议中心为纯数据/接口层**：`internal/proto` 不得 import `app`、`httpsrv`、`install`（当前实现只依赖标准库）；`internal/proto/adapters` 只依赖 `proto` 与标准库；`app`/`httpsrv` 可依赖 `proto`。协议差异只允许存在于协议适配器内（见 [ADR 0002](../adr/0002-phase2-protocol-center.md)）。

## 2. 当前依赖事实（2026-12-25 扫描）

扫描范围：`internal/*` 全部 `.go` 文件（含测试；跳过 `testdata`），`bash scripts/check-modules.sh` 实测为 12 个 Go 包、1034 个文件。

| 包 | 当前导入的 internal 包 | 说明 |
|---|---|---|
| `internal/app` | `config`、`mydb`、`redisclient`、`risk`、`proto`、`app/usergrant` | 业务核心依赖底层、同域子包与协议中心（`RelayProtocols`/`relayAccountProtocols`/`ResponseSideUnsupported` 由 `proto` 注册表派生，`BuildRequest` 查分派注册表）；不依赖 `httpsrv`/`install` |
| `internal/app/usergrant` | `config`、`mydb` | `app` 域内子包，只做额度批次计算与扣减 |
| `internal/httpsrv` | `app`、`config`、`install`、`mydb`、`observability`、`password`、`redisclient`、`risk` | HTTP 接入层可依赖 `app` 及支撑包；已接入 `observability`（Request ID 中间件与日志工具）；当前尚未 import `proto`（阶段 2B 接入方向） |
| `internal/proto` | 无 | 阶段 2A 新增：`request.go`/`response.go`/`stream.go`/`error.go`/`registry.go`/`validate.go`，只依赖标准库；`registry.go` 是协议能力矩阵与协议清单唯一来源（内置 11 个上游/渠道协议 + 3 个入站客户端协议） |
| `internal/proto/adapters` | `proto` | 阶段 2A 新增：`openai_chat.go`/`openai_responses.go`/`anthropic.go`/`sse.go`/`helpers.go`；入站适配器已实现并有单测，尚未接入 `httpsrv` 主链路（阶段 2B） |
| `internal/install` | `app`（例外）、`config`、`mydb`、`password` | 见第 4 节例外登记 |
| `internal/config` | 无 | 解析 `common/config.json`（兼容旧 `config.php` 只读解析） |
| `internal/mydb` | 无 | 手写 MySQL 协议/连接池 |
| `internal/redisclient` | 无 | 手写 RESP 客户端/前缀隔离/熔断 |
| `internal/risk` | 无 | 内容安全支撑 |
| `internal/password` | 无 | 密码哈希 |
| `internal/observability` | 无 | 阶段 1 新增叶子包：统一日志与 Request ID（`RequestIDMiddleware` 已被 `httpsrv` 使用） |
| `cmd/aiapigo` | `app`、`config`、`httpsrv`、`install`、`password` | 组装根，可依赖全部内部包 |

结论：未发现未登记的违规依赖或循环依赖；唯一与「低层不得依赖 app」相冲突的是已登记的 `install → app`。`internal/proto` 当前只依赖标准库、`adapters` 只依赖 `proto`，均符合第 1 节目标规则。

## 3. 违规检查方式

```bash
bash scripts/check-modules.sh
```

- **扫描内容**：解析 `internal/` 下所有 Go 文件的真实 `import` 语句（块注释/行注释不计），按顶层包归属检查依赖方向，并对内部包图做循环依赖检测。
- **输出与退出码**：
  - 始终打印扫描范围、已登记豁免项；发现违规时逐条打印 `违规: internal/...go:行号 导入 aiapigo/internal/xxx（原因）`，退出码 `1`。
  - 合规时打印 `结果: 通过`，退出码 `0`。
  - 缺少 `python3` 时退出码 `2`。
- **构建接入**：`scripts/build.sh` 在第 `[3/6]` 步静态检查中、`go vet` 之后调用该脚本；违规直接终止构建，不带违规产物。
- **修改规则的同步要求**：规则或豁免变更必须同时更新本文件与 `scripts/check-modules.sh`；新增豁免需写明具体文件、原因、计划消除时间/方式，**明显的反向依赖（如 `app → httpsrv`、底层包 → `app`）不允许豁免**。
- **当前脚本对 proto 的覆盖缺口（如实记录，脚本调整留给阶段 2 主任务）**：脚本会扫描 `internal/proto` 与 `internal/proto/adapters` 的 import 并纳入循环依赖检测，但 `FORBIDDEN` 尚未登记 `proto`/`adapters` 两项，因此 `proto → app/httpsrv/install`、`adapters → app/httpsrv/install` 这类反向依赖目前不会被规则直接拦截（仅能靠循环检测间接发现部分）。补齐前按第 1 节规则人工评审；脚本与本文件需同步更新。

## 4. 例外登记

| 来源 → 目标 | 位置 | 原因 | 计划处理 |
|---|---|---|---|
| `internal/install → internal/app` | `internal/install/install.go:7`（调用 `app.RegisterValidatePassword`，仅 1 处） | `install` 作为全新安装的组装层（与 `cmd/aiapigo` 同属最外层），安装向导需要复用管理员密码强度/策略校验 | 把纯密码策略校验下沉到 `internal/password`（或由 `install` 直接调用 `password` 的等价校验），去掉对 `app` 的依赖后同步删除本例外与脚本中的 `ALLOWED` 项 |

除上表外，当前没有其他例外。脚本对豁免项仍会打印一行「豁免（已登记，不阻断）」，提醒后续消除。

## 5. 渐进式执行约定

- **不强制搬迁**：历史代码（尤其 `internal/app`、`internal/httpsrv` 的大文件）按现状保留，不在阶段 1 做目录大搬迁；在阶段 2~9 按业务域拆分时遵循本规则。
- **新增/修改代码**：新文件放在与职责匹配的包；跨层调用只走允许方向；新增业务规则优先落在 `app`（或对应支撑包），不写进 `httpsrv`。
- **新模块先登记**：新增 `internal/*` 顶层包时，先在本文件「分层与依赖规则」表和脚本的 `FORBIDDEN` 中登记其允许/禁止依赖；涉及跨域接口或新协议接入的，按 [ADR 机制](../adr/README.md) 记录决策。
- **当前已知边界债务（非脚本违规，后续阶段收口）**：
  - `httpsrv` 与 `app` 体量大、部分业务判断仍留在接入层（阶段 2+ 收口）；
  - 计划中的 `internal/store`（统一数据访问/事务边界）尚未建立，当前由 `app` 直接经 `mydb` 访问（阶段 3/6 视需要引入）；
  - 统一日志入口（`observability.Log`）在关键路径的覆盖仍在推进；`app` 侧当前通过 `logging_requestid_column.go` 保持与 observability 相同契约的 ctx 适配（未直接 import observability）；
  - 统一配置读取（`config/registry.go` + `app/settings_registry.go`）与配置版本化（`config_versions` 表、记录函数）已落地基础能力；运行期配置写入调用点、请求级配置快照/校验/预览/回滚按阶段 1 任务 13 继续推进。
  - 阶段 2A 新增的 `internal/proto` 与 `internal/proto/adapters` 尚未接入 `httpsrv` 请求主链路：阶段 2B 统一流水线（`internal/httpsrv/pipeline.go`）用 `v1Inbound` 回调复用骨架，`httpsrv` 当前仍未 import `proto`，`proto.ProtocolDesc.NewUpstream`/`NewInbound` 字段已预留但内置协议均未注册适配器构造函数；`scripts/check-modules.sh` 尚未登记 proto 反向依赖规则（见第 3 节）。

## 6. 阶段 3 模型中心新增文件职责与不变式（实现完成，未正式验收）

阶段 3 未新增 `internal/*` 顶层包：模型中心与供应商账号的业务逻辑、存储与视图落在 `internal/app`（只依赖 `config`、`mydb` 与既有支撑包，符合第 1 节规则）；后台/用户端路由在 `internal/httpsrv`（只负责参数解析、鉴权/CSRF、脱敏与响应，业务规则在 `app`）；新增配置项 `model_bindings_source`（默认 `both`）与 `model_center_snapshot_write`（默认 `1`）登记在 `internal/config/registry.go`；迁移版本 `currentSchemaVersion = 2026122501`，`schema_gen.go` 同步 7 张新表与补列。

| 文件 | 职责 | 状态（2026-12-25） |
|---|---|---|
| `internal/app/modelcenter.go` | 模型注册中心 façade：强类型 `ModelBinding`/`ModelCapability`/`ReasoningEffort`；`ResolveUpstreamModel`、`ChannelModelBindings`、`EffectiveCapability`、`SnapshotCapability`；配置开关 `ModelBindingsSource`/`ModelCenterSnapshotWrite` | 已实现 |
| `internal/app/modelcenter_store.go` | 新表 SQL 读写集中处：绑定加载/CRUD、能力快照查重与写入、能力定义与 `model_meta` 回退查询 | 已实现 |
| `internal/app/modelcenter_cache.go` | 绑定/能力缓存：L1 5 秒 + Redis 60 秒，键 `mc:bindings:<channel>`、`mc:cap:<channel>:<hash>`，与旧键隔离；错误当未命中 | 已实现 |
| `internal/app/model_alias_bindings.go` | 绑定表校验（`validateBindingInput`）、同渠道同上游冲突检查（`conflictWithOtherPublic`）、列表/保存/删除（写后清缓存） | 已实现 |
| `internal/app/model_identity_resolve.go` | `ModelIdentity` 结构、纯函数 `ResolveModelIdentity`（legacy 口径）、`resolveModelIdentity` 绑定/回退核心、`mapModelFromSourceModel`、`capabilityModelOverride` | 已实现 |
| `internal/app/model_identity_app.go` | 请求链路唯一入口 `ResolveModelIdentityFor`（三态查绑定/回退/版本读取与 `both` 差异日志）、`UpstreamModelFor`、`CapabilityModelNameFor`、`SnapshotForIdentity` | 已实现 |
| `internal/app/selector_bindings.go` | 选源三态：`selectorSupportsModel`、`sourceBindingSupports`、`sourceSupportsModel`（`new` 绑定命中或 `*` 通配；`legacy` 旧逻辑；`both` 并集） | 已实现 |
| `internal/app/modelcap_for.go` | `ModelCapIntFor`：经 `ResolveModelIdentityFor` 取 `CapabilityModelID` → `EffectiveCapability`（覆盖列 nil=未知），未命中/未覆盖列回退旧 `ModelCapInt` | 已实现 |
| `internal/app/models.go`、`models_list_refs.go`、`models_list_row.go`、`models_upstreams.go` | `/v1/models` 公共模型 + `upstreams` 明细：三态枚举公共模型名、按 `EffectiveCapability` 组装各上游能力、顶层 `capabilities` 仅在全部 upstream 能力一致时输出 | 已实现 |
| `internal/app/account_key.go` | `account_key` 派生（复用 `RelayAccountKey`）、读列优先与回退派生、幂等回填（`BackfillAccountKeys`）、`SourceKeysWithLimits` | 已实现 |
| `internal/app/account_limits.go` | 账号并发/RPM/TPM/有效期/权重字段读取（`AccountLimits`，nil=NULL）与校验归一（`NormalizeAccountLimits`、`validateSourceKeyLimits`、`tableColumnSet`） | 已实现 |
| `internal/app/providers_store.go` | 供应商校验（`providerCodeRe`）、列表/保存/删除（其下有渠道拒绝物理删，提示停用） | 已实现 |
| `internal/app/modelcenter_admin.go`、`modelcenter_admin_store.go` | 能力定义/版本/上游模型/价格版本入参校验与 CRUD，快照只读查询（`ListCapabilitySnapshots`） | 已实现 |
| `internal/app/modelcenter_views.go` | 账号→模型授权视图（`AccountBindings`）、用户端只读绑定（`UserModelBindings`）、密钥明文读取（`SourceKeySecrets`，仅服务端内部用） | 已实现 |
| `internal/app/migrate_p3_tables.go` | 7 张新表建表清单，`init` 追加到 `schemaMigrationTables` | 已实现 |
| `internal/app/migrate_p3_cols.go` | `api_sources`/`source_keys`/`request_logs` 补 18 列与 3 个索引，`init` 追加到 `schemaMigrationsCore`/`schemaMigrationIndexes` | 已实现 |
| `internal/app/migrate_p3_backfill.go` | 阶段 3 增量回填唯一入口 `MigrateP3Backfill`（默认供应商与渠道归属、`account_key` 回填、绑定展开），settings 标记 `p3_backfill_v1`；纯函数 `p3BindingsOfSource` 供测试 | 已实现 |
| `internal/app/abilities_rebuild_from_bindings.go` | `RebuildAbilitiesFromBindings`：按启用绑定 + 启用渠道在事务内重建 `abilities`（`weight` 写 0，priority 取绑定 priority，最小去重）；`abilities.go`/`abilities_selfheal.go` 在非 `legacy` 模式接入 | 已实现 |
| `internal/app/logging_identity_columns.go`、`logging.go`、`logging_rowvals.go` | `request_logs.capability_snapshot_id` / `upstream_model_version` 的列就绪探测与写入（缺列降级不报错）；`attempt_build.go`/`pipeline.go` 携带快照 id | 已实现 |
| `internal/app/sourcemanage.go`、`sourcemanage_write.go`、`sourcemanage_normalize.go`、`sources.go`、`relaycron.go` | 渠道扩展列与密钥限额列保存、`account_key` 落列、`sources` 行带出新列、账号视图优先读 `account_key` 列 | 已实现（改造） |
| `internal/httpsrv/admin-modelcenter.go`、`admin-providers.go`、`admin-model-bindings.go` | 管理端路由：供应商 CRUD、模型定义/版本/上游模型/价格版本 CRUD、快照只读、绑定 CRUD、账号授权视图、`abilities_rebuild`；只做参数解析与响应，调用 `app` | 已实现 |
| `internal/httpsrv/user-modelcenter.go` | 用户端只读路由 `user_model_bindings_list`：仅本人名下渠道的绑定与去重公共模型，无写操作 | 已实现 |
| `internal/httpsrv/adminapi_handlers.go`、`userapi_handlers.go`、`sourceinput.go`、`admin-sources-list.go`、`admin-sources-save.go`、`admin-source-keys.go`、`admin-source-key-test.go` | 新 route 注册（列表 `ro: true`、写操作需 POST+CSRF）；源/密钥表单解析新增列与限额；列表密钥脱敏（`ContribKeyMask`），`source_key_test` 对掩码按 `key_id` 回填原文 | 已实现（前端页面/控件待补） |
| `internal/app/*_test.go`、`internal/httpsrv/admin-modelcenter_test.go` | 阶段 3 新增测试：账号键/限额、迁移清单与回填、身份解析三态、能力快照/优先级、绑定与列表同名不同能力、协议清单、选源三态、后台路由/越权/脱敏 | 已实现（已加入 `.gitignore` 白名单） |
| `scripts/rollback-p3.sql`、`scripts/verify-p3.sh` | 结构回滚（只删本阶段新增索引/列/7 表）；测试库「迁移 → 回滚 → 再迁移」验证（默认 dry-run，`--apply` 要求 `_test` 库） | 已落盘（未在测试库 `--apply` 演练） |

阶段 3 新增/修改代码必须遵守的不变式：

1. **模型身份解析只走 `ResolveModelIdentityFor`**（App 入口；纯函数 `ResolveModelIdentity` 为 legacy 口径）：调用点不得直接使用 `SourceMapModel`/`SourceRequestModelName`（保留为定义/内部辅助，当前直调点为 0）；解析顺序为绑定表优先 → 别名回退（按三态）→ `model_map` 传输层改名 → `model_map_capability` 能力归属覆盖，真名优先。
2. **能力只走 `EffectiveCapability`**：优先级为快照 > `scope=upstream` 能力定义 > `model_meta` 探测值；不做跨源能力并集；返回 `nil,false` 时调用方按「不做该能力判定」处理，禁止把 `nil` 当「不支持」。
3. **绑定读来源受 `model_bindings_source` 控制**（`new|legacy|both`，默认 `both`，非法值回退 `both`）：身份解析、选源、`/v1/models`、`abilities` 重建共用该开关；`new` 未命中绑定不进入候选，`*` 通配渠道保持原语义；回滚切 `legacy`。
4. **能力快照按 `(channel_id, upstream_model, capability_hash)` 去重**，写入受 `model_center_snapshot_write` 控制；`model_meta` 只保留运营标签职责；请求日志写快照 id 与上游版本时按列就绪探测降级。
5. **新表 SQL 集中在 `modelcenter_store.go`/`modelcenter_admin_store.go`/`providers_store.go`、绑定校验在 `model_alias_bindings.go`**；`httpsrv` 不写 SQL、不直接拼表名/列名；后台接口通过 `app` façade 调用。
6. **迁移只增列、幂等可回滚**：不删既有列/表、不改既有列语义；回滚脚本只回退本阶段新增对象；旧表/旧列与 `abilities.weight` 清理由单独变更处理（见 [model-center.md](model-center.md) 与 [ADR 0003](../adr/0003-phase3-model-center.md)）。

## 7. 阶段 4 调度与会话新增文件职责与不变式（实施中）

阶段 4 **未新增 `internal/*` 顶层包**：调度、熔断、会话与多实例协调的业务逻辑与存储落在 `internal/app`（只依赖 `config`、`mydb`/`redisclient` 等既有支撑包，符合第 1 节规则）；后台管理路由规划在 `internal/httpsrv`（只做参数解析、鉴权/CSRF、脱敏与响应）。配置键登记在 `internal/config/registry.go`；迁移版本 `currentSchemaVersion = 2026122502`，`schema_gen.go` 同步 4 张新表与补列。设计口径见 [dispatch-session.md](dispatch-session.md)。

下表「状态（2026-12-25）」区分**已落盘**与**实施中/待落盘**；未落盘文件在后文单列，不依赖最终签名。

| 文件 | 职责 | 状态（2026-12-25） |
|---|---|---|
| `internal/app/dispatch.go` | 调度入口：`DispatchModeLegacy`/`DispatchModeEnabled`、`ManualTarget`、`DispatchRequest`、`DispatchCandidate`、`DispatchExcluded`、`DispatchChoice`、`DispatchDecision`；`DispatchEngineMode`（`dispatch_engine`，非法回退 `legacy`）、`DispatchEnabled`、`Dispatch`、`newDispatchContext`（随机种子可注入） | 已落盘 |
| `internal/app/dispatch_candidate.go` | 统一候选构建与过滤：渠道级排除（停用/已排除/档位/模型/协议/限流/冷却/熔断/并发/视觉）、账号级排除（停用/过期/降级/冷却/额度/积分/熔断/并发/RPM/TPM）、候选填充（权重/成本/延迟/成功率/并发/上游模型）、`AggregateExcludedReasons`、`dispatchIntSet` 等纯函数；无账号渠道保留渠道级候选 | 已落盘（编译依赖计数器方法） |
| `internal/app/dispatch_strategy.go` | 固定 Order 常量（10~130）与策略名常量、`Strategy` 接口、`StrategyConfig`（过滤类默认启用/排序类按 `Primary`）、`RegisterDispatchStrategy`/`DispatchStrategies`/`DispatchStrategyNames`、`dispatchConfig`、`runDispatch`（候选→策略→决策）、`dispatchChoiceOf`/`dispatchChoiceReason`/`dispatchSnapshotID` | 已落盘 |
| `internal/app/dispatch_strategy_common.go` | `DispatchHooks`（测试替身）、`DispatchStats`、`DispatchContext` 与 `init`、`exclude` 去重、依赖桥接（冷却/熔断/额度/积分/并发/RPM/TPM，nil 安全、Redis/DB 不可用放行） | 已落盘（引用的计数方法待 `account_counter.go`） |
| `internal/app/dispatch_strategy_ability.go` | 能力匹配(10)、手动指定(20)、用户等级路由(40) | 已落盘 |
| `internal/app/dispatch_strategy_session.go` | 会话固定(30)：有效绑定命中且存活时只保留绑定账号，不可用允许迁移；`Manual != nil` 跳过；`sessionAffinityAllowed` 读渠道粘性开关 | 已落盘 |
| `internal/app/dispatch_strategy_health.go` | 健康度(50)、并发上限(60)、RPM/TPM(70)（对构建阶段已检查候选跳过重复判定） | 已落盘 |
| `internal/app/dispatch_strategy_cost_weight.go` | 成本优先(80)、加权调度(90)：`effectiveWeight`（渠道×账号/渠道/账号）、`dispatchCandidateWeight`、加权无放回抽样、0 权重保底、手动不重排 | 已落盘 |
| `internal/app/dispatch_strategy_roundrobin.go` | 轮询(100)：Redis `INCR rr:ch:<anchor>` 旋转候选，Redis 不可用退化进程内计数，手动不旋转 | 已落盘 |
| `internal/app/dispatch_strategy_metrics.go` | 最少并发(110)、最低延迟(120)、成功率优先(130)：成功率取近 200 条 `request_logs`（样本 <10 中性 0.5，L1 缓存 30 秒） | 已落盘 |
| `internal/app/dispatch_failure.go` | 失败策略表：10 类错误（+`unknown`）→ `FailurePolicy`（重试/换账号/换渠道/换供应商/熔断范围/冷却/计费/告警）；`FailureSwitchAllowed`（流式已输出禁换）；`classifyDispatchFailure`（归类顺序固定）；failover 接线（`dispatchFailoverRequest`、`dispatchOrderRequest`、`dispatchNextSource`、`dispatchOrderKeys`、`recordDispatchSuccess`、`recordDispatchFailureSignals`、`recordFinalDispatchFailure`） | 已落盘 |
| `internal/app/dispatch_audit.go` | 调度审计：`DispatchAuditSample`（读注册表）、`dispatchAuditSampled`（失败恒写/成功按百分采样）、`WriteDispatchDecision`/`writeDispatchDecision`、`buildDispatchDecisionRow`（脱敏）、`dispatchAuditJSON`（16384 字节截断标记）、`ListDispatchDecisions`（白名单过滤、limit≤200）、`dispatchSanitizeRow`（剔除凭据字段） | 已落盘（管理端路由待落盘） |
| `internal/app/circuitbreaker.go` | 三态熔断状态机：`CBConfig`（`cb_*` 注册表校验）、`CircuitEnabled`、`CircuitAllow`（open 排除、到期转 half_open 抢探测名额、Redis 不可用放行）、`CircuitRecordSuccess`/`CircuitRecordFailure`（失败率/连续失败/半开失败退避加倍）、`CircuitStateOf`（只读）、`CircuitManualReset`（`manual_override=1`）、`cbOpenDuration`（base×2^backoff 封顶） | 已落盘 |
| `internal/app/circuitbreaker_store.go` | 熔断存储：Redis 键 `cb:`/`cbw:`/`cbs:`/`cbconsec:`/`cbprobe:`、`cbLoad`/`cbSave`、`cbClaimProbe`（Lua INCR + EXPIRE）、`cbResetWindow`/`cbClearConsecutive`、`cbSnapshot`（表快照，`ON DUPLICATE KEY UPDATE`，失败只告警一次）、`CircuitStatusList`（`SCAN cb:<scope>:*` 脱敏查询） | 已落盘 |
| `internal/app/session_id.go` | 会话 ID 归一化：来源常量与中文标签、`NormalizeSessionID`（显式来源优先级 + 指纹降级 `fb_<clientKeyID>_<fp>`）、`NormalizeSessionIDFor`（`session_id_fallback_enabled`）、`extractExplicitSessionID`、`anthropicMetadataSession`、`previousResponseSession`、`sanitizeSessionID`（保留 `[A-Za-z0-9._-]`、其余 `_XX`、≤191 字节） | 已落盘（流水线接入/单测/配置登记待补） |
| `internal/app/lease.go` | 密钥租约 token 化：`KeyLeaseAcquireToken`/`KeyLeaseReleaseToken`/`KeyLeaseRenewToken`/`KeyLeaseRenewLoopToken`（Lua 校验 owner，旧值 `"1"` 可覆盖，Redis 不可用放行）、`NewLeaseToken`、`leaseTokenEnabled`（`dispatch_lease_token`） | 已落盘（failover 已接入） |
| `internal/app/distlock.go` | 定时任务分布式锁：`DistLockAcquire`/`DistLockRelease`/`DistLockRenew`（Redis `SET NX EX` + Lua token 校验释放/续期，Redis 不可用退化进程内互斥并告警一次） | 已落盘（尚未接入 `scheduler*.go`） |
| `internal/app/logging_dispatch_columns.go` | `request_logs` 调度列（`dispatch_decision_id`/`session_id`/`dispatch_strategy`）列就绪探测，白名单列名、已存在列缓存、缺列降级 | 已落盘 |
| `internal/app/migrate_p4_tables.go` | 4 张新表建表清单（`circuit_breaker_state`、`dispatch_decisions`、`session_bindings`、`health_checks`），`init` 追加 `schemaMigrationTables` | 已落盘 |
| `internal/app/migrate_p4_cols.go` | 8 列补列（`request_logs` 3、`source_keys` 3、`api_sources` 2）与 `request_logs.idx_session_id`，`init` 追加列/索引切片 | 已落盘 |
| `internal/app/dispatch_strategy_test.go`、`dispatch_weight_test.go`、`dispatch_affinity_test.go`、`dispatch_candidate_test.go`、`dispatch_failure_policy_test.go`、`dispatch_audit_test.go`、`migrate_p4_test.go` | 阶段 4 已落盘单测（39 项）：固定 Order/注册表/启用规则/种子复现/手动覆盖/等级路由/健康并发限流策略、权重分布与全 0、会话固定命中/迁移/新会话/开关/手动/两层一致、候选各类排除与空候选聚合、失败策略表逐项与归类、审计采样/截断/查询过滤/脱敏、迁移 DDL/列/回滚脚本/schema_gen | 已落盘（包编译恢复后运行） |
| `internal/httpsrv/admin-dispatch.go` | 管理端：策略配置、健康状态、熔断状态、手动恢复、调度审计查询、会话查询/清理（规划） | **实施中/待落盘** |
| `internal/app/healthcheck.go` | 主动健康检查任务：渠道/账号探测、连续失败达 `dispatch_health_fail_threshold` 触发渠道级熔断、写 `health_checks`、走 `lock:health_check` 分布式锁（规划） | **实施中/待落盘** |
| `internal/app/account_counter.go` | 并发/RPM/TPM 计数器：`conc:acct:<id>`、`rpm:acct:<id>:<minute>`、`tpm:acct:<id>:<minute>`、`conc:ch:<id>`；原子增减、Lua owner 释放、TTL 兜底、Redis 不可用放行（规划；当前 `dispatch_strategy_common.go` 已引用 `AccountConcurrencyCurrent`/`AccountRPMHit`/`AccountTPMAllowed`/`ChannelConcurrencyAcquire`/`ChannelConcurrencyRelease`，尚无定义） | **实施中/待落盘** |
| `internal/app/session_bindings_store.go` | `session_bindings` 表读写、迁移历史、失效原因写入、CAS `bind_generation` 更新（规划） | **实施中/待落盘** |
| `internal/app/session_id_test.go`、`circuitbreaker_test.go`、`lease_test.go`、`distlock_test.go`、`healthcheck_test.go`、`internal/httpsrv/admin-dispatch_test.go` | 阶段 4 计划单测（会话归一化/熔断三态/租约归属/锁互斥/健康检查/管理端权限脱敏） | **实施中/待落盘** |
| `scripts/rollback-p4.sql`、`scripts/verify-p4.sh` | 结构回滚（删本阶段新增索引/列/4 表、清迁移标记，不动既有对象）与测试库「迁移→回滚→再迁移」验证（默认 dry-run，`--apply` 要求 `_test` 库且配置库名一致） | 已落盘（未在测试库 `--apply` 演练） |

阶段 4 新增/修改代码必须遵守的不变式：

1. **调度入口单一**：`dispatch_engine=enabled` 时选源、账号重排与 failover 重新调度都走 `Dispatch`（`selector.go` 的包装与 `failover*.go` 已接线）；不得在调用点另写一套排序/过滤规则；`legacy` 路径行为不变、与 `enabled` 互不污染。
2. **策略 Order 固定**：10~130 数值不可被配置改写，配置只能停用过滤类策略或切换排序类 `Primary`/额外启用；策略之间不互相调用，只通过候选列表变换衔接；新增策略必须注册在 `builtinDispatchStrategies()` 并补固定 Order 断言。
3. **手动指定与健康规则写死**：手动只缩小候选，不绕过熔断/冷却/过期/停用/限额；手动时权重(90)与轮询(100)不生效、会话固定(30)跳过；手动目标不可用记 `manual_unavailable`。
4. **排除原因可解释**：候选过滤必须经 `ctx.exclude(scope, id, reason, detail)` 记录（机器可读原因、脱敏 detail）；空候选以 `AggregateExcludedReasons` 聚合，不对外泄露内部细节。
5. **熔断热路径只读 Redis**：`circuit_breaker_state` 表只做快照/展示，写失败不影响热路径；Redis 不可用按 `closed` 放行；半开探测名额必须经 Lua 原子抢占；手动恢复写 `manual_override=1` 并在下一次自动转态清除。
6. **失败动作查表**：failover 的「重试/换账号/换渠道/换供应商/熔断/冷却/计费/告警」只从 `FailurePolicyFor` 取；流式已向客户端输出后禁止任何切换/重试（`FailureSwitchAllowed`）；错误归类顺序集中 `classifyDispatchFailure`。
7. **会话归一化只接受明确来源**：`NormalizeSessionID` 不读取消息内容，禁止首条消息/system prompt 哈希；降级绑定必须标记 `fingerprint_fallback` 且受 `session_id_fallback_enabled` 控制；清洗规则固定（`[A-Za-z0-9._-]`、其余 `_XX`、≤191 字节、不含 `:`）。
8. **租约归属校验**：密钥租约必须带 owner token，释放/续期走 Lua `GET==token`；旧值 `"1"` 视为无 owner 可覆盖；`KeyLeaseActive` 语义不变；Redis 不可用放行。定时任务分布式锁同理（Redis 不可用退化进程内互斥并告警）。
9. **多实例共享键命名**：`klease:<key_id>`、`lock:<name>`、`cb:<scope>:<id>`（`cbw/cbs/cbconsec/cbprobe`）、`rr:ch:<anchor>`，计数键 `conc:acct:*`/`rpm:acct:*`/`tpm:acct:*`/`conc:ch:*`（待落盘）；不得在进程内保存跨实例权威状态；计数不可用放行。
10. **审计只写白名单字段**：`dispatch_decisions` 不写凭据/密钥；超长 JSON 截断并带 `truncated`；失败决策 100% 记录、成功按采样；`request_logs` 调度列写入经列就绪探测，缺列降级不阻断请求。
11. **迁移只增、幂等可回滚**：4 张新表 + 8 列 + 1 索引只增；回滚脚本只回退本阶段对象（不动阶段 3 与既有列）；`schema_gen.go` 与迁移清单保持一致。

## Worker 与外部扩展

`internal/worker` 管理任务执行与租约。任务由 `internal/app` 组装，管理路由经 `internal/httpsrv` 调用应用层，重跑沿用审计和权限检查。API 与 Worker 进程角色共享同一份迁移版本。

`internal/ext` 处理扩展声明、出站调用和签名边界。用 `bash scripts/check-arch-deps.sh` 检查其传递依赖，禁止回引应用、HTTP 服务、安装、数据库或缓存客户端。`sdk/go` 单独维护 Go 模块，须独立执行测试。详见[扩展说明](../plugins/README.md)。
