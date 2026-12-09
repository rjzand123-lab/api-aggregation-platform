# 静默失败批次修复清单（fixes-silent）

批次范围：接口回成功但实际没生效 / 失败被吞掉的写操作。
审计基准：docs/validation-audit-20261209/01-管理端.md、02-用户端.md。

## 1. 兑换事务四条写库语句 error 被丢弃

文件:行号与改动：

- internal/app/redeem.go:97 — `RedeemResult` 新增 `Err error` 字段（仅 Reason=error 时有值，原始错误只进日志，不进响应）。
- internal/app/redeem_part2.go:41-44、58-61 — 事务内「读卡密面额」「读用户余额」失败时置 `Reason="error"` + 带上 `Err`，不再当成「卡密无效/不存在」。
- internal/app/redeem_part2.go:73-85 — 余额入账 UPDATE、balance_logs INSERT 两条语句的 error 改为检查并 `return`（Tx 层随即 ROLLBACK）。
- internal/app/redeem_part2.go:94-112 — user_grant_batches INSERT、granted_expire_at 的两条 UPDATE 同样检查 error。
- internal/app/redeem_part2.go:121 — 事务返回非 errAbort 错误时 `RedeemResult{Reason:"error", Err: err}`，不再丢掉原始错误。
- internal/httpsrv/userapi_part7.go:78-83 — wallet_redeem 分支区分两类失败：Reason=error 走 `serverErr(w, r, "wallet_redeem", "兑换失败，请稍后重试", res.Err)`（原文进日志，响应只有固定文案）；其余仍走 `apiErr(RedeemFailText(...), 400)`。

效果：任一写库语句失败 → 卡密状态与余额一起回滚，用户看到「兑换失败，请稍后重试」而不是「卡密不存在」，服务端日志里有原始错误。

## 2. 管理端写操作缺 affected 判定

- internal/httpsrv/adminuserplan.go:132-142 — planDel 捕获 affected，`affected == 0` → `apiErr(w, "月卡不存在", 404)`，不再「删了个不存在的也回成功」。
- internal/httpsrv/adminannouncement.go:155-166 — announcement_delete 同样补 `affected == 0` → `apiErr(w, "公告不存在", 404)`，与同文件 save 分支（:114-125，回 400「公告不存在」）口径一致（删除用 404）。

## 3. 密钥批量操作无条数上限

- internal/httpsrv/adminkeys_part2.go:52-57 — `len(ids) > 200` → `apiErr(w, "一次最多操作 200 个密钥", 400)`，与 user_batch（internal/httpsrv/adminusers_part2.go:38-41）同一上限。

## 4. 批量删用户补齐关联清理

- internal/httpsrv/adminusers_part2.go:58-98 — 删除分支改为**单事务**（`s.App.DB.Tx` + `mydb.Tx`），任一步失败整体回滚；原先用 `s.App.DB.Exec` 逐条执行且全部忽略 error，会留下孤儿密钥（残留密钥仍可通过鉴权）。
- 事务内清理顺序：source_keys → api_sources → client_keys → user_extra_grant_batches → user_tier_plans → user_grant_batches → balance_logs → users。
- internal/httpsrv/adminusers_part2.go:85 — `UPDATE redeem_codes SET used_by = NULL WHERE used_by = ?`：卡密是收过钱的凭证，只解除关联，不删卡密。

表名/列名已用 grep 核实（未凭猜写 SQL）：
- `user_extra_grant_batches(user_id)` — internal/app/migrate_part2.go:58-60
- `user_grant_batches(user_id)` — internal/app/migrate_part2.go:13-15
- `user_tier_plans(user_id)` — internal/app/migrate_tierplans.go:30-32
- `balance_logs(user_id)` — internal/app/redeem_part2.go:70-73 等多处 INSERT
- `redeem_codes.used_by`（可 NULL）— internal/install/schema_gen.go:25

审计里「月卡删除不清理关联」一项：user_tier_plans 没有下游子表（grep 无其它表引用 plan id），无需额外清理；planDel 已只删单行并 `TierPlanInvalidate` 失效缓存，本批次未做多余改动。

## 5. 日志清理字段名取不到就全表删除

前端实际行为（static/js/admin-logs.js:118-135）：prompt 让管理员输入保留天数，文案明确「输入 0 表示全部清空」，随后还有一次 `confirm()` 二次确认，请求体固定为 `{keep_days: days}`。

据此设计（internal/httpsrv/admin-logs-maintain.go）：

- :26-34 — 用新增的 `purgeDays` 同时区分「没传字段」与「传了 0」：两个字段都没有且没有 `confirm=1` → `apiErr(w, "请指定保留天数", 400)`，**不再默认全清**。
- :30-34 — 显式传负数 → `apiErr(w, "保留天数不能为负数", 400)`。
- :74-87 — 新增 `purgeDays(body) (int, bool)`，兼容 `keep_days` / `days` 两个字段名（早期事故：只认 days，前端传 keep_days 时被当成全清）。
- 全清仍有两条显式路径：`keep_days=0`（前端既有行为，已过二次确认）或 `confirm=1`（脚本/其它调用方）。

## 验证

- `GOCACHE=/tmp/gocache-aiapigo GOMAXPROCS=$(nproc) go build ./...` → 通过。
- `GOCACHE=/tmp/gocache-aiapigo go test ./internal/...` → 本批次涉及包中与本次改动相关的用例全部通过；仓库中仍有**与本批次无关**的既有失败，见下。

## 与本次改动无关的既有失败（未修改，仅说明）

- `internal/httpsrv TestShopSellsOutUI`：断言 static/js/user-shop.js 含「已售罄」文案。该文件本轮未改，HEAD 版本里也不含该字符串（`git show HEAD:static/js/user-shop.js | grep -c 已售罄` → 0），属既有失败。
- `internal/app TestIntentQuestionIsNotCommand / TestModerationJudgeRealTrafficNoBlock`：来自他人并行改动的破甲检测文件（moderation_intent.go / moderation_judge.go 等，git status 显示为已修改且非本批次文件），单独跑 `-run TestModerationJudgeRealTrafficNoBlock` 时通过，说明与本次改动无关。
