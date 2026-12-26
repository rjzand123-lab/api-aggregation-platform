# 配置入口

| 配置 | 默认或来源 | 生效范围 |
|---|---|---|
| `SITE_ROOT` | run.sh 所在目录 | 启动时读取站点配置和密钥。旧站分离部署必须明确设置 |
| `common/config.json` | 安装器生成 | db.host、name、user、pass、port 及 redis.host、port、prefix。修改后按滚动流程重启 |
| `AIAPIGO_MODE`、`AIAPIGO_NODE_ID` | all、主机名与 PID | [角色与共享会话](runbooks/cluster.md) |
| `AIAPIGO_DB_POOL`、`AIAPIGO_REDIS_POOL`、`AIAPIGO_DB_TIMEOUT` | 24、16、8 秒 | 每进程上限及数据库读写超时 |
| `worker_max_parallel`、`worker_drain_timeout` | 8、15 秒 | 并发重启生效，停机等待动态读取 |
| `metrics_rollup_enabled`、`alert_eval_enabled`、`log_archive_enabled` | 关闭 | 根据容量、归档路径、告警策略分别启用 |
| `AIAPIGO_RISK_PLUGIN`、`AIAPIGO_PRICING_PLUGIN` | 未设置 | 仅在插件启用且已批准相应动作时可用。见[契约](plugins/README.md) |

管理端 `config_schema` 返回注册项。`config_set` 只接受允许通用修改的键。密钥禁止写入仓库、命令历史或测试报告。配置版本更新后所有进程重新读取 settings 缓存。健康检查只在受限来源返回配置指纹。
