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