# API 聚合网站（自用）

把智谱 / DeepSeek / NVIDIA / 小米MiMo 等多个 AI API 上游，统一成一套 **OpenAI 兼容接口**（chat/completions + Responses 协议）的自用聚合站。
一个地址 + 一个密钥，在 ChatGPT Next Web、Cherry Studio、OpenWebUI 等任意支持 OpenAI API 的工具里直接用。

## 架构（前后端分离）

```
/
├── index.html                      # 首页（静态前端，根目录唯一业务页面文件）
├── 404.html                        # 统一 404 页（旧路径 JS 跳转兼容，见下）
├── admin/
│   ├── panel.html                  # 后台管理 SPA
│   ├── login.html                  # 后台登录
│   └── index.php                   # 后台入口（自动判断登录 → 跳登录页/面板）
├── user/
│   ├── panel.html                  # 个人中心 SPA
│   ├── login.html / register.html  # 用户登录 / 注册
├── static/
│   ├── css/  home.css（首页） app.css admin.css（后台/个人中心）
│   └── js/   common.js  api.js  user.js  admin.js
├── api/                           # 纯 JSON 后端
│   ├── _init.php                  #   统一网关：会话/权限/CSRF/JSON 响应
│   ├── user.php                   #   用户端 API（登录/注册/我的密钥）
│   └── admin.php                  #   后台 API（统计/源/密钥/用户/日志）
├── common/                        # 公共层（配置/DB/迁移/用户/路由/代理/转换）
├── v1/index.php                   # OpenAI 兼容 API 入口（chat/responses/models）
├── docs/README.md                 # 本文档
└── install/                       # 安装系统（向导 + schema.sql + 安装锁）
```

- **前端**：原生 JS + fetch，同源 Cookie 会话，零依赖、无 CDN、无构建
- **后端**：PHP 只返回 JSON，`api/_init.php` 集中做权限校验（用户/管理员）、CSRF、会话加固
- **安全与兼容全部在代码内**（见下方「服务器配置要求」，nginx 只留一条规则）

## 服务器配置要求（唯一需要动 nginx 的地方）

全站**仅一条** nginx rewrite，作用是把 `/v1/chat/completions` 这类无 `.php` 后缀的路径交给 PHP 入口处理（否则 nginx 会按静态文件找 → 404，代码无法接管）。宝塔面板 → 网站 → 伪静态，粘贴：

```nginx
# OpenAI 兼容路径伪静态：/v1/chat/completions /v1/responses /v1/models
# 原理：无 .php 后缀的路径默认不交给 PHP，需重写为 /v1/index.php/... 让 PHP 入口接管（PATH_INFO 解析路由）
location /v1/ {
    if ($request_uri ~ \.php) { break; }
    rewrite ^/v1/(.*)$ /v1/index.php/$1 last;
}

# 旧页面路径 301 → 新目录（页面已收拢到 admin/ 与 user/；新项目若未收拢可删）
location = /admin.html       { return 301 /admin/panel.html; }
location = /admin-login.html { return 301 /admin/login.html; }
location = /user.html        { return 301 /user/panel.html; }
location = /login.html       { return 301 /user/login.html; }
location = /register.html    { return 301 /user/register.html; }
```

> 不想动 nginx？API 地址直接填 `https://你的域名/v1/index.php`，OpenAI 兼容客户端会自动拼上 `/chat/completions`，效果相同；旧路径不重定向时会落入根目录 `404.html`。

