---
kind: architecture
name: 反代渠道并入API源页
category: 横切主题
scope:
  - internal/httpsrv/admin-sources-list.go
  - static/js/admin-sources*.js
source_files:
  - internal/httpsrv/admin-sources-list.go
  - internal/httpsrv/adminrelaysources.go
  - static/js/admin-sources.js
  - static/js/admin-sources-row.js
  - static/js/admin-sources-actions.js
  - static/js/admin-sources-detail.js
  - static/js/admin-relay-expiring.js
  - static/js/admin-sources-probe.js
  - static/js/source-modal-picker.js
  - static/js/source-modal-resource.js
  - static/js/source-modal-account-test.js
  - static/js/sidebar-data.js
  - yqapi/sources.html
---

## 反代渠道并入 API源 页（2026-12-07）

### 需求原话

「我们管理员后台的 API 源那边分了初级、中级、高级、最高对吧，然后现在需要
把反代的那几条渠道合并进 API源 列表，然后反代渠道那一个页面就可以移除掉了。
然后添加反代渠道是怎么样呢？点击新增按钮之后，通过 TAB 标签进行切换。」

### 变更清单

| 项 | 变更前 | 变更后 |
|---|---|---|
| 页面 | 独立的反代渠道页 | 源列表并入 `yqapi/sources.html` |
| 侧边栏 | 「渠道与模型」组里有「反代渠道」 | 菜单项删除（`sidebar-data.js` 与 `static/selfuse/sidebar-data.js` 两处） |
| 列表数据 | 源列表接口过滤掉 `is_relay` | 不再过滤，反代源按自己的 `tier` 落进四个档位 TAB |
| 新增入口 | 两个按钮各开各的弹窗 | 一个「＋ 新增」，先弹类型选择层（两个 TAB） |
| 编辑 | 按页面类型决定弹窗 | 按 `is_relay` 自动选弹窗，**类型锁定不可切** |
| 协议自检 | 反代渠道页中部 | API源 页底部折叠面板，默认收起 |
| 主表列 | 两页各一套列 | 统一一套列，**反代源额外有「账号」「积分」两列**（2026-12-07 补回，见下） |
| 顶部汇总条 | 反代渠道页顶部有「渠道 N/M · 账号 · 自动签到 · 合计剩余积分」 | API源 页表格上方恢复同一条（只统计当前档位） |
| 一键续期 | 反代渠道页行内按钮 | API源 页行内按钮，逻辑转发 `RelayRefresh.open` |

### 为什么编辑时锁死类型

普通源与反代源的字段差异极大：普通源要 `base_url`、限流码、模型映射；
反代源要凭据 JSON、多账号、签到窗口、设备身份。互相转换等于把两套数据模型
硬拼在一起，转换过程中必然丢字段，且丢的是**凭据类**字段——用户会以为
「改个类型而已」，实际账号没了。

要换类型就删了重建，语义清楚。

### 主表为什么又摆回了「账号」「积分」两列（2026-12-07 修正）

初版判断是「反代列只对反代源有意义，摆进主表会让普通源整片留白」，于是只留
折叠明细。**这个判断被需求方否掉了**，原话：

> 「返代账号或者渠道，它就看着比单独的返代渠道页面里面的东西少了很多……
> 最主要的积分你总得显示出来吧，然后还有之前在返代渠道页面的那几个对渠道相关的功能」

所以主表加了「账号」「积分」两列（表头 9 列 → 11 列，空行占位的 `colspan`
用 `COL_N` 常量，改表头必须同步改它，否则空状态那行会短一截；
2026-12-12 复核时 `static/js/admin-sources.js:84` 为 `const COL_N = 12;`，
说明此后表头又加过一列）：

- 反代源：两格内容直接复用 `RelayAccRender.accountCell` / `creditCell`，
  与旧反代页**逐字一致**（同一份投影、同一套渲染，积分口径与「用完倒计时」
  的算法只该有一处实现）；
- 普通源：两格显示「—」，列宽固定不跳动。

「整片留白」的顾虑用「—」占位解决，比「藏起来让人找不到」代价小得多。
折叠明细仍然保留（签到计划 / 模型块），点「账号 / 积分 / 模型」任一格都能展开。

顶部还恢复了旧反代页的汇总条（`AdminSourcesDetail.summary`）：渠道 N/M ·
账号 N · 自动签到 N · 合计剩余积分 N，外加「积分已用完」红色徽标。
**只统计当前档位 TAB 下已显示的反代源**——管理员切到「最高」档时看的是这一档的家底，
混进别的档会让他对不上数。

