# 用户端校验修复记录（依据 docs/validation-audit-20261209/02-用户端.md）

批次：用户端校验缺失。改动只涉及 Go 源码，未动 runtime/、proxy/、.keys/，未重启服务、未动数据库。

## 逐条结果

| # | 审计项 | 结论 | 改动位置 |
|---|---|---|---|
| 1 | key_ds_toggle / key_rep_toggle / key_prefer_toggle 登记了但分发没接 | 已修复 | internal/httpsrv/userapi_part5.go:20-40 |
| 2 | relay_probe 用户端可写全局设置 | 已修复 | internal/httpsrv/admin-relay-dispatch.go:95-98、internal/httpsrv/adminextra_part2.go:92-155 |
| 3 | source_save 的 priority 未钳负 | 已修复 | internal/httpsrv/sourceinput.go:31-55、:88 |
| 4 | source_save 名称无长度 | 已修复 | internal/app/sourcemanage_normalize.go:15-18、:38-43 |
| 5 | products_public 下发管理员内部备注 | 已修复（见下方说明） | internal/httpsrv/userproducts.go:66-77、internal/app/planbaseunit.go:137-165 |
| 6 | key_create 无数量上限 / name 无长度 / daily_limit 无范围 | 已修复 | internal/httpsrv/userapi_part5.go:119-134、:148、internal/httpsrv/userapi_keycreate_limits.go |
| 7 | ticket_create 无限速 | 已修复 | internal/httpsrv/usertickets.go:14-33、:52、internal/httpsrv/userapi_part8.go:73-115、:170-175 |
| 8 | pay_repay 无限速 | 已修复 | internal/httpsrv/userpayrepay.go:81-93、:100-103、:118-127 |
| 9 | 密钥保存失败把驱动原文拼进响应 | 已修复 | internal/app/sourcemanage_write.go:66-71、:121-125 |

## 关键实现说明

### 1. 三条开关路由

三条路由共用 `userKeysKeyToggle`，列名由白名单 switch 按 route 选：
`key_ds_toggle → ds_opt`、`key_rep_toggle → rep_detect`、
`key_prefer_toggle → prefer`（值为 chat / coding，前端
static/js/user-keys.js:167-175 与 static/js/user-keys-dialogs-settings.js:58-60
传的都是 `{id, value}`）。

同时补了 `default: apiErr(w, "未知密钥操作", 400)`：以后新增路由忘接分支
会明确报错，不再出现「200 空 body、库没变」。

### 2. relay_probe 的落库门槛

没有改 `adminRelayProbeExtra` 的签名（管理端三处登记都依赖它），而是把探测本体
抽成 `relayProbeRun(w, r, ownerUID)`：

- 管理端 `adminRelayProbeExtra` → `relayProbeRun(..., 0)`：行为与改前完全一致（照旧 SettingPut 缓存）。
- 用户端 `userRelayRoute` → `relayProbeRun(..., uid)`：只返回本次探测结果，**不写** `relay_probe_*` 全局设置。

### 3. priority 钳位

新增 `clampSourcePriority`（1~10000），在 `parseSourceInput` 里统一作用，
两端共用同一份。缺省仍是 100（sourceinput_test.go 的断言不变）；
显式给 0 或负数归 1（0 在列语义里是「没填」，走到这里说明显式给了值）。

### 4. 名称长度

- 源名称：`sourceNameMaxLen = 60`（internal/app/sourcemanage_normalize.go），
  超长回「源名称不能超过 60 个字符」，由调用方以 400 返回。
- 密钥名称：`maxKeyNameLen = 60`（internal/httpsrv/userapi_keycreate_limits.go），
  超长 apiErr 400「密钥名称不能超过 60 个字符」。

### 5. products_public 的 remark（本条需注意）

审计说「删掉该字段」，但 grep 到前端仍在读 `p.remark`：

- static/js/user-shop-quota.js:119-121 `isBalanced` 用 `/峰谷各半版/` 匹配 remark 判版本；
- static/js/user-shop-card.js:163 拿 remark 当卡片说明文案。

直接删字段会让「均衡版」标签与说明消失（且 user-shop-card.js 的 desc 变空）。
所以做法是：**不再下发 `p.Remark` 原文**，改为下发 `app.PlanVersionMark(&p)`——
只在备注含版本标记时返回字面量 `"峰谷各半版"`，否则空串。渠道类型、采购价、
包倍率这些内部经营信息不再出库，版本标签照常工作。
另外新增 `plan_version`（"50"/"100"）供前端将来改用结构化字段，不必再对 remark 做子串匹配。

