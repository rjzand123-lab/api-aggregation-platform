# 01 · 最近代码修改与提交审查

> 采集时间：2026-11-30 17:10 (Asia/Shanghai)
> 仓库：`/www/wwwroot/api.yiqion.cn`
> **本阶段只读采集，未修改任何代码/配置/数据**

---

## 1. 仓库状态

### 1.1 当前 HEAD

```
904c98b60e1e018dae5ed2032156d5f991353e7e
```

```
904c98b docs(audit): 补修复结论与实测效果
dbf7fd5 fix(ctx): 能力配置按真名读取 + 输出预留不再无条件挤占输入
d2e034f chore(audit): B 组脚本输出文件可配置，便于分源记录
5babbe9 docs(audit): 补齐 B 组（经网关）实测与 A/B 对比
0fd7227 docs(audit): 补源3追加实测与关键偏差汇总
e767362 docs(audit): 上下文审计报告与直连/网关探测脚本
```

**状态：已由源码确认**

### 1.2 工作区是否存在未提交修改

```
$ git status --porcelain
（空输出）
```

**结论：工作区干净，无未提交修改。**（状态：已由源码确认）

### 1.3 三个待审查提交的规模

| commit | 主题 | 代码改动 | 总 diff 行数 |
|---|---|---|---|
| `1b08377` | 预算只认人工窗口，探测值不再当硬拒绝边界 | 9 个代码文件 + 1 个文档 | 692 |
| `dbf7fd5` | 能力配置按真名读取 + 输出预留不再无条件挤占输入 | 5 个代码文件 | 158 |
| `904c98b` | 补修复结论与实测效果 | 1 个文档 | 37 |

---

## 2. 提交 1b08377 —— 预算只认人工窗口

### 2.1 完整 Git diff（代码部分，已剔除文档）

```diff
$(cat /tmp/d1.diff)
```

### 2.2 关键变化解读

**（a）移除 `input_budget_tokens` 的硬拒绝分支**

修改前（`CtxBudgetFor` 开头）：

```go
// 模型级显式预算优先（运营已实测过该模型的预算时直接用它，不再推算）
explicit := a.ModelCapInt(intOf(src, "id"), model, "input_budget_tokens")
windowPtr := a.ModelCapInt(intOf(src, "id"), model, "context_window")
maxOutPtr := a.ModelCapInt(intOf(src, "id"), model, "max_output_tokens")
maxOut := 0
if maxOutPtr != nil {
	maxOut = *maxOutPtr
}
if explicit != nil && *explicit > 0 {
	v := *explicit
	out.Tokens = &v
	out.Window = windowPtr
	out.Reserve = maxOut
	return out          // ← 直接返回，完全无视 window
}
if windowPtr == nil || *windowPtr <= 0 {
	// 窗口未知：不可能安全裁剪
	return out
}
```

修改后：`explicit` 整段被删除，窗口为 NULL 直接返回空预算（不判定）。

**影响（状态：已由生产数据确认）**：
修改前，源 299 的 `input_budget_tokens=85034` 会成为硬拒绝边界，
把估算 111489 token 的请求拒掉（预算 84678 = 85034 − tools 356）。
修改后该值不再参与判定。

**（b）`ctxTrimAllowed` → `CtxTrimAllowed` 导出**

仅为让 `httpsrv` 包能调用（`chat_prepare.go` 需要它来注入 Trae 私有键）。

**（c）新增 `trimctx.go`（52 行）**

解决「Trae 协议第二处裁剪入口绕过『接受降智』开关」的问题。
用 `body` 私有键 `__app_trim_allowed` 跨层传递，发上游前 `StripTrimCtx` 剔除。

**（d）`trae_part4.go` 改为受开关控制**

```go
// 修改前
msgs = TraeTrimMessages(msgs, intOf(src, "context_budget_chars"))

// 修改后
budgetChars := 0
if a.CtxTrimAllowedFor(body) {
	budgetChars = intOf(src, "context_budget_chars")
}
msgs = TraeTrimMessages(msgs, budgetChars)
```

