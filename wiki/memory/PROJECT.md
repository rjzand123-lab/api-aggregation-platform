## 项目定位与硬约束
- **结论**：aiapigo 是 PHP 站点 aiapi.yiqit.top 的 Go 复刻版：零外部依赖（go list -m all 只有自身）、复用同一 MySQL/Redis/.keys/enc.key/common/config.php，切换只需换工作目录，无数据迁移；硬约束是绝不改 nginx（配置片段放 deploy/ 由用户在宝塔操作）。
- **依据**：README.md、go.mod、docs/SWITCHOVER.md
- **更新**：2026-11-18

## 复刻纪律与命名约束
- **结论**：复刻纪律：协议名必须逐字对齐 PHP common/relay.php 的 relay_protocols() 键名（是 qwen-code/gemini-cli，不是 qwencode/geminicli）；settings.skey 是 varchar(64)，哈希键统一用 sha1 而非 sha256；任何行为差异都要能解释，发现 PHP 有 bug 先保持等价再单独讨论。
- **依据**：internal/app/tiers.go、internal/app/qwencode.go、internal/app/trae_probe.go
- **更新**：2026-11-18

## 调试开关实现要点
- **结论**：调试开关用包级原子变量（internal/httpsrv/debug.go 的 SetDebug），三处同步：启动时 main.go 读 config.Debug||RuntimeDebugOn()、后台 debug_set 写库后立即 SetDebug、默认 false；只对 5xx 附 debug 字段（含 at 文件行号与 stack），4xx 不附。
- **依据**：internal/httpsrv/debug.go、cmd/aiapigo/main.go、internal/httpsrv/admincore.go
- **更新**：2026-11-18

## Trae 协议易错点
- **结论**：Trae 三个易错点：积分必须 POST /trae/api/v2/pay/ide_user_ent_usage（带 req_source 体），不是 GET /api/v1/credit/get_user_credit；账号网关按推理 gateway 推导（国际版 growsg-normal.trae.ai，写死 CN 会全 404）；倍率注册表不能当模型目录用（含 302 条 IDE 不显示的配置），只用它给兜底名单补 rate。
- **依据**：internal/app/trae_probe.go、internal/app/trae_rates.go、internal/app/traevault.go
- **更新**：2026-11-18

## 验证方式（PHP 当 oracle）
- **结论**：复刻正确性的唯一可靠证据是拿 PHP 当 oracle 逐字段对拍，不是代码审查：Qoder Encode=1 编码 6 组输入字节一致、COSY 11 个头含 Bodyhash 一致、Gemini Schema 清洗与 messages→contents 语义一致、Trae 倍率 64 模型与目录 10 模型零字段差异。
- **依据**：全部 7 套协议实现与对拍结果
- **更新**：2026-11-18