WorkBuddy 的「一键续期」按钮也随行迁移过来，点击转发 `RelayRefresh.open(id)`，
模块缺失时提示「续期模块未加载，请刷新页面」而不是静默无反应。

明细内容**复用** `RelayAccRender.detailBody`（`admin-relay-accounts-render.js`），
没有另写一套渲染——积分口径与「积分用完倒计时」的算法只该有一处实现，
两处各写一遍必然漂移（显示「可用」但请求侧已跳过该账号）。

### 后端字段合并方式

`adminSourcesList` 对反代源额外调用 `relaySourceItem` 并把结果并进同一个
map（`accounts` / `credits_sum` / `model_rows` / `account_supported` 等）。
普通源不带这些键，前端按 `is_relay` 分支，不会读到 undefined。

复用而不是在 SQL 里再拼一遍：那段投影含凭据解密与按账号聚合，是唯一实现点。

### 新增流程

`source-modal-picker.js` 只做「选类型」，选中后立刻交给既有两个弹窗模块
（`SourceModalResource` / `SourceModalRelayEntry`），不重复实现任何表单字段。
两套弹窗的字段与提交逻辑已经稳定，重写一遍只会引入两处口径漂移。

### 2026-12-09 修复：普通源弹窗主脚本在渠道合并时漏引

现象：API 源页点普通源「编辑」，或「新增 → 普通接口 → 下一步」，控制台报
`SourceModalResource is not defined`（`source-modal-picker.js`），弹窗不打开。

根因：2026-12-07 合并渠道、重排脚本清单时，`yqapi/sources.html` 删掉了
`source-modal-resource.js`，只留下它的三个分片（form/models/submit）；
同时漏掉了普通源行内「测试」按钮所需的 `source-modal-account-test.js`。
选择器对反代弹窗有 `typeof` 缺失提示，对普通弹窗却直接调用，所以缺文件时
表现为未捕获异常，而不是可见的「模块未加载」提示。

修法：在 `source-modal-test-config.js` / `test-result-text.js` 之后、
`source-modal-picker.js` 之前补回这两个 script，版本号取文件内容 sha1 前 8 位。
**新增或搬迁弹窗脚本时，必须核对主模块及其行内测试依赖都在页面里；
只加载分片不会产生 `SourceModalResource` 全局对象。**

### 相关文件

- `internal/httpsrv/admin-sources-list.go` —— 列表投影（含反代字段合并）
- `internal/httpsrv/adminrelaysources.go` —— `relaySourceItem`，反代源投影的唯一实现
- `static/js/admin-sources.js` —— 页面装配：TAB 过滤、排序、行交互
- `static/js/admin-sources-row.js` —— 单行 HTML（纯函数；含「账号 / 积分」两格与折叠明细行）
- `static/js/admin-sources-actions.js` —— 行内交互绑定（2026-12-07 从 `admin-sources.js` 按职责拆出）：
  编辑 / 克隆 / 测试 / 检查 / 查余额 / 一键续期 / 删除、启停徽标、折叠明细展开、账号块签到。
  拆的依据是「主文件负责什么时候加载与渲染什么，本文件负责点了之后调哪个接口」——
  改按钮行为不必读渲染逻辑，改表格结构也不必读接口调用
- `static/js/admin-sources-detail.js` —— 反代折叠明细（转发到 RelayAccRender）+ 顶部汇总条 `summary()`
- `static/js/admin-sources-probe.js` —— 协议自检面板
- `static/js/source-modal-picker.js` —— 新增类型选择层

## 复核记录
- 2026-12-11：复核 `admin-sources-list.go`——本卡结论仍成立（本回合改动：共享号优先 / 额度包参数可配）；参数类数值现为后台可配的出厂默认值，运行时以 `PlanParams` 快照为准。

- 2026-12-07：首次建立（渠道合并当轮）。`relay_sources` 路由保留未删——
  用户端与后台其它位置仍可能读它，删除是独立任务。
- 2026-12-07（行内交互拆文件）：`admin-sources.js` 的行内事件绑定拆到 `admin-sources-actions.js`
  （`AdminSourcesActions.bind(view, srcs, reload)`），主文件末尾按「模块存在才调」的写法接入，
  模块缺失时页面仍能渲染、只是按钮没反应。上表「相关文件」已补该文件；渲染与接口口径未变。