前端若要彻底不再依赖 remark，需要改 user-shop-quota.js / user-shop-card.js
（本次批次只允许改 Go 源码，故未动）。

### 6. key_create 限制

- 数量：`SELECT COUNT(*) c FROM client_keys WHERE user_id = ?`，≥50 拒绝（maxKeysPerUser）。
- name：≤60 字符。
- daily_limit：`clampKeyDailyLimit` 夹到 [0, 1000000]。
  口径与 internal/httpsrv/chat_preflight.go:26-30 一致：**0 = 不限**，
  所以 0 保持 0，负数归 0（不是归 1——负数只可能来自构造请求，归 0 的出错方向是放宽，
  而不是让用户建出一把永远用不了的密钥）。

### 7. ticket_create 限速

新增窗口化限速 helper（不改原有 15 分钟语义）：

- `throttleKeyWin(action, subject, winSec)` / `throttleLockedWinN` / `throttleHitWin`；
- 原 `throttleKey` / `throttleLockedN` 变成它们的 900 秒特例，调用方无需改动。

工单：每用户每小时 10 条（`ticketCreatePerHour`）。**计数在创建成功后记**，
所以「内容不合规被退回」不占额度；撞墙回 429「提交过于频繁：每小时最多提交 10 张工单」。

### 8. pay_repay 限速

与 pay_create **共用同一个 action 名** `pay_create` 与同一份 IP 计数
（`throttleLocked("pay_create", ip)`）。两条路径是同一件事的两个按钮，
分开计数等于给一倍额度。失败路径（关单失败 / 建单失败）都会 `throttleFail`。

### 9. 密钥保存错误文案

`saveSourceUpdate` 与 `saveSourceInsert` 都改成固定文案「密钥保存失败」，
驱动/加密原文走 `log.Printf`（含 source_id）只进日志。

## 验证

```
cd /www/wwwroot/api.yiqion.cn
GOCACHE=/tmp/gocache-aiapigo GOMAXPROCS=$(nproc) go build ./...   → 通过
GOCACHE=/tmp/gocache-aiapigo GOMAXPROCS=$(nproc) go test ./internal/...  → 见下
```

测试结果：**本批次改动无新增失败**。当前仓库内仍有两处与本批次无关的失败
（由其它并行改动/既有陈旧断言导致，未去修改他人文件）：

1. `internal/httpsrv TestShopSellsOutUI`：断言 `static/js/user-shop.js` 含「已售罄」，
   但该文案在 `static/js/user-shop-card.js:183`，`user-shop.js` 里是 0 处
   （`git show HEAD:static/js/user-shop.js | grep -c 已售罄` = 0，即 HEAD 上就失败，属陈旧断言）。
2. `internal/app TestIntentQuestionIsNotCommand` / `TestModerationJudgeRealTrafficNoBlock`：
   对应 `internal/app/moderation_intent.go` 正被其它代理修改（`git diff --stat` 显示 159 行改动），
   失败信息全是内容判定误拦/漏拦，与本批次无关。

`internal/app` 曾出现一次 `[build failed]`，重跑即恢复——即并行改动的瞬时状态。

文件行数（全部 ≤ 240 死线，新增文件 43 行）：

| 文件 | 行数 |
|---|---|
| internal/httpsrv/userapi_part5.go | 160 |
| internal/httpsrv/userapi_keycreate_limits.go（新） | 43 |
| internal/httpsrv/userapi_part8.go | 191 |
| internal/httpsrv/usertickets.go | 107 |
| internal/httpsrv/userpayrepay.go | 142 |
| internal/httpsrv/sourceinput.go | 132 |
| internal/httpsrv/adminextra_part2.go | 181 |
| internal/httpsrv/admin-relay-dispatch.go | 122 |
| internal/httpsrv/userproducts.go | 200 |
| internal/app/sourcemanage_normalize.go | 173 |
| internal/app/sourcemanage_write.go | 158 |
| internal/app/planbaseunit.go | 174 |

属主：以上文件与新建文件均为 `www:www` / 644。

## 未做（不在本批次）

- 审计第 11 条（key_toggle / key_ds_toggle / key_rep_toggle 的 0/1 归一）为 ⚠️，
  本批次未要求；现值仍按 `appInt` 原样写入。
- 审计第 16 条（key_quota 封顶金额无上限）、45/46/47（trae 登录 state 绑定、上传入口、contrib 无限速）
  同属 ⚠️，未在本批次清单内。
