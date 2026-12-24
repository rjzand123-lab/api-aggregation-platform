# 模块边界与依赖规则

> 对应阶段 1 任务 1（模块边界规范）。规则服务于渐进式重构：**约束新增与修改代码，不强制搬迁历史文件**。
> 当前检查脚本：`scripts/check-modules.sh`（已接入 `scripts/build.sh` 第 3 步静态检查）。

## 1. 分层与依赖规则

目标分层（渐进）：

| 层/包 | 定位 | 允许依赖 | 禁止依赖 |
|---|---|---|---|
| `cmd/aiapigo` | 进程组装根 | 任意 `internal/*` 包 | — |
| `internal/httpsrv` | HTTP 接入层：解析、鉴权、会话/CSRF、协议转换、响应成型 | `internal/app` 及所有支撑包、`install`、`observability` | —（只受限下述被依赖方规则与循环依赖） |
| `internal/app`（含子包） | 业务域：选源、协议适配、计费、用户/订单等 | `config`、`mydb`、`redisclient`、`risk`、`password`、`observability`、`app` 自身子域 | **`httpsrv`**、**`install`** |
| `internal/config` | 配置加载与校验 | 标准库 | **`app`**、**`httpsrv`**、**`install`** |
| `internal/mydb` | MySQL 驱动/连接池 | 标准库 | **`app`**、**`httpsrv`**、**`install`** |
| `internal/redisclient` | Redis 客户端 | 标准库 | **`app`**、**`httpsrv`**、**`install`** |
| `internal/risk` | 内容风控支撑 | 标准库（及明确的底层包） | **`app`**、**`httpsrv`**、**`install`** |
| `internal/password` | 密码哈希算法 | 标准库 | **`app`**、**`httpsrv`**、**`install`** |
| `internal/observability` | 统一日志 / Request ID 横切工具 | 标准库 | **`app`**、**`httpsrv`**、**`install`** |
| `internal/install` | 全新安装组装 | `config`、`mydb`、`password`、`app`（**唯一已登记例外**，见第 4 节） | **`httpsrv`** |

附加不变式：

1. **`httpsrv` 可依赖 `app`，`app` 不得依赖 `httpsrv`**（HTTP 接入层只能在上层，业务核心不感知 HTTP）。
2. **底层/支撑包不得反向依赖业务层或接入层**（`config`、`mydb`、`redisclient`、`risk`、`password`、`observability`）。
3. **任意 `internal` 包之间不得形成 import 环**（脚本对所有内部包做 DFS 环检测，包括 `internal/app/usergrant` 这类子包）。
4. **业务域目标方向**：`httpsrv` 只做解析、鉴权、协议转换与响应输出，不新增业务规则；业务逻辑放 `internal/app`。`app` 内部按域拆子包（当前已有 `app/usergrant`），域间通过明确接口/导出函数调用；数据访问统一走 `mydb`，不新增绕过封装的物理连接。
5. **不新增外部依赖**：`go.mod` 保持只有 `aiapigo`；这是构建与离线部署的硬约束（由 `build.sh` 第 2 步检查）。

## 2. 当前依赖事实（2026-12-25 扫描）

扫描范围：`internal/*` 全部 `.go` 文件（含测试；跳过 `testdata`），共 10 个 Go 包。

| 包 | 当前导入的 internal 包 | 说明 |
|---|---|---|
| `internal/app` | `config`、`mydb`、`redisclient`、`risk`、`app/usergrant` | 业务核心依赖底层与同域子包；不依赖 `httpsrv`/`install` |
| `internal/app/usergrant` | `config`、`mydb` | `app` 域内子包，只做额度批次计算与扣减 |
| `internal/httpsrv` | `app`、`config`、`install`、`mydb`、`observability`、`password`、`redisclient`、`risk` | HTTP 接入层可依赖 `app` 及支撑包；已接入 `observability`（Request ID 中间件与日志工具） |
| `internal/install` | `app`（例外）、`config`、`mydb`、`password` | 见第 4 节例外登记 |
| `internal/config` | 无 | 解析 `common/config.json`（兼容旧 `config.php` 只读解析） |
| `internal/mydb` | 无 | 手写 MySQL 协议/连接池 |
| `internal/redisclient` | 无 | 手写 RESP 客户端/前缀隔离/熔断 |
| `internal/risk` | 无 | 内容安全支撑 |
| `internal/password` | 无 | 密码哈希 |
| `internal/observability` | 无 | 阶段 1 新增叶子包：统一日志与 Request ID（`RequestIDMiddleware` 已被 `httpsrv` 使用） |
| `cmd/aiapigo` | `app`、`config`、`httpsrv`、`install`、`password` | 组装根，可依赖全部内部包 |

结论：未发现未登记的违规依赖或循环依赖；唯一与「低层不得依赖 app」相冲突的是已登记的 `install → app`。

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
