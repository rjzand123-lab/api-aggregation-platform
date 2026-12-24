# 开发规范

> 对应阶段 1 任务 14（开发规范）与实施计划第八章/第十一章/第十五章。适用于本仓库所有代码、文档、脚本与配置改动。
> 架构边界见 [../architecture/modules.md](../architecture/modules.md)，数据库迁移见 [../database/README.md](../database/README.md)，备份恢复见 [../operations/backup-restore.md](../operations/backup-restore.md)。

## 1. 环境与构建

- **语言/依赖**：Go（`go.mod` module 为 `aiapigo`），**零外部依赖**；`CGO_ENABLED=0` 静态链接构建。
- **一键构建**（默认满核，按可用内存自动降并行度）：

  ```bash
  bash scripts/build.sh              # 前置检查 + 全核静态编译 + 刷新静态资源 ?v=
  bash scripts/build.sh --check      # 同上，但产物写临时文件，不覆盖 bin/aiapigo
  bash scripts/build.sh --no-assets  # 不改写 HTML 里的 ?v=
  bash scripts/build.sh --jobs 8     # 手动指定并行度
  ```

  构建流程（`scripts/build.sh`）：并行度与环境 → 零外部依赖检查 → 静态检查（`go vet`、**模块依赖边界 `scripts/check-modules.sh`**、gofmt 提示）→ 前端体检（`scripts/check-api-urls.js`、`scripts/check-window-modules.js`）→ 静态资源版本号 → 编译写入 `bin/aiapigo`（先写临时文件再原子替换，属主 `www:www`）。
- **铁律**：
  - 构建/编译**只生成产物，不自动重启服务**；重启由用户在宝塔面板手动执行。
  - 监听端口由命令行参数 `-addr` 传入，参数为空或端口为 0 必须报错退出；新站点只用专属端口，不占用 80 或已占用端口。
  - 改 Go 源码后按「改源码 → 合规/安全检查 → `bash scripts/build.sh` 替换 `bin/` → 源码与二进制一起提交」执行，不等提醒；只改文档/脚本/配置/样式/测试可跳过编译（脚本改动至少跑 `bash -n` 与对应检查）。
  - 运行入口 `run.sh`（宝塔前台命令）；生产运行用户 `www`。

## 2. 测试与验收命令

```bash
go test ./...                                   # 全量测试（当前基线约 110 个测试文件）
API_ROOT=/www/wwwroot/api.yiqion.cn go test ./...   # 需要真实数据库的测试从站点配置取连接参数
LIVE_UPSTREAM=1 go test ./internal/app -run TestLiveWorkBuddy   # 真实上游调用（按需，消耗凭据）
```

- 提交前必须运行本轮写/改的测试并跑通；命令与结果写进提交说明。没跑或失败不提交；**为通过测试删除用例是禁止事项**。
- 静态与架构检查：
  ```bash
  bash scripts/check-modules.sh     # internal 包依赖边界与循环依赖（已接入 build.sh）
  go vet ./...
  gofmt -l <改动文件>               # 新增代码保持 gofmt 一致
  ```
- 已有专项审计脚本（按需运行，均从 `common/config.json` 读取连接参数，不写死凭据）：`scripts/route-audit.sh`、`scripts/user-route-audit.sh`、`scripts/security-audit.sh`、`scripts/smoke-test.sh`、`scripts/asset-audit.sh` 等。
- 提交前（按本机全局规范）：
  ```bash
  bash ~/.dsh/skills/code-review/scripts/check-code-gate.sh <项目根> --changed-only
  bash ~/.dsh/skills/code-review/scripts/pre-commit-check.sh <项目根>
  ```
  涉及权限、加密、登录密码、支付等改动时，先加载并遵循对应规范（`security`、`crypto-conventions`、`password-login`、`payment-logic-review`）。

## 3. 数据库迁移规范

完整机制见 [../database/README.md](../database/README.md)，要点：

1. **只增不改**：新增表/列/索引，不 DROP/RENAME，不改变已有字段含义；高风险迁移必须先有回滚方案。
2. **幂等**：重复执行不报错、不重复写数据；先查 `information_schema` 或使用条件 DDL；数据迁移可重入（版本标记或唯一键去重）。
3. **版本递增**：在 `internal/app/migrate.go` 更新 `currentSchemaVersion`（单调递增）；数据迁移同步记录 `schema_migrations`。
4. **schema_gen 不手改**：`internal/install/schema_gen.go` 由 `python3 internal/install/gen_schema.py <user> <pass> <db>` 从生产结构生成；生产库结构变化后重新生成并做重建 diff 验证。
5. **验证**：在独立测试库连续执行两次确认幂等与版本稳定；不拿生产库做试验；大表评估锁表风险。
6. **备份先行**：生产变更前按 [../operations/backup-restore.md](../operations/backup-restore.md) 备份并记录 binlog 位点。

