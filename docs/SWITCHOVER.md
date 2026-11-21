# 切换检查清单

从 PHP 站点（`/www/wwwroot/aiapi.yiqit.top`）切换到 Go 服务，**不碰 nginx 配置文件本身**，
只改站点根目录指向（宝塔面板操作）与反代规则。

> **重要前置**：本文档只描述「需要你做的事」，所有命令都需你自己在宝塔/终端执行。
> 实现过程中所有 nginx 配置均未改动。

---

## 一、切换前检查（在 PHP 站点仍运行时执行）

### 1.1 确认 Go 服务可启动

```bash
cd /www/wwwroot/AIAPIGO
GOCACHE=/tmp/gocache-aiapigo go build -o bin/aiapigo ./cmd/aiapigo
./run.sh
```

启动日志应包含：

```
配置加载完成: db=... redis=... prefix="aiapi:" tz=Asia/Shanghai
定时任务已启动（每分钟检查，coding-ref 每日一次）
HTTP 服务监听 0.0.0.0:23188
```

另开终端验证：

```bash
curl -s http://127.0.0.1:23188/healthz
# {"db":true,"ok":true,"redis":true}
```

### 1.2 确认数据一致性基线

切走之前，记录 PHP 侧的当前值（切换后用同样命令对比）：

```bash
cd /www/wwwroot/aiapi.yiqit.top
php -r 'require "common/bootstrap.php";
echo "users=", db()->query("SELECT COUNT(*) FROM users")->fetchColumn(),
     " keys=", db()->query("SELECT COUNT(*) FROM client_keys")->fetchColumn(),
     " sources=", db()->query("SELECT COUNT(*) FROM api_sources")->fetchColumn(),
     " logs=", db()->query("SELECT COUNT(*) FROM request_logs")->fetchColumn(),
     " balance_sum=", db()->query("SELECT COALESCE(SUM(balance),0) FROM users")->fetchColumn(),
     "\n";'
```

把输出抄下来，切换后对比。

### 1.3 确认文件属主（关键，历史上因此 502 过多次）

Go 二进制若由 root 构建，**必须**由 www 可执行、可读所有配置：

```bash
ls -ld /www/wwwroot/AIAPIGO
ls -l /www/wwwroot/AIAPIGO/bin/aiapigo
ls -l /www/wwwroot/AIAPIGO/run.sh
```

要求：`bin/aiapigo` 至少 `www` 可执行（建议 `chown www:www` 后 `chmod 755`），
`run.sh` 需 `755` 且 `www` 可读可执行（面板以 www 身份调用它）。

`.keys/enc.key` 必须 www 可读，否则上游密钥无法解密：

```bash
ls -l /www/wwwroot/aiapi.yiqit.top/.keys/enc.key
```

### 1.4 确认 cron 归属

```bash
crontab -l -u www | grep -E 'aiapi|keepalive|relay-cron'
```

预期两行（**切换后保持不变**）：

```
* * * * * /www/wwwroot/aiapi.yiqit.top/proxy/keepalive.sh
* * * * * /www/server/php/83/bin/php /www/wwwroot/aiapi.yiqit.top/scripts/relay-cron.php
```

说明：

- `keepalive.sh` **继续负责 mihomo 保活 + 订阅更新**（它要管理二进制进程，不适合放进 Web 服务）
- `relay-cron.php` **继续负责反代账号签到**（依赖 PHP 脚本，Go 未接管）
- coding-ref 每日抓取：Go 与 PHP **共用同一标记文件** `runtime/coding-ref.last`，两侧不会重复抓取

⚠️ **切换后不要把 PHP 站点目录删掉**——上面两个 cron 仍指向它。

---

## 二、切换操作

### 2.1 启动 Go 服务为常驻进程

**首选方式：宝塔 Go 项目 + `run.sh`**

宝塔 → 网站 → Go 项目 → 添加，各栏填写：

| 栏目 | 值 |
|---|---|
| 项目可执行文件 | `/www/wwwroot/AIAPIGO/run.sh` |
| 项目名称 | `AIAPIGO` |
| 项目端口 | `23188` |
| 执行命令 | `/www/wwwroot/AIAPIGO/run.sh` |
| 运行用户 | `www`（**必须**，`.keys/enc.key` 是 `www:www 600`，root 反而读不到） |
| 开机启动 | 勾选 |
| 绑定域名 | **留空**（80/443 已被现有站点占用，抢了会顶掉原项目） |

