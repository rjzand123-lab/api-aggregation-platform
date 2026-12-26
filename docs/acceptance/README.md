# 发布验收

[最近报告](runs/2026-12-26.md) · [发布检查表](release-checklist.md) · [完整判据](../plan/phases/p12-acceptance.md) · [性能基线](../perf/baseline.md) · [故障手册](../runbooks/README.md)

## 本地复验

在仓库根目录、无站点环境变量的干净环境执行 `bash scripts/ci.sh`。需 Go、Python 3、Node 和 Bash。覆盖依赖、文档、前端约定、两个 Go 模块的 vet 与测试、Linux 构建。接入数据库的测试可能跳过，单独记录。

Windows 的 Linux 快照按下列顺序运行。先确认 `bin/aiapigo` 已从待验源码构建为 linux/amd64。PowerShell 每次记录退出码，两个快照互相独立。

```powershell
./scripts/acceptance/units.ps1
$LASTEXITCODE
./scripts/acceptance/alpine.ps1
$LASTEXITCODE
```

默认使用 `D:\Linux\linux.cmd`，可传 `-Launcher`。主机交叉编译测试文件，快照只接收临时目录中的文件。联测可传 `-ApkDirectory`，其中应包含匹配 Alpine 版本的签名 bash、curl、mariadb、mariadb-client、redis 包及完整依赖。省略时由虚拟机访问 apk 源。仅在一次性镜像内建库、暂停数据库与缓存、终止测试 Worker。禁止在站点上直接运行 alpine.sh。退出后快照丢弃，主机可按输出的路径回收本次生成的临时目录。

`TestLedgerAcceptance` 仅在专用空库运行。`tests/acceptance` 用 acceptance 标签编译，由快照启动，针对三个固定回环地址。离线样例只能证明本地契约。上游、真实支付和生产流量验证须使用隔离账号、脱敏数据与明确窗口。

## 长稳记录

在已批准的隔离 Linux 环境准备混合流量和定期备份。通过 `API_PID=实际进程号 REPORT=新文件名 bash scripts/drills/observe.sh` 采集 72 小时的进程常驻内存、线程、文件描述符、就绪码和延时。另行记录 goroutine、数据库和 Redis 连接数、任务积压、日志增长、错误率与对账结果。出现资金差异、安全事件或持续恶化时停止流量并按故障手册处置。

## 证据归档

每次在 runs 下按日期、候选版本新增报告。记录基线提交、构建哈希、系统、依赖、指令、通过/失败/跳过分母、预期与实测、修复和复测、剩余风险、负责人及放行决定。不得提交真实密钥、Cookie、用户原文或数据库备份。每周复查缺陷与告警，每月复验恢复、性能和文档。版本变更同步 ADR、接口、迁移、看板及知识库索引。
