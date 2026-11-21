# 资源占用基线

实测环境：本机，Go 1.27.4，MySQL 5.7，Redis 8。

## 稳态指标

| 场景 | RSS | 文件描述符 | goroutine |
|---|---|---|---|
| 启动空载 | 9.3 MB | 6 | 2 |
| 300 次 /v1/models | 19.2 MB | 42 | — |
| 60 次流式请求 | 18.4 MB | 36 | — |
| 持续压测 3 轮（60 次流式） | **稳定 18.4–18.9 MB** | **稳定 36** | **2** |

**结论：无内存泄漏、无 fd 泄漏、无 goroutine 泄漏。**

## 连接池分配

| 目标 | 连接数 | 对应配置 |
|---|---|---|
| MySQL | 20 | `PoolSize: 24`（实际用到 20） |
| Redis | 16 | `PoolSize: 16` |
| 上游 API | 10 | `MaxIdleConnsPerHost: 10` |

上游连接数严格卡在 `MaxIdleConnsPerHost`，空闲时以 keepalive 复用，不会无限增长。

## 已知的故障降级行为

| 故障 | 行为 | 实测 |
|---|---|---|
| Redis 假死（STOP） | 熔断后降级到 DB | 首次 6.0s，后续 **15ms**，功能正常 |
| Redis 不可达 | 直接失败并降级 | 立即返回错误 |
| DB 不可达 | 返回错误，不 panic | — |
| 上游不可达 | 快速失败 | **0.4ms** |
| 服务重启 | 无状态丢失 | 17 模型 + 真实请求正常 |

## 一个曾修复的真实泄漏

**流式转发的上游连接不释放**：`ForwardOnce` 把 `context.CancelFunc` 存进 `res.cancel`，
但调用方只 `StreamBody.Close()` 从不调用它，导致 `http.Transport` 不回收连接。

修复：给 `StreamBody` 包一层 `cancelOnClose`，Close 时自动 cancel。
虽然连接池上限挡住了 fd 无限增长，但每个请求会多占一个 goroutine 直到 180s 超时。
修复后 goroutine 数在 50 次请求后仍为基线值。

## 如何复现本基线

```bash
./bin/aiapigo -root /www/wwwroot/aiapi.yiqit.top -addr 0.0.0.0:23188 &
PID=$(pgrep -x aiapigo)

# 基线
ps -o pid,rss -p $PID
ls /proc/$PID/fd | wc -l

# 加压（需要测试密钥）
for i in $(seq 1 100); do
  curl -s -o /dev/null -H "Authorization: Bearer $KEY" http://127.0.0.1:23188/v1/models &
done; wait

# 再测：RSS 应在 ~19MB，fd 应在 ~42，不再增长
```
