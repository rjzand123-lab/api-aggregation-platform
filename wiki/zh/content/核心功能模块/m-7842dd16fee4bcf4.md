# `static/selfuse`

<cite>
**本文引用的文件**

- [admin-settings-routing.js](file://static/selfuse/admin-settings-routing.js)
- [index.html](file://static/selfuse/index.html)
- [sidebar-data.js](file://static/selfuse/sidebar-data.js)
- [user-overview-shard-stub.js](file://static/selfuse/user-overview-shard-stub.js)
- [user-overview.js](file://static/selfuse/user-overview.js)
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

`static/selfuse` 覆盖 5 个文件，共 593 行，其中按路径识别的测试文件有 0 个。文件类型分布为 html 1 个、javascript 4 个。图谱记录了 9 个符号定义和 21 条从本范围发出的静态调用边。

状态为待验证。下文的定义与调用均来自工作区静态快照。先按文件表找到符号，再对照箭头和调用行检查实际分支。表格最多列出十二个文件，完整路径清单见模块索引。

**章节来源** [admin-settings-routing.js](file://static/selfuse/admin-settings-routing.js)、[index.html](file://static/selfuse/index.html)、[sidebar-data.js](file://static/selfuse/sidebar-data.js)

## 核心组件

| 文件 | 语言与行数 | 定义位置（按源码顺序，最多四处） |
|---|---|---|
| [admin-settings-routing.js](file://static/selfuse/admin-settings-routing.js) | javascript · 147 | `bareBadge` [admin-settings-routing.js L14](file://static/selfuse/admin-settings-routing.js#L14)、`card` [admin-settings-routing.js L23](file://static/selfuse/admin-settings-routing.js#L23)、`mount` [admin-settings-routing.js L97](file://static/selfuse/admin-settings-routing.js#L97)、`save` [admin-settings-routing.js L108](file://static/selfuse/admin-settings-routing.js#L108) |
| [index.html](file://static/selfuse/index.html) | html · 170 | 未抽取到符号，按文件查看 |
| [sidebar-data.js](file://static/selfuse/sidebar-data.js) | javascript · 76 | `norm` [sidebar-data.js L65](file://static/selfuse/sidebar-data.js#L65) |
| [user-overview-shard-stub.js](file://static/selfuse/user-overview-shard-stub.js) | javascript · 26 | 未抽取到符号，按文件查看 |
| [user-overview.js](file://static/selfuse/user-overview.js) | javascript · 174 | `fmt` [user-overview.js L28](file://static/selfuse/user-overview.js#L28)、`kpi` [user-overview.js L36](file://static/selfuse/user-overview.js#L36)、`copy` [user-overview.js L96](file://static/selfuse/user-overview.js#L96)、`draw` [user-overview.js L155](file://static/selfuse/user-overview.js#L155) |


**章节来源** [admin-settings-routing.js](file://static/selfuse/admin-settings-routing.js)、[index.html](file://static/selfuse/index.html)、[sidebar-data.js](file://static/selfuse/sidebar-data.js)

## 架构总览

```mermaid
flowchart LR
 N1["card · admin_settings_routing.js L23"]
 N2["bareBadge · admin_settings_routing.js L14"]
 N1 -->|L33| N2
 N3["save · admin_settings_routing.js L108"]
 N4["call · admin_tickets.js L83"]
 N3 -->|L112| N4
 N5["mount · admin_settings_routing.js L97"]
 N5 -->|L128| N3
 N6["copy · user_overview.js L96"]
 N7["copyText · common.js L36"]
 N6 -->|L97| N7
 N8["draw · user_overview.js L155"]
 N9["area · chart_area.js L25"]
 N8 -->|L158| N9
 N10["call · admin_user_grant_actions.js L41"]
 N3 -->|L112| N10
 N11["call · api.js L138"]
 N3 -->|L112| N11
 N12["call · source_modal_relay.js L61"]
 N3 -->|L112| N12
```

**图表来源** [admin-settings-routing.js L33](file://static/selfuse/admin-settings-routing.js#L33)、[admin-settings-routing.js L112](file://static/selfuse/admin-settings-routing.js#L112)、[admin-settings-routing.js L128](file://static/selfuse/admin-settings-routing.js#L128)、[user-overview.js L97](file://static/selfuse/user-overview.js#L97)、[user-overview.js L158](file://static/selfuse/user-overview.js#L158)、[admin-settings-routing.js L112](file://static/selfuse/admin-settings-routing.js#L112)、[admin-settings-routing.js L112](file://static/selfuse/admin-settings-routing.js#L112)、[admin-settings-routing.js L112](file://static/selfuse/admin-settings-routing.js#L112)


**章节来源** [admin-settings-routing.js L33](file://static/selfuse/admin-settings-routing.js#L33)、[user-overview.js L97](file://static/selfuse/user-overview.js#L97)

## 详细分析

从本组文件可追踪到 7 个其他分组，另有 60 条来自其他分组的调用边。分组是浏览目录，跨组调用可能发生在同一个语言包内。




### 调用路径与分支

箭头表示静态调用。分支条件、循环是否有元素以及提前返回都会影响实际执行路径。

#### 从 `copy` 到 `copyText`

1. `copy` [user-overview.js L96](file://static/selfuse/user-overview.js#L96)。第 97 行调用 `copyText`。
2. `copyText` [common.js L36](file://static/js/common.js#L36)。目标定义位于本组之外。

```mermaid
flowchart TD
 F0["copy · user_overview.js L96"]
 F0 -->|调用 L97| F1["copyText · common.js L36"]
```

**图表来源** [user-overview.js L97](file://static/selfuse/user-overview.js#L97)

- E1 · `card` 在 [admin-settings-routing.js L33](file://static/selfuse/admin-settings-routing.js#L33) 调用 `bareBadge`，目标定义见 [admin-settings-routing.js L14](file://static/selfuse/admin-settings-routing.js#L14)。
- E2 · `save` 在 [admin-settings-routing.js L112](file://static/selfuse/admin-settings-routing.js#L112) 调用 `call`，目标定义见 [admin-tickets.js L83](file://static/js/admin-tickets.js#L83)。
- E3 · `mount` 在 [admin-settings-routing.js L128](file://static/selfuse/admin-settings-routing.js#L128) 调用 `save`，目标定义见 [admin-settings-routing.js L108](file://static/selfuse/admin-settings-routing.js#L108)。
- E4 · `copy` 在 [user-overview.js L97](file://static/selfuse/user-overview.js#L97) 调用 `copyText`，目标定义见 [common.js L36](file://static/js/common.js#L36)。
- E5 · `draw` 在 [user-overview.js L158](file://static/selfuse/user-overview.js#L158) 调用 `area`，目标定义见 [chart-area.js L25](file://static/js/chart-area.js#L25)。
- E6 · `save` 在 [admin-settings-routing.js L112](file://static/selfuse/admin-settings-routing.js#L112) 调用 `call`，目标定义见 [admin-user-grant-actions.js L41](file://static/js/admin-user-grant-actions.js#L41)。
- E7 · `save` 在 [admin-settings-routing.js L112](file://static/selfuse/admin-settings-routing.js#L112) 调用 `call`，目标定义见 [api.js L138](file://static/js/api.js#L138)。
- E8 · `save` 在 [admin-settings-routing.js L112](file://static/selfuse/admin-settings-routing.js#L112) 调用 `call`，目标定义见 [source-modal-relay.js L61](file://static/js/source-modal-relay.js#L61)。
- E9 · `save` 在 [admin-settings-routing.js L112](file://static/selfuse/admin-settings-routing.js#L112) 调用 `call`，目标定义见 [source-modal-resource.js L79](file://static/js/source-modal-resource.js#L79)。
- E10 · `save` 在 [admin-settings-routing.js L118](file://static/selfuse/admin-settings-routing.js#L118) 调用 `flash`，目标定义见 [common.js L57](file://static/js/common.js#L57)。
- E11 · `save` 在 [admin-settings-routing.js L118](file://static/selfuse/admin-settings-routing.js#L118) 调用 `flash`，目标定义见 [home-selfuse.js L36](file://static/js/home-selfuse.js#L36)。
- E12 · `save` 在 [admin-settings-routing.js L118](file://static/selfuse/admin-settings-routing.js#L118) 调用 `flash`，目标定义见 [home.js L43](file://static/js/home.js#L43)。


**章节来源** [user-overview.js L96](file://static/selfuse/user-overview.js#L96)、[common.js L36](file://static/js/common.js#L36)、[admin-settings-routing.js L33](file://static/selfuse/admin-settings-routing.js#L33)

## 依赖分析

没有可列出的 Go 导入声明。当前按文件类型统计语言，其他语言的包管理器、框架版本和运行时依赖需要另查清单。

### 来自其他分组的调用

- I1 · `umTipHtml` 在 [admin-dashboard-charts.js L39](file://static/js/admin-dashboard-charts.js#L39) 调用 `fmt`，目标定义见 [user-overview.js L28](file://static/selfuse/user-overview.js#L28)。
- I2 · `mount` 在 [admin-dashboard-charts.js L153](file://static/js/admin-dashboard-charts.js#L153) 调用 `fmt`，目标定义见 [user-overview.js L28](file://static/selfuse/user-overview.js#L28)。
- I3 · `load` 在 [admin-dashboard.js L67](file://static/js/admin-dashboard.js#L67) 调用 `mount`，目标定义见 [admin-settings-routing.js L97](file://static/selfuse/admin-settings-routing.js#L97)。
- I4 · `load` 在 [admin-dashboard.js L73](file://static/js/admin-dashboard.js#L73) 调用 `draw`，目标定义见 [user-overview.js L155](file://static/selfuse/user-overview.js#L155)。
- I5 · `renderMerged` 在 [admin-logs-group.js L44](file://static/js/admin-logs-group.js#L44) 调用 `fmt`，目标定义见 [user-overview.js L28](file://static/selfuse/user-overview.js#L28)。
- I6 · `renderMerged` 在 [admin-logs-group.js L46](file://static/js/admin-logs-group.js#L46) 调用 `fmt`，目标定义见 [user-overview.js L28](file://static/selfuse/user-overview.js#L28)。


**章节来源** [admin-dashboard-charts.js L39](file://static/js/admin-dashboard-charts.js#L39)、[user-overview.js L28](file://static/selfuse/user-overview.js#L28)、[admin-dashboard.js L67](file://static/js/admin-dashboard.js#L67)

## 性能考虑

在本范围发出的调用边中，`save` 被指向 4 次，定义见 [admin-settings-routing.js L108](file://static/selfuse/admin-settings-routing.js#L108)。这个数字表示静态引用规模，不代表执行频次或耗时。若要调整该实现，先复核这些调用点，再用实际输入测量延迟与分配量。

**章节来源** [admin-settings-routing.js L108](file://static/selfuse/admin-settings-routing.js#L108)

## 结论

[本节为通用指导/总结性内容]

变更前按节点 ID 分别检查调用方和被调方。图中的调用仅表示静态分析的候选关系，同名目标可能有多个。每条边需要独立的调用点，间接路径不能作为直接调用的证明。修改后重新生成并校验文档，再用测试核对关键分支的输入和输出。

**章节来源** [admin-settings-routing.js](file://static/selfuse/admin-settings-routing.js)、[index.html](file://static/selfuse/index.html)、[sidebar-data.js](file://static/selfuse/sidebar-data.js)
