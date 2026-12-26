# aiapigo —— 纯 Go 的 AI API 聚合网关

运行时采用单一 Go 二进制。构建依赖标准库和仓内的 [插件 SDK](sdk/go/plugin.go)。

[实施进度](docs/plan/progress.md) · [验收与发布](docs/acceptance/README.md) · [Linux 运维](docs/runbooks/README.md) · [配置](docs/configuration.md)

> ## ⚠️ 分支说明
>
> | 分支 | 内容 | 状态 |
> |---|---|---|
> | **`go`** | Go 重写版 | ✅ **当前唯一活跃分支，所有开发在此进行** |
> | `main` | 旧 PHP 版本 | ❌ **已废弃**，仅作历史存档，不再更新 |
>
> 本项目是**纯 Go 项目**：全仓库**没有任何 `.php` 文件**。
> nginx 全站 `proxy_pass` 到 `127.0.0.1:23188`，没有 fastcgi/PHP 解析。
> 原 PHP 站已删除，PHP 侧能力已全部等价迁移为 Go（见「PHP → Go 迁移记录」）。
> 配置载体是 `common/config.json`（标准 JSON）。
>
> 另：`internal/config` 里保留了一段**只读的 PHP 数组字面量解析器**，用于兼容
> 老部署残留的 `common/config.php`（JSON 存在时优先 JSON）。它不执行 PHP，
> 只把固定格式的文本当数据结构读——与读 JSON 无本质区别。当前站点已用 JSON，
> 这段代码在本站不生效，保留是为升级兼容。

---

## 快速开始

### 构建

```bash
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o bin/aiapigo ./cmd/aiapigo
```

产物为 `statically linked` 的静态二进制（约 14 MB），拷到服务器即可运行，
不需要装 Go、不需要联网拉包。

### 安装

两种方式任选：

**① Web 向导（推荐）**

启动服务后，浏览器访问 `http://<服务器IP>:23188/install`：

```
检测安装锁 → 填写数据库信息 → 环境检查 → 建库 → 建表
→ 生成 common/config.json → 写安装锁
```

- 数据库不存在会自动创建（需账号有 `CREATE` 权限）
- 环境检查覆盖：目录可写、加密密钥、MySQL 连通、Redis（可选）
- 管理员密码留空会自动生成 16 位随机密码，**只显示一次**
- 装完需重启进程才能进入正式模式

**② 命令行**

```bash
./bin/aiapigo -install -install-db -root /www/wwwroot/api.yiqion.cn
```

详见 [internal/install/README.md](internal/install/README.md)。

### 运行

```bash
./run.sh
# 或直接：
./bin/aiapigo -root /www/wwwroot/api.yiqion.cn -addr 0.0.0.0:23188
```

`run.sh` 把启动前置条件拆成 6 个编号步骤逐项自检（二进制 / 站点配置 /
runtime 可写 / 端口占用 / MySQL+Redis / 启动），失败时直接给出修复命令。
端口与站点根是脚本内的 `LISTEN_ADDR` / `SITE_ROOT` 两个变量，改配置只改这里。

宝塔 Go 项目填法：可执行文件与执行命令都填 `/www/wwwroot/api.yiqion.cn/run.sh`，
运行用户选 `www`，端口 `23188`，绑定域名留空。

**默认全地址监听**（`0.0.0.0`）：回环、局域网 IP、外网域名、公网 IPv4
都能直连同一端口。由反向代理接入时，反代目标仍写 `127.0.0.1:23188`
（同机走回环，不必绕公网网卡）。

> `GOCACHE` 有时需显式指定：本机 `/root/.cache/go-build` 曾出现损坏条目，
> 导致 `go build` **静默失败但仍返回 0**，旧二进制原地不动。
> 遇到「改了没生效」先怀疑这个。

### 健康检查

```bash
curl -s http://127.0.0.1:23188/healthz
curl -fsS http://127.0.0.1:23188/readyz
# {"config_stale":false,"db":true,"db_name":"api_yiqion_cn","ok":true,"redis":true}
```

---

## 功能状态

| 模块 | 状态 | 说明 |
|---|---|---|
| MySQL 零依赖驱动（手写协议） | ✅ | 注入转义、UTF-8、并发均有测试 |
| Redis 零依赖客户端（RESP） | ✅ | 含前缀隔离、熔断 |
| Argon2id / bcrypt / blake2b | ✅ | 与存量哈希双向兼容 |
| AES-256-GCM 字段加密 | ✅ | 20 条真实上游密钥全部解密成功 |
| 计费（归一/费率/峰谷/家族价） | ✅ | 5 组 token 组合金额一致 |
| `/v1/models` | ✅ | 17 模型，ID 集合与顺序稳定 |
| `/v1/chat/completions` | ✅ | 真实上游调通（流式 + 非流式） |
| `/v1/responses`、`/v1/messages` | ✅ | 结构逐字段对齐 |
| 管理端 API | ✅ | 100 条路由 |
| 用户端 API | ✅ | 28 条路由 |
| 后台任务（cron / coding-ref） | ✅ | 与既有输出一致 |
| 全新安装（Web 向导 + CLI） | ✅ | 20 张表结构与生产库 100% 一致 |