`run.sh` 把启动前置条件拆成 6 个编号步骤逐项自检并打印 PASS/FAIL，
失败时直接给出修复命令——比面板那句笼统的「启动失败」好定位得多：

```
步骤 1：二进制存在且可执行
步骤 2：站点根目录与 PHP 配置可读
步骤 3：runtime 目录可写
步骤 4：监听端口未被占用
步骤 5：MySQL 与 Redis 连通性
步骤 6：启动服务（exec 接管本进程）
```

**为什么用 run.sh 而不是直接填二进制**：`run.sh` 末尾的 `exec` 让脚本进程被
`aiapigo` 替换，面板记录的 PID 就是真实服务进程。若不走 `exec`，面板 stop 杀的是
外层脚本，服务会变成孤儿进程停不掉（`ynxy` 的 run.sh 同样为此用了 exec）。

端口与站点根是脚本内的 `SITE_ROOT` / `LISTEN_ADDR` 两个变量，改配置只改这里，不用动面板。

**备选方式：systemd**（不使用宝塔面板时）：

```ini
[Unit]
Description=aiapigo (Go 复刻的 API 网关)
After=network.target mysqld.service redis.service

[Service]
Type=simple
User=www
Group=www
WorkingDirectory=/www/wwwroot/AIAPIGO
ExecStart=/www/wwwroot/AIAPIGO/run.sh
Restart=always
RestartSec=3

[Install]
WantedBy=multi-user.target
```

```bash
systemctl daemon-reload
systemctl enable --now aiapigo
systemctl status aiapigo
```

### 2.2 宝塔站点根目录指向

**两种可选方案，选一个：**

#### 方案 A：站点根改为 Go 目录（最彻底）

1. 宝塔 → 网站 → 设置 → 网站目录
2. 把「网站目录」改为 `/www/wwwroot/AIAPIGO`
3. **关闭「防跨站攻击(open_basedir)」**（Go 需读 `aiapi.yiqit.top/.keys/`、`runtime/`）
4. 运行目录设为 `/`

这样所有请求都到 Go，静态资源需要 Go 那边有。**但前端 html/js 仍在 PHP 站点目录**，所以需要在 Go 目录建软链接：

```bash
cd /www/wwwroot/AIAPIGO
ln -s /www/wwwroot/aiapi.yiqit.top/static static
ln -s /www/wwwroot/aiapi.yiqit.top/user user
ln -s /www/wwwroot/aiapi.yiqit.top/yqapi yqapi
ln -s /www/wwwroot/aiapi.yiqit.top/index.html index.html
ln -s /www/wwwroot/aiapi.yiqit.top/404.html 404.html
```

#### 方案 B（更简单）：保持站点根不变，把 /v1 与 /api 反代到 Go

1. 宝塔 → 网站 → 设置 → 反向代理 → 添加
2. 目标 URL：`http://127.0.0.1:23188`
3. 代理目录：`/v1`、`/api`
4. **保留**原有的伪静态规则（`/v1/(.*)` → `/v1/index.php/$1`）——反代优先于 rewrite，不会冲突

这样静态资源、`yqapi/`、`user/` 全由 nginx 直出（与现在完全一样），只有动态接口走 Go。

**推荐方案 B**：改动最小、回滚最快、静态资源零风险。

### 2.3 验证（切换后立即执行）

```bash
bash /www/wwwroot/AIAPIGO/scripts/smoke-test.sh
```

---

## 三、回滚（任何一步不对就执行）

方案 B 回滚：宝塔反向代理里删掉 `/v1` 与 `/api` 两条规则，reload nginx。

方案 A 回滚：站点目录改回 `/www/wwwroot/aiapi.yiqit.top`，运行目录改回 `/`，reload nginx。

数据无需回滚——Go 与 PHP 读写**同一套数据库与 Redis**，不会产生分叉。

```bash
systemctl stop aiapigo   # 停 Go 服务（可选）
```

---

## 四、切换后需要关注的差异

