# `internal/app · 11`

<cite>
**本文引用的文件**

- [doubao_body_prompt.go](file://internal/app/doubao_body_prompt.go)
- [doubao_catalog.go](file://internal/app/doubao_catalog.go)
- [doubao_catalog_fetch.go](file://internal/app/doubao_catalog_fetch.go)
- [doubao_cookie.go](file://internal/app/doubao_cookie.go)
- [doubao_credits.go](file://internal/app/doubao_credits.go)
- [doubao_frame.go](file://internal/app/doubao_frame.go)
- [doubao_normalize.go](file://internal/app/doubao_normalize.go)
- [doubao_pipe.go](file://internal/app/doubao_pipe.go)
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

`internal/app · 11` 覆盖 12 个文件，共 1828 行，其中按路径识别的测试文件有 4 个。文件类型分布为 go 12 个。图谱记录了 70 个符号定义和 144 条从本范围发出的静态调用边。

状态为待验证。下文的定义与调用均来自工作区静态快照。先按文件表找到符号，再对照箭头和调用行检查实际分支。表格最多列出十二个文件，完整路径清单见模块索引。

**章节来源** [doubao_body_prompt.go](file://internal/app/doubao_body_prompt.go)、[doubao_body_test.go](file://internal/app/doubao_body_test.go)、[doubao_catalog.go](file://internal/app/doubao_catalog.go)

## 核心组件

### 文件自述（首行摘录）

- [doubao_body_prompt.go L1](file://internal/app/doubao_body_prompt.go#L1) · `豆包：OpenAI messages → 单段文本 prompt 的压平（从 doubao_body.go 拆出）。`
- [doubao_catalog.go L1](file://internal/app/doubao_catalog.go#L1) · `豆包：模型候选清单（model_item_key）。兜底静态表，真值由 DoubaoFetchCatalog 从上游拉。`
- [doubao_catalog_fetch.go L1](file://internal/app/doubao_catalog_fetch.go#L1) · `豆包：登录后真拉模型清单（brief_list）。`
- [doubao_cookie.go L1](file://internal/app/doubao_cookie.go#L1) · `豆包协议：cookie 与会话身份的工具函数（从 doubao.go 拆出）。`
- [doubao_frame.go L1](file://internal/app/doubao_frame.go#L1) · `豆包：字节跳动三行帧的切帧解析（从 doubao_stream.go 拆出）。`
- [doubao_normalize.go L1](file://internal/app/doubao_normalize.go#L1) · `豆包：非流式响应归一（上游恒为帧流，非流式必须自己聚合）。`

| 文件 | 语言与行数 | 定义位置（按源码顺序，最多四处） |
|---|---|---|
| [doubao_body_prompt.go](file://internal/app/doubao_body_prompt.go) | go · 117 | `doubaoFlattenMessages` [doubao_body_prompt.go L15](file://internal/app/doubao_body_prompt.go#L15)、`doubaoMessageText` [doubao_body_prompt.go L61](file://internal/app/doubao_body_prompt.go#L61)、`doubaoToolCallsText` [doubao_body_prompt.go L85](file://internal/app/doubao_body_prompt.go#L85)、`asSlice` [doubao_body_prompt.go L114](file://internal/app/doubao_body_prompt.go#L114) |
| [doubao_body_test.go](file://internal/app/doubao_body_test.go)（测试） | go · 176 | `TestDoubaoBody_ModelAndEffortWrittenThrice` [doubao_body_test.go L13](file://internal/app/doubao_body_test.go#L13)、`TestDoubaoBody_TaskModelShape` [doubao_body_test.go L43](file://internal/app/doubao_body_test.go#L43)、`TestDoubaoBody_PersonDeepSeekTaskShape` [doubao_body_test.go L67](file://internal/app/doubao_body_test.go#L67)、`TestDoubaoBody_ExtDoubleEncoded` [doubao_body_test.go L88](file://internal/app/doubao_body_test.go#L88) |
| [doubao_catalog.go](file://internal/app/doubao_catalog.go) | go · 55 | `DoubaoCatalogModels` [doubao_catalog.go L22](file://internal/app/doubao_catalog.go#L22)、`DoubaoDefaultEffort` [doubao_catalog.go L48](file://internal/app/doubao_catalog.go#L48) |
| [doubao_catalog_fetch.go](file://internal/app/doubao_catalog_fetch.go) | go · 255 | `DoubaoFetchCatalog` [doubao_catalog_fetch.go L24](file://internal/app/doubao_catalog_fetch.go#L24)、`doubaoBuildBriefURL` [doubao_catalog_fetch.go L53](file://internal/app/doubao_catalog_fetch.go#L53)、`doubaoBriefHeaders` [doubao_catalog_fetch.go L58](file://internal/app/doubao_catalog_fetch.go#L58)、`doubaoParseCatalog` [doubao_catalog_fetch.go L73](file://internal/app/doubao_catalog_fetch.go#L73) |
| [doubao_catalog_fetch_test.go](file://internal/app/doubao_catalog_fetch_test.go)（测试） | go · 39 | `TestDoubaoParseCatalog_FiltersAndDedupes` [doubao_catalog_fetch_test.go L17](file://internal/app/doubao_catalog_fetch_test.go#L17)、`TestDoubaoParseCatalog_EmptyIsEmpty` [doubao_catalog_fetch_test.go L34](file://internal/app/doubao_catalog_fetch_test.go#L34) |
| [doubao_catalog_test.go](file://internal/app/doubao_catalog_test.go)（测试） | go · 93 | `TestDoubaoCatalogModels_ValidKeys` [doubao_catalog_test.go L12](file://internal/app/doubao_catalog_test.go#L12)、`TestDoubaoCatalogModels_TaskModeMatchesBody` [doubao_catalog_test.go L48](file://internal/app/doubao_catalog_test.go#L48)、`TestDoubaoCredentialError_Messages` [doubao_catalog_test.go L58](file://internal/app/doubao_catalog_test.go#L58)、`TestDoubaoDefaultEffort_FromCatalog` [doubao_catalog_test.go L71](file://internal/app/doubao_catalog_test.go#L71) |
| [doubao_cookie.go](file://internal/app/doubao_cookie.go) | go · 169 | `doubaoDeviceParams` [doubao_cookie.go L44](file://internal/app/doubao_cookie.go#L44)、`doubaoDeviceID` [doubao_cookie.go L58](file://internal/app/doubao_cookie.go#L58)、`larkWebDeviceID` [doubao_cookie.go L71](file://internal/app/doubao_cookie.go#L71)、`doubaoDerivedID` [doubao_cookie.go L92](file://internal/app/doubao_cookie.go#L92) |
| [doubao_credits.go](file://internal/app/doubao_credits.go) | go · 383 | `DoubaoFetchCredits` [doubao_credits.go L24](file://internal/app/doubao_credits.go#L24)、`doubaoParseCreditBody` [doubao_credits.go L40](file://internal/app/doubao_credits.go#L40)、`doubaoCreditText` [doubao_credits.go L72](file://internal/app/doubao_credits.go#L72)、`DoubaoFetchQuota` [doubao_credits.go L87](file://internal/app/doubao_credits.go#L87) |
| [doubao_credits_test.go](file://internal/app/doubao_credits_test.go)（测试） | go · 221 | `TestDoubaoParseCreditBody` [doubao_credits_test.go L16](file://internal/app/doubao_credits_test.go#L16)、`TestDoubaoParseCreditBody_ErrorCode` [doubao_credits_test.go L33](file://internal/app/doubao_credits_test.go#L33)、`TestDoubaoTagMultiplier` [doubao_credits_test.go L44](file://internal/app/doubao_credits_test.go#L44)、`TestDoubaoThinkOff` [doubao_credits_test.go L61](file://internal/app/doubao_credits_test.go#L61) |
| [doubao_frame.go](file://internal/app/doubao_frame.go) | go · 83 | `doubaoParseFrames` [doubao_frame.go L25](file://internal/app/doubao_frame.go#L25)、`doubaoFrameBoundary` [doubao_frame.go L75](file://internal/app/doubao_frame.go#L75) |
| [doubao_normalize.go](file://internal/app/doubao_normalize.go) | go · 133 | `DoubaoCompletionFromFrames` [doubao_normalize.go L19](file://internal/app/doubao_normalize.go#L19)、`doubaoErrorBody` [doubao_normalize.go L110](file://internal/app/doubao_normalize.go#L110) |
| [doubao_pipe.go](file://internal/app/doubao_pipe.go) | go · 104 | `pipeDoubaoStream` [doubao_pipe.go L13](file://internal/app/doubao_pipe.go#L13)、`writeConvFrames` [doubao_pipe.go L95](file://internal/app/doubao_pipe.go#L95) |


**章节来源** [doubao_body_prompt.go L1](file://internal/app/doubao_body_prompt.go#L1)、[doubao_catalog.go L1](file://internal/app/doubao_catalog.go#L1)、[doubao_catalog_fetch.go L1](file://internal/app/doubao_catalog_fetch.go#L1)

## 架构总览

```mermaid
flowchart LR
 N1["doubaoFlattenMessages · doubao_body_prompt.go L15"]
 N2["strOf · tiers.go L153"]
 N1 -->|L22| N2
 N3["DoubaoDefaultEffort · doubao_catalog.go L48"]
 N4["DoubaoCatalogModels · doubao_catalog.go L22"]
 N3 -->|L49| N4
 N5["DoubaoFetchCatalog · doubao_catalog_fetch.go L24"]
 N6["doubaoFetchCatalogFromPage · doubao_catalog_fetch.go L193"]
 N5 -->|L28| N6
 N7["doubaoBuildBriefURL · doubao_catalog_fetch.go L53"]
 N8["doubaoBuildQueryURL · doubao.go L122"]
 N7 -->|L54| N8
 N9["doubaoBriefHeaders · doubao_catalog_fetch.go L58"]
 N10["doubaoHeaders · doubao.go L151"]
 N9 -->|L59| N10
 N11["doubaoParseCatalog · doubao_catalog_fetch.go L73"]
 N12["intOf · tiers.go L132"]
 N11 -->|L103| N12
 N13["doubaoBriefHTTPError · doubao_catalog_fetch.go L122"]
 N14["doubaoBriefCodeText · doubao_catalog_fetch.go L133"]
 N13 -->|L126| N14
 N15["doubaoTagMultiplier · doubao_catalog_fetch.go L150"]
 N16["parseDoubaoMultiplier · doubao_catalog_fetch.go L170"]
 N15 -->|L160| N16
```

**图表来源** [doubao_body_prompt.go L22](file://internal/app/doubao_body_prompt.go#L22)、[doubao_catalog.go L49](file://internal/app/doubao_catalog.go#L49)、[doubao_catalog_fetch.go L28](file://internal/app/doubao_catalog_fetch.go#L28)、[doubao_catalog_fetch.go L54](file://internal/app/doubao_catalog_fetch.go#L54)、[doubao_catalog_fetch.go L59](file://internal/app/doubao_catalog_fetch.go#L59)、[doubao_catalog_fetch.go L103](file://internal/app/doubao_catalog_fetch.go#L103)、[doubao_catalog_fetch.go L126](file://internal/app/doubao_catalog_fetch.go#L126)、[doubao_catalog_fetch.go L160](file://internal/app/doubao_catalog_fetch.go#L160)


**章节来源** [doubao_body_prompt.go L22](file://internal/app/doubao_body_prompt.go#L22)、[doubao_catalog.go L49](file://internal/app/doubao_catalog.go#L49)、[doubao_catalog_fetch.go L28](file://internal/app/doubao_catalog_fetch.go#L28)

## 详细分析

从本组文件可追踪到 10 个其他分组，另有 32 条来自其他分组的调用边。分组是浏览目录，跨组调用可能发生在同一个语言包内。




### 调用路径与分支

箭头表示静态调用。分支条件、循环是否有元素以及提前返回都会影响实际执行路径。

#### 从 `DoubaoFetchCatalog` 到 `parseDoubaoMultiplier`

1. `DoubaoFetchCatalog` [doubao_catalog_fetch.go L24](file://internal/app/doubao_catalog_fetch.go#L24)。接收者 `*App`。签名 `func(cred *DoubaoCredential) ([]DoubaoCatalogItem, string, error)`。调用见 `items, err := a.doubaoFetchCatalogFromPage(cred)`。局部判断 `cred == nil` [doubao_catalog_fetch.go L25](file://internal/app/doubao_catalog_fetch.go#L25)，成立时执行 `return nil, "", errDoubaoNoCred` [doubao_catalog_fetch.go L26](file://internal/app/doubao_catalog_fetch.go#L26)。
2. `doubaoFetchCatalogFromPage` [doubao_catalog_fetch.go L193](file://internal/app/doubao_catalog_fetch.go#L193)。接收者 `*App`。签名 `func(cred *DoubaoCredential) ([]DoubaoCatalogItem, error)`。调用见 `return doubaoParseCatalog(raw)`。局部判断 `res.Err != nil` [doubao_catalog_fetch.go L201](file://internal/app/doubao_catalog_fetch.go#L201)，成立时执行 `return nil, res.Err` [doubao_catalog_fetch.go L202](file://internal/app/doubao_catalog_fetch.go#L202)。
3. `doubaoParseCatalog` [doubao_catalog_fetch.go L73](file://internal/app/doubao_catalog_fetch.go#L73)。签名 `func(raw []byte) ([]DoubaoCatalogItem, error)`。遍历 `root.Data.EntryList` 时 [doubao_catalog_fetch.go L91](file://internal/app/doubao_catalog_fetch.go#L91)，遍历 `e.Conf.Menu.Items` 时 [doubao_catalog_fetch.go L95](file://internal/app/doubao_catalog_fetch.go#L95)。调用 `doubaoTagMultiplier`。局部判断 `err != nil` [doubao_catalog_fetch.go L86](file://internal/app/doubao_catalog_fetch.go#L86)，成立时执行 `return nil, err` [doubao_catalog_fetch.go L87](file://internal/app/doubao_catalog_fetch.go#L87)。
4. `doubaoTagMultiplier` [doubao_catalog_fetch.go L150](file://internal/app/doubao_catalog_fetch.go#L150)。签名 `func(v any) *float64`。遍历 `list` 时 [doubao_catalog_fetch.go L155](file://internal/app/doubao_catalog_fetch.go#L155)。调用 `parseDoubaoMultiplier`。局部判断 `!ok` [doubao_catalog_fetch.go L152](file://internal/app/doubao_catalog_fetch.go#L152)，成立时执行 `return nil` [doubao_catalog_fetch.go L153](file://internal/app/doubao_catalog_fetch.go#L153)。
5. `parseDoubaoMultiplier` [doubao_catalog_fetch.go L170](file://internal/app/doubao_catalog_fetch.go#L170)。签名 `func(text string) (float64, bool)`。局部判断 `err != nil || f < 0` [doubao_catalog_fetch.go L180](file://internal/app/doubao_catalog_fetch.go#L180)，成立时执行 `return 0, false` [doubao_catalog_fetch.go L181](file://internal/app/doubao_catalog_fetch.go#L181)。

```mermaid
flowchart TD
 F0["DoubaoFetchCatalog · doubao_catalog_fetch.go L24"]
 F0 -->|调用 L28| F1["doubaoFetchCatalogFromPage · doubao_catalog_fetch.go L193"]
 F1 -->|调用 L211| F2["doubaoParseCatalog · doubao_catalog_fetch.go L73"]
 F2 -->|调用 L110| F3["doubaoTagMultiplier · doubao_catalog_fetch.go L150"]
 F3 -->|调用 L160| F4["parseDoubaoMultiplier · doubao_catalog_fetch.go L170"]
```

**图表来源** [doubao_catalog_fetch.go L28](file://internal/app/doubao_catalog_fetch.go#L28)、[doubao_catalog_fetch.go L211](file://internal/app/doubao_catalog_fetch.go#L211)、[doubao_catalog_fetch.go L110](file://internal/app/doubao_catalog_fetch.go#L110)、[doubao_catalog_fetch.go L160](file://internal/app/doubao_catalog_fetch.go#L160)

- E1 · `doubaoFlattenMessages` 在 [doubao_body_prompt.go L22](file://internal/app/doubao_body_prompt.go#L22) 调用 `strOf`，目标定义见 [tiers.go L153](file://internal/app/tiers.go#L153)。
- E2 · `DoubaoDefaultEffort` 在 [doubao_catalog.go L49](file://internal/app/doubao_catalog.go#L49) 调用 `DoubaoCatalogModels`，目标定义见 [doubao_catalog.go L22](file://internal/app/doubao_catalog.go#L22)。
- E3 · `DoubaoFetchCatalog` 在 [doubao_catalog_fetch.go L28](file://internal/app/doubao_catalog_fetch.go#L28) 调用 `doubaoFetchCatalogFromPage`，目标定义见 [doubao_catalog_fetch.go L193](file://internal/app/doubao_catalog_fetch.go#L193)。
- E4 · `doubaoBuildBriefURL` 在 [doubao_catalog_fetch.go L54](file://internal/app/doubao_catalog_fetch.go#L54) 调用 `doubaoBuildQueryURL`，目标定义见 [doubao.go L122](file://internal/app/doubao.go#L122)。
- E5 · `doubaoBriefHeaders` 在 [doubao_catalog_fetch.go L59](file://internal/app/doubao_catalog_fetch.go#L59) 调用 `doubaoHeaders`，目标定义见 [doubao.go L151](file://internal/app/doubao.go#L151)。
- E6 · `doubaoParseCatalog` 在 [doubao_catalog_fetch.go L103](file://internal/app/doubao_catalog_fetch.go#L103) 调用 `intOf`，目标定义见 [tiers.go L132](file://internal/app/tiers.go#L132)。
- E7 · `doubaoBriefHTTPError` 在 [doubao_catalog_fetch.go L126](file://internal/app/doubao_catalog_fetch.go#L126) 调用 `doubaoBriefCodeText`，目标定义见 [doubao_catalog_fetch.go L133](file://internal/app/doubao_catalog_fetch.go#L133)。
- E8 · `doubaoTagMultiplier` 在 [doubao_catalog_fetch.go L160](file://internal/app/doubao_catalog_fetch.go#L160) 调用 `parseDoubaoMultiplier`，目标定义见 [doubao_catalog_fetch.go L170](file://internal/app/doubao_catalog_fetch.go#L170)。
- E9 · `doubaoFetchCatalogFromPage` 在 [doubao_catalog_fetch.go L200](file://internal/app/doubao_catalog_fetch.go#L200) 调用 `probeHTTP`，目标定义见 [probe.go L86](file://internal/app/probe.go#L86)。
- E10 · `doubaoDeviceParams` 在 [doubao_cookie.go L48](file://internal/app/doubao_cookie.go#L48) 调用 `doubaoDeviceID`，目标定义见 [doubao_cookie.go L58](file://internal/app/doubao_cookie.go#L58)。
- E11 · `doubaoDeviceID` 在 [doubao_cookie.go L60](file://internal/app/doubao_cookie.go#L60) 调用 `doubaoCookiePairs`，目标定义见 [doubao_cookie.go L121](file://internal/app/doubao_cookie.go#L121)。
- E12 · `DoubaoMaskCookie` 在 [doubao_cookie.go L153](file://internal/app/doubao_cookie.go#L153) 调用 `runePrefix`，目标定义见 [relaylabel.go L124](file://internal/app/relaylabel.go#L124)。

### 条件与返回值

以下为源码中的局部分支。判断是否可达时还需检查外层条件和前面的返回语句。

- `doubaoToolCallsText` 在 [doubao_body_prompt.go L87](file://internal/app/doubao_body_prompt.go#L87) 判断 `!ok || len(calls) == 0`。该分支执行 `return ""`，见 [doubao_body_prompt.go L88](file://internal/app/doubao_body_prompt.go#L88)。
- `DoubaoDefaultEffort` 在 [doubao_catalog.go L50](file://internal/app/doubao_catalog.go#L50) 判断 `it.ID == model && it.DefaultEffort > 0`。该分支执行 `return it.DefaultEffort`，见 [doubao_catalog.go L51](file://internal/app/doubao_catalog.go#L51)。
- `DoubaoFetchCatalog` 在 [doubao_catalog_fetch.go L25](file://internal/app/doubao_catalog_fetch.go#L25) 判断 `cred == nil`。该分支执行 `return nil, "", errDoubaoNoCred`，见 [doubao_catalog_fetch.go L26](file://internal/app/doubao_catalog_fetch.go#L26)。
- `larkWebDeviceID` 在 [doubao_cookie.go L73](file://internal/app/doubao_cookie.go#L73) 判断 `len(parts) < 2`。该分支执行 `return ""`，见 [doubao_cookie.go L74](file://internal/app/doubao_cookie.go#L74)。
- `doubaoParseFrames` 在 [doubao_frame.go L30](file://internal/app/doubao_frame.go#L30) 判断 `idx < 0`。该分支执行 `return frames, buf`，见 [doubao_frame.go L31](file://internal/app/doubao_frame.go#L31)。
- `DoubaoCompletionFromFrames` 在 [doubao_normalize.go L52](file://internal/app/doubao_normalize.go#L52) 判断 `errMsg != ""`。该分支执行 `return doubaoErrorBody(errCode, errMsg)`，见 [doubao_normalize.go L53](file://internal/app/doubao_normalize.go#L53)。
- `DoubaoFetchCatalog` 在 [doubao_catalog_fetch.go L36](file://internal/app/doubao_catalog_fetch.go#L36) 判断 `res.Err != nil`。该分支执行 `return nil, res.Location, res.Err`，见 [doubao_catalog_fetch.go L37](file://internal/app/doubao_catalog_fetch.go#L37)。
- `larkWebDeviceID` 在 [doubao_cookie.go L77](file://internal/app/doubao_cookie.go#L77) 判断 `err != nil`。该分支执行 `return ""`，见 [doubao_cookie.go L78](file://internal/app/doubao_cookie.go#L78)。
- `DoubaoCompletionFromFrames` 在 [doubao_normalize.go L55](file://internal/app/doubao_normalize.go#L55) 判断 `!sawAny || (!sawEnd && scanner.answer.Len() == 0 && scanner.reasoning.Len() == 0)`。该分支执行 `return nil`，见 [doubao_normalize.go L56](file://internal/app/doubao_normalize.go#L56)。
- `DoubaoFetchCatalog` 在 [doubao_catalog_fetch.go L39](file://internal/app/doubao_catalog_fetch.go#L39) 判断 `res.HTTP != 200`。该分支执行 `return nil, "", doubaoBriefHTTPError(res.HTTP, res.Body)`，见 [doubao_catalog_fetch.go L40](file://internal/app/doubao_catalog_fetch.go#L40)。
- `doubaoCookieOK` 在 [doubao_cookie.go L106](file://internal/app/doubao_cookie.go#L106) 判断 `strings.TrimSpace(cookie) == ""`。该分支执行 `return false`，见 [doubao_cookie.go L107](file://internal/app/doubao_cookie.go#L107)。
- `DoubaoCompletionFromFrames` 在 [doubao_normalize.go L60](file://internal/app/doubao_normalize.go#L60) 判断 `text == "" && len(scanner.images) == 0`。该分支执行 `return nil`，见 [doubao_normalize.go L61](file://internal/app/doubao_normalize.go#L61)。


**章节来源** [doubao_catalog_fetch.go L24](file://internal/app/doubao_catalog_fetch.go#L24)、[doubao_body_prompt.go L22](file://internal/app/doubao_body_prompt.go#L22)、[tiers.go L153](file://internal/app/tiers.go#L153)

## 依赖分析

实际读到 11 个不同的 Go 导入路径。以下每项列出一处导入文件，最多展示十二项。

- `crypto/sha256` — [doubao_cookie.go](file://internal/app/doubao_cookie.go)
- `encoding/base64` — [doubao_cookie.go](file://internal/app/doubao_cookie.go)
- `encoding/json` — [doubao_body_test.go](file://internal/app/doubao_body_test.go)
- `errors` — [doubao_catalog_fetch.go](file://internal/app/doubao_catalog_fetch.go)
- `fmt` — [doubao_catalog_fetch.go](file://internal/app/doubao_catalog_fetch.go)
- `io` — [doubao_pipe.go](file://internal/app/doubao_pipe.go)
- `net/http` — [doubao_pipe.go](file://internal/app/doubao_pipe.go)
- `strconv` — [doubao_catalog_fetch.go](file://internal/app/doubao_catalog_fetch.go)
- `strings` — [doubao_body_prompt.go](file://internal/app/doubao_body_prompt.go)
- `testing` — [doubao_body_test.go](file://internal/app/doubao_body_test.go)
- `time` — [doubao_catalog_fetch.go](file://internal/app/doubao_catalog_fetch.go)

### 来自其他分组的调用

- I1 · `DoubaoParseCredential` 在 [doubao.go L58](file://internal/app/doubao.go#L58) 调用 `doubaoCookieOK`，目标定义见 [doubao_cookie.go L105](file://internal/app/doubao_cookie.go#L105)。
- I2 · `DoubaoParseCredential` 在 [doubao.go L68](file://internal/app/doubao.go#L68) 调用 `doubaoCookieOK`，目标定义见 [doubao_cookie.go L105](file://internal/app/doubao_cookie.go#L105)。
- I3 · `doubaoFillDefaults` 在 [doubao.go L109](file://internal/app/doubao.go#L109) 调用 `doubaoCookiePairs`，目标定义见 [doubao_cookie.go L121](file://internal/app/doubao_cookie.go#L121)。
- I4 · `doubaoBuildQueryURL` 在 [doubao.go L136](file://internal/app/doubao.go#L136) 调用 `doubaoDeviceParams`，目标定义见 [doubao_cookie.go L44](file://internal/app/doubao_cookie.go#L44)。
- I5 · `doubaoBuildQueryURL` 在 [doubao.go L142](file://internal/app/doubao.go#L142) 调用 `doubaoUUID`，目标定义见 [doubao_cookie.go L163](file://internal/app/doubao_cookie.go#L163)。
- I6 · `doubaoHeaders` 在 [doubao.go L171](file://internal/app/doubao.go#L171) 调用 `doubaoCookiePairs`，目标定义见 [doubao_cookie.go L121](file://internal/app/doubao_cookie.go#L121)。


**章节来源** [doubao_cookie.go](file://internal/app/doubao_cookie.go)、[doubao_body_test.go](file://internal/app/doubao_body_test.go)、[doubao_catalog_fetch.go](file://internal/app/doubao_catalog_fetch.go)

## 性能考虑

在本范围发出的调用边中，`strOf` 被指向 9 次，定义见 [tiers.go L153](file://internal/app/tiers.go#L153)。这个数字表示静态引用规模，不代表执行频次或耗时。若要调整该实现，先复核这些调用点，再用实际输入测量延迟与分配量。

**章节来源** [tiers.go L153](file://internal/app/tiers.go#L153)

## 结论

[本节为通用指导/总结性内容]

变更前按节点 ID 分别检查调用方和被调方。图中的调用仅表示静态分析的候选关系，同名目标可能有多个。每条边需要独立的调用点，间接路径不能作为直接调用的证明。修改后重新生成并校验文档，再用测试核对关键分支的输入和输出。

**章节来源** [doubao_body_prompt.go](file://internal/app/doubao_body_prompt.go)、[doubao_body_test.go](file://internal/app/doubao_body_test.go)、[doubao_catalog.go](file://internal/app/doubao_catalog.go)
