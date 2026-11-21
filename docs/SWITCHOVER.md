# 切换记录（历史归档）

> **状态：本次切换已完成，本文仅作历史记录保留。**
>
> 项目已于 2026-11 完成从 PHP 到 Go 的切换，原 PHP 站
> `/www/wwwroot/aiapi.yiqit.top` **已被删除**。
> 下文描述的「切换步骤」「回滚到 PHP」**已不再适用**——那条路已经不存在。
>
> **当前实际状态**见 [`wiki/zh/content/部署运维/部署与切换.md`](../wiki/zh/content/部署运维/部署与切换.md)
> 与 `README.md`。

---

## 当前实际部署形态（取代本文原有内容）

| 项 | 值 |
|---|---|
| 站点根 | `/www/wwwroot/api.yiqion.cn` |
| 运行时 | 单一 Go 二进制，`bin/aiapigo` |
| 监听 | `0.0.0.0:23188` |
| nginx | 全站 `proxy_pass http://127.0.0.1:23188`，**无 fastcgi/PHP 解析** |
| 数据库 | MySQL，库 `api_yiqion_cn` |
| 缓存 | Redis，前缀 `aiapi:` |
| 配置 | `common/config.php`（PHP 数组语法，Go 只解析不执行） |
| `common/*.php` | **已于 2026-11-22 全部删除**（能力已等价迁移为 Go） |
| 全新安装 | `./bin/aiapigo -install -install-db -root <站点根>` |

启动命令：

```bash
cd /www/wwwroot/api.yiqion.cn
./run.sh          # 内部执行 bin/aiapigo -root <站点根> -addr 0.0.0.0:23188
```

健康检查：

```bash
curl -s http://127.0.0.1:23188/healthz
# {"config_stale":false,"db":true,"db_name":"api_yiqion_cn","ok":true,"redis":true}
```

---

## 历史内容（仅存档，勿据此操作）

以下是切换当时记录的检查清单，保留原因：它解释了若干**至今仍生效**的设计决定
（为什么 Cookie 名带 `_GO` 后缀、为什么 404 降级为 400、为什么 runtime 目录要独立）。
阅读时请只把它们当作「设计由来」，不要当作当前操作指引。

### 为什么 Cookie 名是 `APIGWADMIN_GO` / `APIGWUSER_GO`

切换期 PHP 与 Go 并存，同名 Cookie 会互相覆盖导致随机掉登录。加 `_GO` 后缀隔离。
PHP 删除后已无冲突，但改名会让所有已登录会话失效，因此**保持现状**。

### 为什么 API 的 404 一律降级为 400

PHP 时代 nginx 的 `error_page 404` 会把响应体换成 HTML 错误页，前端拿不到 JSON
文案。Go 侧当前已无此问题（nginx 只做反代），但前端按状态码判断的逻辑仍在，
改动会引入回归，因此**保持现状**。

### 为什么 runtime 目录要与站点根分开

PHP 与 Go 并存时，两边各写各的迁移标记会导致「各自判定今天没跑 → 每天重复抓取
两次」，且 `root:root` 与 `www` 属主冲突会 `permission denied`。PHP 删除后冲突
已消失，但「站点根放内容、runtime 放可变状态」这个划分仍然合理，因此**保持现状**。

### 为什么 `common/config.php` 仍用 PHP 数组语法

它是当年 PHP 站点生成的配置文件，Go 用 `phpScalar()` 解析其中的数组字面量。
改成 JSON/YAML 需要同步改配置生成流程，收益不足，因此**保持现状**。
注意：这**不代表项目是 PHP 项目**，Go 从不执行其中的 PHP 代码。

### 迁移版本标记 `install/.migrated`

生产库该文件内容为 `46`，表示当年 PHP 侧 `common/migrate.php` 的 46 步迁移
已执行完毕。**不要覆盖它**——它会丢失「这个库经历过哪些迁移」的信息。
全新安装（`-install`）时，若标记已存在且非空则不写入。
