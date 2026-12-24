# 模块边界与依赖规则

> 对应阶段 1 任务 1（模块边界规范）。规则服务于渐进式重构：**约束新增与修改代码，不强制搬迁历史文件**。
> 当前检查脚本：`scripts/check-modules.sh`（已接入 `scripts/build.sh` 第 3 步静态检查）。
> 阶段 2A 起新增协议中心包 `internal/proto` 与 `internal/proto/adapters`；其边界规则与当前检查脚本的覆盖缺口见第 1、2、3 节。
> 阶段 3 起新增模型中心相关文件（业务逻辑与存储集中在 `internal/app`，后台路由在 `internal/httpsrv`，未新增顶层包）；文件职责与不变式见第 6 节，设计口径见 [model-center.md](model-center.md)。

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
