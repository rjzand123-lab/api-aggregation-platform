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
  - static/js/admin-sources-detail.js
  - static/js/admin-sources-probe.js
  - static/js/source-modal-picker.js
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
| 页面 | `yqapi/relay.html` 独立页 | **已删除**，源列表并入 `yqapi/sources.html` |
| 侧边栏 | 「渠道与模型」组里有「反代渠道」 | 菜单项删除（`sidebar-data.js` 与 `static/selfuse/sidebar-data.js` 两处） |
| 列表数据 | 源列表接口过滤掉 `is_relay` | 不再过滤，反代源按自己的 `tier` 落进四个档位 TAB |
| 新增入口 | 两个按钮各开各的弹窗 | 一个「＋ 新增」，先弹类型选择层（两个 TAB） |
| 编辑 | 按页面类型决定弹窗 | 按 `is_relay` 自动选弹窗，**类型锁定不可切** |
| 协议自检 | 反代渠道页中部 | API源 页底部折叠面板，默认收起 |
| 主表列 | 两页各一套列 | 统一一套列，反代账号/积分明细进折叠行 |

### 为什么编辑时锁死类型

普通源与反代源的字段差异极大：普通源要 `base_url`、限流码、模型映射；
反代源要凭据 JSON、多账号、签到窗口、设备身份。互相转换等于把两套数据模型
硬拼在一起，转换过程中必然丢字段，且丢的是**凭据类**字段——用户会以为
「改个类型而已」，实际账号没了。

要换类型就删了重建，语义清楚。

### 为什么主表不摆反代列

反代的「账号 / 积分 / 签到」只对反代源有意义。摆进主表后普通源整片留白，
而且表格会变宽到需要横向滚动。所以沿用原反代页的「主行 + 折叠明细行」：
主表一套列，点「模型」格展开明细。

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

### 相关文件

- `internal/httpsrv/admin-sources-list.go` —— 列表投影（含反代字段合并）
- `internal/httpsrv/adminrelaysources.go` —— `relaySourceItem`，反代源投影的唯一实现
- `static/js/admin-sources.js` —— 页面装配：TAB 过滤、排序、行交互
- `static/js/admin-sources-row.js` —— 单行 HTML（纯函数）
- `static/js/admin-sources-detail.js` —— 反代折叠明细（转发到 RelayAccRender）
- `static/js/admin-sources-probe.js` —— 协议自检面板
- `static/js/source-modal-picker.js` —— 新增类型选择层

## 复核记录

- 2026-12-07：首次建立（渠道合并当轮）。`relay_sources` 路由保留未删——
  用户端与后台其它位置仍可能读它，删除是独立任务。