其余所有安全/兼容处理都在项目代码内，无需任何服务器配置：
- **安全响应头**：PHP 响应由 `common/bootstrap.php` 统一输出（nosniff / X-Frame-Options / Referrer-Policy）；HTML 页面在 `<head>` 用 `<meta>` 补充（`frame-ancestors 'self'` 防点击劫持等）
- **404 页**：根目录 `404.html`（nginx 默认 `error_page 404 /404.html` 已指向它）
- **安装锁**：内容仅为 `{"installed":true}` 纯标记，无敏感信息，无需屏蔽
- **密钥存储加固**：上游 Key（`api_sources.api_key`）以 AES-256-GCM 密文存库（`v2:` 前缀），密钥文件在 `.keys/enc.key`（权限 600、nginx 屏蔽，伪静态文件里已有规则）；客户端密钥（`client_keys.key_value`）只存 SHA-256 哈希（`h:` 前缀），明文仅在创建时展示一次，无法找回

## 功能

- **多上游整合**：每个上游是一个「API源」，后台维护地址、模型列表、模型分类
- **一个源多密钥（顺序主备）**：每个源可配多个上游密钥，请求固定用第一个启用密钥，失败自动切换下一个（同源）→ 全失败换下一个源；密钥各自独立计数
- **用户系统**：前台注册/登录/个人中心；后台用户管理（等级/重置密码）
- **用户自接源**：个人中心「我的API源」可接入自己的上游，路由优先于全局源、不设密钥档位限制
- **六种密钥类型**：免费/中等/高级/通用/付费/全权限，严格对应模型分类（免费/中等/高级/付费），跨分类调用 403；通用密钥可调免费+中等+高级（不含付费），全权限/超级密钥可调所有档位；付费/全权限仅管理员后台创建。
- **用户等级**：普通(0)/中等(1)/最高(2)，决定能创建哪种密钥（类型 ≤ 等级；最高等级额外可创建通用密钥）
- **自动选模型**：请求不传 `model`（或 `model=auto`）→ 密钥档位内随机分配，失败自动换下一个
- **Token 统计**：输入/输出/命中缓存 token，后台看总量与缓存命中率
- **多模态守卫**：请求带图片/附件而目标模型不支持视觉时，返回明确中文报错（不再透传上游隐晦 400）
- **Responses 协议**：`POST /v1/responses` 请求/响应/流式自动转换
- **限流鉴权**：Bearer 密钥（绑定用户+类型）+ 每源每分钟限流 + 每密钥每日限额
- **测试连接 / 余额查询**：一键测连接，DeepSeek 等可查余额
- **请求日志**：token 明细、耗时、错误，筛选分页
- **安装系统**：环境检查 / 测试连接 / 建库 / 安装锁

## 后端 API（全部 JSON）

### 用户端 `api/user.php?route=...`（Cookie 会话）
| route | 方法 | 权限 | 说明 |
|-------|------|------|------|
| register / login | POST | 公开 | 注册/登录（自动登录） |
| logout | POST | 登录 | 退出 |
| csrf | GET | 公开 | 取 CSRF token |
| me | GET | 登录 | 我的信息（等级/密钥数/今日用量） |
| keys | GET | 登录 | 我的密钥列表 |
| key_create | POST | 登录+CSRF | 建密钥（类型≤等级，归属本人） |
| key_toggle / key_delete | POST | 登录+CSRF | 启停/删除（仅本人密钥） |

### 后台 `api/admin.php?route=...`（管理员会话）
| route | 权限 | 说明 |
|-------|------|------|
| login / logout / csrf / me | 公开/管理员 | 会话管理 |
| dashboard | 管理员 | 统计卡 + Token + 今日各源 |
| sources | 管理员 | API源列表 |
| source_save / delete / toggle / clone | 管理员+CSRF | 源增删改/复制 |
| source_test / balance | 管理员+CSRF | 测试连接/查余额 |
| keys / key_create / key_toggle / key_delete | 管理员+CSRF | 密钥管理 |
| users / user_create / user_set_level / user_toggle / user_reset_pass | 管理员+CSRF | 用户管理 |
| logs | 管理员 | 日志（筛选+分页） |

**权限校验要点**：用户只能操作 `WHERE user_id=?` 属于自己的密钥；建密钥类型 ≤ 用户等级；后台全部接口要求管理员会话；写操作要求 `X-CSRF-Token` 头；所有外部输入参数绑定。

