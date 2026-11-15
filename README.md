# API 聚合网站

把多个 AI 服务商聚合成**一套 OpenAI 兼容接口**的自用网关。一个地址、一个密钥，
就能在 Cherry Studio、ChatGPT Next Web、OpenWebUI、Claude Code 等任意客户端里调用所有模型；
上游限流或故障时自动切换备用渠道，客户端无需改代码。

- **三协议互通**：OpenAI `chat/completions`、`responses` 与 Anthropic `messages` 相互转换
- **多上游容灾**：同一模型可有多条渠道，失败/限流自动切换；同渠道多账号按密钥轮换
- **档位隔离**：密钥按档位（免费 / 中等 / 高级 / 付费）授权，跨档位调用直接拒绝
- **按 Token 计费**：输入、缓存命中、输出分开计价；支持厂商官方峰谷价自动切换
- **零依赖前端**：原生 JS + 静态 HTML，无构建、无 CDN

---

## 目录结构

```
/
├── index.html              首页（根目录唯一业务页面）
├── 404.html                统一 404
├── admin/                  管理后台（静态 SPA + index.php 入口）
├── user/                   个人中心（静态 SPA + index.php 入口）
├── api/                    纯 JSON 后端
│   ├── _init.php           统一网关：会话 / 权限 / CSRF / JSON 响应
│   ├── public.php          无鉴权的公开接口（首页数据）
│   ├── user.php            用户端 API
│   ├── admin.php           管理后台 API
│   └── {admin,user}-routes/ 按业务域拆分的路由实现
├── v1/                     OpenAI / Anthropic 兼容入口
├── common/                 公共层（配置 / DB / 认证 / 选源 / 转发 / 计费 / 迁移）
├── static/                 css / js（本地资源，无外链）
├── install/                安装向导 + schema.sql + 安装锁
├── proxy/                  mihomo 出站代理（二进制 / 配置 / 保活脚本）
├── scripts/                运维脚本（CLI）
├── docs/                   文档（nginx 配置、补丁存档、设计说明）
├── runtime/                运行时产物（日志 / 上传，nginx 已屏蔽）
└── wiki/                   项目知识库（长期积累的经验，纳入 git）
```

原则：根目录只放一个入口页；公共组件按角色拆分（admin 用管理端、user 用用户端），不重复实现；
配置集中在 `common/config.php`；外部资源一律下载到本地。

---

## 部署

### 1. 环境要求

| 项 | 要求 |
|---|---|
| PHP | 8.3（必需扩展：`pdo_mysql` `curl` `openssl` `mbstring` `json`；建议 `redis` + `apcu`） |
| MySQL | 5.7+（InnoDB / utf8mb4） |
| Nginx | 任意较新版本；**需要配置伪静态**，见下 |
| 可选 | 本地 mihomo（仅当某些上游需要走代理时） |

### 2. 安装

1. 把仓库放到站点根目录，确保 Web 用户可读（宝塔下通常是 `www:www`，文件 644）
2. 浏览器访问 `https://你的域名/install/` → 按向导四步走：
   **① 环境检查 → ② 数据库 → ③ 管理员账号 → ④ 完成**
3. 向导会生成 `common/config.php`（含数据库口令，**不要提交进仓库**）与 `install/install.lock`
4. 登录 `/admin/` 配置「API源」与「费率」，把密钥发给使用者

> 安装目录默认只允许**局域网来源**访问（`install/_guard.php` 仅放行 `192.168.0.0/16`）。
> 装完后建议把 `install/` 目录改名或移出站点根目录。

### 3. Nginx 配置（必须）

完整说明见 **[docs/nginx/README.md](docs/nginx/README.md)**，其中包含可直接粘贴的站点配置与验证命令。
最短版本（宝塔 → 网站 → 伪静态）：

```nginx
location /v1/ {
    if ($request_uri ~ \.php) { break; }
    rewrite ^/v1/(.*)$ /v1/index.php/$1 last;
}
```

⚠️ 两条硬性要求，漏了会出事故：

1. **敏感路径收口必须放在 PHP location 之前**。nginx 的 regex location 按书写顺序取第一个命中，
   而 PHP 处理器本身是 regex；写进伪静态文件（加载在 PHP 之后）等于没写。
   需要收口的目录：`.keys/`、`common/`、`scripts/`、`docs/`、`wiki/`、`install/`、`proxy/`。
2. **静态资源不要设长缓存**。本项目采用 `expires -1` + ETag（`no-cache`），改版后刷新即生效；
   如果设成 `expires 12h`，改 JS 后用户会长时间拿到旧文件。

### 4. 上线后自检

