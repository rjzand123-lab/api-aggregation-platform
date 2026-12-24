# 版本与兼容性基线策略

> 对应阶段 1 任务 15（版本号与兼容性基线）与实施计划第十二章、3.13。本文定义「当前跑的是哪一版、对谁兼容、破坏性变更怎么走」。
> 版本事实来源：`internal/app/buildinfo.go`、`internal/httpsrv/buildinfo.go`、`internal/app/migrate.go`、`internal/app/migrate_governance.go`、`common/config.json`。

## 1. 当前版本对象与查询方式

| 版本对象 | 事实来源 | 查询/查看方式 |
|---|---|---|
| 应用构建身份 | `internal/app/buildinfo.go` 的 `BuildInfo`：`Time`（编译时刻）、`Commit`（提交前 8 位）、`Source`（`ldflags`/`vcs`/`unknown`）、`StartTime`、`Stale`（磁盘二进制是否比当前进程更新） | `curl -s 'http://127.0.0.1:23188/api/admin?route=version'`（`pub: true` 只读探针）；或响应头 `X-Build-Time`、`X-Build-Commit`、`X-Build-Source`（stale 时 `X-Build-Stale: 1`） |
| 数据库结构/迁移版本 | `internal/app/migrate.go` 的 `currentSchemaVersion`（当前 `2026121902`）；`settings.schema_migration_version` = `版本:清单指纹`；`schema_migrations` 表记录已执行版本（`internal/app/migrate_governance.go`） | `SELECT svalue FROM settings WHERE skey='schema_migration_version';`、`SELECT MAX(version) FROM schema_migrations;`、启动日志 `migrate:` 行 |
| 配置版本 | `common/config.json` 的 `version` 字段 + 文件内容指纹（`config.Fingerprint`/`/healthz` 的 `config_stale`）；接口版本与兼容基线常量在 `internal/config/version.go`（`APIVersion = "v1"`、`CompatPolicy`）；配置修改版本表 `config_versions` 已建（阶段 1 新增），运行期写入调用点与请求级快照按 p1 任务 13 接入 | `/healthz` 的 `config_stale`；`SELECT * FROM config_versions ORDER BY id DESC LIMIT N;`；版本记录函数 `ConfigVersionRecord`/`ConfigVersionLatest` |
| API 版本 | 路径分组：`/v1/*`（对外数据面协议）、`/api/v1/auth/*` 与 `/api/v1/apps/*`（开发者认证平台）、`/api/{user,admin,public}?route=...`（内部/后台路由名）；当前对外版本常量 `config.APIVersion = "v1"` | 接口分组与代码位置见 [../api/README.md](../api/README.md) |
| 模型能力/价格版本 | `model_catalog`/`model_meta`/`price_rules` 等当前表；价格版本化与模型能力版本在阶段 3/6 细化 | 阶段 3/6 文档；当前以数据库记录为准 |
| 发布二进制 | `bin/aiapigo`（与源码一起提交；`scripts/build.sh` 注入 `BuildStamp`/`BuildCommit`） | `route=version` 的 `build` 字段/响应头 |

### 1.1 构建身份语义

- `scripts/build.sh` 通过 `-ldflags "-X aiapigo/internal/app.BuildStamp=... -X aiapigo/internal/app.BuildCommit=..."` 注入构建时刻与提交号；未注入时回退到 Go buildinfo 的 `vcs.time`/`vcs.revision`，都没有则为 `unknown`（不编造时间）。
- `Stale` 判定：磁盘上的可执行文件修改时间晚于当前进程启动时间（2 秒容差）→ 当前进程仍是旧程序；`route=version` 的 `hint` 会直接提示重启。
- `/api/admin?route=version` 为公开只读探针（无需登录，只暴露构建时间、提交前 8 位、路由计数与提示，不含路径/配置/密钥），用于「登录异常/接口 404」时先确认线上跑的是哪一版。
- **当前未引入独立语义化版本号/发布标签**；在引入前，兼容基线以「最近一次验收通过的构建提交 + 构建身份」和数据库迁移版本为准。若后续新增 `version` 常量或发布标签，以新机制为准并更新本文。

## 2. 兼容性承诺（N-1 基线）

**定义**：N 为当前待发布/新上线的稳定构建；N-1 为上一个验收通过的稳定发布。只要客户端的调用方式在 N-1 可用，在 N 上必须继续可用（除非按第 3 节走了重大变更流程并提供迁移窗口）。