## 安装

1. 上传整个目录到站点根目录。
2. 访问 `https://你的域名/install/index.php` 完成安装（建库、生成配置、安装锁）。
3. 访问 `/admin/login.html` 登录后台（账号在安装时设置），在「用户」页创建你自己的最高等级主账号，为各 API 源填入真实 Key。

> 已安装后，`install/` 的测试连接被禁用，重装/清库需管理员会话才能执行；建议仍将 `install/` 目录改名或删除。

> 老库升级无需重装：`common/migrate.php` 自动补列/建表（users、key_type、token 列、tier 三级迁移）。

## 使用

```bash
# chat/completions
curl https://你的域名/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer <个人中心创建的密钥>" \
  -d '{"model":"glm-4.7-flash","messages":[{"role":"user","content":"你好"}],"stream":true}'

# Responses 协议 / 自动选模型
curl https://你的域名/v1/responses \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer <密钥>" \
  -d '{"model":"auto","instructions":"你是助手","input":"你好"}'
```

- 接口地址（三种入口等价，任选其一）：`https://你的域名/v1`（rewrite）/ `/v1/index.php/chat/completions`（PATH_INFO）/ `/v1/index.php?route=chat/completions`（query，地址精确到 `?route=` 全串，不要拼写成 `/v1/?route=`）
- 接口：`POST /v1/chat/completions`、`POST /v1/responses`、`GET /v1/models`、`GET /v1/user/balance`；Anthropic 通道：`POST /v1/messages`、`POST /v1/messages/count_tokens`（供 Claude Code 等 Anthropic 生态工具直连）
- 自动选模型：不传 `model` 或 `model=auto`

**工具里怎么填地址（调用 AI 就是调用接口）：**

| 工具类型 | Base URL 填什么 | 不填 /v1 会怎样 |
|---|---|---|
| OpenAI 兼容工具（Cherry Studio / OpenWebUI / OpenAI SDK 等） | `https://你的域名/v1` | 401/404（SDK 拼不出 /chat/completions） |
| Anthropic 兼容工具（Claude Code / Anthropic SDK / Vercel AI SDK 等） | `https://你的域名`（**不带 /v1**） | ✅ 工具内置 /v1 前缀自动拼 /v1/messages |

> ⚠️ **别把带 `/v1` 的地址填给 Anthropic 类工具**：Claude Code、Anthropic SDK、Vercel AI SDK 等**内置 `/v1` 前缀**，会自动请求 `/v1/messages`。直接把 `https://你的域名/v1` 复制进去，会拼成 `https://你的域名/v1/v1/messages`（`/v1` 重复）→ 网关按固定地址原则返回 404。Anthropic 类工具一律填**站点根地址**（不带 `/v1`）。

**余额接口（DeepSeek 兼容）**：`GET /v1/user/balance`，Bearer 密钥认证，返回挂件可直接解析的站内钱包余额：

```json
{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"110.00","granted_balance":"10.00","topped_up_balance":"100.00"}]}
```

- 金额为**字符串、2 位小数**；`total_balance`=钱包总余额，`granted_balance`=赠送部分（过期自动清零），`topped_up_balance`=充值部分
- **超级密钥**（不挂钱包）→ `is_available` 恒 `true`、金额为 `0`
- 站内 6 位精度明细走 `api/user.php?route=wallet`（需登录）；后台「查询余额」查的是**上游账号**配额，与本站钱包无关

### 挂件显示余额（怎么填，照着抄）

**余额接口地址固定为**：`https://你的域名/v1/user/balance`——复制粘贴这一串即可，不做任何拼接、不填变体。

| 挂件设置项 | 填什么 |
|---|---|
| 余额接口地址 | `https://你的域名/v1/user/balance`（唯一地址，直接复制粘贴） |
| API 密钥 | 个人中心创建的密钥（Bearer 认证，不用写 `Bearer` 前缀） |

