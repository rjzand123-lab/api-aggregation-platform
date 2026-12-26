# Linux Worker 运维手册

## 发布前

1. 备份 MySQL 和现有二进制，保留原有站点配置、安装状态、密钥和静态资源。检查用户及系统 crontab、systemd timers、有无外部 relay / coding-ref 脚本，避免和内置任务重复运行。旧二进制与新 Worker 不宜混跑。
2. Linux x86_64 沿用 `bin/aiapigo` 和 `run.sh`，两者应为 `www:www`、权限 755。已有站点同步本次新增的后台页面及 JS/CSS，若已改后台目录名，请将 `worker.html` 放到当前后台目录。脚本默认使用脚本目录为站点根，分离部署用 `SITE_ROOT` 指定原站点。已安装站点监听 `0.0.0.0:23188`。首次安装在空目录用脚本和二进制即可打开本机 `127.0.0.1:23188/install`，完成安装仍需 MySQL、Redis 和站点参数。
3. 发布窗口内由运维切换进程。阶段 9 启动会按迁移版本 `2026122603` 建立三个 InnoDB 表并同步任务。缺建表权限、库连接失败或表结构不兼容时检查启动日志。拆分角色和就绪检查见[多实例手册](cluster.md)。
4. 核对 `curl -fsS http://127.0.0.1:23188/healthz`，再检查同端口的 /readyz、任务计数及最近执行记录。健康检查通过仅证明 HTTP 进程可用。

```sql
SELECT group_name, COUNT(*) AS jobs, SUM(enabled) AS enabled
FROM worker_jobs GROUP BY group_name;
SELECT job_code, status, COUNT(*) AS runs, MAX(started_at) AS last_start
FROM worker_runs WHERE created_at >= NOW() - INTERVAL 1 HOUR
GROUP BY job_code,status;
SELECT id,job_code,attempt,lease_until,error_code FROM worker_runs
WHERE status='dead' OR (status='running' AND lease_until<NOW())
ORDER BY id DESC LIMIT 50;
```

阶段 11 增至 40 个任务。插件启用后可向外部发送告警和指定导出数据，见[权限说明](../plugins/README.md)。

## 处理失败

- 登录后台的“任务与监控”。`worker:read` 负责查看，`worker:operate` 负责启停、调整、执行和重跑。操作需要 POST 和 CSRF，按管理员每实例每自然分钟最多 30 次。关键操作会先记录请求，再追加处理结果，以 request_id 查操作审计。
- 在“执行记录”查看失败原因、执行历史与前次编号。失败默认最多尝试三次，退避基准 30 秒，指数增长、约 20% 抖动，上限 30 分钟。死信和校验差异由 `alert_dispatch` 写入阶段 8 的 `alerts`，内部事件使用规则号 0。检查告警列表及未投递的 `alert_pending=1`，不会自动发送外部消息。
- 执行语义为至少一次。涉及资金、发货或签到时先核实业务记录，确认没有重复副作用后再重跑。重跑生成独立记录并保留 `retry_of`，不会修改原死信。禁用仅停止后续调度，已排队或执行中的任务继续，允许手动触发一次。不要手改运行中记录或删除租约。
- 订单组预留一个并发名额。默认并发为 8，`worker_max_parallel` 变更后重启生效。`worker_drain_timeout` 默认 15 秒。超时使用协作取消，旧同步调用可能继续到自身超时。进程异常退出后按租约回收，凭证过期后旧进程不能覆盖新执行结果。
- 指标、告警规则评估、日志归档仍分别取决于 `metrics_rollup_enabled`、`alert_eval_enabled`、`log_archive_enabled`。启用前检查容量、归档路径与规则。日志 `request_cost` 记录正原价，按 `request_log_id` 与 `request_done` 关联，实收以账本为准。
- 监控 `worker_runs` 与 `worker_attempts` 容量。当前没有自动删除执行历史。管理审计和资金审计分开保存，不参与清理。

## 验证与回退

执行 `go test ./... -count=1 -p 4`。数据库回归单独运行，提供全新空库，名称必须以 `_worker_test` 结尾，连接变量为 `MYSQL_HOST`、`MYSQL_PORT`、`MYSQL_USER`、`MYSQL_PASSWORD`、`MYSQL_DB`。仅运行 `go test ./internal/app -run '^TestWorkerDB$' -count=1 -v`。测试会建表并写入合成数据，请勿指向业务库。

回退时先停止新版本领取并等待在途操作结束，核对订单与预扣，再恢复之前的二进制及前端。保留新增表。旧版本不处理新队列，重新切回新版本前需核对遗留 pending 与过期租约。