```bash
# 敏感路径应全部 404
for p in .keys/enc.key proxy/config.yaml proxy/sub_url.txt common/config.php \
         wiki/memory/PROJECT.md install/install.lock; do
  printf '%-28s %s\n' "$p" \
    "$(curl -sk -o /dev/null -w '%{http_code}' -H 'Host: 你的域名' \
       -H 'X-Forwarded-Proto: https' "https://127.0.0.1/$p")"
done

# 网关应返回 401（正常鉴权流程）
curl -sk -o /dev/null -w '%{http_code}\n' -H 'Host: 你的域名' https://127.0.0.1/v1/models
```

---

## 使用者接入

1. 登录 `/user/login.html`（账号由管理员开通）
2. 在「密钥管理」创建密钥——**明文只显示一次**，库中只存哈希，丢了只能重建
3. 把地址和密钥填进客户端

**地址怎么填**（取决于工具有没有「协议 / 接口类型」选项）：

| 工具情况 | OpenAI 兼容 | Anthropic |
|---|---|---|
| 有协议选项（Cherry Studio / OpenWebUI 等） | `https://你的域名/v1` | `https://你的域名`（不带 `/v1`） |
| 只有一个地址框、不自动拼路径 | `https://你的域名/v1/chat/completions` | `https://你的域名/v1/messages` |

**模型名**以 `/v1/models` 返回的 `id` 为准。同名模型可能在不同上游有多种写法，
网关已按模型身份归一，调用时用清单里的名字即可。

```bash
curl https://你的域名/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer <你的密钥>" \
  -d '{"model":"deepseek-flash","messages":[{"role":"user","content":"你好"}],"stream":true}'
```

Claude Code 只需四个环境变量（地址不带 `/v1`）：

```bash
export ANTHROPIC_BASE_URL=https://你的域名
export ANTHROPIC_API_KEY=<你的密钥>
export ANTHROPIC_MODEL=deepseek-flash
export ANTHROPIC_SMALL_FAST_MODEL=deepseek-flash
```

---

## 核心概念

### API 源

每个上游服务商是一条「API 源」，记录地址、协议、优先级、支持的模型、代理开关等。
同名模型可挂在多条源上——选源按 `priority` 升序取第一个「支持该模型且未被限流」的源，
失败自动切下一条。

### 客户端密钥与档位

- `key_type`：`0` 免费 / `1` 中等 / `2` 高级 / `3` 通用 / `4` 付费 / `5` 全权限 / `NULL` 超级密钥 / `6` 反代
- `key_tiers`：可调用档位**掩码**——免费 `1`、中等 `2`、高级 `4`、付费 `8`（可多选叠加）
- 反代密钥（`6`）用于第三方渠道（Trae / WorkBuddy 等），同时可按掩码访问普通源

### 用户等级

`0` 初级 / `1` 中级 / `2` 高级 / `3` 赞助 / `4` 特权。等级决定可创建的密钥档位上限、
每分钟请求数（RPM）与并发上限。特权等级不受限速约束。

### 计费

- `price_rules` 按权重匹配：**源+精确模型(3) > 全站+精确模型(2) > 源+通配(1) > 全站+通配(0)**
- 单位「元 / 每百万 token」（与厂商官方报价同口径）；输入、缓存命中、输出分开计
- **峰谷价**：部分厂商（如 DeepSeek）官方区分高峰/空闲时段，
  高峰 = 北京时间周一至周五 9:00–12:00、14:00–18:00（不含法定节假日），空闲价为高峰的一半。
  规则的 `*_price_offpeak` 为 NULL 表示该模型不分峰谷。节假日表在 `settings.billing_holidays`
- **未配价的新模型**：按模型家族参考价自动定价（`common/billing-family-price.php`），
  无需逐个手工配置

### 模型身份

同一模型在不同上游写法不同（`deepseek-flash` / `deepseek-v4-flash` / `DeepSeek-V4.1-Flash` …）。
`common/billing-model-canonical.php` 统一归一到规范名，**计费与模型清单共用同一套归一逻辑**，
所以「一条规则覆盖同一模型的全部写法」才成立。

---

## 接口一览

### `/v1/*`（对外，Bearer 或 `x-api-key`）

| 路径 | 说明 |
|---|---|
| `POST /v1/chat/completions` | OpenAI 格式对话（支持 `stream`） |
| `POST /v1/responses` | OpenAI Responses 协议 |
| `POST /v1/messages` | Anthropic 协议（Claude Code 用这个） |
| `POST /v1/messages/count_tokens` | 本地估算 token |
| `GET /v1/models` | 当前密钥可用的模型清单 |
| `GET /v1/user/balance` | 余额查询 |

固定精确匹配：地址就是最终请求地址，不做任何拼接/剥离容忍。

### `api/public.php`（无鉴权，首页数据用）

