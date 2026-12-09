## 库存测试禁止全表快照还原：并发覆盖正式商品数量（2026-12-09 修复）
- **结论**：商品批量库存测试不得直接 UPDATE 全表后按快照还原；并发测试会互相覆盖中间值。2026-12-09 已改为 ProductRestockByIDs / ProductDeductByIDs / ProductStockSumByIDs，只操作 newTestProduct 的临时 id；All 系列仅后台整架使用。事故中 51 个商品数量被改乱、11 个归零，已恢复 49 个 10 份 + 6151/6162/6167 各 9 份，订单与已发额度未动。
- **依据**：binlog 显示多个测试线程同时执行 ProductDeductAll 与全表 stock=N 还原；商品表当前值、订单发货记录与 2026-12-08 备份交叉核对。库存测试 7 项通过，测试前后正式库存合计 517 不变。
- **文件**：internal/app/productstock_bulk.go
- **文件**：internal/app/productstock_bulk_test.go
- **文件**：wiki/knowledge/zh/横切主题/商品系统与库存.md
- **更新**：2026-12-09