| 项 | PHP 侧行为 | Go 侧行为 | 影响 |
|---|---|---|---|
| 未知 `/v1/*` 路由 | 返回 nginx 404 HTML 页 | 返回结构化 JSON 404 | **Go 更正确**，客户端能拿到错误文案 |
| 管理端/用户端登录 | 复用 PHP 会话文件 | 独立 Cookie 会话 | 切换后需重新登录一次 |
| 反代协议 | 全部可用 | **7 套全部实现** | 见下节 |
| 质量保障模块 B/C/D/E | 只记录 | 未实现 | 这些开关当前均为 0（关闭），无行为差异 |
| Trae 上传解析 | 用 PDO SQLite | **手写 SQLite 解析器**（零依赖，纯内存）| 已用真实文件验证，行为等价 |
| 登录会话 | PHP session（secure cookie）| Go 独立 cookie（`APIGWADMIN_GO`）| 切换后需重新登录一次 |

### 4.1 功能覆盖实测（第 36 轮后）

| 维度 | 状态 |
|---|---|
| 前端调用的 89 个 route | **全部已实现，零缺口** |
| 管理端 API | 85 条 |
| 用户端 API | 28 条 |
| 公开 API（`api/public.php`） | 4 条（sources/models/prices/get_delay_token）|
| `/v1` 端点 | 4 个（chat/responses/messages/models + count_tokens）|

### 4.2 反代协议覆盖情况（7 套全部已实现）

| 协议 | Go 实现 | 验证程度 | 数据库中的源 |
|---|---|---|---|
| `openai` | ✅ | 真实流量 | 16 个（7 启用） |
| `anthropic` | ✅ | 单元测试 | 0 个 |
| `workbuddy` | ✅ | **真实调通**（积分/签到/模型目录） | 1 个（启用） |
| `trae` | ✅ | **真实调通**（对话/积分/签到/倍率/目录） | 1 个（启用） |
| `kiro` | ✅ | 单元测试（凭据已过期，待重新登录） | 1 个（**已停用**） |
| `qoder` | ✅ | COSY 签名与 PHP **逐字段对齐**；无可用凭据 | 0 个 |
| `qwen-code` | ✅ | 设备码登录**真实可用**；token 交换被出口 IP 的 WAF 拦（405，与 PHP 同） | 0 个 |
| `iflow` | ✅ | 凭据/错误信封/静态目录；无可用 Key | 0 个 |
| `gemini-cli` | ✅ | 凭据/续期/项目发现/Schema 清洗/响应转换；无可用凭据 | 0 个 |

**结论**：当前所有启用中的源（7 个 openai + WorkBuddy + Trae）在 Go 侧都可用，
且 WorkBuddy / Trae 已用真实凭据跑通对话与账号接口。

后 4 套协议（qoder / qwen-code / iflow / gemini-cli）的**代码已完整实现**，
但数据库里没有对应凭据，因此只能验证到「协议形状与错误路径与 PHP 一致」这一层。
拿到凭据后即可直接使用，无需改代码。

### 4.3 协议实现的验证方式

每个协议的关键算法都用 PHP 当 oracle 逐字段比对过（不是凭记忆写的）：

| 算法 | 比对方式 | 结果 |
|---|---|---|
| Qoder Encode=1 编码 | PHP `qoder_encode_body()` 6 组输入 | 字节完全一致 |
| Qoder COSY 请求头 | PHP `qoder_cosy_headers()` 11 个头 | 全部一致（含 Bodyhash） |
| Gemini JSON Schema 清洗 | PHP `geminicli_clean_schema()` | 语义完全一致 |
| Gemini messages→contents | PHP `geminicli_messages_to_contents()` | 语义完全一致（含 tool 往返） |
| Trae 倍率解析 | 真实上游 64 个模型 | 零字段差异 |
| Trae 模型目录 | 真实上游 10 个模型 | 零字段差异 |
| Trae 积分 | 真实上游 | 零字段差异 |

---

## 五、切换后验证计费连续性

