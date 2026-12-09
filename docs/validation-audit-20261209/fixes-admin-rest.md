# 管理端其余校验缺失 —— 修复记录（2026-12-09）

对应审计：`docs/validation-audit-20261209/01-管理端.md` 的 ⚠️ 段。
本批次只改下列文件，未触碰 runtime/、proxy/、.keys/，未重启服务、未改数据库。

验证：
- `GOCACHE=/tmp/gocache-aiapigo GOMAXPROCS=$(nproc) go build ./...` → 通过
- `GOCACHE=/tmp/gocache-aiapigo go test ./internal/...` → 与本次改动无关的用例仍失败，见文末「遗留」

---

## A. admin-sources-save.go（审计 #4）+ modelmeta_write.go（审计 #7）

**#4 thinking_mode / context_budget_chars 原样入库**

- `internal/httpsrv/admin-sources-save.go:50-72`
- thinking_mode 走白名单 0/1/2（`app.ThinkingModeAuto/On/Off`，见
  `internal/app/prepare_thinking.go:16-18`），越界夹成 0（自动）；
  context_budget_chars 夹到 0 ~ 2000000。
- 写法与同文件 `quota_reset_hour`（:73-79 改后为 :89-95）一致：不拒绝保存，只夹紧入库值。

**#7 model_meta 能力字段无上下限**

- `internal/app/modelmeta_write.go:44-51` 在 `ModelMetaSave` 入口统一调用
  `in.clamped()`；`clamped / clampTokenPtr` 定义在同文件（新增约 60 行）。
- 规则：Multiplier <= 0 → 1（0/负会让分项倍率归零或为负，`billing_unit.go:81-84`
  之后 Normalize 只兜 0 不兜负），上限 1000；ContextWindow 负→0、上限 1e7；
  MaxOutputTokens 负→0、上限 1e6；InputBudget 负→0、上限 1e7。nil 保持 nil（未配置≠0）。
- 放在 `ModelMetaSave` 而不是 `ModelMetaSaveMap`：前者是唯一写库口
  （`thinking_cap_persist.go:39` 也只写 effort_json），能覆盖未来所有调用方。

## B. admin-source-key-test.go（审计 #9）

- `internal/httpsrv/admin-source-key-test.go:78-90`：未保存源的 base_url 在判空之后、
  发请求之前调用 `app.UrlGuardError(baseURL, "源地址")`，非空即返回错误由调用方回 400。
- 与保存路径 `internal/app/sourcemanage_normalize.go:92` 同一份实现、同一口径。

## C. adminproxy.go（审计 #20 + #10）

**#20 mode / type 无白名单**

- `internal/httpsrv/adminproxy.go:24-52`：mode 只接受 `manual` / `mihomo`，其它 400
  （改前非 mihomo 被 `OrDefault` 静默降级成 manual）；type 只接受
  http / https / socks5 / socks4（与前端下拉 `static/js/admin-proxy-render.js:71-76` 一致），
  并统一转小写，空值仍表示「按 http」。

**#10 group 未转义拼进 mihomo API 路径**

- `internal/httpsrv/adminproxy.go:110-124`：新增 `proxyGroupAllowed`，字符集白名单为
  unicode 字母 / 数字 / 下划线 / 短横线，长度 1~64，不满足即 400。
