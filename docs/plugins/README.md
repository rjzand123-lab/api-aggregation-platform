# HTTP 插件开发指南

宿主契约版本 `v1`，最低宿主版本按协议实现的 `1.0.0` 比较。Go 1.27 SDK 在 [sdk/go](../../sdk/go/plugin.go)。部署必须使用隔离账号或容器，禁止挂载宿主目录、密钥与数据库凭据，出口限制到批准目的地。示例仅用于本地联调。

## 编写与验证

在仓库根执行以下命令。两个示例分别把告警编号、导出行写到本机输出。不要在生产环境重定向到公开日志。

```bash
(cd sdk/go && go test ./...)
go test ./internal/ext
d=$(mktemp -d)
go build -o "$d/notifier-webhook" ./examples/plugins/notifier-webhook
go build -o "$d/exporter-jsonl" ./examples/plugins/exporter-jsonl
go build -o "$d/check" aiapigo/sdk/go/cmd/check
script="$PWD/scripts/test-plugin-examples.sh"
(cd "$d" && bash "$script")
```

复制 [通知示例](../../examples/plugins/notifier-webhook/main.go) 或 [导出示例](../../examples/plugins/exporter-jsonl/main.go)。服务进程用 `PLUGIN_ADDR` 指定本机监听地址，默认 127.0.0.1:24560。`PLUGIN_SECRET` 从私密配置注入。示例检查器直接访问回环，宿主管理入口只接受公网 HTTPS 源站。生产部署在受信代理终止 TLS，保留原始请求体和签名头，禁止代理改写响应体。

## 登记与授权

后台统一入口为 `/api/admin?route=...`。查看需要 `plugins:read`，写操作需要 `plugins:operate`、登录 Cookie、POST 和 `X-CSRF-Token`。插件管理沿用后台 API，尚无独立配置页面。

1. `plugin_fetch_manifest` 接收 `endpoint`，不包含路径。宿主读取 `/.well-known/aiapigo-plugin.json`。核验名称、版本、域名归属、动作和所需权限。也可以直接提交已审阅的 manifest。
2. `plugin_save` 使用以下结构。审批只允许请求范围内的子集。域名为说明用占位符。

```json
{
  "endpoint": "https://plugin.example.org",
  "approved": ["alert.send"],
  "manifest": {
    "api_version": "v1", "name": "example-notifier",
    "version": "1.0.0", "min_host_version": "1.0.0",
    "capabilities": [{"type":"notifier","actions":["send"],"endpoint":"/v1/send","timeout_ms":3000,"scopes_requested":["alert.send"]}]
  }
}
```

3. 保存后立即保管一次性 `secret`，插件初始禁用。部署后通过 `plugin_toggle` 提交 `{"id":1,"enabled":true}`。`plugin_test` 向已批准的通知动作发送合成消息。`plugin_export` 接收 `id`、`after`，返回导出队列号。每批最多 100 行后台运行元数据，不含业务原文。
4. `plugins` 与 `plugin_calls` 只读。`plugin_rotate_secret` 会关闭插件并替换密钥，部署新密钥后显式启用。`plugin_uninstall` 只允许删除禁用项。已发出的请求可能继续执行。调用日志按日清理 30 天前的数据，单批上限一万行。报价记录保留用于资金追溯。

## 动作、限额与失败处理

| 能力与动作 | 审批范围 | 最大超时 | 用途 |
|---|---|---|---|
| notifier.send | alert.send | 3 秒 | 发送编号、规则、时间和等级，接收端按告警 ID 去重。首次启用从已有告警开始 |
| exporter.export | export.read | 30 秒 | 后台手动排队，只读导出，按请求 ID 去重 |
| risk.augment | risk.augment | 200 毫秒 | `AIAPIGO_RISK_PLUGIN` 指向已启用 ID，返回 `{"deny":true}` 仅可增加拒绝。错误默认放行附加检查，`AIAPIGO_RISK_FAIL_CLOSED=1` 时拒绝 |
| billing.pricing | billing.pricing | 100 毫秒 | `AIAPIGO_PRICING_PLUGIN` 可选。账本 v2 余额路径按整数基点限定 1 至 50000，10000 为原价。非法、溢出或舍入至零回退核心值，记录首笔报价。不作用于免费、TokenPlan 或自有账号 |
| protocol.convert、provider.adapt、ops.action | 见 [白名单](../../internal/ext/manifest.go) | 3 至 5 秒 | 保留契约。尚未接入真实供应商转发、凭据下发或运维执行 |

不配置插件 ID 时不调用附加风控和计价。插件连续失败 5 次在本进程内熔断 30 秒，之后只允许一个探测调用。单插件并发 16，单能力 8。启用前确认各 API 节点使用相同配置。单进程 SDK 的 nonce 缓存不跨副本或重启，生产多副本需要统一防重放入口。

## 签名与兼容性

版本只接受三段十进制数，拒绝预发布版本和高于宿主的最低版本。使用 `sdk.Headers` 和 `sdk.New`，请求 HMAC-SHA256 输入依次为时间戳、nonce、调用 ID 和正文 SHA256 小写十六进制值，字段以 LF 分隔。时间偏差最多五分钟。响应把时间戳字段换为固定值 `response`，其余字段使用请求 nonce、调用 ID 和响应正文摘要。两端比较签名，严格限制 JSON 为 256 KiB，宿主响应上限 16 层。接收方返回 `{"ok":true,"result":{}}`，失败仅返回稳定错误码。SDK 处理函数须遵守 context 取消。

变更能力、源站或审批需要重新登记并撤销旧项。上线前用真实证书测试代理、故障恢复和插件侧持久去重，核实无密钥及请求正文出现在日志中。
