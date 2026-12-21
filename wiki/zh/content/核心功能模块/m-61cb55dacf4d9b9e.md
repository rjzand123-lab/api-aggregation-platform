# `static/js · 2`

<cite>
**本文引用的文件**

- [admin-keys-create.js](file://static/js/admin-keys-create.js)
- [admin-keys-render.js](file://static/js/admin-keys-render.js)
- [admin-keys-settings.js](file://static/js/admin-keys-settings.js)
- [admin-keys-type.js](file://static/js/admin-keys-type.js)
- [admin-keys.js](file://static/js/admin-keys.js)
- [admin-logs-cellzoom.js](file://static/js/admin-logs-cellzoom.js)
- [admin-logs-diag.js](file://static/js/admin-logs-diag.js)
- [admin-logs-filter-form.js](file://static/js/admin-logs-filter-form.js)
- [admin-logs-group.js](file://static/js/admin-logs-group.js)
- [admin-logs-params.js](file://static/js/admin-logs-params.js)
- [admin-logs-payload-core.js](file://static/js/admin-logs-payload-core.js)
- [admin-logs-payload-heavy.js](file://static/js/admin-logs-payload-heavy.js)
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

`static/js · 2` 覆盖 12 个文件，共 1242 行，其中按路径识别的测试文件有 0 个。文件类型分布为 javascript 12 个。图谱记录了 57 个符号定义和 905 条从本范围发出的静态调用边。

状态为待验证。下文的定义与调用均来自工作区静态快照。先按文件表找到符号，再对照箭头和调用行检查实际分支。表格最多列出十二个文件，完整路径清单见模块索引。

**章节来源** [admin-keys-create.js](file://static/js/admin-keys-create.js)、[admin-keys-render.js](file://static/js/admin-keys-render.js)、[admin-keys-settings.js](file://static/js/admin-keys-settings.js)

## 核心组件

| 文件 | 语言与行数 | 定义位置（按源码顺序，最多四处） |
|---|---|---|
| [admin-keys-create.js](file://static/js/admin-keys-create.js) | javascript · 136 | `LevelMaxForUI` [admin-keys-create.js L18](file://static/js/admin-keys-create.js#L18)、`open` [admin-keys-create.js L21](file://static/js/admin-keys-create.js#L21)、`syncTiers` [admin-keys-create.js L68](file://static/js/admin-keys-create.js#L68)、`submit` [admin-keys-create.js L94](file://static/js/admin-keys-create.js#L94) |
| [admin-keys-render.js](file://static/js/admin-keys-render.js) | javascript · 99 | `fmt` [admin-keys-render.js L11](file://static/js/admin-keys-render.js#L11)、`tierMask` [admin-keys-render.js L14](file://static/js/admin-keys-render.js#L14)、`tiersOf` [admin-keys-render.js L20](file://static/js/admin-keys-render.js#L20)、`withExclusive` [admin-keys-render.js L28](file://static/js/admin-keys-render.js#L28) |
| [admin-keys-settings.js](file://static/js/admin-keys-settings.js) | javascript · 104 | `open` [admin-keys-settings.js L25](file://static/js/admin-keys-settings.js#L25)、`renderBody` [admin-keys-settings.js L41](file://static/js/admin-keys-settings.js#L41) |
| [admin-keys-type.js](file://static/js/admin-keys-type.js) | javascript · 153 | `open` [admin-keys-type.js L29](file://static/js/admin-keys-type.js#L29)、`parseOrder` [admin-keys-type.js L44](file://static/js/admin-keys-type.js#L44)、`syncBill` [admin-keys-type.js L90](file://static/js/admin-keys-type.js#L90)、`renderOrder` [admin-keys-type.js L99](file://static/js/admin-keys-type.js#L99) |
| [admin-keys.js](file://static/js/admin-keys.js) | javascript · 116 | `loadKeys` [admin-keys.js L26](file://static/js/admin-keys.js#L26)、`bindRowActions` [admin-keys.js L64](file://static/js/admin-keys.js#L64)、`bindBatch` [admin-keys.js L86](file://static/js/admin-keys.js#L86)、`countSel` [admin-keys.js L87](file://static/js/admin-keys.js#L87) |
| [admin-logs-cellzoom.js](file://static/js/admin-logs-cellzoom.js) | javascript · 46 | `markClipped` [admin-logs-cellzoom.js L10](file://static/js/admin-logs-cellzoom.js#L10)、`bind` [admin-logs-cellzoom.js L21](file://static/js/admin-logs-cellzoom.js#L21)、`refresh` [admin-logs-cellzoom.js L34](file://static/js/admin-logs-cellzoom.js#L34) |
| [admin-logs-diag.js](file://static/js/admin-logs-diag.js) | javascript · 73 | `cell` [admin-logs-diag.js L9](file://static/js/admin-logs-diag.js#L9)、`empty` [admin-logs-diag.js L70](file://static/js/admin-logs-diag.js#L70) |
| [admin-logs-filter-form.js](file://static/js/admin-logs-filter-form.js) | javascript · 110 | `field` [admin-logs-filter-form.js L25](file://static/js/admin-logs-filter-form.js#L25)、`selectHtml` [admin-logs-filter-form.js L29](file://static/js/admin-logs-filter-form.js#L29)、`html` [admin-logs-filter-form.js L36](file://static/js/admin-logs-filter-form.js#L36)、`read` [admin-logs-filter-form.js L69](file://static/js/admin-logs-filter-form.js#L69) |
| [admin-logs-group.js](file://static/js/admin-logs-group.js) | javascript · 100 | `errCell` [admin-logs-group.js L18](file://static/js/admin-logs-group.js#L18)、`payloadCell` [admin-logs-group.js L28](file://static/js/admin-logs-group.js#L28)、`renderMerged` [admin-logs-group.js L35](file://static/js/admin-logs-group.js#L35) |
| [admin-logs-params.js](file://static/js/admin-logs-params.js) | javascript · 73 | `parse` [admin-logs-params.js L32](file://static/js/admin-logs-params.js#L32)、`pretty` [admin-logs-params.js L48](file://static/js/admin-logs-params.js#L48)、`cell` [admin-logs-params.js L60](file://static/js/admin-logs-params.js#L60) |
| [admin-logs-payload-core.js](file://static/js/admin-logs-payload-core.js) | javascript · 92 | `sizeOf` [admin-logs-payload-core.js L35](file://static/js/admin-logs-payload-core.js#L35)、`msgBlock` [admin-logs-payload-core.js L41](file://static/js/admin-logs-payload-core.js#L41)、`prettify` [admin-logs-payload-core.js L54](file://static/js/admin-logs-payload-core.js#L54)、`clip` [admin-logs-payload-core.js L60](file://static/js/admin-logs-payload-core.js#L60) |
| [admin-logs-payload-heavy.js](file://static/js/admin-logs-payload-heavy.js) | javascript · 140 | `core` [admin-logs-payload-heavy.js L21](file://static/js/admin-logs-payload-heavy.js#L21)、`esc` [admin-logs-payload-heavy.js L22](file://static/js/admin-logs-payload-heavy.js#L22)、`PRE` [admin-logs-payload-heavy.js L23](file://static/js/admin-logs-payload-heavy.js#L23)、`bodyLen` [admin-logs-payload-heavy.js L33](file://static/js/admin-logs-payload-heavy.js#L33) |


**章节来源** [admin-keys-create.js](file://static/js/admin-keys-create.js)、[admin-keys-render.js](file://static/js/admin-keys-render.js)、[admin-keys-settings.js](file://static/js/admin-keys-settings.js)

## 架构总览

```mermaid
flowchart LR
 N1["open · admin_keys_create.js L21"]
 N2["LevelMaxForUI · admin_keys_create.js L18"]
 N1 -->|L23| N2
 N3["syncTiers · admin_keys_create.js L68"]
 N4["find · admin_sources_actions.js L92"]
 N3 -->|L85| N4
 N5["submit · admin_keys_create.js L94"]
 N6["read · admin_logs_filter_form.js L69"]
 N5 -->|L106| N6
 N7["showCreated · admin_keys_create.js L120"]
 N8["modal · common_modal.js L83"]
 N7 -->|L122| N8
 N9["withExclusive · admin_keys_render.js L28"]
 N10["tiersOf · admin_keys_render.js L20"]
 N9 -->|L29| N10
 N11["typeCell · admin_keys_render.js L37"]
 N12["tierMask · admin_keys_render.js L14"]
 N11 -->|L39| N12
 N13["row · admin_keys_render.js L68"]
 N14["T · admin_moderation_record_modal.js L21"]
 N13 -->|L72| N14
 N15["open · admin_keys_settings.js L25"]
 N16["modal · common.js L188"]
 N15 -->|L28| N16
```

**图表来源** [admin-keys-create.js L23](file://static/js/admin-keys-create.js#L23)、[admin-keys-create.js L85](file://static/js/admin-keys-create.js#L85)、[admin-keys-create.js L106](file://static/js/admin-keys-create.js#L106)、[admin-keys-create.js L122](file://static/js/admin-keys-create.js#L122)、[admin-keys-render.js L29](file://static/js/admin-keys-render.js#L29)、[admin-keys-render.js L39](file://static/js/admin-keys-render.js#L39)、[admin-keys-render.js L72](file://static/js/admin-keys-render.js#L72)、[admin-keys-settings.js L28](file://static/js/admin-keys-settings.js#L28)


**章节来源** [admin-keys-create.js L23](file://static/js/admin-keys-create.js#L23)、[admin-keys-render.js L29](file://static/js/admin-keys-render.js#L29)、[admin-keys-settings.js L28](file://static/js/admin-keys-settings.js#L28)

## 详细分析

从本组文件可追踪到 27 个其他分组，另有 384 条来自其他分组的调用边。分组是浏览目录，跨组调用可能发生在同一个语言包内。




### 调用路径与分支

箭头表示静态调用。分支条件、循环是否有元素以及提前返回都会影响实际执行路径。

#### 从 `bindRowActions` 到 `countSel`

1. `bindRowActions` [admin-keys.js L64](file://static/js/admin-keys.js#L64)。第 79 行调用 `loadKeys`。
2. `loadKeys` [admin-keys.js L26](file://static/js/admin-keys.js#L26)。第 50 行调用 `bindBatch`。
3. `bindBatch` [admin-keys.js L86](file://static/js/admin-keys.js#L86)。第 99 行调用 `updBatch`。
4. `updBatch` [admin-keys.js L88](file://static/js/admin-keys.js#L88)。第 89 行调用 `countSel`。
5. `countSel` [admin-keys.js L87](file://static/js/admin-keys.js#L87)。
- **变更影响** 若调整 `loadKeys`，还需检查 `go` 在 [admin-keys.js L106](file://static/js/admin-keys.js#L106) 的调用。

```mermaid
flowchart TD
 F0["bindRowActions · admin_keys.js L64"]
 F0 -->|调用 L79| F1["loadKeys · admin_keys.js L26"]
 F1 -->|调用 L50| F2["bindBatch · admin_keys.js L86"]
 F2 -->|调用 L99| F3["updBatch · admin_keys.js L88"]
 F3 -->|调用 L89| F4["countSel · admin_keys.js L87"]
```

**图表来源** [admin-keys.js L79](file://static/js/admin-keys.js#L79)、[admin-keys.js L50](file://static/js/admin-keys.js#L50)、[admin-keys.js L99](file://static/js/admin-keys.js#L99)、[admin-keys.js L89](file://static/js/admin-keys.js#L89)

- E1 · `open` 在 [admin-keys-create.js L23](file://static/js/admin-keys-create.js#L23) 调用 `LevelMaxForUI`，目标定义见 [admin-keys-create.js L18](file://static/js/admin-keys-create.js#L18)。
- E2 · `syncTiers` 在 [admin-keys-create.js L85](file://static/js/admin-keys-create.js#L85) 调用 `find`，目标定义见 [admin-sources-actions.js L92](file://static/js/admin-sources-actions.js#L92)。
- E3 · `submit` 在 [admin-keys-create.js L106](file://static/js/admin-keys-create.js#L106) 调用 `read`，目标定义见 [admin-logs-filter-form.js L69](file://static/js/admin-logs-filter-form.js#L69)。
- E4 · `showCreated` 在 [admin-keys-create.js L122](file://static/js/admin-keys-create.js#L122) 调用 `modal`，目标定义见 [common-modal.js L83](file://static/js/common-modal.js#L83)。
- E5 · `withExclusive` 在 [admin-keys-render.js L29](file://static/js/admin-keys-render.js#L29) 调用 `tiersOf`，目标定义见 [admin-keys-render.js L20](file://static/js/admin-keys-render.js#L20)。
- E6 · `typeCell` 在 [admin-keys-render.js L39](file://static/js/admin-keys-render.js#L39) 调用 `tierMask`，目标定义见 [admin-keys-render.js L14](file://static/js/admin-keys-render.js#L14)。
- E7 · `row` 在 [admin-keys-render.js L72](file://static/js/admin-keys-render.js#L72) 调用 `T`，目标定义见 [admin-moderation-record-modal.js L21](file://static/js/admin-moderation-record-modal.js#L21)。
- E8 · `open` 在 [admin-keys-settings.js L28](file://static/js/admin-keys-settings.js#L28) 调用 `modal`，目标定义见 [common.js L188](file://static/js/common.js#L188)。
- E9 · `renderBody` 在 [admin-keys-settings.js L76](file://static/js/admin-keys-settings.js#L76) 调用 `open`，目标定义见 [admin-keys-settings.js L25](file://static/js/admin-keys-settings.js#L25)。
- E10 · `open` 在 [admin-keys-type.js L50](file://static/js/admin-keys-type.js#L50) 调用 `parseOrder`，目标定义见 [admin-keys-type.js L44](file://static/js/admin-keys-type.js#L44)。
- E11 · `syncBill` 在 [admin-keys-type.js L91](file://static/js/admin-keys-type.js#L91) 调用 `toggle`，目标定义见 [admin-content.js L147](file://static/js/admin-content.js#L147)。
- E12 · `renderOrder` 在 [admin-keys-type.js L114](file://static/js/admin-keys-type.js#L114) 调用 `renderOrder`，目标定义见 [admin-keys-type.js L99](file://static/js/admin-keys-type.js#L99)。


**章节来源** [admin-keys.js L64](file://static/js/admin-keys.js#L64)、[admin-keys-create.js L23](file://static/js/admin-keys-create.js#L23)、[admin-sources-actions.js L92](file://static/js/admin-sources-actions.js#L92)

## 依赖分析

没有可列出的 Go 导入声明。当前按文件类型统计语言，其他语言的包管理器、框架版本和运行时依赖需要另查清单。

### 来自其他分组的调用

- I1 · `statusOf` 在 [admin-announcements.js L32](file://static/js/admin-announcements.js#L32) 调用 `parse`，目标定义见 [admin-logs-params.js L32](file://static/js/admin-logs-params.js#L32)。
- I2 · `statusOf` 在 [admin-announcements.js L33](file://static/js/admin-announcements.js#L33) 调用 `parse`，目标定义见 [admin-logs-params.js L32](file://static/js/admin-logs-params.js#L32)。
- I3 · `rowHTML` 在 [admin-announcements.js L44](file://static/js/admin-announcements.js#L44) 调用 `esc`，目标定义见 [admin-logs-payload-heavy.js L22](file://static/js/admin-logs-payload-heavy.js#L22)。
- I4 · `rowHTML` 在 [admin-announcements.js L46](file://static/js/admin-announcements.js#L46) 调用 `esc`，目标定义见 [admin-logs-payload-heavy.js L22](file://static/js/admin-logs-payload-heavy.js#L22)。
- I5 · `rowHTML` 在 [admin-announcements.js L48](file://static/js/admin-announcements.js#L48) 调用 `esc`，目标定义见 [admin-logs-payload-heavy.js L22](file://static/js/admin-logs-payload-heavy.js#L22)。
- I6 · `rowHTML` 在 [admin-announcements.js L49](file://static/js/admin-announcements.js#L49) 调用 `esc`，目标定义见 [admin-logs-payload-heavy.js L22](file://static/js/admin-logs-payload-heavy.js#L22)。


**章节来源** [admin-announcements.js L32](file://static/js/admin-announcements.js#L32)、[admin-logs-params.js L32](file://static/js/admin-logs-params.js#L32)、[admin-logs-payload-heavy.js L22](file://static/js/admin-logs-payload-heavy.js#L22)

## 性能考虑

在本范围发出的调用边中，`T` 被指向 27 次，定义见 [admin-moderation-record-modal.js L21](file://static/js/admin-moderation-record-modal.js#L21)。这个数字表示静态引用规模，不代表执行频次或耗时。若要调整该实现，先复核这些调用点，再用实际输入测量延迟与分配量。

**章节来源** [admin-moderation-record-modal.js L21](file://static/js/admin-moderation-record-modal.js#L21)

## 结论

[本节为通用指导/总结性内容]

变更前按节点 ID 分别检查调用方和被调方。图中的调用仅表示静态分析的候选关系，同名目标可能有多个。每条边需要独立的调用点，间接路径不能作为直接调用的证明。修改后重新生成并校验文档，再用测试核对关键分支的输入和输出。

**章节来源** [admin-keys-create.js](file://static/js/admin-keys-create.js)、[admin-keys-render.js](file://static/js/admin-keys-render.js)、[admin-keys-settings.js](file://static/js/admin-keys-settings.js)