`?route=sources`（上游渠道）· `?route=models`（归一后的模型清单）· `?route=prices`（价目表）·
`?route=get_delay_token`（代理测速一次性令牌）

### `api/user.php` / `api/admin.php`

Cookie 会话 + `X-CSRF-Token`。按业务域分组，主要路由：

| 域 | 用户端 | 管理端 |
|---|---|---|
| 认证 | `login` `logout` `register` `me` `csrf` | `login` `logout` `me` `csrf` |
| 密钥 | `keys` `key_create` `key_delete` `key_toggle` `key_quota` `key_tiers_update` | `keys` `key_batch` `key_create` `key_quotas` … |
| API 源 | `sources` `source_save` `source_test` `source_toggle` `source_fetch_models` | `sources` `source_save` `source_clone` `source_delete` `relay_*` `trae_*` `wb_*` |
| 用量 | `overview` `tokens` `wallet` `wallet_redeem` `checkin` | `dashboard` `logs` `logs_purge` |
| 计费 | — | `price_list` `price_save` `price_delete` `billing_switch` `balance_adjust` |
| 系统 | — | `settings` `session_set` `debug_set` `naming_set` `routing_set` `proxy_*` |

---

## 安全设计

| 项 | 做法 |
|---|---|
| 上游密钥 | AES-256-GCM 加密存库（`v2:` 前缀），密钥文件 `.keys/enc.key`（600，nginx 已 404）；**加密失败拒绝保存**，绝不静默存明文 |
| 客户端密钥 | 只存 SHA-256 哈希（`h:` 前缀），明文仅创建时展示一次 |
| 账号密码 | Argon2id 哈希入库，无硬编码凭据 |
| 会话 | 管理员与用户端**独立 Cookie 名**，互不覆盖；HttpOnly + SameSite=Lax；登录后重建 session id |
| CSRF | 所有写操作校验 `X-CSRF-Token` |
| 限流 | 密钥级日限额、账号与 IP 维度分钟限流、并发槽位 |
| 路径收口 | `.keys/` `common/` `scripts/` `docs/` `wiki/` `install/` `proxy/` 一律 404（见 `docs/nginx/`） |
| 错误收敛 | 生产环境只回通用文案，详情进日志；后台可开 DEBUG 浮层 |

⚠️ 以下文件**不可**进仓库（`.gitignore` 已覆盖）：`common/config.php`、`.keys/`、
`proxy/config.yaml`、`proxy/sub_url.txt`、`install/install.lock`、`runtime/`。

---

## 常见问题

**Q：`/v1/*` 全部 404（返回的是 HTML 错误页）**
伪静态没配或文件被清空。PHP 返回的 404 会被 nginx `fastcgi_intercept_errors` 替换成 `/404.html`，
所以看到的是 HTML。按 `docs/nginx/` 恢复规则。

**Q：配好 nginx 后敏感文件仍能下载**
安全收口规则写在了 PHP location 之后 → 失效。必须前置。

**Q：改了 JS 前端没变化**
检查静态资源是否被设了长缓存；本项目应为 `no-cache` + ETag。不要靠改文件名解决。

**Q：接口返回 429**
限流。看响应头 `Retry-After`；流式请求会先保活等配额恢复，超过上限才返回 429。

**Q：模型能查到但调用报 `model_not_found`**
用密钥调 `/v1/models` 看**该密钥**实际可见的模型——不同档位的密钥看到的清单不同。

**Q：部署后整站 502 / Permission denied**
文件属主不对（常见于用 root 拉代码）。`chown -R www:www`，`.user.ini` 保持不动。

---

## 文档索引

| 文档 | 内容 |
|---|---|
| [docs/nginx/README.md](docs/nginx/README.md) | 站点 nginx 配置、规则顺序、验证命令 |
| [docs/patches/README.md](docs/patches/README.md) | 仓库外文件补丁存档（含应用方法） |
| [docs/user-levels-spec.md](docs/user-levels-spec.md) | 用户等级与密钥档位规格 |
| [docs/model-layer-refactor.md](docs/model-layer-refactor.md) | 模型分层与身份归一设计 |
| [docs/relay-providers-research.md](docs/relay-providers-research.md) | 第三方渠道接入调研 |
| [docs/trae-porting-spec.md](docs/trae-porting-spec.md) | Trae 渠道移植规格 |
| `wiki/` | 知识库：架构卡片、故障复盘、长期经验（**纳入 git**） |

---

## 免责

本项目为自用工具，仅用于接入**自己有权限使用**的 AI 服务。接入与使用须遵守各上游服务商的服务条款
及所在地区法律法规；不得用于生成违法内容或规避服务商的合法限制。因使用不当产生的一切后果由使用者自负。
