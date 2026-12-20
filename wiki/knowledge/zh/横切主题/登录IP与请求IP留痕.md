---
kind: cross_cutting
name: 登录IP与请求IP留痕
category: 横切主题
scope:
  - internal/app/clientip_info.go
  - internal/app/loginip.go
  - internal/app/migrate_loginip.go
  - internal/httpsrv/userapi_loginip.go
source_files:
  - internal/app/clientip_info.go
  - internal/app/clientip_info_test.go
  - internal/app/aliyun_edge.go
  - internal/app/frp_ip.go
  - internal/app/loginip_test.go
  - internal/app/loginip.go
  - internal/app/migrate_loginip.go
  - internal/httpsrv/userapi_loginip.go
  - internal/httpsrv/userapi_overview.go
  - internal/httpsrv/userapi_public.go
  - internal/httpsrv/userapi_profile.go
  - internal/httpsrv/server.go
  - internal/httpsrv/chat.go
  - internal/app/logging.go
  - internal/app/logging.go
  - internal/app/failover.go
  - internal/app/failover.go
  - internal/app/failover_raw.go
  - internal/httpsrv/adminusers.go
  - internal/httpsrv/admin-logs-query.go
  - internal/httpsrv/admin-logs-render.go
  - internal/httpsrv/userlogs.go
  - internal/httpsrv/userlogs_render.go
  - static/js/user-overview-hero.js
  - static/js/admin-users-render.js
  - static/js/admin-logs.js
  - static/js/admin-logs-render.js
  - static/js/admin-logs-group.js
  - static/js/user-logs.js
---

# 登录IP与请求IP留痕

## 一句话

两个 IP 是两件事：**登录 IP 用来发现盗号**（本次 vs 上次对比），
**请求 IP 用来发现绕过限速**（最终认定 + 直连来源 + 代理头原文三列对比）。

## 1. 登录 IP：两列才能判读

`users.last_login_ip` / `prev_login_ip` / `last_login_at` 三列。

单独一个 IP 无法判读——用户看到「203.0.113.7」既不知道自己是否被盗号，
也不知道该不该在意。所以写入时滚动一次（`app/loginip.go` 的 `RecordLoginIP`）：

    prev_login_ip ← last_login_ip   （上一次的）
    last_login_ip ← 本次
    last_login_at ← NOW()

**必须在一条 UPDATE 里完成**：MySQL 的赋值在单条语句内左到右顺序求值，
先写 `prev = last_login_ip` 时读到的仍是旧值。拆成「先查后写两条语句」会产生
并发登录插队的窗口。

**写入点在登录校验通过之后**（`userapi_public.go` 的 login 分支）：
失败尝试不写，否则攻击者连错五次密码就能把「上一次登录 IP」冲成自己的地址，
把真实痕迹盖掉。失败留痕在 `rate_counters`（见
[限速计数的三态判定](限速计数的三态判定.md)），两者职责不同。