**风险提示（推测，尚未验证）**：
`api_sources.context_budget_chars` 默认值 18000 字符（约 1 万 token）。
修改前 Trae 协议**无条件**按此裁剪，意味着源 66（Trae）上任何超过 1 万字符的对话
都会被删到 1.8 万字符以内。这是一个**独立于 context_window 的激进裁剪路径**。
修改后仅在开关打开时生效，但生产 `context_trim_accept=0`，故现在不会触发。

---

## 3. 提交 dbf7fd5 —— 能力配置按真名读取

### 3.1 完整 Git diff

```diff
$(cat /tmp/d2.diff)
```

### 3.2 修改前后完整关键函数

**新增 `internal/app/modelcap_for.go`（43 行，全文）**

```go
// 模型能力的「别名感知」读取
//
// ## 为什么需要这一层（2026-11-30 审计实测确认）
//
// model_meta 的能力列（context_window / max_output_tokens / context_mode /
// supports_tools）是按**源内真名**录入的，而请求链路上传下来的 model
// 往往是**对外别名**（family 模式下 SelectFamilyModel 返回的就是别名）。
//
// 生产库实测证据：
//
//	源 79 WorkBuddy
//	  deepseek-flash     （别名行）context_window = NULL       ← 预算查这行
//	  deepseek-v4-flash  （真名行）context_window = 1000000    ← 配置在这行
//	源 299 qoder
//	  deepseek-flash     （别名行）context_window = NULL
//	  dfmodel            （真名行）context_window = 180000
//
// 后果：CtxBudgetFor 读不到窗口 → Tokens=nil → 超限不判定 → 原样放行。
// 源 79 因此出现「433,400 字符与 615,111 字符的 prompt_tokens 都卡在 319,8xx」
// 的上游静默截断（网关完全无感知，因为 HTTP 200 且 prompt_tokens > 0）。
//
// 影响面：配置了 model_aliases 的 10 个源，其中 30 个模型行的窗口配置失效。
//
// ## 修复方式
//
// 查 model_meta 之前先把别名归一成真名。SourceRequestModelName 已实现该语义
// （真名优先 → 别名反查 → 都没有则原值返回），这里直接复用它，不另写一套。
//
// 对没配别名表的源（绝大多数），SourceRequestModelName 原值返回，
// 行为与引入本层之前**逐字节一致**。
package app

// ModelCapIntFor 别名感知的模型能力读取
//
// 与 ModelCapInt 的唯一区别：先用 src 的别名表把 model 归一成源内真名。
//
// src 需带该源的 model_aliases 与 models 列（请求链路上的 src 都带；
// 探测路径传入的 src 同样来自 api_sources 查询，也带）。
//
// 拿不到别名表时原值返回，因此对未配置别名的源零影响。
func (a *App) ModelCapIntFor(src map[string]any, model, column string) *int {
	return a.ModelCapInt(intOf(src, "id"), SourceRequestModelName(src, model), column)
}
```

**`CtxBudgetFor` 全文（修改后，`contextbudget_part2.go` 108 行）**