```bash
cd /www/wwwroot/aiapi.yiqit.top
php -r 'require "common/bootstrap.php";
// 切换后新产生的日志（最近 10 分钟）
$r = db()->query("SELECT COUNT(*) c, SUM(status=1) ok FROM request_logs WHERE created_at >= DATE_SUB(NOW(), INTERVAL 10 MINUTE)")->fetch();
echo "近10分钟请求: ", $r["c"], " 成功: ", $r["ok"], "\n";
$b = db()->query("SELECT COUNT(*) c, COALESCE(SUM(amount),0) s FROM balance_logs WHERE created_at >= DATE_SUB(NOW(), INTERVAL 10 MINUTE) AND type=\"consume\"")->fetch();
echo "近10分钟消费流水: ", $b["c"], " 笔 合计: ", $b["s"], "\n";
$t = db()->query("SELECT total_tokens FROM usage_totals WHERE id=1")->fetchColumn();
echo "全站累计 token: ", $t, "\n";'
```

判据：

- 请求数与成功数**不为 0**（说明有流量且成功）
- 消费流水**有记录**且金额为负（说明扣费在工作）
- 累计 token **持续增长**（说明 usage_totals 在累加）

---

## 六、本文档的边界

本文档**不含**任何 nginx 配置文件的实际修改内容——按用户要求，nginx 由你自己操作，
实现方未执行任何 nginx 命令、未改动任何 nginx 配置文件。

---

## 附：当前实际部署方式（2026-11-20 起）

服务已改为 **systemd 托管**，不再依赖宝塔 Go 项目面板与 www 用户 crontab。

### 服务管理

```bash
systemctl status aiapigo      # 状态
systemctl restart aiapigo     # 重启（改完配置/换二进制后用）
systemctl stop aiapigo        # 停止
systemctl enable aiapigo      # 开机自启（已启用）
journalctl -u aiapigo -f      # 实时日志
journalctl -u aiapigo -n 100  # 最近 100 行
```

单元文件：`/etc/systemd/system/aiapigo.service`
- `User=www`（必须：`.keys/enc.key` 与 `common/config.php` 是 www:www 600）
- `ExecStart=/www/wwwroot/AIAPIGO/run.sh`（走 6 步自检，失败给出修复命令）
- `Restart=always` / `RestartSec=3`（崩溃 3 秒后自动拉起，已实测）

### 站点根已自治

`run.sh` 的 `SITE_ROOT` 与 `main.go` 的 `-root` 默认值均已改为
`/www/wwwroot/AIAPIGO`，**不再依赖 `/www/wwwroot/aiapi.yiqit.top`**。

从旧站点复制过来的内容（全部为 cp，旧目录未动）：

```
common/config.php   .keys/enc.key   install/.migrated
proxy/（mihomo + 配置 + 订阅）      static/   yqapi/   user/
index.html   404.html
```

### mihomo 已内置（不再需要 keepalive.sh）

Go 的 scheduler 每分钟接管全部职责，见 `internal/app/mihomo.go`：

| 动作 | 触发 | 实测 |
|------|------|------|
| 保活 | 端口 7890 不通则拉起 | 杀掉后 35–45 秒恢复 |
| 停止 | 后台点停止 → 写 stop.flag | 50 秒内生效 |
| 启动 | 后台点启动 → 删 stop.flag | 15 秒内生效 |
| 更新订阅 | 后台点更新 → 写 update.flag，Go 拉订阅生成 config.yaml 并重启 | 35 秒完成 |

**www 用户的 crontab 已全部注释**（备份：`/tmp/crontab-www-20261120-215859.bak`）：

```
# [已由 Go 内置接管] * * * * * .../aiapi.yiqit.top/proxy/keepalive.sh
# [已由 Go 服务接管] * * * * * .../relay-cron.php
```

### 与 PHP 原站的差异（契约已逐项对齐）

管理端 98 个路由、用户端 31 个路由与 PHP 一一对应；核心 24 个路由的
返回字段经 A/B 对比（PHP :83 vs Go :23188）**零差异**。

已知并已修复的契约偏差：`relay_status`/`relay_sources`（items）、`logs`
（groups）、`models`（分页）、`naming_settings`、`routing_settings`、
`price_list`（enforce）、`billing_switch`（enforce）、`redeem_list`（stat）、
`balance_logs`（pages）、`register_status`（recent）、`debug_status`。

未移植：多订阅合并（`gen-config-merge.php`）。当前只配了 1 个订阅，
`MihomoRegenerateConfig` 遇到多订阅会**明确报错**而非生成半截配置。
