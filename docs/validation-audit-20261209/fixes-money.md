# 资金类校验缺失 —— 修复清单（批次 fix-money）

日期：2026-12-09　范围：审计 01-管理端.md 第 1/2/5/6/11/14 条、03-支付计费.md 余额调整条目
验证：`GOCACHE=/tmp/gocache-aiapigo GOMAXPROCS=$(nproc) go build ./...` 通过；`GOCACHE=/tmp/gocache-aiapigo go test ./internal/...` 除下述既有失败外全部通过。

## 改动清单

### 1. 签到/注册金额无上下限（01-管理端 #1）
- `internal/httpsrv/admincoresettings.go:112-155`（adminSettingsMarketingSet）——signup_bonus / checkin_min / checkin_max 三项统一走 moneyOf 解析后校验 0~10000 元，越界 `apiErr 400`；并比较生效区间，`checkin_min > checkin_max` 拒绝（只提交一边时与库里现值比较，避免 CheckinRange 静默交换）。
- 同处删掉了第一轮 `app.Itoa(intOfAny(...))` 对这三个金额键的写入（原来会把 0.5 截断成 0 后再被第二轮覆盖，等于校验通过也写不对），金额只保留浮点写入（`app.FmtMoney(f, 6)`）；checkin_enabled 仍走整数写入。
- `internal/httpsrv/admincoresettings.go:2`——文件头豁免行数说明同步更新为 235 行。

### 2. 价格保存谷价三项绕过校验（01-管理端 #2）
- `internal/httpsrv/adminprices.go:79-89`（price_save）——删除原来的三项自写循环，改调 `app.ValidatePriceInput(body)`（internal/app/pricegroup.go:17-35），六项全部校验 0~100000，返回文案直接 `apiErr 400`。校验通过后才继续原来的 source_id 范围处理与 SQL，语义未变。

### 3. 卡密生成面额无上限、kind 无枚举（01-管理端 #6）
- `internal/httpsrv/adminredeem.go:91-101`——amount 增加上限 50000 元（与 ValidatePayAmount 的 1~50000 对齐）。
- `internal/httpsrv/adminredeem.go:106-113`——kind 只接受 0/1，其余值 `apiErr 400`（下游 internal/app/redeem_part2.go 只按 kind==1 二分，其它整数会静默当「充值额度」）。

### 4. 余额调整无上限 + 错误被吞（01-管理端 #5 / 03-支付计费）
- `internal/httpsrv/adminbilling.go:45-52`——amount 绝对值上限 1000000 元，越界 `apiErr 400`。
- `internal/httpsrv/adminbilling.go:73-82`——grant 分支 expire_days 夹到 0~3650（负数原会被 grantbatch 当成「永久」）。
- `internal/httpsrv/adminbilling.go:88-94`——`BalanceAdjustPart` 返回 error 时 `logErr` + `apiErr(w, "调整余额失败", 500)`，不再回 ok:true。
- `internal/app/levels.go:132-163`——`BalanceAdjustPart` 改为返回 error，`billingApply` 的 error 不再丢弃；失败时不写审计账本。全仓仅 adminbilling.go 一处调用点（已同步）。

### 5. 额度包 token_limit 无上限（01-管理端 #11）
- `internal/httpsrv/adminusergrant_fields.go:23-28`——新增 `grantTokenLimitMax = 1_000_000_000_000`。
- `internal/httpsrv/adminusergrant_fields.go:50-57`——token_limit 超过上限 `apiErr 400`；文件头安全边界注释同步补一句。

### 6. 新建商品 stock 无上限（01-管理端 #14）
- `internal/app/productwrite.go:23-28`——新增 `productStockMax = 100000`（与 product_restock 的 ≤100000 同口径）。
- `internal/app/productwrite.go:103-116`——`insertProduct` 中 stock > 100000 返回 `ErrProductBad`（负数仍夹 0）。

## 未改动 / 说明
- `internal/httpsrv/adminproducts.go:77` 未改：上限落在 app 层 `insertProduct`（唯一写 stock 的新建路径），handler 侧不再重复一次同样的判断。
- 既有失败（与本次改动无关，HEAD 基线同样失败）：`TestShopSellsOutUI`（internal/httpsrv/frontend_assets_test.go:271「购买卡片缺少已售罄文案」）。