### 反代协议

| 协议 | 状态 | 验证程度 |
|---|---|---|
| `trae` | ✅ | **真实调通**：对话/积分/签到/倍率/目录 |
| `workbuddy` | ✅ | **真实调通**：对话/积分/签到/模型目录 |
| `kiro` | ✅ | 单元测试（凭据已过期，需重新登录） |
| `qwen-code` | ✅ | 设备码登录真实可用；token 交换被出口 IP 的 WAF 拦 |
| `iflow` | ✅ | 凭据/错误信封/静态目录；无可用 Key |
| `gemini-cli` | ✅ | 凭据/续期/项目发现/Schema 清洗/响应转换；无可用凭据 |

后 5 套代码完整，但数据库里没有对应凭据，因此验证到「协议形状与错误路径」
这一层。拿到凭据即可直接使用。

---

## 诊断端点

| 端点 | 用途 |
|---|---|
| `GET /healthz` | 进程存活 |
| `GET /readyz` | 数据库迁移、Redis、Worker 心跳与接流量状态 |
| `GET /debug/sources` | 仅回环可访问；列出生效源、模型与能力缓存条目数 |
| `GET /install` | 安装向导（仅未安装时可用，已安装会跳首页） |

调试开关集中在后台「调试」面板：打开后所有 5xx 会附带文件行号与堆栈，
4xx 不附带（客户端问题，堆栈无价值还泄露内部结构）。

---

## 测试

```bash
go test ./...          # 全部
go test ./... -v       # 带详情
LIVE_UPSTREAM=1 go test ./internal/app -run TestLiveWorkBuddy  # 真实调用上游
```

`go test ./...` **全绿**（2026-11-22 起）。此前有 20 个测试文件硬编码了
已删除的旧站点 `aiapi.yiqit.top`、或用 `php -r` 拿 PHP 当 oracle，
这些设施已随 PHP 一并清理：能保留的用例改成**单端断言**，
依赖真实环境的改成从 `config.json` 读连接参数（找不到环境则 skip）。

需要真实数据库的测试（`mydb` / `httpsrv` / `password` 的 live 测试）
会从站点配置取连接参数，可用 `API_ROOT` 指定站点根：

```bash
API_ROOT=/www/wwwroot/api.yiqion.cn go test ./...
```

当前有效的验证方式：

1. **真实数据库断言** —— 直调 handler 后查库比对（如 `internal/httpsrv` 的契约测试）
2. **前后端字段契约比对** —— 前端 `Api.call` 的 body 键 vs 后端 `decodeJSONBody` 读取的键
3. **真实 HTTP 请求** —— 打 `127.0.0.1:23188` 验证行为
4. **运维脚本探活** —— `scripts/{smoke-test,security-audit,route-audit,user-route-audit}.sh`

### 维护子命令

删除 PHP 后，运维脚本原本靠 `php -r` 做的底层操作改由二进制提供：

```bash
bin/aiapigo -maintenance hash-password -value '<明文>'   # Argon2id 哈希
bin/aiapigo -maintenance hash-key      -value '<明文>'   # 客户端密钥哈希（h:sha256）
bin/aiapigo -maintenance sql           -value '<SQL>'    # 执行一条 SQL（脚本建/删测试数据用）
```

---

## 项目结构

```
cmd/aiapigo/          程序入口（-root / -addr / -install）
internal/
  app/                业务核心：选源、计费、转发、7 套反代协议
  httpsrv/            HTTP 服务：路由、会话、CSRF、静态托管
  install/            全新安装：建表 DDL（从生产库生成）、配置生成
  mydb/               手写 MySQL 协议客户端
  redisclient/        手写 Redis RESP 客户端
  password/           Argon2id / bcrypt / blake2b
  config/             配置解析（config.json；兼容读取旧 config.php）
static/               前端资源（原生 HTML/CSS/JS）
user/ yqapi/          用户端 / 管理端页面
common/               配置载体（config.json）
wiki/                 知识库：架构、模块、约定、长期记忆
```

---

## 文档

- [internal/install/README.md](internal/install/README.md) —— 安装原理与 DDL 生成方式
- [Linux 滚动升级与回退](docs/runbooks/cluster.md)
- [wiki/](wiki/) —— 知识库：架构、模块、约定、长期记忆

