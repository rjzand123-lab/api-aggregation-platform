---
kind: card
name: 代理转发 mihomo 模块
category: 运维
scope: module
source_files:
  - common/proxy-config.php
  - common/proxy-mihomo.php
  - common/proxy.php
  - common/proxy-request.php
  - common/proxy-failover.php
  - api/admin-routes/proxy.php
  - api/admin-routes/mihomo-token.php
  - api/public.php
  - proxy/control.php
  - proxy/keepalive.sh
  - proxy/gen-config.php
  - proxy/gen-config-merge.php
  - proxy/gen-config-from-db.php
  - proxy/mihomo-direct.php
  - static/js/admin-proxy-nodes.js
---

# 代理转发 mihomo 模块

## 模块定位

让「国内无法直连的 AI 上游」走代理转发的统一方案：后台填入 Clash 订阅链接，本地跑 mihomo（Clash Meta 内核）内核自动测速选节点，PHP 侧只通过 `127.0.0.1:9091` 本地 API 读取/切换节点，mihomo 的启停/更新/保活全部交给 cron 每分钟执行的 `proxy/keepalive.sh`（FPM 不用 exec，PHP 只写标记文件由 cron 处理）。代理配置存 `settings` 表（key=proxy），支持 `mihomo`（订阅+本地代理）与 `manual`（手动固定地址）两种模式。

## 关键设计/机制

### 双层开关：源级 use_proxy + 全局代理配置

- 每个 API 源有 `api_sources.use_proxy`（TINYINT 默认 0=直连 1=经代理转发，`common/migrate.php` 补列）；全局配置由 `common/proxy-config.php` 管理。
- `curl_apply_proxy()`（common/proxy-request.php）只在「源开了 use_proxy 且全局代理已配置」时才给 cURL 挂 `CURLOPT_PROXY`，manual 模式支持 http/https/socks4/socks5 与账号密码。
- `proxy_config()` 三级缓存：进程内静态 → APCu(10s) → Redis(30s) → DB；`proxy_config_save()` 写库后 `cache_clear('all')` 让所有 worker 立即读到新代理，并同步订阅链接到 `proxy/sub_url.txt`（cron 更新订阅时读取，CLI 无数据库连接）。

### mihomo 模式固定端口与超时收紧

- mihomo 模式经 `proxy_resolve()` 解析为 `http 127.0.0.1:7890`；external-controller 固定 `127.0.0.1:9091`（gen-config.php 的 `secure_yaml()` 强制覆盖订阅商自带值，防止 9090 等被系统占用冲突）。
- `mihomo_api()`（common/proxy-mihomo.php）只连 9091，`CONNECTTIMEOUT=1s / TIMEOUT=3s` 收紧超时——注释明确：防止 mihomo 假死/重启时后台节点管理请求拖住 PHP-FPM worker 导致全后台「加载中」。

### cron 保活与标记文件控制（keepalive.sh）

- `stop.flag` 存在 → pkill 停止；`update.flag` 存在 → `gen-config-from-db.php` 读 sub_url.txt 输出订阅链接、`gen-config.php` 重生成配置并重启；无标记 → 未运行则保活启动。
- 启动用 `nohup ./mihomo -d . -f config.yaml > mihomo.log 2>&1 3>&- &`：**3>&- 关闭继承自 cron flock 的 fd3**，否则 mihomo 永久持有 /tmp 锁文件，之后每分钟 cron 的 flock 拿不到锁、保活永久失效。
- 后台 `mihomo_control` 路由只写标记文件并提示「cron 将在 1 分钟内处理」；`proxy/control.php` 是 CLI 版（start/stop/status/update），`valid_sub_url()` 过滤 shell 特殊字符、`proc_open` 用数组形式传参不经过 shell。

### 配置生成：单订阅原样 + 多订阅合并

