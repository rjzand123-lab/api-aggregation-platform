# `static/js · 13`

<cite>
**本文引用的文件**

- [common-modal.js](file://static/js/common-modal.js)
- [common-theme.js](file://static/js/common-theme.js)
- [common.js](file://static/js/common.js)
- [debug-overlay-css.js](file://static/js/debug-overlay-css.js)
- [debug-overlay-net.js](file://static/js/debug-overlay-net.js)
- [debug-overlay-render.js](file://static/js/debug-overlay-render.js)
- [debug-overlay-store.js](file://static/js/debug-overlay-store.js)
- [debug-overlay.js](file://static/js/debug-overlay.js)
- [doc-features.js](file://static/js/doc-features.js)
- [doc-usage.js](file://static/js/doc-usage.js)
- [docs-toc.js](file://static/js/docs-toc.js)
- [home-selfuse.js](file://static/js/home-selfuse.js)
</cite>

## 目录
1. [简介](#简介)
2. [核心组件](#核心组件)
3. [架构总览](#架构总览)
4. [详细分析](#详细分析)
5. [依赖分析](#依赖分析)
6. [性能考虑](#性能考虑)
7. [结论](#结论)

## 简介

`static/js · 13` 覆盖 12 个文件，共 1717 行，其中按路径识别的测试文件有 0 个。文件类型分布为 javascript 12 个。图谱记录了 75 个符号定义和 405 条从本范围发出的静态调用边。

状态为待验证。下文的定义与调用均来自工作区静态快照。先按文件表找到符号，再对照箭头和调用行检查实际分支。表格最多列出十二个文件，完整路径清单见模块索引。

**章节来源** [common-modal.js](file://static/js/common-modal.js)、[common-theme.js](file://static/js/common-theme.js)、[common.js](file://static/js/common.js)

## 核心组件

| 文件 | 语言与行数 | 定义位置（按源码顺序，最多四处） |
|---|---|---|
| [common-modal.js](file://static/js/common-modal.js) | javascript · 239 | `focusablesIn` [common-modal.js L28](file://static/js/common-modal.js#L28)、`lockScroll` [common-modal.js L40](file://static/js/common-modal.js#L40)、`unlockScroll` [common-modal.js L47](file://static/js/common-modal.js#L47)、`modal` [common-modal.js L83](file://static/js/common-modal.js#L83) |
| [common-theme.js](file://static/js/common-theme.js) | javascript · 155 | `current` [common-theme.js L26](file://static/js/common-theme.js#L26)、`apply` [common-theme.js L27](file://static/js/common-theme.js#L27)、`toggle` [common-theme.js L28](file://static/js/common-theme.js#L28)、`getPalette` [common-theme.js L29](file://static/js/common-theme.js#L29) |
| [common.js](file://static/js/common.js) | javascript · 191 | `esc` [common.js L14](file://static/js/common.js#L14)、`arr` [common.js L21](file://static/js/common.js#L21)、`genKey` [common.js L29](file://static/js/common.js#L29)、`copyText` [common.js L36](file://static/js/common.js#L36) |
| [debug-overlay-css.js](file://static/js/debug-overlay-css.js) | javascript · 80 | 未抽取到符号，按文件查看 |
| [debug-overlay-net.js](file://static/js/debug-overlay-net.js) | javascript · 125 | `csrfHeaders` [debug-overlay-net.js L17](file://static/js/debug-overlay-net.js#L17)、`primeCsrf` [debug-overlay-net.js L23](file://static/js/debug-overlay-net.js#L23)、`loadServer` [debug-overlay-net.js L30](file://static/js/debug-overlay-net.js#L30)、`fetchServer` [debug-overlay-net.js L51](file://static/js/debug-overlay-net.js#L51) |
| [debug-overlay-render.js](file://static/js/debug-overlay-render.js) | javascript · 167 | `esc` [debug-overlay-render.js L19](file://static/js/debug-overlay-render.js#L19)、`renderItem` [debug-overlay-render.js L23](file://static/js/debug-overlay-render.js#L23)、`kindOf` [debug-overlay-render.js L53](file://static/js/debug-overlay-render.js#L53)、`keep` [debug-overlay-render.js L61](file://static/js/debug-overlay-render.js#L61) |
| [debug-overlay-store.js](file://static/js/debug-overlay-store.js) | javascript · 99 | `defaultFilters` [debug-overlay-store.js L38](file://static/js/debug-overlay-store.js#L38)、`loadErrors` [debug-overlay-store.js L43](file://static/js/debug-overlay-store.js#L43)、`saveErrors` [debug-overlay-store.js L56](file://static/js/debug-overlay-store.js#L56)、`clearErrors` [debug-overlay-store.js L66](file://static/js/debug-overlay-store.js#L66) |
| [debug-overlay.js](file://static/js/debug-overlay.js) | javascript · 267 | `place` [debug-overlay.js L97](file://static/js/debug-overlay.js#L97)、`show` [debug-overlay.js L111](file://static/js/debug-overlay.js#L111)、`hide` [debug-overlay.js L124](file://static/js/debug-overlay.js#L124)、`toggle` [debug-overlay.js L130](file://static/js/debug-overlay.js#L130) |
| [doc-features.js](file://static/js/doc-features.js) | javascript · 88 | `svg` [doc-features.js L50](file://static/js/doc-features.js#L50)、`render` [doc-features.js L65](file://static/js/doc-features.js#L65) |
| [doc-usage.js](file://static/js/doc-usage.js) | javascript · 81 | `card` [doc-usage.js L23](file://static/js/doc-usage.js#L23)、`render` [doc-usage.js L30](file://static/js/doc-usage.js#L30) |
| [docs-toc.js](file://static/js/docs-toc.js) | javascript · 127 | `setActive` [docs-toc.js L62](file://static/js/docs-toc.js#L62)、`activeSection` [docs-toc.js L91](file://static/js/docs-toc.js#L91)、`refresh` [docs-toc.js L101](file://static/js/docs-toc.js#L101) |
| [home-selfuse.js](file://static/js/home-selfuse.js) | javascript · 98 | `walk` [home-selfuse.js L13](file://static/js/home-selfuse.js#L13)、`flash` [home-selfuse.js L36](file://static/js/home-selfuse.js#L36)、`legacy` [home-selfuse.js L41](file://static/js/home-selfuse.js#L41)、`renderModels` [home-selfuse.js L71](file://static/js/home-selfuse.js#L71) |


**章节来源** [common-modal.js](file://static/js/common-modal.js)、[common-theme.js](file://static/js/common-theme.js)、[common.js](file://static/js/common.js)

## 架构总览

```mermaid
flowchart LR
 N1["close · common_modal.js L123"]
 N2["unlockScroll · common_modal.js L47"]
 N1 -->|L133| N2
 N3["onKeydown · common_modal.js L155"]
 N3 -->|L164| N1
 N4["modal · common_modal.js L83"]
 N5["lockScroll · common_modal.js L40"]
 N4 -->|L203| N5
 N6["confirmDialog · common_modal.js L222"]
 N6 -->|L223| N4
 N7["current · common_theme.js L26"]
 N7 -->|L26| N7
 N8["apply · common_theme.js L27"]
 N8 -->|L27| N8
 N9["toggle · common_theme.js L28"]
 N9 -->|L28| N9
 N10["getPalette · common_theme.js L29"]
 N10 -->|L29| N10
```

**图表来源** [common-modal.js L133](file://static/js/common-modal.js#L133)、[common-modal.js L164](file://static/js/common-modal.js#L164)、[common-modal.js L203](file://static/js/common-modal.js#L203)、[common-modal.js L223](file://static/js/common-modal.js#L223)、[common-theme.js L26](file://static/js/common-theme.js#L26)、[common-theme.js L27](file://static/js/common-theme.js#L27)、[common-theme.js L28](file://static/js/common-theme.js#L28)、[common-theme.js L29](file://static/js/common-theme.js#L29)


**章节来源** [common-modal.js L133](file://static/js/common-modal.js#L133)、[common-theme.js L26](file://static/js/common-theme.js#L26)

## 详细分析

从本组文件可追踪到 21 个其他分组，另有 1402 条来自其他分组的调用边。分组是浏览目录，跨组调用可能发生在同一个语言包内。




### 调用路径与分支

箭头表示静态调用。分支条件、循环是否有元素以及提前返回都会影响实际执行路径。

#### 从 `bootAll` 到 `tick`

1. `bootAll` [common-theme.js L139](file://static/js/common-theme.js#L139)。第 150 行调用 `bootAnnouncements`。
2. `bootAnnouncements` [common-theme.js L62](file://static/js/common-theme.js#L62)。第 76 行调用 `deferAnnounceLoad`。
3. `deferAnnounceLoad` [common-theme.js L90](file://static/js/common-theme.js#L90)。第 91 行调用 `waitApi`。
4. `waitApi` [common-theme.js L97](file://static/js/common-theme.js#L97)。第 106 行调用 `tick`。
5. `tick` [common-theme.js L99](file://static/js/common-theme.js#L99)。

```mermaid
flowchart TD
 F0["bootAll · common_theme.js L139"]
 F0 -->|调用 L150| F1["bootAnnouncements · common_theme.js L62"]
 F1 -->|调用 L76| F2["deferAnnounceLoad · common_theme.js L90"]
 F2 -->|调用 L91| F3["waitApi · common_theme.js L97"]
 F3 -->|调用 L106| F4["tick · common_theme.js L99"]
```

**图表来源** [common-theme.js L150](file://static/js/common-theme.js#L150)、[common-theme.js L76](file://static/js/common-theme.js#L76)、[common-theme.js L91](file://static/js/common-theme.js#L91)、[common-theme.js L106](file://static/js/common-theme.js#L106)

- E1 · `close` 在 [common-modal.js L133](file://static/js/common-modal.js#L133) 调用 `unlockScroll`，目标定义见 [common-modal.js L47](file://static/js/common-modal.js#L47)。
- E2 · `onKeydown` 在 [common-modal.js L164](file://static/js/common-modal.js#L164) 调用 `close`，目标定义见 [common-modal.js L123](file://static/js/common-modal.js#L123)。
- E3 · `modal` 在 [common-modal.js L203](file://static/js/common-modal.js#L203) 调用 `lockScroll`，目标定义见 [common-modal.js L40](file://static/js/common-modal.js#L40)。
- E4 · `confirmDialog` 在 [common-modal.js L223](file://static/js/common-modal.js#L223) 调用 `modal`，目标定义见 [common-modal.js L83](file://static/js/common-modal.js#L83)。
- E5 · `current` 在 [common-theme.js L26](file://static/js/common-theme.js#L26) 调用 `current`，目标定义见 [common-theme.js L26](file://static/js/common-theme.js#L26)。
- E6 · `apply` 在 [common-theme.js L27](file://static/js/common-theme.js#L27) 调用 `apply`，目标定义见 [common-theme.js L27](file://static/js/common-theme.js#L27)。
- E7 · `toggle` 在 [common-theme.js L28](file://static/js/common-theme.js#L28) 调用 `toggle`，目标定义见 [common-theme.js L28](file://static/js/common-theme.js#L28)。
- E8 · `getPalette` 在 [common-theme.js L29](file://static/js/common-theme.js#L29) 调用 `getPalette`，目标定义见 [common-theme.js L29](file://static/js/common-theme.js#L29)。
- E9 · `setPalette` 在 [common-theme.js L30](file://static/js/common-theme.js#L30) 调用 `setPalette`，目标定义见 [common-theme.js L30](file://static/js/common-theme.js#L30)。
- E10 · `bootBell` 在 [common-theme.js L35](file://static/js/common-theme.js#L35) 调用 `addCss`，目标定义见 [common-theme.js L52](file://static/js/common-theme.js#L52)。
- E11 · `inject` 在 [common-theme.js L37](file://static/js/common-theme.js#L37) 调用 `boot`，目标定义见 [admin-logs.js L201](file://static/js/admin-logs.js#L201)。
- E12 · `bootAnnouncements` 在 [common-theme.js L76](file://static/js/common-theme.js#L76) 调用 `deferAnnounceLoad`，目标定义见 [common-theme.js L90](file://static/js/common-theme.js#L90)。


**章节来源** [common-theme.js L139](file://static/js/common-theme.js#L139)、[common-modal.js L133](file://static/js/common-modal.js#L133)、[admin-logs.js L201](file://static/js/admin-logs.js#L201)

## 依赖分析

没有可列出的 Go 导入声明。当前按文件类型统计语言，其他语言的包管理器、框架版本和运行时依赖需要另查清单。

### 来自其他分组的调用

- I1 · `rowHTML` 在 [admin-announcements.js L44](file://static/js/admin-announcements.js#L44) 调用 `esc`，目标定义见 [common.js L14](file://static/js/common.js#L14)。
- I2 · `rowHTML` 在 [admin-announcements.js L44](file://static/js/admin-announcements.js#L44) 调用 `esc`，目标定义见 [debug-overlay-render.js L19](file://static/js/debug-overlay-render.js#L19)。
- I3 · `rowHTML` 在 [admin-announcements.js L46](file://static/js/admin-announcements.js#L46) 调用 `esc`，目标定义见 [common.js L14](file://static/js/common.js#L14)。
- I4 · `rowHTML` 在 [admin-announcements.js L46](file://static/js/admin-announcements.js#L46) 调用 `esc`，目标定义见 [debug-overlay-render.js L19](file://static/js/debug-overlay-render.js#L19)。
- I5 · `rowHTML` 在 [admin-announcements.js L48](file://static/js/admin-announcements.js#L48) 调用 `esc`，目标定义见 [common.js L14](file://static/js/common.js#L14)。
- I6 · `rowHTML` 在 [admin-announcements.js L48](file://static/js/admin-announcements.js#L48) 调用 `esc`，目标定义见 [debug-overlay-render.js L19](file://static/js/debug-overlay-render.js#L19)。


**章节来源** [admin-announcements.js L44](file://static/js/admin-announcements.js#L44)、[common.js L14](file://static/js/common.js#L14)、[debug-overlay-render.js L19](file://static/js/debug-overlay-render.js#L19)

## 性能考虑

在本范围发出的调用边中，`esc` 被指向 14 次，定义见 [debug-overlay-render.js L19](file://static/js/debug-overlay-render.js#L19)。这个数字表示静态引用规模，不代表执行频次或耗时。若要调整该实现，先复核这些调用点，再用实际输入测量延迟与分配量。

**章节来源** [debug-overlay-render.js L19](file://static/js/debug-overlay-render.js#L19)

## 结论

[本节为通用指导/总结性内容]

变更前按节点 ID 分别检查调用方和被调方。图中的调用仅表示静态分析的候选关系，同名目标可能有多个。每条边需要独立的调用点，间接路径不能作为直接调用的证明。修改后重新生成并校验文档，再用测试核对关键分支的输入和输出。

**章节来源** [common-modal.js](file://static/js/common-modal.js)、[common-theme.js](file://static/js/common-theme.js)、[common.js](file://static/js/common.js)
