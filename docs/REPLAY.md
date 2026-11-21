# replay 双端对拍测试

判断「Go 复刻是否正确」的唯一可执行标准：**把同一份请求同时发给 Go 与 PHP 两个实现，逐字段比对响应。**

纯逻辑单测只能验证局部，端到端对拍才能发现宿主差异。本项目已经靠它抓到 3 个真实缺陷：

1. 未知模型的错误码：Go 返回 `503 no_source_available`，PHP 返回 `400 model_not_found`
2. 空 messages：Go 返回到上游拿 `400 upstream_error`，PHP 在本地就返回 `400 invalid_request_error`
3. （更早）`SUM`/`AVG` 返回字符串导致 dashboard 统计恒为 0

## 运行

```bash
# 1) 创建双端共用的临时测试密钥
bash scripts/replay-prepare.sh

# 2) 启动 Go 服务（PHP 由 nginx 提供服务，需已运行）
./run.sh

# 3) 跑对拍
GO_PHP_REPLAY=1 go test ./internal/replay -v

# 4) 清理临时密钥
bash scripts/replay-prepare.sh --clean
```

未设置 `GO_PHP_REPLAY=1` 时自动跳过，不阻塞常规 `go test ./...`。

## 覆盖的用例

| 用例 | 比对内容 |
|---|---|
| `TestModelsParity` | `/v1/models` 完整字段（17 个模型含 capabilities/labels/档位） |
| `TestAuthErrors` | 4 种鉴权失败（无密钥/空 Bearer/无效密钥/x-api-key） |
| `TestUnknownRoute` | 未知路由状态码 |
| `TestInvalidJSONBody` | 非法 JSON 请求体 |
| `TestChatErrorShapes` | 缺 model / 不存在 model / 空 messages |
| `TestCountTokens` | `count_tokens` 本地估算（3 组中英混合） |
| `TestChatSuccessShape` | 真实成功请求的响应骨架（键集合） |
| `TestModelPrefixRequired` | 非 family 模式的裸名语义 |
| `TestAuthorizedEndpointMatrix` | `/v1/models` + `/v1/user/balance` 键集合 |

## 已知的两处「故意不一致」

这两处 CSV 里显示为不一致，但**不是缺陷**，Go 的行为才是正确的：

### 1. 未知路由的响应体

PHP 部署在 nginx 下，`fastcgi_intercept_errors on` + `error_page 404 /404.html` 会把
JSON 响应体整个替换成 HTML 错误页——客户端拿不到 JSON 文案。
Go 作为独立服务没有这层拦截，返回结构化 JSON。**不模仿这个部署缺陷。**

### 2. 能力缓存（caps）的时序

`/v1/models` 的 `capabilities` 来自上游 `/models` 的解析结果，缓存在 `caps:<sid>`（TTL 300s，
Redis + `/tmp/aiapi_caps_*.json` 双层）。若缓存恰好过期，两侧可能读到不同数据，制造假差异。

因此 `TestModelsParity` **固定先跑 PHP、再跑 Go**：PHP 侧会刷新缓存，Go 紧接着读同一份。
反过来会看到「17 个 vs 11 个模型」的假差异（已实测踩过）。

## 为什么不用 request_logs 的历史请求体重放

`request_logs.request_body` 只在 `settings.payload_log=1` 时才有值，而线上是关闭的
（当前 5525 条成功日志里只有 21 条带请求体）。样本量不足以构成回归集，所以用例以
「构造 + 覆盖关键路径」为主，参数形状取自生产中真实出现过的请求。
