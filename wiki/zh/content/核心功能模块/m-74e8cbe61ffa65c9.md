# `internal/app · 42`

<cite>
**本文引用的文件**

- [productquote.go](file://internal/app/productquote.go)
- [productquote_compare.go](file://internal/app/productquote_compare.go)
- [productquote_payg.go](file://internal/app/productquote_payg.go)
- [productquote_peak.go](file://internal/app/productquote_peak.go)
- [productstock.go](file://internal/app/productstock.go)
- [productstock_bulk.go](file://internal/app/productstock_bulk.go)
- [productwrite.go](file://internal/app/productwrite.go)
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

`internal/app · 42` 覆盖 12 个文件，共 1536 行，其中按路径识别的测试文件有 5 个。文件类型分布为 go 12 个。图谱记录了 57 个符号定义和 127 条从本范围发出的静态调用边。

状态为待验证。下文的定义与调用均来自工作区静态快照。先按文件表找到符号，再对照箭头和调用行检查实际分支。表格最多列出十二个文件，完整路径清单见模块索引。

**章节来源** [productquote.go](file://internal/app/productquote.go)、[productquote_compare.go](file://internal/app/productquote_compare.go)、[productquote_db_test.go](file://internal/app/productquote_db_test.go)

## 核心组件

### 文件自述（首行摘录）

- [productquote.go L1](file://internal/app/productquote.go#L1) · `商品报价的「可自证」字段：把用户自己会算的那笔账，直接算给他看。`
- [productquote_compare.go L1](file://internal/app/productquote_compare.go#L1) · `额度包对比所需的原始价格（2026-12-11）。`
- [productquote_payg.go L1](file://internal/app/productquote_payg.go#L1) · `按量付费单价的查询与换算：回答「我不买包，用余额调这一档要多少钱」。`
- [productquote_peak.go L1](file://internal/app/productquote_peak.go#L1) · `峰谷时段的**真实占比**：把「按量付费单价」折算成单一时段权重用（2026-12-06）。`
- [productstock.go L1](file://internal/app/productstock.go#L1) · `商品库存的原子操作：扣减、归还、补货。`
- [productstock_bulk.go L1](file://internal/app/productstock_bulk.go#L1) · `商品库存的批量操作：一次性给「所有商品」补货或扣减。`

| 文件 | 语言与行数 | 定义位置（按源码顺序，最多四处） |
|---|---|---|
| [productquote.go](file://internal/app/productquote.go) | go · 157 | `PlanEstimateCacheHit` [productquote.go L64](file://internal/app/productquote.go#L64)、`PlanEstimateOutputRatio` [productquote.go L77](file://internal/app/productquote.go#L77)、`planMissRatio` [productquote.go L95](file://internal/app/productquote.go#L95)、`PlanRawTokenEstimate` [productquote.go L117](file://internal/app/productquote.go#L117) |
| [productquote_compare.go](file://internal/app/productquote_compare.go) | go · 166 | `OfficialComparePriceSet` [productquote_compare.go L78](file://internal/app/productquote_compare.go#L78)、`PaygComparePriceSet` [productquote_compare.go L99](file://internal/app/productquote_compare.go#L99)、`UnitAt` [productquote_compare.go L150](file://internal/app/productquote_compare.go#L150) |
| [productquote_db_test.go](file://internal/app/productquote_db_test.go)（测试） | go · 79 | `TestTierListUnitPriceFromDB` [productquote_db_test.go L17](file://internal/app/productquote_db_test.go#L17)、`TestProductsCheaperThanPayAsYouGo` [productquote_db_test.go L32](file://internal/app/productquote_db_test.go#L32) |
| [productquote_payg.go](file://internal/app/productquote_payg.go) | go · 160 | `PayAsYouGoUnitPrice` [productquote_payg.go L29](file://internal/app/productquote_payg.go#L29)、`tierListUnitPrice` [productquote_payg.go L58](file://internal/app/productquote_payg.go#L58)、`priceRuleNoCache` [productquote_payg.go L77](file://internal/app/productquote_payg.go#L77)、`tierPeakUnitPrice` [productquote_payg.go L112](file://internal/app/productquote_payg.go#L112) |
| [productquote_peak.go](file://internal/app/productquote_peak.go) | go · 91 | `planPeakShare` [productquote_peak.go L40](file://internal/app/productquote_peak.go#L40)、`peakShare` [productquote_peak.go L49](file://internal/app/productquote_peak.go#L49)、`peakShareWith` [productquote_peak.go L59](file://internal/app/productquote_peak.go#L59)、`blendPeakOffpeak` [productquote_peak.go L83](file://internal/app/productquote_peak.go#L83) |
| [productquote_peak_test.go](file://internal/app/productquote_peak_test.go)（测试） | go · 87 | `TestPlanPeakShareMatchesPeakHours` [productquote_peak_test.go L23](file://internal/app/productquote_peak_test.go#L23)、`TestPlanPeakShareIsNotHalf` [productquote_peak_test.go L49](file://internal/app/productquote_peak_test.go#L49)、`TestBlendPeakOffpeak` [productquote_peak_test.go L59](file://internal/app/productquote_peak_test.go#L59)、`TestPeakShareLowersPriceVsHalf` [productquote_peak_test.go L79](file://internal/app/productquote_peak_test.go#L79) |
| [productquote_test.go](file://internal/app/productquote_test.go)（测试） | go · 129 | `TestUnitAtThreeStates` [productquote_test.go L17](file://internal/app/productquote_test.go#L17)、`TestPlanRawTokenEstimate` [productquote_test.go L60](file://internal/app/productquote_test.go#L60)、`TestProductUnitPrice` [productquote_test.go L72](file://internal/app/productquote_test.go#L72)、`TestPlanPriceUndercutsPayAsYouGo` [productquote_test.go L94](file://internal/app/productquote_test.go#L94) |
| [productstock.go](file://internal/app/productstock.go) | go · 122 | `ProductTakeStock` [productstock.go L23](file://internal/app/productstock.go#L23)、`ProductReleaseOrderStock` [productstock.go L50](file://internal/app/productstock.go#L50)、`ProductReturnStock` [productstock.go L71](file://internal/app/productstock.go#L71)、`ProductRestock` [productstock.go L88](file://internal/app/productstock.go#L88) |
| [productstock_bulk.go](file://internal/app/productstock_bulk.go) | go · 142 | `productIDWhere` [productstock_bulk.go L24](file://internal/app/productstock_bulk.go#L24)、`ProductRestockAll` [productstock_bulk.go L39](file://internal/app/productstock_bulk.go#L39)、`ProductRestockByIDs` [productstock_bulk.go L45](file://internal/app/productstock_bulk.go#L45)、`productRestock` [productstock_bulk.go L54](file://internal/app/productstock_bulk.go#L54) |
| [productstock_bulk_test.go](file://internal/app/productstock_bulk_test.go)（测试） | go · 121 | `TestProductRestockByIDs` [productstock_bulk_test.go L17](file://internal/app/productstock_bulk_test.go#L17)、`TestProductDeductByIDsClampsAtZero` [productstock_bulk_test.go L45](file://internal/app/productstock_bulk_test.go#L45)、`TestProductDeductByIDsThenSoldOut` [productstock_bulk_test.go L76](file://internal/app/productstock_bulk_test.go#L76)、`TestProductStockBulkRejectsNonPositive` [productstock_bulk_test.go L93](file://internal/app/productstock_bulk_test.go#L93) |
| [productstock_lock_test.go](file://internal/app/productstock_lock_test.go)（测试） | go · 96 | `TestCreatePayOrderTakesStockForAllKinds` [productstock_lock_test.go L26](file://internal/app/productstock_lock_test.go#L26)、`TestCreatePayOrderTopupSoldOut` [productstock_lock_test.go L62](file://internal/app/productstock_lock_test.go#L62)、`newKindTestProduct` [productstock_lock_test.go L84](file://internal/app/productstock_lock_test.go#L84) |
| [productwrite.go](file://internal/app/productwrite.go) | go · 186 | `ProductSave` [productwrite.go L35](file://internal/app/productwrite.go#L35)、`insertProduct` [productwrite.go L109](file://internal/app/productwrite.go#L109)、`updateProduct` [productwrite.go L137](file://internal/app/productwrite.go#L137)、`ProductDelete` [productwrite.go L174](file://internal/app/productwrite.go#L174) |


**章节来源** [productquote.go L1](file://internal/app/productquote.go#L1)、[productquote_compare.go L1](file://internal/app/productquote_compare.go#L1)、[productquote_payg.go L1](file://internal/app/productquote_payg.go#L1)

## 架构总览

```mermaid
flowchart LR
 N1["PlanEstimateCacheHit · productquote.go L64"]
 N2["planParams · planparams_read.go L106"]
 N1 -->|L64| N2
 N3["ProductUnitPrice · productquote.go L123"]
 N4["roundTo · numberutil.go L163"]
 N3 -->|L127| N4
 N5["unitFromPriceRule · productquote.go L134"]
 N6["planMissRatio · productquote.go L95"]
 N5 -->|L139| N6
 N7["PaygComparePriceSet · productquote_compare.go L99"]
 N8["tierPeakRule · productquote_payg.go L125"]
 N7 -->|L100| N8
 N9["PayAsYouGoUnitPrice · productquote_payg.go L29"]
 N10["tierListUnitPrice · productquote_payg.go L58"]
 N9 -->|L33| N10
 N10 -->|L65| N5
 N11["priceRuleNoCache · productquote_payg.go L77"]
 N12["priceRuleFromRow · billing_pricematch.go L90"]
 N11 -->|L81| N12
 N13["Query · mydb.go L106"]
 N8 -->|L129| N13
```

**图表来源** [productquote.go L64](file://internal/app/productquote.go#L64)、[productquote.go L127](file://internal/app/productquote.go#L127)、[productquote.go L139](file://internal/app/productquote.go#L139)、[productquote_compare.go L100](file://internal/app/productquote_compare.go#L100)、[productquote_payg.go L33](file://internal/app/productquote_payg.go#L33)、[productquote_payg.go L65](file://internal/app/productquote_payg.go#L65)、[productquote_payg.go L81](file://internal/app/productquote_payg.go#L81)、[productquote_payg.go L129](file://internal/app/productquote_payg.go#L129)


**章节来源** [productquote.go L64](file://internal/app/productquote.go#L64)、[productquote_compare.go L100](file://internal/app/productquote_compare.go#L100)、[productquote_payg.go L33](file://internal/app/productquote_payg.go#L33)

## 详细分析

从本组文件可追踪到 14 个其他分组，另有 69 条来自其他分组的调用边。分组是浏览目录，跨组调用可能发生在同一个语言包内。




### 调用路径与分支

箭头表示静态调用。分支条件、循环是否有元素以及提前返回都会影响实际执行路径。

#### 从 `PayAsYouGoUnitPrice` 到 `Query`

1. `PayAsYouGoUnitPrice` [productquote_payg.go L29](file://internal/app/productquote_payg.go#L29)。接收者 `*App`。签名 `func(productTier, userTier int) float64`。调用见 `base := a.tierListUnitPrice(productTier)`。局部判断 `productTier < 0 || productTier > TierMax || a == nil` [productquote_payg.go L30](file://internal/app/productquote_payg.go#L30)，成立时执行 `return 0` [productquote_payg.go L31](file://internal/app/productquote_payg.go#L31)。
2. `tierListUnitPrice` [productquote_payg.go L58](file://internal/app/productquote_payg.go#L58)。接收者 `*App`。签名 `func(tier int) float64`。调用见 `pr := a.tierPeakRule(tier)`。局部判断 `pr == nil` [productquote_payg.go L60](file://internal/app/productquote_payg.go#L60)，成立时执行 `return 0` [productquote_payg.go L61](file://internal/app/productquote_payg.go#L61)。
3. `tierPeakRule` [productquote_payg.go L125](file://internal/app/productquote_payg.go#L125)。接收者 `*App`。签名 `func(tier int) *PriceRule`。调用 `a.DB.Query`。调用后若 `err != nil` [productquote_payg.go L131](file://internal/app/productquote_payg.go#L131)，执行 `return nil` [productquote_payg.go L132](file://internal/app/productquote_payg.go#L132)。
4. `Query` [mydb.go L106](file://internal/mydb/mydb.go#L106)。目标定义位于本组之外。
- **变更影响** 若调整 `tierPeakRule`，还需检查 `PaygComparePriceSet` 在 [productquote_compare.go L100](file://internal/app/productquote_compare.go#L100) 的调用。

```mermaid
flowchart TD
 F0["PayAsYouGoUnitPrice · productquote_payg.go L29"]
 F0 -->|调用 L33| F1["tierListUnitPrice · productquote_payg.go L58"]
 F1 -->|调用 L59| F2["tierPeakRule · productquote_payg.go L125"]
 F2 -->|调用 L129| F3["Query · mydb.go L106"]
```

**图表来源** [productquote_payg.go L33](file://internal/app/productquote_payg.go#L33)、[productquote_payg.go L59](file://internal/app/productquote_payg.go#L59)、[productquote_payg.go L129](file://internal/app/productquote_payg.go#L129)

- E1 · `PlanEstimateCacheHit` 在 [productquote.go L64](file://internal/app/productquote.go#L64) 调用 `planParams`，目标定义见 [planparams_read.go L106](file://internal/app/planparams_read.go#L106)。
- E2 · `ProductUnitPrice` 在 [productquote.go L127](file://internal/app/productquote.go#L127) 调用 `roundTo`，目标定义见 [numberutil.go L163](file://internal/app/numberutil.go#L163)。
- E3 · `unitFromPriceRule` 在 [productquote.go L139](file://internal/app/productquote.go#L139) 调用 `planMissRatio`，目标定义见 [productquote.go L95](file://internal/app/productquote.go#L95)。
- E4 · `PaygComparePriceSet` 在 [productquote_compare.go L100](file://internal/app/productquote_compare.go#L100) 调用 `tierPeakRule`，目标定义见 [productquote_payg.go L125](file://internal/app/productquote_payg.go#L125)。
- E5 · `PayAsYouGoUnitPrice` 在 [productquote_payg.go L33](file://internal/app/productquote_payg.go#L33) 调用 `tierListUnitPrice`，目标定义见 [productquote_payg.go L58](file://internal/app/productquote_payg.go#L58)。
- E6 · `tierListUnitPrice` 在 [productquote_payg.go L65](file://internal/app/productquote_payg.go#L65) 调用 `unitFromPriceRule`，目标定义见 [productquote.go L134](file://internal/app/productquote.go#L134)。
- E7 · `priceRuleNoCache` 在 [productquote_payg.go L81](file://internal/app/productquote_payg.go#L81) 调用 `priceRuleFromRow`，目标定义见 [billing_pricematch.go L90](file://internal/app/billing_pricematch.go#L90)。
- E8 · `tierPeakRule` 在 [productquote_payg.go L129](file://internal/app/productquote_payg.go#L129) 调用 `Query`，目标定义见 [mydb.go L106](file://internal/mydb/mydb.go#L106)。
- E9 · `planPeakShare` 在 [productquote_peak.go L41](file://internal/app/productquote_peak.go#L41) 调用 `peakShareWith`，目标定义见 [productquote_peak.go L59](file://internal/app/productquote_peak.go#L59)。
- E10 · `peakShare` 在 [productquote_peak.go L53](file://internal/app/productquote_peak.go#L53) 调用 `PlanParams`，目标定义见 [planparams_read.go L18](file://internal/app/planparams_read.go#L18)。
- E11 · `ProductTakeStock` 在 [productstock.go L27](file://internal/app/productstock.go#L27) 调用 `Exec`，目标定义见 [mydb.go L136](file://internal/mydb/mydb.go#L136)。
- E12 · `ProductReleaseOrderStock` 在 [productstock.go L60](file://internal/app/productstock.go#L60) 调用 `ProductReturnStock`，目标定义见 [productstock.go L71](file://internal/app/productstock.go#L71)。

### 条件与返回值

以下为源码中的局部分支。判断是否可达时还需检查外层条件和前面的返回语句。

- `planMissRatio` 在 [productquote.go L98](file://internal/app/productquote.go#L98) 判断 `miss < 0`。该分支执行 `return 0`，见 [productquote.go L99](file://internal/app/productquote.go#L99)。
- `PayAsYouGoUnitPrice` 在 [productquote_payg.go L30](file://internal/app/productquote_payg.go#L30) 判断 `productTier < 0 || productTier > TierMax || a == nil`。该分支执行 `return 0`，见 [productquote_payg.go L31](file://internal/app/productquote_payg.go#L31)。
- `peakShare` 在 [productquote_peak.go L50](file://internal/app/productquote_peak.go#L50) 判断 `a == nil`。该分支执行 `return peakShareWith(defaultPlanPeakShareOverride)`，见 [productquote_peak.go L51](file://internal/app/productquote_peak.go#L51)。
- `ProductTakeStock` 在 [productstock.go L24](file://internal/app/productstock.go#L24) 判断 `a == nil || a.DB == nil || productID <= 0`。该分支执行 `return 0, ErrProductGone`，见 [productstock.go L25](file://internal/app/productstock.go#L25)。
- `productIDWhere` 在 [productstock_bulk.go L25](file://internal/app/productstock_bulk.go#L25) 判断 `len(ids) == 0`。该分支执行 `return "", nil, nil`，见 [productstock_bulk.go L26](file://internal/app/productstock_bulk.go#L26)。
- `ProductSave` 在 [productwrite.go L36](file://internal/app/productwrite.go#L36) 判断 `a == nil || a.DB == nil`。该分支执行 `return 0, ErrProductBad`，见 [productwrite.go L37](file://internal/app/productwrite.go#L37)。
- `ProductUnitPrice` 在 [productquote.go L124](file://internal/app/productquote.go#L124) 判断 `tokenLimit <= 0`。该分支执行 `return 0`，见 [productquote.go L125](file://internal/app/productquote.go#L125)。
- `PayAsYouGoUnitPrice` 在 [productquote_payg.go L34](file://internal/app/productquote_payg.go#L34) 判断 `base <= 0`。该分支执行 `return 0`，见 [productquote_payg.go L35](file://internal/app/productquote_payg.go#L35)。
- `peakShareWith` 在 [productquote_peak.go L63](file://internal/app/productquote_peak.go#L63) 判断 `override >= 0`。该分支执行 `return override`，见 [productquote_peak.go L64](file://internal/app/productquote_peak.go#L64)。
- `ProductReleaseOrderStock` 在 [productstock.go L51](file://internal/app/productstock.go#L51) 判断 `a == nil || a.DB == nil || orderID <= 0 || productID <= 0`。该分支执行 `return false`，见 [productstock.go L52](file://internal/app/productstock.go#L52)。
- `productIDWhere` 在 [productstock_bulk.go L30](file://internal/app/productstock_bulk.go#L30) 判断 `id <= 0`。该分支执行 `return "", nil, ErrProductBad`，见 [productstock_bulk.go L31](file://internal/app/productstock_bulk.go#L31)。
- `ProductSave` 在 [productwrite.go L40](file://internal/app/productwrite.go#L40) 判断 `p.Name == "" || len([]rune(p.Name)) > productNameMax`。该分支执行 `return 0, ErrProductBad`，见 [productwrite.go L41](file://internal/app/productwrite.go#L41)。


**章节来源** [productquote_payg.go L29](file://internal/app/productquote_payg.go#L29)、[mydb.go L106](file://internal/mydb/mydb.go#L106)、[productquote_compare.go L100](file://internal/app/productquote_compare.go#L100)

## 依赖分析

实际读到 6 个不同的 Go 导入路径。以下每项列出一处导入文件，最多展示十二项。

- `fmt` — [productstock_lock_test.go](file://internal/app/productstock_lock_test.go)
- `log` — [productstock.go](file://internal/app/productstock.go)
- `math` — [productquote_test.go](file://internal/app/productquote_test.go)
- `strings` — [productquote_payg.go](file://internal/app/productquote_payg.go)
- `testing` — [productquote_db_test.go](file://internal/app/productquote_db_test.go)
- `time` — [productstock_lock_test.go](file://internal/app/productstock_lock_test.go)

### 来自其他分组的调用

- I1 · `BuyProductWithBalance` 在 [balancepurchase.go L99](file://internal/app/balancepurchase.go#L99) 调用 `ProductTakeStock`，目标定义见 [productstock.go L23](file://internal/app/productstock.go#L23)。
- I2 · `BuyProductWithBalance` 在 [balancepurchase.go L110](file://internal/app/balancepurchase.go#L110) 调用 `ProductReturnStock`，目标定义见 [productstock.go L71](file://internal/app/productstock.go#L71)。
- I3 · `TestExactModelNameWinsOverCanon` 在 [billing_pricematch_test.go L107](file://internal/app/billing_pricematch_test.go#L107) 调用 `priceRuleNoCache`，目标定义见 [productquote_payg.go L77](file://internal/app/productquote_payg.go#L77)。
- I4 · `TestCanonFallbackWhenNoExactRule` 在 [billing_pricematch_test.go L127](file://internal/app/billing_pricematch_test.go#L127) 调用 `priceRuleNoCache`，目标定义见 [productquote_payg.go L77](file://internal/app/productquote_payg.go#L77)。
- I5 · `TestCanonFallbackWhenNoExactRule` 在 [billing_pricematch_test.go L136](file://internal/app/billing_pricematch_test.go#L136) 调用 `priceRuleNoCache`，目标定义见 [productquote_payg.go L77](file://internal/app/productquote_payg.go#L77)。
- I6 · `TestStarWildcardStillCoversUnknown` 在 [billing_pricematch_test.go L159](file://internal/app/billing_pricematch_test.go#L159) 调用 `priceRuleNoCache`，目标定义见 [productquote_payg.go L77](file://internal/app/productquote_payg.go#L77)。


**章节来源** [productstock_lock_test.go](file://internal/app/productstock_lock_test.go)、[productstock.go](file://internal/app/productstock.go)、[productquote_test.go](file://internal/app/productquote_test.go)

## 性能考虑

在本范围发出的调用边中，`Exec` 被指向 11 次，定义见 [mydb.go L136](file://internal/mydb/mydb.go#L136)。这个数字表示静态引用规模，不代表执行频次或耗时。若要调整该实现，先复核这些调用点，再用实际输入测量延迟与分配量。

**章节来源** [mydb.go L136](file://internal/mydb/mydb.go#L136)

## 结论

[本节为通用指导/总结性内容]

变更前按节点 ID 分别检查调用方和被调方。图中的调用仅表示静态分析的候选关系，同名目标可能有多个。每条边需要独立的调用点，间接路径不能作为直接调用的证明。修改后重新生成并校验文档，再用测试核对关键分支的输入和输出。

**章节来源** [productquote.go](file://internal/app/productquote.go)、[productquote_compare.go](file://internal/app/productquote_compare.go)、[productquote_db_test.go](file://internal/app/productquote_db_test.go)