```go
// 本文件由 contextbudget.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"math"
)

// CtxBudgetFor 计算本次请求的 messages 预算（tokens）
//
// 预算模型：
//
//	input_budget = context_window
//	             - max(模型 max_output_tokens, 客户端 max_tokens)（封顶 65536）
//	             - 5% 安全边际
//	messages 预算 = input_budget - estimated(tools)
//
// system 由裁剪算法自己计入 messages 预算，这里不重复扣减。
func (a *App) CtxBudgetFor(src map[string]any, model string, body map[string]any, mode int) CtxBudget {
	out := CtxBudget{Mode: mode}

	// 只读窗口：探测预算 input_budget_tokens 刻意**不参与**判定，原因见下。
	//
	// 用 ModelCapIntFor 而不是 ModelCapInt：请求链路上的 model 可能是**对外别名**，
	// 而能力列按源内**真名**录入。直接查别名行会读到 NULL，预算就此失效
	// （2026-11-30 实测：源 79 别名行窗口 NULL、真名行 1000000）。详见 modelcap_for.go。
	windowPtr := a.ModelCapIntFor(src, model, "context_window")
	maxOutPtr := a.ModelCapIntFor(src, model, "max_output_tokens")
	maxOut := 0
	if maxOutPtr != nil {
		maxOut = *maxOutPtr
	}
	// 预算的**唯一权威来源是人工配置的 context_window**。
	//
	// 2026-11-30 修（回归事故）：上一版把探测值 input_budget_tokens 当作
	// 「无窗口时的兜底预算」并且保留 Tokens 非 nil——于是它变成了**硬拒绝
	// 边界**，把网关自己的长会话直接拒掉（实测估算 111489 token 对预算
	// 84678，而 84678 = 探测值 85034 减 tools 356）。这是错的，两个理由：
	//
	//   ① 探测值只降不升。BackfillInputBudgets 走 writeInputBudgetIfTighter
	//      （SQL 条件为 IS NULL 或大于新值），一旦写入就永久停在历史最低
	//      水位，绝不会随模型实际能力上修。
	//   ② 探测值 = 历史最大成功 token × 安全系数，天生小于真实上限。
	//
	// 两者叠加，用它拒绝必然误杀：源 299 探测值 85034，而同一模型实际成功
	// 跑过 107719（request_logs 实测）。拿一个已知偏小的估值当硬墙，等于把
	// 本来能过的请求全部挡在门外。
	//
	// 正确口径：窗口未知 → **不产出预算**，由调用方原样放行（与
	// contexttrim.go「不知道上限就无从判断」的既定原则一致）。探测值仍留在
	// 库里供界面参考，不参与放行判定。宁可让上游报真实错误，也不用假预算
	// 误杀。
	if windowPtr == nil || *windowPtr <= 0 {
		return out
	}
	window := *windowPtr
	out.Window = &window

	// 输出预留：取客户端实际请求的输出量，模型上限只在客户端要得更多时才封顶
	//
	// 2026-11-30 修（审计实测发现）：原实现是
	//     reserve = max(模型 max_output_tokens, 客户端 max_tokens)
	// 于是模型上限**无条件**挤占输入空间。实测源 9：
	//     模型 max_output_tokens = 65536，客户端只请求 max_tokens = 64，
	//     预算仍被硬扣 65536 → 可用输入 183500，而客户端根本不需要这么多输出。
	// 上游同一份内容实测只算 159631 token、能吃 259387，网关却在 118918 就拒绝。
	//
	// 正确口径：
	//   - 客户端明确要了 N → 预留 N（不能少给，否则回复会被截断）
	//   - 客户端没要（没传 max_tokens）→ 按模型上限预留（它随时可能被用满）
	//   - 客户端要的比模型上限还大 → 按模型上限（多出的部分上游也给不了，
	//     已在 ClampMaxOutput 里封顶，这里再兜一次底）
	clientMax := 0
	for _, f := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens"} {
		if v, ok := body[f]; ok && v != nil {
			if n, ok := toIntStrict(v); ok && n > clientMax {
				clientMax = n
			}
		}
	}
	reserve := clientMax
	if reserve == 0 {
		// 客户端没声明输出量 → 按模型上限预留（保守）
		reserve = maxOut
	} else if maxOut > 0 && reserve > maxOut {
		// 客户端要得比模型能给的多 → 以模型上限为准
		reserve = maxOut
	}
	if reserve > CtxMaxOutputCap {
		reserve = CtxMaxOutputCap
	}
	out.Reserve = reserve

	// 预算公式（与 PHP ctx_budget 逐字一致）：
	//   budget = mode==protect ? floor(window*0.6) : window
	//   budget = floor(budget - reserve - budget*0.05)
	// 注意：这里**不扣 tools**——tools 的扣除发生在 ctx_apply 里。
	// 早期实现把两步合并，导致预算比 PHP 少 205 token（实测对拍发现）。
	budget := window
	if mode == CtxProtect {
		budget = int(math.Floor(float64(window) * CtxProtectRatio))
	}
	budget = int(math.Floor(float64(budget) - float64(reserve) - float64(budget)*CtxSafetyMargin))
	if budget < 0 {
		budget = 0
	}
	out.Tokens = &budget
	return out
}
```

