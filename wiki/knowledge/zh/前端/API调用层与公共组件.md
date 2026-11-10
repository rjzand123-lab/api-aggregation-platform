---
kind: card
name: API调用层与公共组件
category: 架构
scope: project
source_files:
  - static/js/api.js
  - static/js/common.js
  - static/js/sidebar.js
  - static/js/source-modal.js
  - static/js/admin-common.js
  - static/js/user-common.js
---

# API调用层与公共组件

## 模块定位

全部前端页面（首页除外）共享同一套原生 JS 基础设施：`api.js` 封装统一 fetch 调用（CSRF 头、401 重定向、统一错误），`common.js` 提供 App 工具库与主题切换，`sidebar.js` 统一渲染侧边栏导航，`source-modal.js` 是后台/用户端共用的 API 源编辑弹窗。加载顺序固定为 sidebar → common → api → 各端 common → 页面脚本，任何新页面照此接入即可。

## 关键设计/机制

### api.js — fetch 封装（核心安全网关）
- `Api.getCsrf()`：拉 CSRF token 并**会话内缓存**；端判定不靠传参，靠 `window.location.pathname.indexOf('/admin')` 自动选 `/api/admin.php?route=csrf` 或 `/api/user.php?route=csrf`——后台目录名改了也照样命中。
- `Api.request(url, {method, body, csrf})`：带 `Accept: application/json`；有 body 时设 `Content-Type: application/json` 并 `JSON.stringify`；`csrf:true` 时取 token 加 `X-CSRF-Token` 头；`credentials: 'same-origin'`。响应要求 `{ok:true, data}`，否则抛 `Error(后端 error 字段或 HTTP 状态)`。
- **401 会话失效处理**：跳转前判断当前 URL 是否已是 `login.html`（避免死循环），否则 `window.location.href = 'login.html'`——相对路径，管理员端与用户端各自落在本端登录页，不感知目录名。
- `Api.call(url, opts, silent)`：request 的薄封装，非 silent 时 `App.flash(e.message, true)` 弹错误再抛。

### common.js — App 工具库 + Theme
- `App.esc()`：HTML 转义 `& < > " '`，所有插值渲染前必经它（模板字符串直接拼数据时唯一防 XSS 手段）。
- `App.genKey()`：本地生成 `sk-` + 24 字节 `crypto.getRandomValues` hex（仅用于展示需求）。
- `App.copyText()`：Clipboard API → `execCommand` → prompt 三级降级。
- `App.flash(msg, isErr)`：顶部居中轻提示，2.2s 自动淡出，成功绿/失败红（JS 内联样式，不依赖 CSS 类）。
- `App.modal(html, backdropClose)`：弹层工厂：插入 `.modal-mask`，**自动把子节点重组成三段式**（`.modal-head`＝关闭按钮+h3+modal-sub、`.modal-body`＝其余内容可滚动、`.modal-foot`＝modal-actions）；事件委托：点遮罩（backdropClose=true 时）或任意 `[data-close]` 关闭，动态添加的元素也生效；返回 close 函数。
- `App.confirmDialog(msg, onOk)`：轻量确认框。
- 常量 `LEVELS`（普通/中等/最高）、`KEY_TYPES`（免费…全权限 6 种）、`TIERS`（免费/中等/高级/付费）被两端页面共用。
- `Theme` 模块：`localStorage['apigw-theme']` 持久化；`boot()` 恢复上次主题并注入切换按钮（优先 `.maintop-right`，登录页则固定右上角），按钮图标 = 点击后要切换到的目标主题；`data-theme` 属性驱动 CSS 变量切换。各 HTML `<head>` 的内联脚本先行写 `data-theme`，配合 `apply()` 防主题闪烁（FOUC）。

### sidebar.js — 侧边栏公共渲染器
- 各 HTML 只写占位 `<aside class="sidebar" data-sidebar="admin|user"></aside>`，`boot()` 按 `data-sidebar` 取 `SETS` 配置渲染。
- `SETS.admin`（9 项：概览/API源/密钥/用户/财务/费率/卡密/日志/代理设置）与 `SETS.user`（6 项：概览/钱包/Token用量/密钥管理/我的API源/接入指南）集中维护**导航清单、跳转 href、内联 SVG 图标**；版本号 `VERSION='v1.2.0'` 显示在底部。
- **active 高亮按 `location.pathname` 自动判定**：`new URL(href, location.href).pathname` 与当前路径比对（`index.html` 后缀与尾部斜杠归一化），后台目录改名不破坏高亮。
- **响应式汉堡抽屉（≤900px，2026-09 重构）**：桌面（>900px）保持 240px 固定侧边栏 + 内容区 `flex:1` 自适应（无 max-width 上限，全屏铺满）；窄屏（≤900px）侧边栏转 `position:fixed` 抽屉（`translateX(-100%)→0` 滑入），`initDrawer()` 注入顶栏左侧三线汉堡按钮（点击变 ✕）、半透明遮罩 `.nav-mask`（点遮罩关闭）、抽屉内右上角 ✕ 关闭按钮——三入口均可用；点击导航项自动收起；`resize` 回到桌面宽度自动清理 `nav-open`。`body.nav-open` 锁滚动，Z 序：抽屉 100 > 遮罩 90 > 顶栏 40。
- 断点规则统一放 `admin-layout.css`（`@media max-width:900px`），旧 `admin-components.css` 的 640px 顶部横排导航逻辑已删除（用户反馈横排不好用）。

### source-modal.js — API 源编辑弹窗（两端共用）
- `SourceModal.open({src, mode, onSaved})`；`mode:'admin'` 走 `/api/admin.php` 并显示模型分类（tier 0免费/1中等/2高级/3付费）与"走代理"勾选；`mode:'user'` 走 `/api/user.php`、隐藏 tier（自有源固定 tier=2）。
- 表单能力：多上游密钥行（备注/明文/启用/删除，要求至少一个）、模型清单（每行"启用 + 图片(多模态)"双勾选）、`source_fetch_models` 从上游拉模型（默认不启用，需手动勾选）、模型映射 `model_map` 与附加请求头 `extra_headers` 的 JSON 文本域、余额查询 URL、启用开关；`guessVision()` 按模型名正则启发式预判多模态；保存 `source_save` 后回调 `onSaved` 刷新列表。
- 用户端变体 `user-source-modal.js` 是同一设计的精简复制（无 tier、文案差异），说明该弹窗已是双端协议约定的一部分。

### 各端公共模块（简述）
- `admin-common.js`：`AdminCommon.requireLogin()`（`route=me` 探活，401 由 api.js 跳登录）、`bindLogout()`、tier/keyType 徽章渲染。
- `user-common.js`：`UserCommon.getMe()` 一次性缓存 me、`typeBadge()`、`bindLogout()`。

## 与外部的关系

- 上层消费方：所有 admin/*.html 与 user/*.html 页面（日志页的 `logs_purge` 手工 fetch 是唯一绕过 Api 的写操作，仍需手动取 CSRF 头）。
- 服务端契约：`{ok:true, data:...}` / `{ok:false, error:'...'}`；写操作必须带 `X-CSRF-Token`；401 = 会话失效。此契约在 `api/_init.php` 网关统一实现，前端 api.js 与之完全对应。
- 与样式系统：弹窗/闪提示/徽章/导航均依赖 `admin.css`+`app.css` 中的 `.modal-*`、`.badge.*`、`.side-*`、`.btn` 等类，新增组件需先确认样式类存在。