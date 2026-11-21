---
kind: architecture
name: 后台任务与 PHP 接管边界
category: 横切主题
scope:
  - internal/app/scheduler.go
  - internal/app/relaycron.go
  - internal/config/config.go
source_files:
  - internal/app/scheduler.go
  - internal/app/relaycron.go
  - internal/config/config.go
---

# 后台任务与 PHP 接管边界

## 运行期目录必须分开

`Config` 有两个根，**不能混用**：

| 字段 | 指向 | 用途 |
|---|---|---|
| `Root`（`-root`） | `/www/wwwroot/aiapi.yiqit.top` | 读 `common/config.php`、`.keys/enc.key`、`proxy/`、托管静态资源 |
| `RuntimeDir`（自动推导） | `/www/wwwroot/AIAPIGO/runtime` | 锁文件、每日标记、调试开关、日志 |

`RuntimeDir` 由可执行文件位置推导：二进制在 `bin/` 下 → 取上一层 + `/runtime`
（见 `config.defaultRuntimeDir`）。

**为什么必须分开**，三条都是实测踩到的：

1. **权限打架**：PHP 以 root 建的 `runtime/coding-ref.last` 属主 `root:root`，
   Go 以 www 身份 `os.WriteFile` 直接 `permission denied`。
2. **锁互不可见**：两边各写各的标记，各自判定「今天没跑」→ **每天重复抓取两次**。
3. **调试开关不同步**：PHP 后台开的 `debug.on` Go 读不到，反之亦然。

## 接管关系

| 任务 | 执行者 | 说明 |
|---|---|---|
| mihomo 保活 | **PHP** `proxy/keepalive.sh` | 要管子进程生命周期，不适合放进 Web 服务 |
| coding-ref 每日抓取 | **Go** scheduler | PHP 侧已注释停用 |
| 反代积分刷新 | **Go** scheduler | PHP crontab 的 relay-cron 已注释 |
| 自动签到 | **已关闭** | 改用后台手动签到 |

## 自动签到怎么关的（重要）

**没有改代码**，改的是数据库：`relay_account_state.checkin_enabled = 0`。

PHP 的 `relay_cron_run()` 与 Go 的 `RelayCronRun()` **都读这个字段**，
所以一条 UPDATE 让两边同时停，是最干净的做法：

```sql
UPDATE relay_account_state SET checkin_enabled = 0;
```

日志表现为 `反代调度完成：账号 3，积分 0(失败0)，签到 0(失败0)`。
恢复：把 `checkin_enabled` 改回 1。

## 停掉 PHP 侧的两处（都可回滚）

```bash
# 1) crontab（已备份到 /tmp/www_crontab.bak-*）
crontab -l -u www
# [已由 Go 服务接管] * * * * * php .../scripts/relay-cron.php >> ...

# 2) keepalive.sh 的 coding-ref 段（已备份 keepalive.sh.bak-*）
# 原文 5 行连同 REF_MARK 一起注释
```

**文件一个都没删**：`common/relay-cron.php` 的 `relay_cron_run()` 还被后台
「刷新积分」「一键签到」按钮调用，删了会连带弄坏那些功能。

## 一个遗留权衡

停掉 PHP 的 relay-cron 后，**积分缓存不再自动刷新**（原本每 30 分钟）。

影响：`relay-credit-gate.php` 靠 `relay_account_state.credits_remain` 判断
「积分耗尽就先别选它」。缓存不刷新 → 耗尽账号不会被提前跳过，会请求一次才失败。

兜底存在：缓存超过 `RELAY_CREDIT_GATE_TTL` 时「照常尝试」，不会把账号永久拉黑。
后台「刷新积分」按钮可手动刷。

## 历史日志别误读

`proxy/keepalive.log` 里可能有 `line 62: runtime/coding-ref.last: Permission denied`
——那是停用前的历史记录。判断是否仍在发生：看日志 **mtime 是否在增长**，
而不是看文件里有什么内容。