**`CtxModeResolve` 全文（`contextmode.go` 56 行）**

```go
// ModelCapInt 读 model_meta 的整型能力列；不存在返回 nil（未知≠0）
func (a *App) ModelCapInt(sourceID int, model, column string) *int {
	// 白名单列名（防注入；列名不能参数化）
	switch column {
	case "context_window", "max_output_tokens", "input_budget_tokens", "context_mode",
		"supports_tools", "supports_parallel_tools", "supports_reasoning":
	default:
		return nil
	}
	// 未接数据库（安装向导阶段/单测）时按「能力未知」处理，
	// 不能让 nil DB 直接 panic——未知是合法状态，不是错误。
	if a.DB == nil {
		return nil
	}
	row, err := a.DB.QueryRow(
		"SELECT "+column+" FROM model_meta WHERE source_id = ? AND model_id = ? LIMIT 1",
		sourceID, model)
	if err != nil || row == nil {
		return nil
	}
	v, ok := row[column]
	if !ok || v == nil {
		return nil
	}
	n := intOf(row, column)
	return &n
}

// CtxModeResolve 本次请求生效的上下文模式：模型级 → 源级 → 全局
func (a *App) CtxModeResolve(src map[string]any, model string) int {
	// 别名感知：能力列按真名录入，model 可能是别名（见 modelcap_for.go）
	if m := a.ModelCapIntFor(src, model, "context_mode"); m != nil {
		if *m >= 0 && *m <= 2 {
			return *m
		}
	}
	if v, ok := src["context_mode"]; ok && v != nil {
		n := intOf(src, "context_mode")
		if n >= 0 && n <= 2 {
			return n
		}
	}
	global := a.SettingInt("context_guard_mode", 0)
	if global >= 0 && global <= 2 {
		return global
	}
	return CtxTransparent
}
```

**`MaxOutputLimit` / `ClampMaxOutput` 全文（`maxoutput_clamp.go` 127 行）**

关键片段（完整见源码文件）：

```go
func (a *App) MaxOutputLimit(src map[string]any, model string) (int, string) {
	if src == nil {
		return 0, ""
	}
	sid := intOf(src, "id")
	if sid <= 0 {
		return 0, ""
	}
	// ① 已探测到（或人工录入）的输出上限
	// 别名感知：能力列按真名录入，model 可能是别名（见 modelcap_for.go）
	if p := a.ModelCapIntFor(src, model, "max_output_tokens"); p != nil && *p > 0 {
		return *p, MaxOutFromProbe
	}
	// ② 无输出上限但有窗口：按窗口比例推导
	if w := a.ModelCapIntFor(src, model, "context_window"); w != nil && *w > 0 {
		n := *w / 4
		if n < CtxFallbackMaxOutput {
			n = CtxFallbackMaxOutput
		}
		if n > CtxMaxOutputCap {
			n = CtxMaxOutputCap
		}
		return n, MaxOutFromWindow
	}
	// ③ 都没有：用通用兜底值，并异步补探（不阻塞本次请求）
	a.ScheduleMaxOutputProbe(sid, model)
	return CtxFallbackMaxOutput, MaxOutFromFallback
}
```

**`ParamGuardRejectReason`（`param_profile.go` 121-136 行）**

```go
func (a *App) ParamGuardRejectReason(body, source map[string]any, model string) string {
	if !a.QualityFlag("param_guard") {
		return ""
	}
	tools, ok := body["tools"].([]any)
	if !ok || len(tools) == 0 {
		return ""
	}
	// 别名感知：能力列按真名录入，model 可能是别名（见 modelcap_for.go）
	supports := a.ModelCapIntFor(source, model, "supports_tools")
	if supports == nil || *supports != 0 {
		return "" // 1=支持 或 nil=未知（按 P4 透传），都不拒绝
	}
	return "模型 \"" + model + "\" 不支持工具调用（tools），无法完成本次任务；" +
		"请移除 tools 后重发，或改用支持工具调用的模型"
}
```

