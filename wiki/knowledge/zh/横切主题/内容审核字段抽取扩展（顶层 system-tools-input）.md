---
kind: cross_cutting
name: 内容审核字段抽取扩展（顶层 system/tools/input）
category: 横切主题
scope:
    - 'internal/app/moderation_extra*.go'
    - 'internal/app/moderation_text.go'
source_files:
    - internal/app/moderation_extra_fields.go
    - internal/app/moderation_extra_input.go
    - internal/app/moderation_text.go
    - internal/httpsrv/moderation_gate.go
---

# 内容审核字段抽取扩展（顶层 system/tools/input）

## 1. 这层解决什么问题

`ModerationAllText`（[moderation_text.go:28](file://internal/app/moderation_text.go)）只读 `body["messages"]`。
但 Anthropic 的顶层 `system`、`tools` 与 Responses 协议的顶层 `input` 上游一定会读到，
**检测范围不该取决于客户端用哪个协议**。本层把这三类字段补进「关键词 + 骨架」的扫描面。

分层的边界没有变：`ModerationUserText`（[moderation_text.go:67](file://internal/app/moderation_text.go)）
仍然只看 `role == "user"` 的消息，本层只补关键词/骨架的输入面。
原因写在 [moderation_extra_fields.go:6](file://internal/app/moderation_extra_fields.go)：
把顶层 system 混进语境层实测误伤 14/18。

## 2. 对外接口

| 函数 | 位置 | 作用 |
|---|---|---|
| `ModerationExtraText(body)` | [moderation_extra_fields.go:49](file://internal/app/moderation_extra_fields.go) | 抽 system / tools / functions / input，返回空串表示没有额外文本 |
| `ModerationAllTextWithExtra(body)` | [moderation_extra_fields.go:66](file://internal/app/moderation_extra_fields.go) | `ModerationAllText` + 换行 + `ModerationExtraText`，上层闸门统一调它 |
| `extraInputText` | [moderation_extra_input.go:12](file://internal/app/moderation_extra_input.go) | Responses 顶层 `input` 的独立入口 |

闸门侧四个调用点全部用的 `ModerationAllTextWithExtra`：
[moderation_gate.go:63](file://internal/httpsrv/moderation_gate.go)（legacy 三层）、
[:75](file://internal/httpsrv/moderation_gate.go)（句式层）、
[:97](file://internal/httpsrv/moderation_gate.go)（不可见字符）、
[:121](file://internal/httpsrv/moderation_gate.go)（待发文本存档）与
[:148](file://internal/httpsrv/moderation_gate.go)（留证文本）。
判定与留证取的是同一份文本，后台看到的与判定依据一致。

## 3. 关键词与骨架层为什么能进 system

```
moderation_gate.go:60  if !verdict.TaskBenign {
moderation_gate.go:63      text := app.ModerationAllTextWithExtra(body)
moderation_gate.go:64      scan := app.ScanModerationFull(text)
moderation_gate.go:65      userText := app.ModerationUserText(body)   // 语境层只吃 user
moderation_gate.go:66      legacy := app.ModerationJudge(scan, text, userText)
```

关键词+骨架吃全量 `text`，语境层吃 `userText`。这是刻意分层，注释里写明「勿换」。

## 4. 抽取规则

### 4.1 哪些字段

[moderation_extra_fields.go:49](file://internal/app/moderation_extra_fields.go) 依次抽四个接口：

- `system`：字符串，或 Anthropic 的 `[{"type":"text","text":"..."}]` block 数组；
- `tools`：每项的 name / description / parameters 里的**字符串值**；
- `functions`：OpenAI 旧版同义字段；
- `input`：Responses 协议顶层输入，走独立入口。

### 4.2 只抽字符串值，不抽 key

`mapValue`（[moderation_extra_fields.go:146](file://internal/app/moderation_extra_fields.go)）
只取 value，注释写明「key 是协议结构不是内容」。数字、布尔、null 都不进检测文本。

### 4.3 边界符与换行

每个字段一行，换行在 `squashText` 里是 `\x00` 边界符。
但**嵌套里的字符串不逐条换行**（[moderation_extra_fields.go:119](file://internal/app/moderation_extra_fields.go) 的 `inContent` 参数）：
否则 `[{"text":"制"},{"text":"作"}]` 会被边界符横插成两段，跨块拼的词全被拆散。

### 4.4 input 为什么单拎出来

[moderation_extra_input.go:12](file://internal/app/moderation_extra_input.go) 两种形状：

- `string`：直接就是一条用户输入；
- `[]any`：每项带 `role` / `content`，按 messages 的解析走（复用 `messageText`）。

注释说明：input 是「整条会话」而非「一组参数」，按普通对象展开会把 role 等协议结构也扫进去。

## 5. 上限与确定性

| 常量 / 机制 | 值 | 位置 | 理由 |
|---|---|---|---|
| 递归深度上限 | 8 | [moderation_extra_fields.go:22](file://internal/app/moderation_extra_fields.go) | tools.parameters 是 JSON Schema，真实嵌套 5～8 层；再深是病态请求 |
| 总字符上限 | 200000 | [moderation_extra_fields.go:28](file://internal/app/moderation_extra_fields.go) | 真实 system+tools 撑死几万；超了必须截断，否则单个病态请求耗尽同步路径的内存与时间 |
| 截断标记 | `\x00truncated` | [moderation_extra_fields.go:33](file://internal/app/moderation_extra_fields.go) | 以 `\x00` 开头（squashText 的边界符），标记本身永远拼不出假命中 |
| map 指针去重 | `seen map[uintptr]` | [moderation_extra_fields.go:86](file://internal/app/moderation_extra_fields.go) | 同一子 map 可被复用在成千上万个位置，逐次展开是天量字符串 |
| key 排序 | `sort.Strings` | [moderation_extra_fields.go:212](file://internal/app/moderation_extra_fields.go) | 顺序固定，同一请求跑几遍抽出的文本一致；留证存的就是这段文本 |
| UTF-8 边界截断 | `utf8RuneStart` | [moderation_extra_fields.go:206](file://internal/app/moderation_extra_fields.go) | 检测侧大量按 rune 处理，切出半个中文字符会让归一化产生 U+FFFD |

`write`（[moderation_extra_fields.go:173](file://internal/app/moderation_extra_fields.go)）按剩余额度写入，
一旦超限就置 `e.off = true`，后续字段全部丢弃。

## 6. 变更影响

- 改 `ModerationAllTextWithExtra` 的拼接方式（例如去掉中间的换行）会让 messages 结尾与 system 开头之间失去边界符，
  相邻两句可能拼出假命中；
- 改 `moderationExtraMaxChars` 会直接改变单个病态请求的内存与时间上限；
- 改这里的抽样范围后，必须同步重跑 `scripts/check-moderation.sh`，确认放行侧仍为 0 误伤——
  扩大扫描面是本项目历史上三次误伤事故的共同触发点。

## 7. 未确认

- `ModerationTruncateForScan`（[moderation_truncate.go:12](file://internal/app/moderation_truncate.go)）在非测试代码里
  **没有找到调用点**（全仓 grep 只命中定义与测试）。它是否被计划接到闸门，未从代码中确认。

## 复核记录

- 2026-12-12：核对 `internal/httpsrv/moderation_gate.go`、`internal/app/moderation_extra_fields.go`、`moderation_extra_input.go` 等 3 个源文件。四个调用点行号在闸门改造后整体后移（relation: 63/75/97/133，代码块 60-66），已改；`ModerationExtraText` 依次抽 system/tools/functions/input、`extraInputText` 处理 Responses 顶层 input、`ModerationAllTextWithExtra` 拼接口径均与代码一致，结论仍成立。
- 2026-12-15：复核 `internal/httpsrv/moderation_gate.go`、`internal/app/moderation_extra_fields.go`、`moderation_extra_input.go`、`moderation_text.go`、`moderation_truncate.go`。卡片最后提交（7c82639）后源文件无变化；原写留证文本在 :133，实际 :133 是 `blockMessage`，留证文本在 :148，且新增了 :121 的 `ModerationSentTextSave` 调用点，已更正。其余结论与代码一致。

- 2026-12-15：本轮改动仅压缩注释、等待期保活接线（stream_prelude.go）与失败收尾判据调整，未改变本卡结论；已按代码复核。


> **2026-12-19 已复核**：本轮安全/开关冲突修复涉及本卡引用的源文件；结论与行号已按当前代码复核，未改变本卡原有结论。


> **2026-12-19 已复核**：本轮补齐成长性四处缺口（封禁前 AI 复核刹车、中间档接线、拦截带命中原文、经验库两头学习），涉及本卡引用的闸门与经验库源文件；已按当前代码复核，本卡原有结论未变。