## 4. 知识库（Repo Wiki MCP）使用

- 项目 ID：`e03e49fd-70d3-4f18-807e-820071e7b186`（记录在 `.git/repo-wiki-project-id`）。
- 工具：Repo Wiki MCP（连接器 `wiki`，`http://127.0.0.1:21873/mcp`）：
  - `kb_context`：理解实现、定位代码、回答「为什么」；
  - `kb_graph`：查调用链/影响面；**改已有函数/方法/类定义（含函数体）前必须做影响查询**，改完用 `kb_changes` 复核；
  - `kb_project` / `kb_changes` / `kb_maintenance`：项目、变更、维护。
- 使用顺序：改代码/配置前先用知识库定位；知识库未覆盖再读源码片段（长文件分段读），不要一上来 grep 全仓库；同一问题复用结果，不重复查询。
- 知识库数据（`wiki/`、`wiki/project.db`）由 MCP 维护，**不要手工编辑**，也不要把它当普通业务目录提交；提交前按 `wiki-knowledge` 技能要求核验图谱使用与同步。
- 未安装/连接不可用时按源码继续，不阻塞，但不得伪造知识库结论。

## 5. 提交要求

- **提交身份**：`yiqit <776799053@qq.com>`。
- **提交说明必须包含三项证据**：
  1. 本轮测试跑了什么、结果如何（文档/脚本改动写 `bash -n`、检查脚本实测结果）；
  2. 新函数/新文件经 grep 或知识库确认到的已有实现（没有就写「无」）；
  3. 「下个月加同类功能要动几处」（改动点数量与位置）。
- **源与产物一起提交**：编译型改动重新编译后源码与 `bin/aiapigo` 一起提交，保证 `bin/` 与源码一致；仅文档/脚本改动不重编译，不触碰 `bin/`。
- **提交后推送**：推送到 `git remote` 列出的每个远端；漏推等于没推完，失败要说明远端与原因。
- **敏感与无关改动**：不提交 `common/config.json`、`.keys/` 等密钥/配置（已在 `.gitignore`）；不混入无关改动、不覆盖他人未提交内容；新建站点文件属主 `www:www`，敏感配置 600（工作区不在站点目录时属主检查不适用）。
- **先试不猜**：可逆改动用最小一步验证；不可逆/高代价（数据、计费、安全、用户可见行为）先确认或按保守默认实现并记录。

## 6. 目录与文档地图

| 目录 | 内容 |
|---|---|
| `cmd/aiapigo/` | 程序入口（`-root`/`-addr`/`-install`/`-maintenance`） |
| `internal/app/` | 业务核心（选源、协议、计费、订单、后台任务等）；子包 `usergrant/` |
| `internal/httpsrv/` | HTTP 接入层（路由、鉴权、会话/CSRF、错误、静态托管） |
| `internal/install/` | 全新安装与 `schema_gen.go`；说明见 `internal/install/README.md` |
| `internal/mydb/`、`internal/redisclient/` | 手写 MySQL/Redis 客户端 |
| `internal/password/`、`internal/risk/`、`internal/config/`、`internal/observability/` | 支撑包 |
| `docs/architecture/`、`docs/modules/`、`docs/database/`、`docs/api/`、`docs/product/`、`docs/development/`、`docs/operations/`、`docs/adr/` | 文档体系（本轮新建/补齐） |
| `docs/plan/` | 总实施计划、阶段 0 审计、p1~p12 阶段文档与进度看板 |
| `scripts/` | 构建、迁移/备份/安全/路由审计脚本 |
| `static/`、`user/`、`yqapi/` | 前端静态资源与页面（Go 二进制内嵌路由 + 静态托管） |
| `wiki/` | 知识库（由 MCP 维护） |

## 7. 禁止事项

完整 25 条见 [实施计划第十五章：全局禁止事项](../plan/aiapigo-implementation-plan.md#L2467)，属于项目级硬约束。开发中最常触发的几类（不替代原文）：

- **不破坏现有功能与数据语义**：未经审计直接大规模重写、未经批准删除旧功能、擅自改变核心数据含义/计费规则/生产数据；没有回滚方案不执行高风险迁移。
- **不破坏请求与协议正确性**：供应商专有逻辑不散落核心业务；不把模型别名当真实能力、不混淆上下文窗口与输入限制；不默认裁剪用户上下文、不静默删除消息或改变思考参数；不对已输出给客户端的流式内容无条件重试；不用不可靠文本哈希冒充稳定会话 ID。
- **不破坏财务与安全**：不用浮点数处理真实账务金额；不重复结算/重复扣费；不让 Redis 成为唯一财务数据源；不让插件绕过认证与计费；后台权限不只依赖前端控制；不将密钥明文写入日志。
- **不破坏协作与证据链**：子代理不擅自修改全局架构；不为通过测试删除测试用例；不只改代码不更新文档、不只写文档不验证代码；没有证据不宣称功能完成。
