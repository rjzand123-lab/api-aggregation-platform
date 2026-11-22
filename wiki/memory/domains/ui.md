## 窄屏表格溢出与背景断裂（table-scroll 容器）
- **结论**：窄屏「表格溢出卡片、背景只有一小块」的根因：背景/圆角/边框画在 .card 上，而 table 的最小内容宽由 th（white-space:nowrap）+ 单元格决定，窗口更窄时 table 直接溢出父容器 → 右侧变成无背景的裸表格。修法：static/js/table-scroll.js 用 MutationObserver 自动给所有卡片内表格套 .table-scroll（width/max-width 100% + overflow-x:auto），内容在盒内横向滚动、背景始终包住内容。22 个页面已引入该脚本；已包过/带 .no-scroll 的表格跳过（幂等）。
- **依据**：static/js/table-scroll.js + admin-layout-components.css 的 .table-scroll 规则
- **文件**：static/js/table-scroll.js
- **文件**：static/css/admin-layout-components.css
- **更新**：2026-11-22
