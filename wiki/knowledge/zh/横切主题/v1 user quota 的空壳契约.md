---
kind: business_term
name: v1 user quota 的空壳契约
category: 横切主题
scope:
  - internal/app/userquota.go
  - internal/httpsrv/userquota.go
  - internal/app/balance.go
source_files:
  - internal/app/userquota.go
  - internal/httpsrv/userquota.go
  - internal/app/balance.go
---

## 结论

`UserQuotaPayload()`（`userquota.go:29`）文件头（:3-11）说明为什么不塞进 `balance.go`：
`balance.go` 是「DeepSeek 兼容形状」的余额接口，形状被第三方挂件严格解析，不能加字段；
本接口是新增的独立接口，形状由自己定。

三条设计原则：只读（不写库、不触发结算）、脱敏（不返回批次数据库 id、不返回扣费模式原始枚举）、
稳定（字段名一旦发布就是契约）。

四条空壳路径都返回 `enabled: false` 的同一份结构，**不是 404**（:25-28）：
超级密钥（未绑定用户）、`userID <= 0`、自用模式、以及没有额度记录。
注释说明「客户端轮询时拿到一个明确『你这里没有这东西』比拿到错误更好处理」。

有记录但全部失效时（:87-101）给出失效原因，让客户端能显示「已过期」而不是「无额度」。
`percent` 计算时先钳住 `used <= limit`，避免超过 100%。

> **2026-12-19 复核（余额分列）**：本轮余额展示改为「赠送余额 / 充值余额」两项、去掉合计；充值余额 = 总额 − 赠送，可为负（负值即欠款），不再夹成 0。后端用户列表与调账接口新增 topped_up_balance，/v1/user/balance 不再返回 total_balance。
