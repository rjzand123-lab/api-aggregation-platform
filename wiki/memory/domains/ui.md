## 窄屏表格溢出与背景断裂（table-scroll 容器）
- **结论**：窄屏「表格溢出卡片、背景只有一小块」的根因：背景/圆角/边框画在 .card 上，而 table 的最小内容宽由 th（white-space:nowrap）+ 单元格决定，窗口更窄时 table 直接溢出父容器 → 右侧变成无背景的裸表格。修法：static/js/table-scroll.js 用 MutationObserver 自动给所有卡片内表格套 .table-scroll（width/max-width 100% + overflow-x:auto），内容在盒内横向滚动、背景始终包住内容。22 个页面已引入该脚本；已包过/带 .no-scroll 的表格跳过（幂等）。
- **依据**：static/js/table-scroll.js + admin-layout-components.css 的 .table-scroll 规则
- **文件**：static/js/table-scroll.js
- **文件**：static/css/admin-layout-components.css
- **更新**：2026-11-22

## 反代弹窗「查积分」不显示套餐的根因（明细被丢弃）
- **结论**：**「查积分只出数字、看不到套餐」是三层各丢一次套餐明细导致的**：① `app.RelayAccountCredits` 的 workbuddy 分支只填 `Remain`，WorkBuddyFetchCredits 返回的 `Accounts`（套餐名/CycleCapacitySize/CycleCapacityRemain/CycleEndTime）被就地丢弃；② `relay_credits_refresh` 只回 remain/total/consumed/ratio，前端 `fetchCreditsForRow` 也只读 `r.accounts`，统一路由回的明细无人接；③ 缓存表没有套餐列，`credits_packages` 是 2026-11-23 新增列（迁移版本 2026112303），没它则关掉弹窗再打开只剩合计。修复：`RelayCreditsResult` 加 `Packages`，workbuddy 分支同时回填 `Packages` 与 `Total`（各套餐容量之和），`wb_credits`/`relay_credits_refresh` 统一回 `packages` 并落库，前端 `source-modal-account-info.js` 改为 `r.accounts || r.packages`，且明细显示条件从 `pkgs.length > 1` 改为 `>= 1`（单套餐账号以前整块隐藏）。
- **依据**：读代码确认链条：workbuddy 分支丢 Accounts → 前端只读 r.accounts
- **文件**：internal/app/relaycron.go
- **文件**：internal/app/relaystate.go
- **文件**：internal/httpsrv/adminrelay.go
- **文件**：internal/httpsrv/admin-relay-credits.go
- **文件**：internal/httpsrv/adminrelaysources.go
- **文件**：static/js/source-modal-account-info.js
- **更新**：2026-11-23

## 反代弹窗「最近签到时间」不显示的根因（只回写积分）
- **结论**：**弹窗「最近签到时间」不显示的根因是「前端拿了结果却只回写积分」**：`relay_checkin_all` 早期只回 `account_key/state/message/next_at/credits`，前端 `SourceAccountBulk.run()` 也只调 `SourceAccountInfo.applyBulk()` 写积分，**从不更新行上的 `data-checkin-at`** → 刚签完到，行内时间仍是打开弹窗时的旧值，新账号更是永久空白。另有两处放大问题：`checkinText()` 在时间戳为空时返回空串且 `refresh()` 整块 `display:none`（分不清「今天没签」「从没签过」「界面坏了」）；`.skey-checkin` 全项目没有 CSS。修复：后端 items 增加 `last_at`/`last_date`（用 `s.App.Loc()` 时区）；前端新增 `SourceAccountDevice.applyCheckin(items)` 写回 `dataset.checkinAt/checkinState` 并 `refresh()`，空时间戳显示「未签到」不再隐藏，未保存行显示「保存后可见」，补 `[data-signed]` 绿/橙徽标样式。另：`source-modal-account-device.js` 曾因属主 root + 600 权限被服务器 403（该文件缺失时签到时间与设备身份整块失效），巡检命令见「静态资源 403」条目。
- **依据**：对比后端 items 字段与前端 applyBulk 的写入范围
- **文件**：internal/httpsrv/admin-relay-checkin_part2.go
- **文件**：static/js/source-modal-account-bulk.js
- **文件**：static/js/source-modal-account-device.js
- **文件**：static/js/source-modal-relayentry.js
- **文件**：static/css/source-modal.css
- **更新**：2026-11-23

## 首页内容拆分到 pricing.html
- **结论**：公开页 /pricing.html 承载支持模型、价格（含峰谷）、特性、FAQ 四块；首页只留 Hero、数据条、接入方式。新页必须同步加入 selfuse.go 的 selfUseHiddenPages（自用模式下返 404），否则绕过首页替代版直接访问该页会泄露完整费率。自用模式对内网 IP 自动绕过（SelfUseBypassActive），本机测试看不到隐藏效果，需伪造 X-Real-IP 公网地址验证。
- **文件**：pricing.html
- **文件**：index.html
- **文件**：internal/app/selfuse.go
- **更新**：2026-11-23

## 页面样式错乱先查 CSS 是否加载（本项目两处漏引）
- **结论**：「页面看起来没样式/长得不对」先查 CSS 是否真的被加载，而不是先改样式：本项目实测 pricing.html 只引用了 home-theme.css + home-sections.css，而价格表、FAQ、模型清单的规则分别住在 home-sections-price-table.css / home-sections-faq.css / home-sections-pricing.css —— 那三份从未被该页引用，价格表与 FAQ 一直吃浏览器默认样式。同理自用版首页也漏引 home-sections-pricing.css 与 home-sections-faq.css。核对方法：把页面里用到的 class 与「已加载 CSS 里定义的选择器」做集合差。
- **依据**：2026-11-25 重构时实测：旧 pricing.html 只引 home-theme + home-sections，价格表/FAQ 样式在另两个文件里从未加载。
- **文件**：pricing.html
- **文件**：static/selfuse/index.html
- **文件**：static/css/home-sections-pricing.css
- **更新**：2026-11-25

## 弹窗关闭语义：用 onClose 回调，不要给 close.root 挂 click
- **结论**：App.modal 返回的 close.root 是**遮罩层**，弹窗内容全是它的子节点，点弹窗内部任何位置事件都会冒泡到遮罩层。因此不能用 close.root 的 click 事件判断「弹窗是否关闭」——2026-11-28 设置页据此把卡片节点搬回隐藏仓库，导致点一下输入框弹窗就变白板。关闭语义改由 App.modal(html, backdropClose, onClose) 的 onClose 回调表达（点遮罩/点×/点[data-close] 三条路径都触发，且幂等只触发一次）。
- **依据**：2026-11-28 修复系统设置弹窗变白板；弹层实现已从 common.js 拆到 common-modal.js，24 个页面均已在其后加载该文件。
- **文件**：static/js/common-modal.js
- **文件**：static/js/common.js
- **文件**：static/js/admin-settings-layout.js
- **更新**：2026-11-28
