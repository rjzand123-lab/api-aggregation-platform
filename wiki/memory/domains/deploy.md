## 静态资源缓存策略
- **结论**：静态资源统一由 internal/httpsrv/static.go 的 staticHandler 输出，已设 Cache-Control: no-cache（配合 Last-Modified 走 304 协商）：未修改返回 304、修改后立刻拿到新内容。此前完全不发缓存头导致浏览器启发式缓存数天，是「改了前端但用户看不到」的根因（已踩坑三次）。项目引用处普遍无版本号参数，因此不做长缓存。
- **文件**：internal/httpsrv/static.go
- **更新**：2026-11-23

## 公开站版式分工（首页营销 / pricing.html 文档 / 各自 CSS 边界）
- **结论**：pricing.html 是「文档中心」（左目录 Scrollspy + 窄正文），用 docs-layout.css / docs-toc.css / docs-content.css / docs-content-2.css，不再引用 home-sections.css 与营销类（section/sec-head/grid-feat/faq-item/price-table）；index.html 只保留 Hero + 信任带 + 数据条 + 接入示例 + 能力三条 + CTA，用 home-theme.css / home-sections.css / home-sections-pricing.css / home-trust.css；平台特性六宫格由 doc-features.js 一份渲染、两页共用（自用版传 sectionClass:'section'）。改版式的入口是这三组文件的边界，不是往单页里塞样式。
- **依据**：2026-11-25 首页重构：用户反馈「文档页设计得像首页」，根因是 pricing.html 直接复用了首页营销 CSS。
- **文件**：pricing.html
- **文件**：index.html
- **文件**：static/css/docs-layout.css
- **文件**：static/css/docs-toc.css
- **文件**：static/css/docs-content.css
- **文件**：static/css/docs-content-2.css
- **文件**：static/css/home-trust.css
- **文件**：static/js/doc-features.js
- **文件**：static/js/docs-toc.js
- **更新**：2026-11-25
