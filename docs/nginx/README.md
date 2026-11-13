# Nginx 配置（纳入版本控制）

本目录保存线上站点的 nginx 配置副本。**它不受宝塔面板管理**，重装/迁移站点后会丢失——
此前已有两次因此踩坑：

- 伪静态文件被清空 → `/v1/*` 全部 404（PHP 的 404 又被 `fastcgi_intercept_errors`
  转成 `/404.html`，表现为「接口不存在」的 HTML 页面）
- 敏感路径收口缺失 → `/.keys/enc.key`（加密主密钥）、`proxy/config.yaml`（节点密码）
  等文件可被公网直接下载

因此，**修改线上 nginx 后必须同步更新本目录并提交**，部署新机器时从这里复制过去。

## 文件对照

| 仓库文件 | 线上位置 |
|---|---|
| `docs/nginx/site.conf` | `/www/server/panel/vhost/nginx/<域名>.conf` |
| `docs/nginx/rewrite.conf` | `/www/server/panel/vhost/rewrite/<域名>.conf` |

## 部署步骤

```bash
# 1. 复制（替换为实际域名）
cp docs/nginx/site.conf    /www/server/panel/vhost/nginx/aiapi.yiqit.top.conf
cp docs/nginx/rewrite.conf /www/server/panel/vhost/rewrite/aiapi.yiqit.top.conf

# 2. 按环境修改 site.conf 中的这些值：
#    - server_name（域名 + 内网 IP）
#    - ssl_certificate / ssl_certificate_key 路径
#    - root 站点根目录
#    - listen 端口（本项目内网常用的 83 端口按需保留）
#    注意：rewrite.conf 里如有 fastcgi_pass 需与站点 PHP 版本一致（当前 8.3）

# 3. 语法检查并重载
nginx -t && nginx -s reload
```

## ⚠️ 最关键的一条：规则顺序

`site.conf` 中「敏感路径收口」那一段**必须放在 `include enable-php-83.conf;` 之前**。

原因：nginx 的 regex location **按书写顺序取第一个命中**。PHP 处理器本身是 regex
（`location ~ [^/]\.php(/|$)`），而伪静态文件是经 `include` 加载在 PHP 之后的。
如果把安全拦截写在伪静态文件里，`*.php` 会先被 PHP 接管，拦截规则永远不生效。

实测教训：第一版把拦截写进 rewrite.conf，`common/config.php` 和
`proxy/control.php` 仍返回 200；移到 PHP include 之前后全部 404。

## 本配置提供的两层保护

**1. 敏感路径收口**（`site.conf`，PHP location 之前）

| 路径 | 说明 |
|---|---|
| `/.keys/` | 加密主密钥，泄露 = 所有上游 Key 密文等于明文 |
| 根目录点文件 | `.migrated`、`.env`、`.user.ini` 等兜底 |
| `/common/` `/scripts/` `/docs/` `/wiki/` | 只被 PHP include，不应直接对外 |
| `/install/` | 保留 `*.php` 入口（`_guard.php` 已限局域网），静态文件与迁移标记不外泄 |
| `/proxy/` | 整目录封闭：含 mihomo 二进制、节点密码、订阅 token 与可执行的 CLI 脚本 |

**2. 静态资源不缓存**

```nginx
location ~* \.(js|css)$ { expires -1; }
```

原配置是 `location ~ .*\.(js|css)?$ { expires 12h; }`，有两个问题：

- `(js|css)?` 分组可选，实际能匹配**任意含点的路径**（含 `.php`），靠书写顺序侥幸没出事
- 12 小时强缓存导致改 JS 后用户拿不到新版本，历史上被迫用「文件名加日期戳」规避

现在改为 `no-cache` + ETag/304：内容变更立即生效，未变更时返回 304 几乎不耗流量，
**静态资源已回归稳定文件名，不再需要日期戳**。

## 验证命令

```bash
# 敏感路径应全部 404
for p in .keys/enc.key proxy/config.yaml proxy/sub_url.txt common/config.php \
         wiki/memory/PROJECT.md install/install.lock; do
  printf '%-28s %s\n' "$p" \
    "$(curl -sk -o /dev/null -w '%{http_code}' -H 'Host: <域名>' \
       -H 'X-Forwarded-Proto: https' -H 'CF-Ray: test' "https://127.0.0.1/$p")"
done

# 静态资源应返回 no-cache
curl -skI -H 'Host: <域名>' https://127.0.0.1/static/js/common.js | grep -i cache-control

# 网关应能正常鉴权（401 = 正常，未带密钥）
curl -sk -o /dev/null -w '%{http_code}\n' -H 'Host: <域名>' https://127.0.0.1/v1/models
```

## 注意事项

- **不要**在宝塔面板选 ThinkPHP/Laravel 等预设伪静态模板，会覆盖 `rewrite.conf`
- 站点经 Cloudflare 代理且 SSL 为 Flexible 时，本地 curl 测试需带
  `X-Forwarded-Proto: https` 与 `CF-Ray` 头，否则会先吃到 `bootstrap.php` 的 301 跳转
- `<域名>.conf` 在宝塔里权限为 `600 root`，改动需 root；改完记得同步回本目录
