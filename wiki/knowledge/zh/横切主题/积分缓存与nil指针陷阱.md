---
kind: bugfix
name: 积分缓存与 nil 指针陷阱
category: 横切主题
scope:
  - internal/app/relaycron.go
  - internal/app/relaystate.go
  - internal/mydb/mydb.go
source_files:
  - internal/app/relaycron.go
  - internal/app/relaystate.go
  - internal/mydb/mydb.go
---

# 积分缓存与 nil 指针陷阱

## 症状

日志每分钟打 `反代调度完成：账号 3，积分 2(失败0)，签到 0(失败0)`——**看起来全部成功**，
但数据库里 `relay_account_state.credits_at` 一直是旧值，积分从未真正刷新。

日志说成功、库里没变化，是这类 bug 最典型的迷惑形态。

> 本卡所引 `relaycron.go` 现含 `relayAccountProtocols` 清单（trae/workbuddy/qoder/doubao），
> 积分/签到能力以它为准；不支持协议的账号不会进入调度刷新。

## 两个叠加的缺陷

### 1. nil 指针被拼成字面量 `'<nil>'`

`RelayCreditsResult` 的 `Total` / `Consumed` / `Ratio` 是 `*float64`（可空）。
某些渠道（如 Trae）只返回 `remain`，其余是 `nil`。

旧代码直接把 map 里放了 nil 指针：

```go
// 错
_ = a.RelayStateSaveCredits(sid, key, map[string]any{
    "remain":   r.Remain,
    "total":    r.Total,      // nil
    "consumed": r.Consumed,   // nil
    "ratio":    r.Ratio,      // nil
}, "")
```

`mydb` 的参数拼接把 nil 展开成字符串 `'<nil>'`，SQL 变成：

```sql
... credits_total = '<nil>' ...
```

MySQL 直接拒绝：

```
error 1366: Incorrect decimal value: '<nil>' for column 'credits_total' at row 1
```

**整条 UPDATE 失败**——注意是整条，连正常的 `remain` 和 `credits_at` 都没写进去。

正确写法：只放非 nil 字段。

```go
cv := map[string]any{"remain": r.Remain}
if r.Total != nil    { cv["total"] = *r.Total }
if r.Consumed != nil { cv["consumed"] = *r.Consumed }
if r.Ratio != nil    { cv["ratio"] = *r.Ratio }
```

### 2. 错误被 `_ =` 静默丢弃

```go
// 错：失败也照样 sum.Credits++
_ = a.RelayStateSaveCredits(t.sid, t.key, cv, "")
sum.Credits++
```

这才是「日志说成功」的原因：错误丢了，计数器照加。

```go
// 对：失败计入 Failed 并留下日志
if e := a.RelayStateSaveCredits(t.sid, t.key, cv, ""); e != nil {
    log.Printf("积分保存失败 sid=%d: %v", t.sid, e)
    sum.CreditsFailed++
    continue
}
sum.Credits++
```

## 教训

1. **可空字段写库前必须判 nil**，不能依赖拼接层兜底——它会把 nil 变成字面量。
2. **不要用 `_ =` 丢掉持久化错误**。读操作可以忽略，写操作忽略等于假装成功。
3. **日志里的「成功」要能被验证**：光看计数器不够，得回查库里 `credits_at` 变没变。

## 回归测试

`internal/app/relaycredits_test.go` 锁住两条：

- `TestRelayStateSaveCreditsPartialNil`：只传 remain，其余 nil 时必须成功落库，
  且 `credits_total` 保持 NULL、`credits_at` 被写入（证明 UPDATE 真执行了）
- `TestRelayStateSaveCreditsFull`：四项齐全时全部写入

验证方法（确认测试有效）：把修复临时改回旧写法，跑
`TestBugRepro` 能稳定复现 `error 1366 '<nil>'`——说明这个 bug 是真的，
测试不是摆设。

## 相关背景

积分缓存供 `relay-credit-gate` 判断「积分耗尽就先跳过该账号」，
TTL 30 分钟（`RelayCreditsTTL = 1800`）。缓存不刷新不会把账号永久拉黑
（超 TTL 会照常尝试），但会让耗尽账号仍被选中、请求一次才失败。

## 2026-12-06：根因已在 mydb 层修掉

上面的「教训 1：可空字段写库前必须判 nil」当时只是**在业务层绕过**，
根因一直留着：`mydb` 的 `sqlLiteral` 只对 `nil`（interface 值为空）返回 NULL，
**对 nil 指针不成立**——`(*float64)(nil)` 不是 `nil` 接口，会落到
`default: quote(fmt.Sprint(x))`，得到字符串 `'<nil>'`，于是任何「传 nil 指针
表示这个字段不动」的调用都会生成非法 SQL。

同一根因在 `ModelMetaSave` 上复现过：`ModelMetaInput` 的 15 个字段全是
`*int` / `*string` / `*float64`，语义正是「传了才更新」，前端只提交部分字段时
其余为 nil → `is_free = '<nil>'` → MySQL 1366。

修复（`internal/mydb/mydb_value.go` 的 `sqlLiteral`）：

```go
case *int:      if x == nil { return "NULL" }; return itoa(int64(*x))
case *int64:    if x == nil { return "NULL" }; return itoa(*x)
case *float64:  if x == nil { return "NULL" }; return ftoa(*x)
case *string:   if x == nil { return "NULL" }; return quote(*x)
```

**nil 指针一律变成 NULL**，与调用方「这个字段不动」的语义对齐。

> 为什么放在 mydb 而不是每个业务函数里判：这是**拼接层**的职责。
> 只要有一个调用点漏判就是 1366，而放在拼接层一次修完，
> 所有「可空字段 + COALESCE」的写法都自动安全。业务层仍应遵守
> 「写操作不要用 `_ =` 丢错误」，但不必再逐个字段判 nil。

## 复核记录

- 2026-12-09：RelayStateGet 补上 a.DB==nil 早返回，把「无数据库」从 panic 变成默认状态；这是本卡所述 nil 指针陷阱的又一处封堵。

- 2026-12-07：`internal/app/relaystate.go` —— 删除零引用符号/订正注释；本卡结论已按代码复核。
- 2026-12-15：积分缓存口径补充：`credits_remain/credits_total` 只存对话积分；WorkBuddy 资源点从 `credits_packages` 中拆出单独下发，不再混入余额。nil 指针写入规则未变。

> **2026-12-19 复核（停用仍签到 + 账号级固定出口）**：本轮新增账号专属代理出口（按账号分配 mihomo 出口节点、专属本地监听端口）与停用账号仍进签到列表并继续自动签到的逻辑；本卡结论未受影响。
