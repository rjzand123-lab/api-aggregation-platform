# `internal/app · 41`

<cite>
**本文引用的文件**

- [productdeliver_level.go](file://internal/app/productdeliver_level.go)
- [productdeliver_snapshot.go](file://internal/app/productdeliver_snapshot.go)
- [productdeliver_state.go](file://internal/app/productdeliver_state.go)
- [productexpire.go](file://internal/app/productexpire.go)
- [productorder.go](file://internal/app/productorder.go)
- [productprice.go](file://internal/app/productprice.go)
- [productprice_batch.go](file://internal/app/productprice_batch.go)
</cite>

## 目录
1. [简介](#简介)
2. [核心组件](#核心组件)
3. [架构总览](#架构总览)
4. [详细分析](#详细分析)
5. [依赖分析](#依赖分析)
6. [性能考虑](#性能考虑)
7. [结论](#结论)

## 简介

`internal/app · 41` 覆盖 12 个文件，共 1429 行，其中按路径识别的测试文件有 5 个。文件类型分布为 go 12 个。图谱记录了 48 个符号定义和 194 条从本范围发出的静态调用边。

状态为待验证。下文的定义与调用均来自工作区静态快照。先按文件表找到符号，再对照箭头和调用行检查实际分支。表格最多列出十二个文件，完整路径清单见模块索引。

**章节来源** [productdeliver_fixture_test.go](file://internal/app/productdeliver_fixture_test.go)、[productdeliver_level.go](file://internal/app/productdeliver_level.go)、[productdeliver_snapshot.go](file://internal/app/productdeliver_snapshot.go)

## 核心组件

### 文件自述（首行摘录）

- [productdeliver_level.go L1](file://internal/app/productdeliver_level.go#L1) · `商品发货后的「用户等级」与「余额入账」（2026-12-05 从 productdeliver.go 拆出）。`
- [productdeliver_snapshot.go L1](file://internal/app/productdeliver_snapshot.go#L1) · `发货时取「用户付款所对应的那份商品条件」（2026-12-06）。`
- [productexpire.go L1](file://internal/app/productexpire.go#L1) · `超时未支付订单的关闭与库存归还。`
- [productorder.go L1](file://internal/app/productorder.go#L1) · `按商品建单：把「买货」接进既有的支付建单流程。`
- [productprice.go L1](file://internal/app/productprice.go#L1) · `商品的「按等级定价」：同一个额度包，不同档位的用户买它价格不同。`
- [productprice_batch.go L1](file://internal/app/productprice_batch.go#L1) · `商品定价的批量计算（2026-12-06）。`

| 文件 | 语言与行数 | 定义位置（按源码顺序，最多四处） |
|---|---|---|
| [productdeliver_fixture_test.go](file://internal/app/productdeliver_fixture_test.go)（测试） | go · 164 | `newDeliverTestApp` [productdeliver_fixture_test.go L19](file://internal/app/productdeliver_fixture_test.go#L19)、`newDeliverTestUser` [productdeliver_fixture_test.go L50](file://internal/app/productdeliver_fixture_test.go#L50)、`newDeliverTestProduct` [productdeliver_fixture_test.go L72](file://internal/app/productdeliver_fixture_test.go#L72)、`newCreatedOrder` [productdeliver_fixture_test.go L92](file://internal/app/productdeliver_fixture_test.go#L92) |
| [productdeliver_level.go](file://internal/app/productdeliver_level.go) | go · 79 | `grantExpireAt` [productdeliver_level.go L27](file://internal/app/productdeliver_level.go#L27)、`grantRemarkOf` [productdeliver_level.go L49](file://internal/app/productdeliver_level.go#L49)、`creditOrderToBalance` [productdeliver_level.go L76](file://internal/app/productdeliver_level.go#L76) |
| [productdeliver_snapshot.go](file://internal/app/productdeliver_snapshot.go) | go · 65 | `effectiveOrderProduct` [productdeliver_snapshot.go L26](file://internal/app/productdeliver_snapshot.go#L26) |
| [productdeliver_state.go](file://internal/app/productdeliver_state.go) | go · 46 | `markDeliver` [productdeliver_state.go L13](file://internal/app/productdeliver_state.go#L13)、`deliverNeedManual` [productdeliver_state.go L29](file://internal/app/productdeliver_state.go#L29)、`deliverPartial` [productdeliver_state.go L41](file://internal/app/productdeliver_state.go#L41) |
| [productdeliver_state_test.go](file://internal/app/productdeliver_state_test.go)（测试） | go · 35 | `TestDeliverPartialDistinctFromFailed` [productdeliver_state_test.go L12](file://internal/app/productdeliver_state_test.go#L12) |
| [productdeliver_test.go](file://internal/app/productdeliver_test.go)（测试） | go · 211 | `TestDeliverTopupOnlyBalance` [productdeliver_test.go L29](file://internal/app/productdeliver_test.go#L29)、`TestDeliverTierGrantsTierPlan` [productdeliver_test.go L70](file://internal/app/productdeliver_test.go#L70)、`TestDeliverTierNeverTouchesLevel` [productdeliver_test.go L118](file://internal/app/productdeliver_test.go#L118)、`TestDeliverQuotaKeepsLevel` [productdeliver_test.go L141](file://internal/app/productdeliver_test.go#L141) |
| [productexpire.go](file://internal/app/productexpire.go) | go · 174 | `PayExpireOrders` [productexpire.go L43](file://internal/app/productexpire.go#L43)、`ClosePayOrderForRepay` [productexpire.go L106](file://internal/app/productexpire.go#L106)、`closeExpiredOrder` [productexpire.go L131](file://internal/app/productexpire.go#L131)、`maybePayExpire` [productexpire.go L164](file://internal/app/productexpire.go#L164) |
| [productexpire_test.go](file://internal/app/productexpire_test.go)（测试） | go · 119 | `newExpiredOrder` [productexpire_test.go L18](file://internal/app/productexpire_test.go#L18)、`TestPayExpireReturnsStockOnce` [productexpire_test.go L38](file://internal/app/productexpire_test.go#L38)、`TestPayExpireSkipsPaidOrder` [productexpire_test.go L77](file://internal/app/productexpire_test.go#L77)、`TestProductReturnStockFloor` [productexpire_test.go L97](file://internal/app/productexpire_test.go#L97) |
| [productorder.go](file://internal/app/productorder.go) | go · 157 | `CreatePayOrderWithProduct` [productorder.go L33](file://internal/app/productorder.go#L33)、`CreatePayOrderWithProductDevice` [productorder.go L42](file://internal/app/productorder.go#L42)、`CreatePayOrderWithProductFull` [productorder.go L47](file://internal/app/productorder.go#L47)、`productSnapshotOf` [productorder.go L130](file://internal/app/productorder.go#L130) |
| [productorder_audit_test.go](file://internal/app/productorder_audit_test.go)（测试） | go · 210 | `auditTestOrder` [productorder_audit_test.go L22](file://internal/app/productorder_audit_test.go#L22)、`TestOrderStockReleasedOnlyOnce` [productorder_audit_test.go L51](file://internal/app/productorder_audit_test.go#L51)、`TestOrderStockReleaseKeepsLegacyOrdersWorking` [productorder_audit_test.go L84](file://internal/app/productorder_audit_test.go#L84)、`TestDeliverUsesOrderSnapshot` [productorder_audit_test.go L113](file://internal/app/productorder_audit_test.go#L113) |
| [productprice.go](file://internal/app/productprice.go) | go · 120 | `ProductPriceFor` [productprice.go L76](file://internal/app/productprice.go#L76)、`ProductUserTier` [productprice.go L101](file://internal/app/productprice.go#L101)、`userTierLevel` [productprice.go L103](file://internal/app/productprice.go#L103) |
| [productprice_batch.go](file://internal/app/productprice_batch.go) | go · 49 | `NewProductPriceContext` [productprice_batch.go L29](file://internal/app/productprice_batch.go#L29)、`Price` [productprice_batch.go L44](file://internal/app/productprice_batch.go#L44) |


**章节来源** [productdeliver_level.go L1](file://internal/app/productdeliver_level.go#L1)、[productdeliver_snapshot.go L1](file://internal/app/productdeliver_snapshot.go#L1)、[productexpire.go L1](file://internal/app/productexpire.go#L1)

## 架构总览

```mermaid
flowchart LR
 N1["grantExpireAt · productdeliver_level.go L27"]
 N2["Now · app.go L110"]
 N1 -->|L31| N2
 N3["grantRemarkOf · productdeliver_level.go L49"]
 N4["Itoa · numberutil.go L88"]
 N3 -->|L54| N4
 N5["creditOrderToBalance · productdeliver_level.go L76"]
 N6["PayCreditBalance · paycredit.go L24"]
 N5 -->|L77| N6
 N7["effectiveOrderProduct · productdeliver_snapshot.go L26"]
 N8["atoiSafe · tiers.go L105"]
 N7 -->|L51| N8
 N9["markDeliver · productdeliver_state.go L13"]
 N10["Exec · mydb.go L136"]
 N9 -->|L14| N10
 N11["deliverNeedManual · productdeliver_state.go L29"]
 N11 -->|L33| N9
 N12["PayExpireOrders · productexpire.go L43"]
 N13["Query · mydb.go L106"]
 N12 -->|L60| N13
 N14["ClosePayOrderForRepay · productexpire.go L106"]
 N15["QueryRow · mydb.go L124"]
 N14 -->|L111| N15
```

**图表来源** [productdeliver_level.go L31](file://internal/app/productdeliver_level.go#L31)、[productdeliver_level.go L54](file://internal/app/productdeliver_level.go#L54)、[productdeliver_level.go L77](file://internal/app/productdeliver_level.go#L77)、[productdeliver_snapshot.go L51](file://internal/app/productdeliver_snapshot.go#L51)、[productdeliver_state.go L14](file://internal/app/productdeliver_state.go#L14)、[productdeliver_state.go L33](file://internal/app/productdeliver_state.go#L33)、[productexpire.go L60](file://internal/app/productexpire.go#L60)、[productexpire.go L111](file://internal/app/productexpire.go#L111)


**章节来源** [productdeliver_level.go L31](file://internal/app/productdeliver_level.go#L31)、[productdeliver_snapshot.go L51](file://internal/app/productdeliver_snapshot.go#L51)、[productdeliver_state.go L14](file://internal/app/productdeliver_state.go#L14)

## 详细分析

从本组文件可追踪到 16 个其他分组，另有 126 条来自其他分组的调用边。分组是浏览目录，跨组调用可能发生在同一个语言包内。




### 调用路径与分支

箭头表示静态调用。分支条件、循环是否有元素以及提前返回都会影响实际执行路径。

#### 从 `CreatePayOrderWithProduct` 到 `PlanVersionOf`

1. `CreatePayOrderWithProduct` [productorder.go L33](file://internal/app/productorder.go#L33)。接收者 `*App`。签名 `func(userID, productID int, notifyURL string) (*PayOrder, error)`。调用见 `return a.CreatePayOrderWithProductDevice(userID, productID, notifyURL, "")`。
2. `CreatePayOrderWithProductDevice` [productorder.go L42](file://internal/app/productorder.go#L42)。接收者 `*App`。签名 `func(userID, productID int, notifyURL, appType string) (*PayOrder, error)`。调用见 `return a.CreatePayOrderWithProductFull(userID, productID, notifyURL, appType, "")`。
3. `CreatePayOrderWithProductFull` [productorder.go L47](file://internal/app/productorder.go#L47)。接收者 `*App`。签名 `func(userID, productID int, notifyURL, appType, payType string) (*PayOrder, error)`。调用见 `order, err := a.newPayOrderRowSnap(userID, payAmount, product.Name, Itoa(product.ID), productSnapshotOf(product))`。局部判断 `err != nil` [productorder.go L49](file://internal/app/productorder.go#L49)，成立时执行 `return nil, err` [productorder.go L50](file://internal/app/productorder.go#L50)。
4. `productSnapshotOf` [productorder.go L130](file://internal/app/productorder.go#L130)。签名 `func(p *Product) *productSnapshot`。调用见 `PlanVersionOf(p)`。局部判断 `p == nil` [productorder.go L131](file://internal/app/productorder.go#L131)，成立时执行 `return nil` [productorder.go L132](file://internal/app/productorder.go#L132)。
5. `PlanVersionOf` [planversion.go L84](file://internal/app/planversion.go#L84)。目标定义位于本组之外。

```mermaid
flowchart TD
 F0["CreatePayOrderWithProduct · productorder.go L33"]
 F0 -->|调用 L34| F1["CreatePayOrderWithProductDevice · productorder.go L42"]
 F1 -->|调用 L43| F2["CreatePayOrderWithProductFull · productorder.go L47"]
 F2 -->|调用 L91| F3["productSnapshotOf · productorder.go L130"]
 F3 -->|调用 L144| F4["PlanVersionOf · planversion.go L84"]
```

**图表来源** [productorder.go L34](file://internal/app/productorder.go#L34)、[productorder.go L43](file://internal/app/productorder.go#L43)、[productorder.go L91](file://internal/app/productorder.go#L91)、[productorder.go L144](file://internal/app/productorder.go#L144)

- E1 · `grantExpireAt` 在 [productdeliver_level.go L31](file://internal/app/productdeliver_level.go#L31) 调用 `Now`，目标定义见 [app.go L110](file://internal/app/app.go#L110)。
- E2 · `grantRemarkOf` 在 [productdeliver_level.go L54](file://internal/app/productdeliver_level.go#L54) 调用 `Itoa`，目标定义见 [numberutil.go L88](file://internal/app/numberutil.go#L88)。
- E3 · `creditOrderToBalance` 在 [productdeliver_level.go L77](file://internal/app/productdeliver_level.go#L77) 调用 `PayCreditBalance`，目标定义见 [paycredit.go L24](file://internal/app/paycredit.go#L24)。
- E4 · `effectiveOrderProduct` 在 [productdeliver_snapshot.go L51](file://internal/app/productdeliver_snapshot.go#L51) 调用 `atoiSafe`，目标定义见 [tiers.go L105](file://internal/app/tiers.go#L105)。
- E5 · `markDeliver` 在 [productdeliver_state.go L14](file://internal/app/productdeliver_state.go#L14) 调用 `Exec`，目标定义见 [mydb.go L136](file://internal/mydb/mydb.go#L136)。
- E6 · `deliverNeedManual` 在 [productdeliver_state.go L33](file://internal/app/productdeliver_state.go#L33) 调用 `markDeliver`，目标定义见 [productdeliver_state.go L13](file://internal/app/productdeliver_state.go#L13)。
- E7 · `PayExpireOrders` 在 [productexpire.go L60](file://internal/app/productexpire.go#L60) 调用 `Query`，目标定义见 [mydb.go L106](file://internal/mydb/mydb.go#L106)。
- E8 · `ClosePayOrderForRepay` 在 [productexpire.go L111](file://internal/app/productexpire.go#L111) 调用 `QueryRow`，目标定义见 [mydb.go L124](file://internal/mydb/mydb.go#L124)。
- E9 · `closeExpiredOrder` 在 [productexpire.go L144](file://internal/app/productexpire.go#L144) 调用 `AtoiSafe`，目标定义见 [levels.go L130](file://internal/app/levels.go#L130)。
- E10 · `maybePayExpire` 在 [productexpire.go L172](file://internal/app/productexpire.go#L172) 调用 `PaySweepPending`，目标定义见 [paysweep.go L56](file://internal/app/paysweep.go#L56)。
- E11 · `CreatePayOrderWithProduct` 在 [productorder.go L34](file://internal/app/productorder.go#L34) 调用 `CreatePayOrderWithProductDevice`，目标定义见 [productorder.go L42](file://internal/app/productorder.go#L42)。
- E12 · `CreatePayOrderWithProductDevice` 在 [productorder.go L43](file://internal/app/productorder.go#L43) 调用 `CreatePayOrderWithProductFull`，目标定义见 [productorder.go L47](file://internal/app/productorder.go#L47)。

### 条件与返回值

以下为源码中的局部分支。判断是否可达时还需检查外层条件和前面的返回语句。

- `grantExpireAt` 在 [productdeliver_level.go L28](file://internal/app/productdeliver_level.go#L28) 判断 `days <= 0`。该分支执行 `return ""`，见 [productdeliver_level.go L29](file://internal/app/productdeliver_level.go#L29)。
- `effectiveOrderProduct` 在 [productdeliver_snapshot.go L27](file://internal/app/productdeliver_snapshot.go#L27) 判断 `order == nil`。该分支执行 `return nil, false`，见 [productdeliver_snapshot.go L28](file://internal/app/productdeliver_snapshot.go#L28)。
- `PayExpireOrders` 在 [productexpire.go L44](file://internal/app/productexpire.go#L44) 判断 `a == nil || a.DB == nil`。该分支执行 `return 0`，见 [productexpire.go L45](file://internal/app/productexpire.go#L45)。
- `CreatePayOrderWithProductFull` 在 [productorder.go L49](file://internal/app/productorder.go#L49) 判断 `err != nil`。该分支执行 `return nil, err`，见 [productorder.go L50](file://internal/app/productorder.go#L50)。
- `ProductPriceFor` 在 [productprice.go L77](file://internal/app/productprice.go#L77) 判断 `p == nil`。该分支执行 `return 0`，见 [productprice.go L78](file://internal/app/productprice.go#L78)。
- `Price` 在 [productprice_batch.go L45](file://internal/app/productprice_batch.go#L45) 判断 `p == nil`。该分支执行 `return 0`，见 [productprice_batch.go L46](file://internal/app/productprice_batch.go#L46)。
- `grantRemarkOf` 在 [productdeliver_level.go L60](file://internal/app/productdeliver_level.go#L60) 判断 `mark == ""`。该分支执行 `return TruncRunes(base, 200)`，见 [productdeliver_level.go L61](file://internal/app/productdeliver_level.go#L61)。
- `PayExpireOrders` 在 [productexpire.go L71](file://internal/app/productexpire.go#L71) 判断 `err != nil`。该分支执行 `return 0`，见 [productexpire.go L72](file://internal/app/productexpire.go#L72)。
- `CreatePayOrderWithProductFull` 在 [productorder.go L52](file://internal/app/productorder.go#L52) 判断 `product == nil || product.Enabled != 1`。该分支执行 `return nil, ErrProductGone`，见 [productorder.go L53](file://internal/app/productorder.go#L53)。
- `userTierLevel` 在 [productprice.go L104](file://internal/app/productprice.go#L104) 判断 `a == nil || a.DB == nil || userID <= 0`。该分支执行 `return 0`，见 [productprice.go L105](file://internal/app/productprice.go#L105)。
- `closeExpiredOrder` 在 [productexpire.go L132](file://internal/app/productexpire.go#L132) 判断 `orderID <= 0`。该分支执行 `return false`，见 [productexpire.go L133](file://internal/app/productexpire.go#L133)。
- `CreatePayOrderWithProductFull` 在 [productorder.go L73](file://internal/app/productorder.go#L73) 判断 `err != nil`。该分支执行 `return nil, err`，见 [productorder.go L74](file://internal/app/productorder.go#L74)。


**章节来源** [productorder.go L33](file://internal/app/productorder.go#L33)、[planversion.go L84](file://internal/app/planversion.go#L84)、[productdeliver_level.go L31](file://internal/app/productdeliver_level.go#L31)

## 依赖分析

实际读到 6 个不同的 Go 导入路径。以下每项列出一处导入文件，最多展示十二项。

- `errors` — [productexpire.go](file://internal/app/productexpire.go)
- `fmt` — [productdeliver_fixture_test.go](file://internal/app/productdeliver_fixture_test.go)
- `log` — [productdeliver_state.go](file://internal/app/productdeliver_state.go)
- `strings` — [productdeliver_test.go](file://internal/app/productdeliver_test.go)
- `testing` — [productdeliver_fixture_test.go](file://internal/app/productdeliver_fixture_test.go)
- `time` — [productdeliver_fixture_test.go](file://internal/app/productdeliver_fixture_test.go)

### 来自其他分组的调用

- I1 · `BuyProductWithBalance` 在 [balancepurchase.go L106](file://internal/app/balancepurchase.go#L106) 调用 `ProductPriceFor`，目标定义见 [productprice.go L76](file://internal/app/productprice.go#L76)。
- I2 · `BuyProductWithBalance` 在 [balancepurchase.go L107](file://internal/app/balancepurchase.go#L107) 调用 `productSnapshotOf`，目标定义见 [productorder.go L130](file://internal/app/productorder.go#L130)。
- I3 · `BuyCustomQuotaWithBalance` 在 [balancepurchase.go L140](file://internal/app/balancepurchase.go#L140) 调用 `userTierLevel`，目标定义见 [productprice.go L103](file://internal/app/productprice.go#L103)。
- I4 · `TestBalanceBuyCustomQuotaDelivers` 在 [balancepurchase_custom_test.go L35](file://internal/app/balancepurchase_custom_test.go#L35) 调用 `userTierLevel`，目标定义见 [productprice.go L103](file://internal/app/productprice.go#L103)。
- I5 · `TestBalanceBuyCustomQuotaDelivers` 在 [balancepurchase_custom_test.go L39](file://internal/app/balancepurchase_custom_test.go#L39) 调用 `userGrantRows`，目标定义见 [productdeliver_fixture_test.go L130](file://internal/app/productdeliver_fixture_test.go#L130)。
- I6 · `TestBalanceBuyCustomQuotaDelivers` 在 [balancepurchase_custom_test.go L55](file://internal/app/balancepurchase_custom_test.go#L55) 调用 `deliverStateOf`，目标定义见 [productdeliver_fixture_test.go L157](file://internal/app/productdeliver_fixture_test.go#L157)。


**章节来源** [productexpire.go](file://internal/app/productexpire.go)、[productdeliver_fixture_test.go](file://internal/app/productdeliver_fixture_test.go)、[productdeliver_state.go](file://internal/app/productdeliver_state.go)

## 性能考虑

在本范围发出的调用边中，`newDeliverTestApp` 被指向 12 次，定义见 [productdeliver_fixture_test.go L19](file://internal/app/productdeliver_fixture_test.go#L19)。这个数字表示静态引用规模，不代表执行频次或耗时。若要调整该实现，先复核这些调用点，再用实际输入测量延迟与分配量。

**章节来源** [productdeliver_fixture_test.go L19](file://internal/app/productdeliver_fixture_test.go#L19)

## 结论

[本节为通用指导/总结性内容]

变更前按节点 ID 分别检查调用方和被调方。图中的调用仅表示静态分析的候选关系，同名目标可能有多个。每条边需要独立的调用点，间接路径不能作为直接调用的证明。修改后重新生成并校验文档，再用测试核对关键分支的输入和输出。

**章节来源** [productdeliver_fixture_test.go](file://internal/app/productdeliver_fixture_test.go)、[productdeliver_level.go](file://internal/app/productdeliver_level.go)、[productdeliver_snapshot.go](file://internal/app/productdeliver_snapshot.go)