- 2026-12-07（信息量补回）：**已修正**——初版「主表不摆反代列」的结论被推翻，
  主表加回「账号」「积分」两列（普通源显示「—」），并恢复顶部汇总条与
  一键续期入口；详见上面「主表为什么又摆回了」一节。

## 2026-12-08 修复：编辑反代源时凭据被合并投影抹掉

现象：管理员点开反代源、什么都不改、点保存 → 提示「至少填写一个账号凭据」。

根因：`adminSourcesList` 先用 `sourceKeys()` 填好含明文的 `keys`，随后
`for k, v := range s.relaySourceItem(...)` 把整份投影盖上去——而那份投影的
`keys` 按安全约定**不含 `key_value`**（只有 id/note/account/enabled/credits/checkin）。
于是弹窗里每行输入框都是空白，提交时 `keys.length === 0`。

修法：合并前先把完整凭据取出来，合并后原样放回。不改成「让 relaySourceItem
也返回明文」——那份投影还被 `relay_sources` 用，它的注释明确承诺不含完整凭据。

## 2026-12-08 备注

管理端菜单重排（见「管理端信息架构」卡）：「贡献审核」从「渠道与模型」
移到「用户与交易」组，因为它是审核**用户**提交的源，属于用户行为。
API 源页本身与反代渠道的合并逻辑未变。

## 2026-12-09 修复：反代源的模型列表勾选保存后「重开还是空的」

现象：给反代源获取模型列表、勾选、点保存后，重新打开编辑弹窗（或看列表模型列）
模型列表是空的。**保存完全成功**，库里 `api_sources.models` 有值，是「读回来解析不了」。

根因：`adminSourcesList` 对反代源做整份投影合并时，
`for k, v := range s.relaySourceItem(...)` 把 `relaySourceItem` 返回的
`models`（**已解析的 `[]string` 数组**）盖到本路由原本的 `strOf()` **JSON 字符串**上。
而读它的前端（`source-modal-relayentry-models.js` 的 `build()` 与
`admin-sources-row.js` 的行渲染）都按**JSON 字符串**做 `JSON.parse`：
`JSON.parse(["DeepSeek-V4-Flash"])` 会先把数组转成 `"DeepSeek-V4-Flash"`（非 JSON 文本）
→ 抛错 → 被 try/catch 吞掉 → 渲染成空。故现象是「勾了保存，重开还是空的」。

修法：与 `keys` 同理，合并前取出字符串版 `fullModels := item["models"]`，
合并后 `item["models"] = fullModels` 放回。`relay_sources` 路由仍单独返回数组给旧反代页，不受影响。
**同形状陷阱**：同一 map 里同一个键不能一半是字符串一半是数组——前端 `JSON.parse` 只认字符串。

> 2026-12-09 复核：`sidebar-data.js` 仅在「用户与交易」组新增「工单」入口，反代渠道合并逻辑未变。


## 2026-12-09 补充：列表响应新增三个字段

`internal/httpsrv/admin-sources-list.go` 的 SELECT 与响应 map 各加三项：

| 字段 | 含义 |
|---|---|
| `token_chars_ratio` | 字符/token 换算系数（NULL = 按字符构成估算） |
| `context_mode` | 0 透明 / 1 平衡 / 2 保护（NULL = 跟随全局） |
| `ratio_measured` | 近 14 天实测的字符/token（样本不足为 null） |

前两个此前**前端完全拿不到**（SELECT 里就没有这两列），所以后台既看不到
也改不了，配错了无人察觉。第三个是新增的只读投影，供「预算量尺」列做偏差对照。

`static/js/admin-sources.js` 表头相应加一列（11 → 12），
`static/js/admin-sources-row.js` 的折叠行 `colspan` 同步改为 12。
反代源合并逻辑、`models` 字符串/数组同形状陷阱等既有结论全部未变。
> 2026-12-09 复核：`admin-sources.js` / `admin-sources-row.js` 本轮只给表头与单元格加列宽档位类名（`col-priority` / `col-name` / `col-tier` / `col-acc` / `col-credit` / `col-wide` / `col-mid` / `col-cum` / `col-status` / `col-ops`），样式在新增的 `admin-sources-table.css`。反代渠道的账号/积分渲染（`RelayAccRender`）、折叠明细、档位归属全部未变，本卡结论不变。列宽口径见《源档位只有四档》的 2026-12-09 一节。