---

## 已知的兼容陷阱（已处理）

1. **JSON 缓存的数值类型**：经 Redis/JSON 往返后 `int64` 变成 `float64`。
   只判 `int64` 会让档位掩码静默回退（实测 `key_tiers=15` 被误读为 1，权限被缩小）。
2. **JSON 序列化遇非法 UTF-8**：旧实现会发出空 body 导致上游 400。
   Go 侧要么得到合法 JSON 要么明确报错，绝不静默发空 body。
3. **`null` 转字符串**：Go 的 `fmt.Sprint(nil)` 是 `"<nil>"`，而期望值是 `""`。
4. **能力缓存（caps）缺失不等于「不支持」**：缺失时不写负缓存，避免把「无信息」钉死。
5. **目录标签优先于 model_meta**：`is_free`/`coding_ref`/`coding_manual` 以及
   `capabilities` 里显式记录的 `vision`/`coding` 都以 `model_catalog` 为准。
6. **切换类接口按「传入值」写库，不是「读现值取反」**：
   `boolToIntVal` 在字段缺失时返回 0，前端必须显式下发目标值，
   否则点一次只会把开关置 0（永远关）。

---

## PHP → Go 迁移记录（2026-11-22 完成）

项目原为 PHP 站点，Go 重写后 `common/` 下仍留有 192 个、`proxy/` 下 5 个
`.php` 文件。它们**不执行**（nginx 无 fastcgi，crontab 无 PHP 任务），
但其中若干能力在 Go 侧其实**从未实现**——开关能点、列能建，行为是空的。
2026-11-22 把这些能力补齐为等价 Go 实现后，PHP 文件已全部删除。

补齐清单（都是「PHP 有、Go 没有」的真实缺口）：

| 能力 | 原 PHP | 现 Go | 补齐前的问题 |
|---|---|---|---|
| Anthropic 流式 | `anthropic-stream-*.php` | `internal/app/anthropic_stream_out.go` | `/v1/messages` 流式吐的是 chat 帧，Claude Code 类客户端解析失败 |
| Responses 流式 | `responses-stream.php` | `internal/app/responses_stream.go` | 缺 `response.output_text.delta` 等 10 类事件 |
| chat 末帧兜底 | `stream-frames.php` | `internal/app/stream_frames.go` | 上游漏发 `finish_reason` 时严格客户端丢内容 |
| 余额拆分 | `balance-api.php` | `internal/app/balance.go` | `granted_balance` 硬编码 `"0.00"`，赠送余额显示不出来 |
| 复读熔断 | `proxy-repetition.php` | `internal/app/repetition.go` | `client_keys.rep_detect` 只存不用，开关无效 |
| 载荷落盘 | `payload-*.php` | `internal/app/payload.go` | `payload_log` 打开也不产生任何文件 |
| 质量诊断 | `protocol-validate*` / `param-profile` / `response-state` / `quality-*` / `model-identity*` | `internal/app/{quality,protocol_validate,param_profile,response_state,model_identity}.go` | 5 个开关「只存不用」，`request_logs` 诊断列永不写入 |
| abilities 索引 | `abilities.php` | `internal/app/abilities.go` | `route_use_abilities` 只存取不用 |
| 配置载体 | `config.php`（PHP 数组） | `common/config.json` | Go 需解析 PHP 语法，是最后一块 PHP 依赖 |

迁移纪律：**Go 已有等价实现的能力不再重写一遍**（否则同一个上游会跑两套代码，
出问题查不出来），只补真实缺口，然后删 PHP。

**删除后的连带清理**（PHP 没了，但仍有设施指向它）：

- `run.sh` 第 2 步检查 `common/config.php` → 会导致生产启动脚本直接失败，
  改为接受 `config.json` 与旧 `config.php`
- `scripts/*.sh` 用 `php -r` 查库/算哈希 → 改为调 `-maintenance` 子命令 +
  mysql 客户端（凭据从 config.json 解析，不写死）
- 20 个 `_test.go` 拿 PHP 当 oracle 或硬编码旧站点 → 能保留的改成单端断言，
  依赖环境的改成读配置（找不到则 skip）；纯对拍设施（`internal/replay`、
  `docs/REPLAY.md`、`replay-prepare.sh`、`billing-parity.sh`）整体删除
- `proxy/keepalive.sh` → 其职责早已被 `internal/app/mihomo.go` 完整接管，删除

结果：**`go test ./...` 首次全绿**（此前因连不上旧 PHP 站长期失败）。

回退点：`git tag pre-php-removal-20261122`（删除前最后一刻的完整状态）。

---

## 许可

内部项目，未公开授权。