IP 来源必须是 `clientIP(r)`（即 `app.ResolveClientIP`，不可伪造），
不是读头拼出来的——理由见 [客户端真实IP的信任链](#) 与 `internal/app/clientip.go` 文件头。

## 2. 展示位置与判空口径

| 位置 | 展示内容 | 文件 |
|---|---|---|
| 用户端概览 hero 行 | 登录 IP +（上次 IP）+ 登录时间 | `static/js/user-overview-hero.js` |
| 用户端概览提示条 | 两次 IP 不同时红色警告 + 建议改密 | 同上 |
| 管理端用户列表「登录 IP」列 | 本次 / 上次 / 时间，「换过」徽标 | `static/js/admin-users-render.js` |

`login_ip_changed` **由后端算**（`app.LoginIPChanged`，`userapi_loginip.go` 下发），
前端不自己比较两个 IP：判空口径（首次登录没有「上一次」→ 不提示）只应有一处实现，
否则前后端各写一份，改一处漏一处就会变成「新用户一登录就看到异地登录警告」。

### 判据是网段，不是单个地址（2026-12-11 修正）

初版写成 `last != prev`，即两个地址不同就报警。这在真实网络里**等于天天报警**：
家宽与手机流量的出口 IP 是按段分配的，重启光猫、切换基站、运营商重新拨号
都会换一个同段内的地址（`61.170.77.45` → `61.170.77.102`）。把这种正常漂移
报成「异地登录」，用户两天就学会无视这条警告——而警告的全部价值就是让他注意到。

现在的判据（`app.SameIPSegment`）：

| 场景 | 段长 | 判定 |
|---|---|---|
| IPv4 | `/24`（256 个地址） | 同段内换地址 → 不提示 |
| IPv6 | `/64`（一个用户通常拿到一整个 /64） | 同段内换地址 → 不提示 |
| 跨段 | — | 提示「这次登录换了一个网段」 |
| 一侧为空 / 解析失败 | — | 按「不同段」处理（宁可多提示，不静默吞掉真异常） |

用前缀掩码比较而不是切字符串：IPv6 有压缩写法（`2001:db8::1` 与
`2001:db8:0:0:0:0:0:1` 是同一个地址），字符串前缀比对会漏判。

段长**刻意写死不做设置项**：这条判据只决定「要不要弹一条提示」，调粗调细收益
都很小，而多一个设置项就多一处「改了不生效」的可能。真正值得可配段长的是限速
（`rpm.go` 的 IP 维度），那里是防绕过的闸门。

为什么用户端也要显示：被盗号的当事人是自己，等他发现额度被刷光时损失已经发生。

## 3. 请求 IP：三值快照

`request_logs` 三列（`app/clientip_info.go` 的 `IPInfo`）：

| 列 | 含义 | 用途 |
|---|---|---|
| `client_ip` | 最终认定 IP（`ResolveClientIP` 结果） | **限速键同源**，唯一权威 |
| `client_ip_direct` | 直连来源地址（生产是 frpc/nginx） | 看出链路形态 |
| `client_ip_forwarded` | 代理头原文（XFF / CF-Connecting-IP，截断 255） | 识别伪造 |

**只看最终 IP 时，「套了代理」与「真的从那个 IP 来」在日志里一模一样。**
三列并排才能事后识别「客户端自己塞了 X-Forwarded-For」——那是换 IP 绕过
`rpm:ip:*` 限速桶的典型特征。

传递路径（为什么走 context 而不是加参数）：`server.go` 的 `handleV1` 在鉴权后
`WithIPInfo` 放一次 → `ProxyWithFailover*` 从 ctx 取出挂到 `FailoverResult.IPInfo`
→ 四条输出路径（chat 失败/流式/非流式、Anthropic）的 `finishLog` / `logFailure`
经 `ipInfoOf(res)` 取同一份。逐个加函数参数会牵动十余处签名。

## 4. 疑似代理的判据与边界

`IPInfo.ProxySuspected()`：代理头**最左一跳**与最终认定 IP 不一致即为真。

- 正常用户不发 XFF → 头里只有我们自己的链路写入的值 → 最左就是最终 IP；
- 套代理/伪造 → 头里最左是客户端自己写的值 → 与认定 IP 不同。

**只是提示，绝不参与限速或权限判定**：判错会误伤正常用户（例如用户自己部署了
一层反代），而真正的防线是 `clientip.go` 的「来源网段受信才采信头」。
判据只此一处实现（后端算好 `proxy_suspected` 下发），前端不再比较。

## 5. 迁移与自检

- 列清单：`internal/app/migrate_loginip.go`（追加到 `schemaMigrationsCore`，
  版本号 bump 到 `2026121201`）。
- `schemacheck.go` 把 `request_logs.client_ip` 与 `users.last_login_ip` 列为必需列
  ——缺列时 `LogRequest` 的整条 INSERT 会失败（1054），表现为「请求全成功、日志全没有」。
- `internal/app/product_test.go` 的测试库构造会补建这些列：测试直连库、不走
  `RunMigrations`，缺列时测试会以「主键没回传」的形式失败，误导成主键回传写反了。

## 6. 登录日志表（2026-12-15 新增）

`login_logs` 在每次登录尝试（成功/失败、用户/管理员）落一行，`client_ip` / `client_ip_direct` / `client_ip_forwarded` 与请求日志三列同源（`ResolveIPInfo`）。
个人中心通过 `route=login_logs` 查看自己的记录。边缘节点名单失效时，认定 IP 可能变成边缘节点地址，但直连地址与原始转发记录仍保留，可事后还原；前端会并列展示这三列。

## 7. 验证方式

FRP 链路解析来源 IP 时，除了本机/内网和已配置的 CDN 网段，还会跳过内置的阿里云边缘节点网段（`internal/app/aliyun_edge.go`，AS24429 宣告网段）与 **Cloudflare 边缘节点网段**（2026-12-18 新增，`internal/app/frp_ip.go:49` 的 `isCloudflareEdgeIP` 判断，网段表见 `clientip.go` 的 `cdnCloudflareCIDRs`）。全球模式下 XFF 中间的 `163.181.x.x` 等阿里云边缘节点或 Cloudflare 边缘节点不会再被认成用户 IP，会继续向左取真实来源。

- 单测（不连库）：`internal/app/clientip_info_test.go`
  （Final 与 `ResolveClientIP` 必须逐字一致 / 伪造头判疑似 / 正常链路不误报 / context 往返）。
- 单测（连真库，连不上则跳过）：`internal/app/loginip_test.go`
  —— `TestRecordLoginIPRollsPrevious` 钉住「单条 UPDATE 里 prev 读到的是旧值」
  （写成两条 UPDATE 时 prev 会等于 last，异地登录提示永远不触发）；
  `TestLogRequestPersistsIPColumns` 钉住三列真的落库、读回后仍能判出疑似代理。
- 线上可验证：登录后打开用户概览，hero 下方出现「登录 IP：x.x.x.x（上次 y.y.y.y）」；
  换网络再登录一次，出现红色「这次登录与上次不是同一个 IP」。
- 管理端 `yqapi/logs.html` 每行多出「请求 IP」列；客户端自带转发头时该列出现「可疑」徽标。

## 复核记录

- 2026-12-16：新增阿里云全球边缘节点过滤（`aliyun_edge.go`），`frp_ip.go` 解析来源 IP 时跳过这些网段；本卡结论与行号已复核。

- 2026-12-11：本卡随「登录 IP + 请求 IP」需求新建。

- 2026-12-12：核对 `internal/app/loginip.go`、`clientip.go`、`adminsession.go` 等源码。`RecordLoginIP` 单条 UPDATE 滚动两列、`SameIPSegment`(:87) IPv4 /24 与 IPv6 /64、`maskSuffix`(:118)、`adminAlive`(:31) 回查 `admins` 表 与卡内表述一致，未改动。
## 本轮变更（2026-12-13 邀请机制）

`userapi_public.go` 的 `register` 分支由占位桩（返回 503「注册接口迁移中」）
改为调用真实实现 `s.userRegister(w, r)`。注册沿用登录同一个 IP 限速桶
（`throttleLocked/throttleFail/throttleClear`）与 `clientIP(r)` 口径，
因此「登录 IP 与请求 IP」的判定链没有任何变化，只是多了一个消耗它的入口。

> 2026-12-15：`chat.go` 的日志参数 `Chars` 改取裁剪前字符数（`qualityMeta.PromptChars`）；`admin-logs-query.go` / `admin-logs-render.go` 多下发 `prompt_chars`。IP 三列与 `ipInfoOf` 的取数口径未变，本卡结论不变。

- 2026-12-15：核对 source_files 所列源码，自卡片最后提交（1812367）以来无变化；登录 IP 与请求 IP 留痕结论与代码一致，未改动。


> 2026-12-15 复核：本轮改动（用户个人中心：改昵称/绑定邮箱/修改密码，昵称与邮箱下发到 /me，顶栏改显示昵称，侧栏加入口）涉及本卡引用的 `internal/httpsrv/userapi_profile.go`、`static/js/user-overview-hero.js`；相关结论与行号已按代码复核，未改变本卡原有结论。

- 2026-12-15：本卡所引源文件随「上下文裁剪改自动学习」有改动（请求路径不再按估算提前裁剪；超限时裁一次重试并自动学习容量）。本卡其余结论未变。

> 2026-12-16 复核：本轮改动（请求日志先占位后回填 + 按量付费档位百分比）已核对，本卡结论未受影响。
> 日志占位口径见[请求日志先占位后回填](请求日志先占位后回填.md)，定价口径见[商品定价与计费口径](商品定价与计费口径.md)。

> 2026-12-16 复核：`static/js/admin-logs.js` 仅新增会话明细按需加载与展开控制，请求 IP 列与判定口径未变。

> **2026-12-19 复核**：本轮修复概览接口余额字段的负号丢失（`internal/httpsrv/userapi_profile.go` 中 `balance`、`granted_balance` 由 `floatOfAny` 改为 `moneyOf`），只影响金额解析，未改变本卡结论。

> **2026-12-19 复核（签到防护）**：本轮在 `internal/httpsrv/server.go` 增加 `checkinGuard` 字段、在 `userapi_wallet.go` 的签到分支接入一次性票据/签名校验、前端签到脚本改为取票并签名。原卡结论与行号未受影响，详见 [[签到防护]]。

> **2026-12-19 复核（余额分列）**：本轮余额展示改为「赠送余额 / 充值余额」两项、去掉合计；充值余额 = 总额 − 赠送，可为负（负值即欠款），不再夹成 0。后端用户列表与调账接口新增 topped_up_balance，/v1/user/balance 不再返回 total_balance。

> **2026-12-19 已复核**：本轮修复 Trae 流内限流被报成 502 涉及本卡引用的源文件；已按当前代码复核，结论未变。

> **2026-12-20 复核**：`userapi_public.go` 普通登录支持远端认证优先、本地兜底；远端成功同样走 `RecordLoginIP` 与成功日志，远端登录请求的 `X-Forwarded-For` 使用本站已解析的 `clientIP(r)`，不改变本卡 IP 信任链结论。

> **2026-12-20 追加**：`server.go` 增加 `/api/v1/apps/` 分发路由；登录 IP 与请求 IP 留痕结论不变。
\n\n> **2026-12-20 复核（认证接口路径去 .php）**：`server.go` 将 `/api/v1/apps/self.php` 路由改为 `/api/v1/apps/self`（并保留 `.php` 兼容）；本卡结论不变。

> **2026-12-20 复核（老账号补邮箱）**：`userapi_public.go` 对未补邮箱账号提前返回而不记成功日志；补邮箱验证通过后按通常口径写 `RecordLoginIP` 与成功日志，成功登录时间点为验证码通过时。