**验证接口是否通：**
```bash
curl -H "Authorization: Bearer <密钥>" https://你的域名/v1/user/balance
```
返回开头那个 JSON → 接口正常。

**排查「挂件一直加载中」：**
1. 先跑上面的 curl —— 返回 JSON 则接口正常，问题在挂件里填的地址（必须与上面一字不差）
2. curl 返回 404 页面 → 新装站点**伪静态规则没配**，把上文「服务器配置要求」那段 rewrite 贴进宝塔 → 网站 → 伪静态
3. 提示：网关只认这一个地址，地址多拼/少拼任何一段都会 404

## 等级与密钥类型

| 用户等级 | 可创建密钥 | 免费模型 | 中等模型 | 高级模型 | 全档位 |
|----------|-----------|:---:|:---:|:---:|:---:|
| 普通(0) | 免费密钥 | ✅ | ❌ | ❌ | ❌ |
| 中等(1) | 免费+中等 | ✅ | ✅ | ❌ | ❌ |
| 最高(2) | 免费+中等+高级+**全权限** | ✅ | ✅ | ✅ | **✅** |

- 密钥类型与源分类**严格对应**，跨分类调用 → `403 key_type_mismatch`
- **全权限密钥（type=3）**：最高等级用户可创建，可调用**所有档位**的模型（免费/中等/高级），不受档位限制
- 模型名前缀（命名模式可切换）：`/v1/models` 返回的模型 id 带档位前缀（默认 `free/`/`mid/`/`high/`/`paid/`，如 `free/glm-4.7-flash`），便于全权限密钥在客户端一眼区分模型所属档位；请求时也支持用前缀模型名精确限定档位。后台「系统设置 → 模型命名模式」可全局切换为英文直白（`free/standard/premium/paid`）、中文档位（`免费/中等/高级/付费`）或模型族（`deepseek/xxx`，档位由密钥类型决定，同名跨档报 400 model_tier_ambiguous）。切换对费率/标签无影响（库中存的是不含前缀的裸模型名），且旧前缀 `free/mid/high/paid` 在任何模式下都可解析，旧客户端无需立即改配置
- 超级密钥（后台创建、不绑定用户）全权限

## 上游接入参数（2026-08 官方核实，分类可在后台自改）

| 上游 | chat/completions 地址 | 认证 | 模型名（后台 models 填） | 分类 |
|------|----------------------|------|--------------------------|------|
| 智谱GLM | `https://open.bigmodel.cn/api/paas/v4/chat/completions` | Bearer | `glm-4.7-flash`、`glm-4-flash-250414`、`glm-4.6v-flash`(视觉)、`glm-4v-flash`(视觉) | 免费 |
| NVIDIA NIM | `https://integrate.api.nvidia.com/v1/chat/completions` | Bearer | `nvidia/llama-3.3-70b-instruct` | 免费 |
| Agents | 需自行补充真实地址 | 待确认 | `["*"]` | 免费 |
| 小米MiMo | `https://api.mimo.mi.com/v1/chat/completions` | Bearer(待官网确认) | `MiMo-V2.5-Pro`、`MiMo-V2.5-Pro-UltraSpeed` | 中等 |
| DeepSeek | `https://api.deepseek.com/v1/chat/completions` | Bearer | `deepseek-v4-flash`、`deepseek-v4-pro` | 高级 |

> 预置数据仅供参考，**一切以各家官网为准**；同平台多 Key 用「复制源」+ 优先级主备。

## 安全建议

- 安装完成后删除 `install/` 目录
- `common/config.php` 含数据库密码（系统级密钥），勿提交公开仓库；管理员账号密码不落文件，存于数据库 `admins` 表（Argon2id 哈希）
- 会话 Cookie：HttpOnly + SameSite=Lax；写操作 CSRF 校验；管理员路径建议自用限制