- 单订阅：`gen-config.php` 拉取后原样保存订阅商 YAML，仅做 `secure_yaml()` 安全调整：`allow-lan: false`、`bind-address: '127.0.0.1'`、external-controller 覆盖为 9091、`mixed-port: 7890`、替换 url-test/fallback 分组的测速 `url` 与 `interval`（值来自 settings 的 `speed_test_interval`/`speed_test_url`）、按 `tun_enable` 追加 TUN 段。
- 多订阅：`gen-config-merge.php` 纯文本解析各订阅 proxies/proxy-groups，分组名加「订阅N-」前缀、组内引用同步加前缀（DIRECT/REJECT 等内置值不加），生成汇总 **AI服务** select 分组（引用各订阅的 AI服务 分组 + DIRECT）。
- 订阅链接 SSRF 防护：仅允许 http/https，`gethostbyname` 解析后拒绝内网/私有地址；拉取用多 UA 尝试（clash-verge/mihomo/ClashforWindows）。

### 节点管理与测速

- `mihomo_nodes()` 读 `/proxies`：Vless/Trojan/Hysteria2/Shadowsocks/Vmess/Http/Socks5 归为节点（取 history 最近一次 delay），Selector/URLTest/Fallback 归为分组，单独追踪 AI服务 分组当前选中。
- `mihomo_delay()` 对 `MIHOMO_TEST_URLS`（3 个 generate_204 地址）用 curl_multi 并行测速、总超时 5s，结果排序取**中位数**（`median` 参数为 false 时只用第一个地址）。
- `mihomo_select()`：目标已是当前选中节点时直接返回 true（mihomo 对「切换到当前节点」返回 400）。

### 走代理失败自动切节点（最多 3 次）

- `common/proxy-failover.php` 的 attempt 闭包：源开 `use_proxy` 且请求失败且 `http==0`（连接失败/超时=节点问题）时，循环 `mihomo_switch_next()` 最多 `PROXY_NODE_MAX_SWITCH=3` 次（常量定义于 common/proxy.php）；上游返回明确错误（http>0）不切节点。全失败返回「无法连接上游（代理节点不可用）」。
- `mihomo_switch_next()`：`flock` 并发锁 + `proxy/node_switch.lock` 记录时间做 **30 秒限频**（避免并发请求频繁切节点导致用旧节点的会话连接被重置），从 AI服务 分组当前选中节点向后轮询下一个可切换节点。

### PUT 204 空 body 与前端直连测速

- `mihomo_api()` 对 2xx 且 body 为空（如 PUT 切换节点返回 204）返回空数组而非 null，与失败区分开。
- 前端 `admin-proxy-nodes.js` 先调 `api/public.php?route=get_delay_token` 取一次性令牌（Redis `delay_token_*`，10s TTL 只能用一次，IP 每分钟 20 个限频），再请求 `proxy/mihomo-direct.php?token=&path=/proxies/{node}/delay`：该校验 Redis 令牌（`unused`→原子 set `used` 防重放）、只放行 `/proxies/` 前缀路径、透传时带环境变量 `MIHOMO_SECRET`。`api/admin-routes/mihomo-token.php`（APCu 版签发，admin.php 公开路由）为另一条签发路径，前端未实际引用。

## 与外部的关系

- `common/proxy.php` 统一 require proxy-config / proxy-mihomo / proxy-failover 等；请求转发入口 `forward_request()`（proxy-request.php）调 `curl_apply_proxy()`。
- 后台管理面：`api/admin-routes/proxy.php` 提供 proxy_get/proxy_save/proxy_nodes/proxy_node_select/proxy_node_delay/mihomo_control；前端 `admin/proxy.html` 节点管理由 admin-proxy-nodes.js 挂载。
- 依赖文件产物：`proxy/config.yaml`、`proxy/mihomo.pid`、`proxy/sub_url.txt`、`proxy/node_switch.lock`、`proxy/stop.flag`、`proxy/update.flag`。