- **没有采用 `url.PathEscape`**：`PathEscape("..") == ".."`，点号原样保留，挡不住
  `../../configs` 这类路径穿越；白名单直接拒掉 `/`、`.`、`%`、`\` 与控制字符。
- 白名单用 unicode 字母而不是 ASCII：默认分组名是中文「AI服务」
  （`internal/app/proxy_part2.go:139`），只放行 ASCII 会把默认分组直接拒掉。

## D. adminkeys_actions.go（审计 #8）

- `internal/httpsrv/adminkeys_actions.go:50-60`：user_id>0 时先
  `SELECT id FROM users WHERE id = ?`，查不到即 400「用户不存在」，不再产生孤儿密钥。
- `internal/httpsrv/adminkeys_actions.go:61-71`：daily_limit 夹到 0 ~ 1000000。
  0 的语义按 `internal/httpsrv/chat_preflight.go:26-35` 确认是「不限」（`daily > 0` 才计限），
  所以下限取 0 而不是 1。

## E. admin-import-budget.go（审计 #22）

- `internal/httpsrv/admin-import-budget.go:20-45`：改用 `decodeJSONBody(r)`，
  与全站收口一致。按该函数签名与 `bodyDecodeCode/bodyDecodeMsg`
  （`internal/httpsrv/httplimits.go:96-150`）处理：超限回 413，JSON 不合法按「无参」继续
  （保持改前行为，导入本身幂等）。
- 顺带修正：前端实际发 `{overwrite: 1}`（`static/js/admin-settings-quality.js:95`），
  改前只认 `bool`，数字形态永远被当成 false（「覆盖导入」按钮实际是只填空值）。
  现用 `app.BoolToIntVal` 归一。

## F. adminusers_write.go（审计 #21）

- `internal/httpsrv/adminusers_write.go:27-34` 调用新增的 `adminUsernameInvalidMsg`：
  长度 3~32（按 rune 计，中文名不被误判），字符集字母/数字/下划线/短横线，违规 400 并给可读文案。

## H. moderation_admin.go（审计 #23）

- `internal/httpsrv/moderation_admin.go:121-165`：改为两轮写入（参照
  `internal/httpsrv/adminrpmsettings.go:78-107`）。第一轮把所有键（level / source_ids /
  key_ids / tier_mask / auto_ban / baseline / refund_violation_pct）校验并暂存进
  `pending`，全部通过后第二轮才 `SettingPut`。改前 level 先落库、后续校验失败回 400
  时配置已半生效。
- 落库失败的错误改走 `serverErr`（`internal/httpsrv/httplimits.go:152+`），不再固定 500 文案。

## I. adminsettingspay.go（审计 #19）

- `internal/httpsrv/adminsettingspay.go:78-90`：pay_notify_base 非空时调用
  `app.UrlGuardError(base, "回调地址")`，内网/保留地址/非法端口一律 400。
  注释宣称的「提前拦掉内网」现在才真正实现。

---

## 未处理 / 遗留

- **G. adminuserplan.go 月卡删除不判 affected（审计 #12）**：按任务说明该文件已分配给
  其它代理，本批次未触碰。
- **测试失败项均与本次改动无关**（改动文件不在失败用例的依赖路径上）：
  - `internal/app`：`TestIntentQuestionIsNotCommand`、`TestModerationJudgeRealTrafficNoBlock`
    —— 由另一代理正在修改的 `internal/app/moderation_intent.go` 引起（该文件 `git status` 显示 M）。
  - `internal/httpsrv`：`TestShopSellsOutUI` —— 断言 `static/js/user-shop.js` 含「已售罄」，
    该文案在 HEAD 版本里就不存在（`git show HEAD:static/js/user-shop.js | grep -c 已售罄` = 0），
    属历史遗留失败，非本次引入。
  - 另有 `TestPayOrderPurgeStatsMatchesActualDelete` / `TestOrderStockReleasedOnlyOnce`
    / `TestDeliverTopupOnlyBalance` / `TestDeliverRecoverSkipsNoProduct` /
    `TestDeliverPartsFromSnapshotAfterProductDowngraded` / `TestCreatePayOrderTakesStockForAllKinds`
    在并发编译期偶发失败或由另一代理正在改的 `internal/app/productwrite.go`（`git status` 显示 M）
    引起，单独重跑或与本次改动无关，已按任务说明重试未去改别人的文件。
- 本批次改动文件的定向测试（`-run 'Model|Meta'` 与
  `-run 'Moderation|Admin|Proxy|Import|User'`）全部通过。
