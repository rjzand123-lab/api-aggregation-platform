---
basis: 源码逐行核对（2026-12-21）
kind: business_term
name: Redis key 前缀拼接位置
status: pending_verification
source_files:
    - internal/redisclient/redis.go
---

## Redis key 前缀在哪里拼

前缀在客户端内拼接，来源是 `p.cfg.Prefix`，实现在 `internal/redisclient/redis.go`：

- `Pool.Key(key)`（第 191 行）直接返回 `p.cfg.Prefix + key`。
- `Pool.DoPrefixed(args...)`（第 196 行）把参数列表的第 2 个（`args[1]`，即第一个 key 参数）拼上前缀后再执行。
- `Get`（第 214 行）、`Set`（第 224 行）、`SetEX`（第 230 行）、`SetNX`（第 271 行）、`Keys`（第 287 行）等走 `DoPrefixed`，自动加前缀。
- `Del(keys...)`（第 236 行）对每个 key 逐个拼前缀。
- `Scan`（第 299 行）不能用 `DoPrefixed`（游标会被误加前缀），它直接 `Do("SCAN", cursor, "MATCH", p.cfg.Prefix+pattern, ...)`；`ScanAll`（第 320 行）拿到结果后 `strings.TrimPrefix` 去前缀。
- `Do`（第 172 行）是原始执行入口，不加前缀。

```mermaid
flowchart TD
    A[调用 Get/Set/SetEX] --> B[DoPrefixed]
    B --> C[args[1] 拼 prefix]
    C --> D[Do 直接执行]
    E[调用 Do 原样] --> D
    F[调用 Scan] --> G[MATCH 拼 prefix，游标不拼]
```

源码：[redis.go](file://internal/redisclient/redis.go)