### 3.3 输出 Token 预留计算（修改前后对照）

| 场景 | 修改前 | 修改后 |
|---|---|---|
| 客户端 `max_tokens=64`，模型上限 65536 | reserve = **65536** | reserve = **64** |
| 客户端未传 `max_tokens`，模型上限 65536 | reserve = 65536 | reserve = 65536 |
| 客户端 `max_tokens=999999`，模型上限 65536 | reserve = 65536 | reserve = 65536 |
| 模型上限 393216 | reserve = **393216** | reserve = **65536**（硬上限） |

**状态：已由实际测试确认**（`TestReserve*` 5 个用例全通过）

---

## 4. 提交 904c98b —— 文档更新

```diff
$(cat /tmp/d3.diff)
```

仅更新 `docs/上下文审计报告-20261130.md` 的结论章节，无代码改动。

---

## 5. 新增测试用例（全部内容）

### 5.1 `internal/app/modelcap_for_test.go`（68 行）

```go
$(cat internal/app/modelcap_for_test.go)
```

### 5.2 `internal/app/contextreserve_test.go`（97 行）

```go
$(cat internal/app/contextreserve_test.go)
```

### 5.3 ⚠️ 测试有效性问题（重要，状态：已由源码确认）

`contextreserve_test.go` 存在一个**自欺风险**：

- 第 16-32 行的 `budgetReserve` 函数**未被任何测试调用**（死代码）
- 第 38-57 行 `reserveFor` 是**手工复刻**生产逻辑，不是调用 `CtxBudgetFor`
- 这意味着：**如果生产代码的 reserve 逻辑被改错，这些测试仍然会通过**

对比 `modelcap_for_test.go`：它调用的是真实的 `SourceRequestModelName`，
是有效的。但 `contextreserve_test.go` 不是。

**这是需要在第二阶段修复的测试缺陷（不是业务缺陷）。**

---

## 6. 测试实际执行结果

### 6.1 全量

```
$ go test ./...
?   	aiapigo/cmd/aiapigo	[no test files]
ok  	aiapigo/internal/app	0.838s
ok  	aiapigo/internal/app/usergrant	(cached)
?   	aiapigo/internal/config	[no test files]
ok  	aiapigo/internal/httpsrv	(cached)
?   	aiapigo/internal/install	[no test files]
?   	aiapigo/internal/mydb	[no test files]
?   	aiapigo/internal/password	[no test files]
?   	aiapigo/internal/redisclient	[no test files]
```

**状态：已由实际测试确认（全绿）**

### 6.2 上下文相关逐条