> 2026-12-11 复核（排版重做，交互入口有变）：表格改 colgroup 比例 + fixed 布局、主行恒单行（详见《源档位只有四档》2026-12-11 节）。**两处入口变化**：
> ① 反代明细行不再靠点「账号/积分/模型」格开关——那三格现在各自负责展开自己的溢出内容，明细行改由操作列独立的「明细」按钮（`data-detail-toggle`）开关；
> ② `RelayAccRender.accountCell/creditCell` 主行格从 `<div>` 改为行内 `<span class="src-acc-item">`（多账号不再撑高行，展开后每账号一行），明细块 `detailBody`/`accountBlock` 未动，签到按钮与积分口径全部不变。


> 2026-12-11（账号浮层）：账号格不再就地撑高整行，改为挂在 `body` 的自动加宽浮层 `.src-acc-pop`（表格滚动容器会裁切内部浮层）；每条账号拆 `.src-acc-name`（可截断）与 `.src-acc-credit`（不收缩），长别名不再挤掉积分。点外部/Esc/滚动/缩放/列表重绘均关闭，同一时刻只开一个。
> 2026-12-11（浮层高度）：`.src-acc-pop` 不再随账号数无限增高，`max-height: calc(var(--fs-1)*11.4)`（约 5 行，随字号缩放），超出部分 `overflow-y:auto` 只在浮层内滚动；账号少时仍按内容自适应缩小。

> 2026-12-11 复核：`admin-sources-row.js` 本轮只把「一键续期」按钮的显示条件从 `protocol === 'workbuddy'` 扩到 `workbuddy || trae`，按钮位置、操作列结构、折叠明细与列宽类名全部未变。本卡结论不变。

- 2026-12-11：`sidebar-data.js` 的管理端「系统」组新增「异常交叉」入口（`cross.html`），反代渠道相关菜单未变。（本卡结论已按代码复核）

- 2026-12-12：管理端菜单重排为「日常/更多」两组（见「管理端信息架构」卡），「API源」移入日常组；反代渠道并入逻辑未变。（本卡结论已按代码复核）

- 2026-12-12：新增「菜单设置」页，菜单分组与顺序改由 settings 表 admin_menu_layout 驱动（见「菜单自定义」卡）；API源入口与反代渠道合并逻辑均未变。

- 2026-12-12：原写「`COL_N = 11`」，实际 `static/js/admin-sources.js:84` 为 `const COL_N = 12;`（此后表头又加过一列），已改。其余「表头 9 列 → 11 列」的描述对应本次加列时的状态，作为历史保留。核对 `admin-sources.js` 等源码。
## 本轮变更（2026-12-13 邀请机制）

`sidebar-data.js` 在「账户」分组新增一项 `{ href: '/user/invite.html', label: '邀请好友', icon: 'share' }`，
并补了对应的 `share` 图标定义。菜单结构本身（分组顺序、渲染方式）未改。

## 2026-12-14：列表页「测试」按钮加测试中状态与行内结果

- `admin-sources-row.js` 每行新增一个默认隐藏的 `tr[data-src-test-row]`（colspan=12，紧随主行），承载该源测试结论；`syncTestRow` 按行内当时的状态回填文字与颜色（绿 `--ok-text` / 红 `--red-text`），测试中显示 `--ink-dim`；
- `admin-sources-actions.js` 的 `runTest` 点击后按钮变「测试中…」并禁用，结论按 `TestResult.describe` 写成绿字/红字留在结果行；状态存模块内 `testState`（按源 id），列表重绘后由 `bind` 遍历 `[data-src-test-row]` 恢复；
- 「查余额」仍走提示条（`App.flash`），不再与测试共用一个函数；
- `admin-sources-table.css` 的主行单行规则排除 `tr[data-src-test-row]`，结果行 `white-space: normal` / `word-break: break-word` / `overflow: visible`，允许换行显示完整失败原因。

`TestResult` 缺失时的降级：`runTest` 写 `typeof window.TestResult` 判断，缺失就退回 `d.message` 或「测试完成/失败」——结果行照常出现，不会整块消失（其余两个测试入口是硬依赖，模块缺失直接报错）。

## 复核记录（2026-12-15）

对照 `internal/httpsrv/admin-sources-list.go`、`adminrelaysources.go`、`static/js/admin-sources*.js`、`source-modal-*.js`、`sidebar-data.js`、`yqapi/sources.html` 逐条核对，本卡结论全部成立：

