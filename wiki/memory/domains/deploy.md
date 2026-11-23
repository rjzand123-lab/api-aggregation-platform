## 静态资源缓存策略
- **结论**：静态资源统一由 internal/httpsrv/static.go 的 staticHandler 输出，已设 Cache-Control: no-cache（配合 Last-Modified 走 304 协商）：未修改返回 304、修改后立刻拿到新内容。此前完全不发缓存头导致浏览器启发式缓存数天，是「改了前端但用户看不到」的根因（已踩坑三次）。项目引用处普遍无版本号参数，因此不做长缓存。
- **文件**：internal/httpsrv/static.go
- **更新**：2026-11-23