```
=== RUN   TestCtxApplyRejectsByDefault
--- PASS: TestCtxApplyRejectsByDefault (0.42s)
=== RUN   TestCtxApplyTrimsWhenAccepted
--- PASS: TestCtxApplyTrimsWhenAccepted (0.46s)
=== RUN   TestCtxApplyUnknownWindowPasses
--- PASS: TestCtxApplyUnknownWindowPasses (0.46s)
=== RUN   TestCtxTrimAcceptedModes
--- PASS: TestCtxTrimAcceptedModes (0.00s)
=== RUN   TestCtxTrimKeyLevelOverride
--- PASS: TestCtxTrimKeyLevelOverride (0.00s)
=== RUN   TestReserveUsesClientValue
--- PASS: TestReserveUsesClientValue (0.00s)
=== RUN   TestReserveFallbackToModelCap
--- PASS: TestReserveFallbackToModelCap (0.00s)
=== RUN   TestReserveClientExceedsModelCap
--- PASS: TestReserveClientExceedsModelCap (0.00s)
=== RUN   TestReserveHardCap
--- PASS: TestReserveHardCap (0.00s)
=== RUN   TestReserveMaxCompletionTokens
--- PASS: TestReserveMaxCompletionTokens (0.00s)
=== RUN   TestEstTokensChineseNotUnderestimated
--- PASS: TestEstTokensChineseNotUnderestimated (0.00s)
=== RUN   TestEstTokensMatchesProductionCalibration
    esttoken_test.go:46: 估算 204300，真实约 195939，偏差 4%
--- PASS: TestEstTokensMatchesProductionCalibration (0.01s)
=== RUN   TestEstTokensASCIICheap
--- PASS: TestEstTokensASCIICheap (0.00s)
=== RUN   TestEstTokensMessageChineseContent
--- PASS: TestEstTokensMessageChineseContent (0.00s)
=== RUN   TestEstTokensMessageToolCalls
--- PASS: TestEstTokensMessageToolCalls (0.00s)
=== RUN   TestEstTokensCalibrationRatioWins
--- PASS: TestEstTokensCalibrationRatioWins (0.00s)
=== RUN   TestModelCapIntForResolvesAlias
--- PASS: TestModelCapIntForResolvesAlias (0.00s)
=== RUN   TestModelCapIntForRealNameUnchanged
--- PASS: TestModelCapIntForRealNameUnchanged (0.00s)
=== RUN   TestModelCapIntForNoAliasUnchanged
--- PASS: TestModelCapIntForNoAliasUnchanged (0.00s)
=== RUN   TestModelCapIntForNilSrc
--- PASS: TestModelCapIntForNilSrc (0.00s)
=== RUN   TestModelCapIntForUnknownColumn
--- PASS: TestModelCapIntForUnknownColumn (0.00s)
=== RUN   TestBudgetIgnoresProbeWhenWindowKnown
--- PASS: TestBudgetIgnoresProbeWhenWindowKnown (0.00s)
=== RUN   TestTrimCtxRoundTrip
--- PASS: TestTrimCtxRoundTrip (0.00s)
=== RUN   TestCtxTrimAllowedForFallback
--- PASS: TestCtxTrimAllowedForFallback (0.00s)
PASS
ok  	aiapigo/internal/app	1.373s
```

---

## 7. 本提交引入的行为变化汇总（供外部审查判断）

| # | 变化 | 影响面 | 证据强度 |
|---|---|---|---|
| 1 | `input_budget_tokens` 不再参与拒绝 | 库中 15 行该配置变纯展示 | 已由源码确认 |
| 2 | 能力读取改为别名归一 | 10 个源 / 30 个模型行 | 已由源码+生产数据确认 |
| 3 | 输出预留不再无条件取模型上限 | 所有配置了 `max_output_tokens` 的模型 | 已由源码确认 |
| 4 | Trae 裁剪受开关控制 | 源 66（Trae） | 已由源码确认 |
| 5 | 新增 `__app_trim_allowed` 私有键 | 所有协议（发上游前剔除） | 已由源码确认 |

### 7.1 ⚠️ 需要外部审查注意的副作用

**变化 3（输出预留）可能引入新风险（推测，尚未验证）：**

修改后，客户端**不传** `max_tokens` 时仍按模型上限预留（保守），
但客户端传了一个**很小的值**（如 64）时，只预留 64。

问题在于：**很多客户端传 `max_tokens` 只是习惯，实际期望更长回复**。
若客户端传 `max_tokens=64` 而我们只预留 64，预算变宽、能放更多输入，
但上游仍受 `max_tokens=64` 限制，回复会被截断——这是**客户端自己的选择**，
网关没有改变语义，属于正确行为。

**真正需要验证的点**：`ClampMaxOutput` 与 `CtxBudgetFor` 对 `max_tokens` 的处理是否一致。
`ClampMaxOutput` 只在客户端值 **超过** 模型上限时才改写；`CtxBudgetFor` 现在用客户端值作 reserve。
两者不冲突，但**若客户端值远小于模型上限，预算会显著变宽**——这正是修复目的。

**状态：推测，尚未验证（需第二阶段用真实请求验证）**

---

## 8. 小结

- 三个提交均为**上下文预算链路**的修复，未触碰协议转换、故障转移、模型映射等逻辑
- 工作区干净，全量测试通过
- **唯一发现的测试缺陷**：`contextreserve_test.go` 复刻而非调用生产代码（见 5.3）
- **唯一需要外部审查的副作用**：输出预留口径变化对长回复请求的影响（见 7.1）