| 卡内断言 | 现状 |
|---|---|
| 表头列数 `COL_N = 12` | `admin-sources.js:84` 仍为 12；空状态行用 `colspan="${COL_N}"` |
| 反代源复用 `RelayAccRender` 三处 | `accountCell`(:143) / `creditCell`(:176) / `detailBody`(:231) 均在 `admin-relay-accounts-render.js`，本卡无第二套实现 |
| 汇总条 `AdminSourcesDetail.summary` 只统计当前档位反代源 | `admin-sources-detail.js:39` 先 `filter(s => s && s.is_relay)`，调用方只传当前 TAB 的列表 |
| 一键续期转发 + 缺失提示 | `admin-sources-actions.js:153` 先 `typeof RelayRefresh === 'undefined'` 再给「续期模块未加载，请刷新页面」 |
| 续期按钮的协议条件 | `admin-sources-row.js:101` 已从 `workbuddy` 扩到「`workbuddy` 或 `trae`」（卡内 2026-12-11 一条已记） |
| 「测试」结果留在行内 | 见上一节，2026-12-14 落地 |

自 2026-12-14 之后本卡 source_files 里的**后端**（`admin-sources-list.go`、`adminrelaysources.go`）与**列表前端**（`admin-sources*.js`、`source-modal-picker.js`、`source-modal-resource.js`、`source-modal-account-test.js`）都没有新提交：本轮 `yqapi/sources.html` 的改动只有两类——① 2026-12-14 `a02b2d8` 的静态资源版本号刷新；② 2026-12-14 `02f7c16` 补回 `admin-relay-trae-test.js` 这个**漏引**（详见《反代账号管理》卡的问题 1）；③ 2026-12-15 `1812367` 加 `relay-credit-pkg-list.js` 与两个 css `<link>`（额度包明细，属《反代账号管理》范围）。这三处都不改变「反代渠道并入 API 源页」的架构结论。

**当前脚本清单的一处非直觉顺序**（改页面时照着抄，别凭直觉重排）：`admin-relay-trae-test.js` 必须夹在 `admin-relay-accounts-render.js` 与 `admin-relay-accounts.js` 之间——前者渲染账号块、后者的事件委托调 `RelayTraeTest.run`；而 `test-result-text.js` 早在第 66 行就已加载，所以 `RelayTraeTest.describe` 在那时已经可用。


> 2026-12-15 复核：本轮改动（用户个人中心：改昵称/绑定邮箱/修改密码，昵称与邮箱下发到 /me，顶栏改显示昵称，侧栏加入口）涉及本卡引用的 `static/js/sidebar-data.js`；相关结论与行号已按代码复核，未改变本卡原有结论。

> 2026-12-15 复核：`static/js/sidebar-data.js` 本轮将管理端默认菜单改为五组制（概览 / 运营 / 用户与交易 / 内容与安全 / 系统），仅菜单分组变化，本卡其余结论不变。

- 2026-12-15：新增「不常用」收纳区。入口可在菜单设置页逐个勾选/取消，收进侧栏底部默认收起的「不常用」组；**取消勾选即回到它原来的分组**（分组字段全程不改写，只是渲染时被 collectRare 摘出来）。默认被收进的入口：内容管理、异常交叉。

- 2026-12-15：`static/js/sidebar-data.js` 默认菜单调整——原「更多」组里的 10 个入口（模型、费率定价、代理设置、贡献审核、工单、内容管理、异常交叉、密钥、卡密、菜单设置）改标 rare，统一收进侧栏底部默认收起的「不常用」组；其余入口与所属分组不变，取消标记即回原分组。

> 2026-12-16 复核：`admin-sources-actions.js` 绑定 `RelayExpiring` 的渠道/汇总条点击弹窗，`admin-sources-detail.js` 汇总条新增「7 天内到期 N 个」入口；渠道合并与列表渲染结论不变。

> 2026-12-16 复核：`yqapi/sources.html:123` 新增 `admin-relay-expiring.js` 脚本标签（置于 `admin-relay-accounts-render.js` 之后），页内其余脚本顺序不变、相关静态资源版本号同步刷新。



> **2026-12-19 复核（签到惩罚）**：本轮新增 `checkin_penalty_events` 表（`migrate_checkinpenalty.go`）、签到惩罚应用层与 `checkin_penalties` / `checkin_penalty_lift` 管理端路由，侧边栏新增「签到惩罚」入口；原卡结论未受影响，详见 [[签到防护]]。

> **2026-12-19 复核（停用仍签到 + 账号级固定出口）**：本轮新增账号专属代理出口（按账号分配 mihomo 出口节点、专属本地监听端口）与停用账号仍进签到列表并继续自动签到的逻辑；本卡结论未受影响。
