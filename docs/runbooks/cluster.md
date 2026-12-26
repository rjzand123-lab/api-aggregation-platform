# Linux 多实例运行手册

全新站点使用默认 `./run.sh` 安装。拆分前备份并统一各节点的配置、密钥、版本和 Redis 前缀。每节点独立 runtime 和日志目录。启动示例中每个进程使用独立主机或容器。

```bash
AIAPIGO_MODE=worker AIAPIGO_NODE_ID=w1 ./run.sh
AIAPIGO_MODE=api AIAPIGO_NODE_ID=a1 ./run.sh
AIAPIGO_MODE=api AIAPIGO_NODE_ID=a2 ./run.sh
curl -fsS http://127.0.0.1:23188/readyz
```

同机多进程测试可用 `bin/aiapigo -root "$PWD" -mode api -node-id a2 -addr 127.0.0.1:23189`。同一主机使用独立的程序目录。`all` 要与拆分节点共享会话时显式传 `-shared-sessions`。Redis 应用独立网络和访问控制，仅支持单个逻辑 Redis 服务。会话和队列不可共享非受信租户的键空间。

默认每进程 MySQL 24 条、Redis 16 条。`AIAPIGO_DB_POOL`、`AIAPIGO_REDIS_POOL` 控制上限。启动迁移另用一个专属连接。数据库容量按进程数乘以上限再留出迁移、运维和备份连接。`AIAPIGO_DB_TIMEOUT` 默认 8 秒，单位为单次读写。先看排队和慢查询再调整。

滚动顺序为备份、确认 N-1 兼容、启动一台新 Worker、检查 Redis 中带前缀的 `ha:worker` 的 TTL、启动一台新 API。负载均衡只接收 `/readyz` 为 200 的节点。先摘旧节点再发 SIGTERM，保留至少 45 秒退出时间，逐台复核长连接与账本。在途超长请求可能超过 20 秒 HTTP 保护窗口。`/healthz` 仅表示进程存活。Worker 心跳每秒刷新，超时 15 秒。配置版本轮询一秒，超时或网络故障期间不保证延迟。故障回退先停新增流量，保留只增表列，对数据库做离线核对后再确定恢复路径。
