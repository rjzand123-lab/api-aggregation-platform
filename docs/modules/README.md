# 模块文档索引与模板

> 对应阶段 1 任务 9（架构文档目录）。模块边界规则见 [../architecture/modules.md](../architecture/modules.md)；总体架构见 [../architecture/README.md](../architecture/README.md)。
> 约定：模块文档不建空占位文件；某模块进入重构/新增能力或需要交接时，按下方模板补充。当前未单独建文档的模块以代码包注释、本索引与知识库为准。

## 模块索引

| 模块 | 代码位置 | 现有说明/备注 |
|---|---|---|
| 程序入口 | `cmd/aiapigo/` | 参数解析、安装/维护分支、启动 HTTP 与迁移；见 `cmd/aiapigo/main.go` |
| HTTP 接入层 | `internal/httpsrv/` | 路由、鉴权/会话/CSRF、协议与响应、静态托管；接口分组见 [../api/README.md](../api/README.md) |
| 业务核心 | `internal/app/` | 选源/故障转移/会话、上游协议、模型参数、计费与用户订单、后台任务等 |
| 额度包子域 | `internal/app/usergrant/` | 额度批次、扣减、过期与暂停逻辑 |
| 配置 | `internal/config/` | `common/config.json` 加载（兼容旧 `config.php` 只读）、指纹、来源识别 |
| MySQL 驱动 | `internal/mydb/` | 手写协议、连接池、转义与并发 |
| Redis 客户端 | `internal/redisclient/` | 手写 RESP、前缀隔离、熔断 |
| 内容风控 | `internal/risk/` | 内容审核与风控模型支撑 |
| 密码算法 | `internal/password/` | Argon2id / bcrypt / blake2b 与存量兼容 |
| 安装 | `internal/install/` | 全新安装、DDL 生成与校验；见 [internal/install/README.md](../../internal/install/README.md) |
| 可观测性（阶段 1 新增） | `internal/observability/` | 统一日志入口、Request ID 生成/校验/ctx 透传 |

## 模块文档模板

新增模块文档放在 `docs/modules/<模块名>.md`，并更新上表；至少包含以下 7 个必填小节，其余小节按阶段要求补充（对应实施计划第八章 C 节）：

```markdown
# <模块名>

## 职责
一句话说明模块负责什么、在系统中的位置。

## 不负责
明确边界外的事项（由哪个模块负责）。

## 输入
来自哪里（HTTP 请求、上层调用、任务触发、配置/数据库等），关键字段与校验。

## 输出
返回给谁（响应、事件、落库、回调），关键字段与错误形态。

## 数据结构
核心结构体/表/缓存结构/消息格式；引用实际定义文件，不复制整段代码。

## 接口
对外暴露的函数/方法/路由/命令及稳定性说明；跨模块调用只通过这里列出的接口。

## 依赖
允许依赖的 internal 包与外部系统（MySQL/Redis/上游协议/文件）；对照
docs/architecture/modules.md 确认不在禁止方向内。

## 业务流程（按需）
主要路径与异常分支，必要时给出文字流程或时序图。

## 异常处理（按需）
失败、重试、降级、冷却、回滚；错误如何映射为对外错误码。

## 安全要求（按需）
输入校验、鉴权/授权、密钥与敏感数据、日志脱敏、防注入/越权。

## 测试要求（按需）
单元/集成测试位置与必须覆盖的场景；验收命令。

## 扩展方式（按需）
新增协议/供应商/模型/计费方式等扩展点；是否需要 ADR。
```

### 写作约束

- 与代码保持一致：接口、表名、错误码、路由必须能在代码里找到出处；不写「计划中」而不标注阶段。
- 不复制 DDL、路由表或错误码表全文（它们在代码中是唯一来源），只写入口位置与约束。
- 涉及跨模块依赖变更时，同步更新 `docs/architecture/modules.md` 与 ADR。