| 范围 | 对 N-1 的承诺 | 不允许 |
|---|---|---|
| 公开 API（`/v1/*`、`/api/v1/auth/*`、`/api/v1/apps/*`） | 既有路径、请求字段、响应核心字段、流式事件形状保持兼容；新增字段/可选参数/新路由允许 | 无迁移窗口删除/改名路由、改变已有字段语义或类型、破坏性改变流式/错误信封形状 |
| 内部/后台 API（`/api/user`、`/api/admin`、`/api/public` 的 `route=`） | 既有 route 名与关键参数/响应字段保持可用；新增 route 不冲突；自用模式与未知路由 404 形状不变 | 直接删除 route 或静默改字段语义；只靠前端隐藏而移除后端校验 |
| 错误码 | `error.type` 与 HTTP 状态码语义一致；已登记的 type 不回收、不复用；新错误类型先在 `internal/httpsrv/errcodes.go` 的 `errCodeTable` 登记真实产生点再使用 | 同一 type 挂多个状态码，或删除已在表中公开的错误类型而不更新文档/迁移窗口 |
| 数据库 | 新版本代码可对 N-1 库启动（迁移只增表/列/索引，幂等补齐）；旧代码回滚后不因新表/新列报错（新列有默认值/可空，旧代码不读） | DROP/RENAME 旧结构、无回滚方案的破坏性数据重写；强制新列无默认值导致旧代码写入失败 |
| 配置 | 新增配置项带默认值与合法范围，旧 `common/config.json` 可直接加载；语义变更走版本化/预览/回滚 | 删除旧配置字段导致旧部署启动失败；普通后台配置破坏安全边界/财务正确性/协议正确性 |
| 上游协议与模型 | 对外模型名与别名保持兼容（必要时通过 `model_aliases`/映射承接）；对外协议 shape 不因上游适配细节改变 | 把模型别名当真实能力、因上游变更直接改变对外协议或静默改用户思考参数 |
| 计费/价格 | 价格与计费规则变更可追溯（价格版本/配置版本），并提供过渡说明 | 无版本记录直接改历史计费口径；对历史余额/流水做不可逆重算 |

**兼容边界**：N-1 承诺覆盖「接口契约与数据可读/可启动」，不承诺未文档化的内部实现细节、私有调试字段或明确标注为实验性的内部 route；不兼容变更必须按第 3 节执行，并提供明确迁移方式、影响范围与废弃时间。

## 3. 重大变更流程（必须走 ADR）

出现以下任一情况视为重大变更，**先在 `docs/adr/` 记录 ADR 并获确认，再实施**：

- 删除/重命名公开或后台 route、改变既有 API/错误码语义、破坏既有响应字段或流式协议；
- 删除/重命名表、列、索引或改变已有字段/计费/余额含义，或需要不可逆数据重写；
- 改变模块边界/依赖方向、引入新的 `internal/*` 顶层包或外部依赖；
- 改变认证/授权/密钥体系、配置版本化模型、迁移版本机制；
- 定价/计费/退款/额度包规则变更；
- 需要回滚数据库结构或回滚已产生的数据变更。

流程：

1. **ADR**：按 [../adr/README.md](../adr/README.md) 模板记录背景、决策、备选方案、兼容性影响、迁移方式、废弃时间、回滚方案。
2. **文档同步**：更新 [API 文档](../api/README.md)、[数据库文档](../database/README.md)、本文兼容表，以及对应阶段文档与 [进度看板](../plan/progress.md)。
3. **迁移窗口**：涉及客户端可见变更时，说明旧/新接口、变化原因、影响范围、迁移方式、废弃时间与兼容策略；必要时提供开关/灰度与新旧结果对比（计费、调度、上下文等核心逻辑优先影子计算/双读验证）。
4. **验证与证据**：测试覆盖旧行为兼容（至少 N-1 关键路径）+ 新行为；数据库迁移在独立库连续执行两次并验证回滚影响；提交说明写明测试与影响面。
5. **回滚预案**：明确应用回退版本、数据库回退方式（只增不改下旧代码可忽略新结构；不可逆迁移须有备份与恢复步骤，见 [../operations/backup-restore.md](../operations/backup-restore.md)）。

## 4. 发布与回滚检查表

- [ ] `bash scripts/build.sh --check` 通过（零依赖、`go vet`、模块边界、前端体检/资源版本）。
- [ ] `go test ./...` 通过；涉及 N-1 兼容路径的测试覆盖。
- [ ] `route=version` 对应的构建身份/提交与发布预期一致；`stale=false`。
- [ ] 数据库迁移只增不改、幂等；备份与 binlog 位点已记录；恢复校验（独立库）通过。
- [ ] 配置变化有默认值/合法范围/版本记录或回滚方案；`config_stale=false`。
- [ ] 接口/错误码/数据库/兼容表文档与 ADR 已更新。
- [ ] 回滚步骤明确；重启由用户在宝塔面板手动执行。

## 5. 错误码登记（与兼容策略的关系）

- 统一错误码表沿用 `internal/httpsrv/errcodes.go` 的 `errCodeTable`，**不另起第二套**；对外 `error.type` 由 `errorTypeForStatus` 或显式语义派生，必须在表中登记真实产生点。
- 新增错误类型属于兼容性增量：追加登记 + 文档自动同步；修改/删除已公开类型属于重大变更，按第 3 节走 ADR 与迁移窗口。
- 详细接口约束见 [../api/README.md](../api/README.md) 第 4 节。
