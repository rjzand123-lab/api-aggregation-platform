---
basis: 源码逐行核对（2026-12-26）
kind: business_term
name: 金额 µ 元基础库
status: pending_verification
source_files:
    - internal/app/money/money.go
---

## 阶段 6：金额基础库——µ 元（`internal/app/money`）

2026-12-26 阶段 6 落地。全仓财务路径金额统一改为 **µ 元**（微元）整数：`1 元 = 1_000_000 µ`；倍率以 millionths 表示（`1_000_000 = 1.0`）；费率是「µ 元 / 百万 token」。

### 接口

- 解析/格式化：`Parse` / `Format`（`int64 µ 元 ↔ 十进制字符串`，不经过 `float64`）。
- `MulDiv(a, b, div)`：`a × b ÷ div` 四舍五入（roundHalfUp），中间量用 `math/big.Int`，结果超出 `int64` 返回错误而不是静默截断。
- `MulPercent`：按 millionths 倍率（如 `× 1.6 = 1_600_000`）作答，同样 big.Int + roundHalfUp。
- 舍入统一 `roundHalfUp`，避免浮点舍入导致的对账误差与平台舍入差异。

### 边界

- 精度：tokens 与单价按最大 1e9 估算，乘积 1e18 逼近 `int64` 上限，所以乘法一律走 big.Int 并做范围检查。
- 费率可为 0（免费模型）或正数，不接受负单价。
- float 只出现在旧接口签名与展示边界（`yuanMicro` / `microYuanFloat`）。

源码：[money.go](file://internal/app/money/money.go)、[billingv2 金额用法](file://internal/app/billingv2/store.go)、[ADR 0006](file://docs/adr/0006-phase6-billing-v2.md)
