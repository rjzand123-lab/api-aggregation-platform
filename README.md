# aiapigo —— 纯 Go 的 AI API 聚合网关

**零外部依赖**（`go list -m all` 仅输出 `aiapigo` 自身），单一 Go 二进制即全部运行时。

> ⚠️ **本项目不是 PHP 项目。** nginx 全站 `proxy_pass` 到 `127.0.0.1:23188`，
> 没有任何 fastcgi/PHP 解析；原 PHP 站 `aiapi.yiqit.top` 已被删除。
> `common/` 下的 `.php` 文件是**不执行的历史死代码**，唯一仍被读取的是
> `common/config.php`（仅作配置载体解析 PHP 数组，不执行 PHP）。
> **新增功能一律写 Go，不要写 PHP。**

## 快速开始

```bash
# 构建
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o bin/aiapigo ./cmd/aiapigo

# 全新安装（两种方式任选）
#   ① Web 向导：启动服务后浏览器访问 http://<IP>:23188/install
#   ② 命令行：
./bin/aiapigo -install -install-db -root /www/wwwroot/api.yiqion.cn

# 正常运行
./bin/aiapigo -root /www/wwwroot/api.yiqion.cn -addr 0.0.0.0:23188

# 健康检查
curl -s http://127.0.0.1:23188/healthz
```

## 文档

- [internal/install/README.md](internal/install/README.md) —— 全新安装原理与 DDL 生成方式
- [docs/SWITCHOVER.md](docs/SWITCHOVER.md) —— 历史切换记录（**已完成，仅存档**）
- [wiki/](wiki/) —— 知识库：架构、模块、约定、长期记忆
- `scripts/smoke-test.sh` —— 一键冒烟验证

## 当前进度

全部功能已实现并通过测试。7 套反代协议全部就绪。

| 模块 | 状态 | 验证方式 |
|---|---|---|
| MySQL 零依赖驱动（手写协议） | ✅ | 7 项测试（注入转义、UTF-8、并发） |
| Redis 零依赖客户端（RESP） | ✅ | 8 项测试（含前缀隔离、熔断） |
| Argon2id / bcrypt / blake2b | ✅ | 与 PHP `password_verify/hash` **双向**交叉验证 |
| AES-256-GCM 字段加密 | ✅ | 20 条真实上游密钥全部解密成功，与 PHP 逐条对拍 |
| 计费（归一/费率/峰谷/家族价） | ✅ | 与 PHP 逐笔对拍，5 组 token 组合完全一致 |
| `/v1/models` | ✅ | 与 PHP **零差异**：17 模型、ID 集合、顺序、字段 |
| `/v1/chat/completions` 数据面 | ✅ | 真实上游调通（流式 + 非流式） |
| `/v1/responses`、`/v1/messages` | ✅ | 结构逐字段对齐 PHP |
| 7 套反代协议 | ✅ | 详见下表 |
| 管理端 / 用户端 API（117+ 路由） | ✅ | 路由探活无 500 |
| 后台任务（cron / coding-ref） | ✅ | 输出与 PHP 一致 |

### 反代协议

| 协议 | 状态 | 验证程度 |
|---|---|---|
| `trae` | ✅ | **真实调通**：对话/积分/签到/倍率/目录，与 PHP 零字段差异 |
| `workbuddy` | ✅ | **真实调通**：积分/签到/模型目录 |
| `kiro` | ✅ | 单元测试（凭据已过期，需重新登录） |
| `qoder` | ✅ | COSY 签名与 Encode=1 与 PHP **逐字节一致**；无可用凭据 |
| `qwen-code` | ✅ | 设备码登录**真实可用**；token 交换被出口 IP 的 WAF 拦（与 PHP 同） |
| `iflow` | ✅ | 凭据/错误信封/静态目录；无可用 Key |
| `gemini-cli` | ✅ | 凭据/续期/项目发现/Schema 清洗/响应转换；无可用凭据 |

后 4 套代码完整，但数据库里没有对应凭据，因此验证到「协议形状与错误路径与 PHP 一致」这一层。拿到凭据即可直接使用。

## 运行

```bash
GOCACHE=/tmp/gocache-aiapigo go build -o bin/aiapigo ./cmd/aiapigo
./run.sh                      # 推荐：分步自检 + exec 启动
```

`run.sh` 把启动前置条件拆成 6 个编号步骤逐项自检（二进制 / 站点配置 / runtime 可写 /
端口占用 / MySQL+Redis / 启动），失败时直接给出修复命令。
端口与站点根是脚本内的 `LISTEN_ADDR` / `SITE_ROOT` 两个变量，改配置只改这里。

宝塔 Go 项目填法：可执行文件与执行命令都填 `/www/wwwroot/api.yiqion.cn/run.sh`，
运行用户选 `www`，端口 `23188`，绑定域名留空。

不用脚本时也可以直连：`./bin/aiapigo -root /www/wwwroot/aiapi.yiqit.top -addr 0.0.0.0:23188`

**默认全地址监听**（`0.0.0.0`）：回环、局域网 IP、外网域名、公网 IPv4 都能直连同一端口。
由反向代理接入时，反代目标仍写 `127.0.0.1:23188`（同机走回环，不必绕公网网卡）。

> `GOCACHE` 必须显式指定：本机 `/root/.cache/go-build` 存在损坏条目，
> 直接 `go build` 会**静默失败但仍返回 0**，旧二进制原地不动。

## 诊断端点

- `GET /healthz` —— 数据库与 Redis 连通性
- `GET /debug/sources` —— 仅回环可访问；列出生效源及其模型与能力缓存条目数

## 测试

```bash
go test ./...            # 全部（需要本机 MySQL/Redis 与 PHP CLI 作为对照）
go test ./... -v         # 带详情
LIVE_UPSTREAM=1 go test ./internal/app -run TestLiveUpstreamConnect  # 真实调用上游
```

测试用 PHP 的 `billing_*`、`key_decrypt`、`password_verify` 作为 oracle 逐项对拍，
这是「复刻正确」的唯一可靠证据。

## 已知的兼容陷阱（已处理）

1. **JSON 缓存的数值类型**：经 Redis/JSON 往返后 `int64` 变成 `float64`。
   只判 `int64` 会让档位掩码静默回退（实测 `key_tiers=15` 被误读为 1，权限被缩小）。
2. **`json_encode` 遇非法 UTF-8 返回 false**：PHP 旧代码 `(string)false` 会发出空 body。
   Go 侧要么得到合法 JSON 要么明确报错，绝不静默发空 body。
3. **`null` 转字符串**：Go 的 `fmt.Sprint(nil)` 是 `"<nil>"`，PHP 的 `(string)null` 是 `""`。
4. **能力缓存（caps）缺失不等于「不支持」**：缺失时不写负缓存，避免把「无信息」钉死。
5. **目录标签优先于 model_meta**：`is_free`/`coding_ref`/`coding_manual` 以及
   `capabilities` 里显式记录的 `vision`/`coding` 都以 `model_catalog` 为准。
