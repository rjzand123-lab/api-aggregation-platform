# 03 · 模型身份与能力识别系统

> 采集时间：2026-11-30 17:20 (Asia/Shanghai)
> **本阶段只读采集**

---

## 1. 六个模型名概念的定义与来源

| # | 概念 | 定义 | 来源 |
|---|---|---|---|
| 1 | **客户端请求模型名** | 客户端 `body["model"]` 原始值 | HTTP 请求体 |
| 2 | **平台内部模型名** | `chatSelectSource` 返回的 `model`（可能被改写） | `SelectFamilyModel` / `ResolveRequest` |
| 3 | **SourceMapModel 映射结果** | 别名→真名→model_map 后的名字 | `sources_part2.go:155` |
| 4 | **上游真实模型名** | 最终 HTTP 请求体里的 `model` 字段 | `BuildRequest` 输出的 payload |
| 5 | **model_meta 查询名** | 查能力表时用的键 | `ModelCapInt` / `ModelMetaAll` |
| 6 | **日志中的 upstream_model** | 事后记录的真实上游名 | `UpstreamModelName(res.Source, model)` |

**状态：已由源码确认**

---

## 2. 完整映射链路（含代码行号）

```
客户端 body["model"] = "deepseek-flash"
   │
   ├─[chat_select.go:21] SplitModelPrefix → bare="deepseek-flash", tier=nil
   │
   ├─[chat_select.go:34-42] naming_mode=="family" → SelectFamilyModel(bare, ...)
   │     └─[resolve_part2.go:53-157]
   │          cands := []string{model}                 // "deepseek-flash"
   │          for src in SourcesForUser(userID):
   │              if SourceSupports(src, cand):        // 源内 models 或 别名 命中
   │                  matched = cand                  // ★ 仍是别名
   │          return PickSource(matched, ctx), matched, 0, ""
   │
   ├─[chat_select.go:41] body["model"] = matched       // ★ 仍是 "deepseek-flash"
   │
   ├─[chat_prepare.go:32] PrepareUpstreamRequestEx(body, src, model="deepseek-flash", c)
   │     └─[prepare_part3.go:17] out["model"] = SourceMapModel(src, "deepseek-flash")
   │          └─[sources_part2.go:155-169]
   │               SourceDeclaresRealModel(src, "deepseek-flash")? 
   │                 ├─ 是（源内 models 含该名）→ 不改
   │                 └─ 否 → SourceModelByAlias(src, "deepseek-flash")
   │                        └─ 从 model_aliases 反查 → 得到真名
   │               m := jsonMap(src["model_map"])
   │               if v, ok := m[mapped]; ok { return v }   // 第二层映射
   │               return mapped
   │
   ├─[prepare_part3.go:31] AdaptFields(..., Model: model /* 仍是别名！ */)
   │
   ├─[maxoutput_clamp.go:104] MaxOutputLimit(src, model="deepseek-flash")
   │     └─ ModelCapIntFor(src, "deepseek-flash", ...) → 别名归一后查 model_meta
   │
   ├─[contextbudget_part2.go:26] ModelCapIntFor(src, "deepseek-flash", "context_window")
   │
   ├─[failover_part3.go:33] (auto 模式换模型时) altBody["model"] = SourceMapModel(src, alt)
   │
   ├─[failover_part3.go:91] (切备源时) backupBody["model"] = SourceMapModel(next, clientModel)
   │
   └─[upstream_part2.go:27] BuildRequest → UpstreamNormalizeOpenAIBody(body)
          └─ payload["model"] = out["model"]（上游真名）
```

**状态：已由源码确认**

---

## 3. 别名组实测：一个别名对应 10 个不同真实模型

### 3.1 生产库全量

`deepseek-flash` 这个别名被 **10 个源**声明，分别指向 **10 个完全不同的真实模型**：

| 源 | 名称 | 协议 | tier | status | 别名映射 |
|---|---|---|---|---|---|
| 11 | openruter | openai | 0 | 1 | `openrouter/free` → `deepseek-flash` |
| 66 | Trae | trae | 3 | 0 | `DeepSeek-V4-Flash` → `deepseek-flash` |
| 72 | AMD | openai | 0 | 1 | `DeepSeek-V4.1-Flash` → `deepseek-flash` |
| 73 | 魔塔社区 | openai | 0 | 0 | `deepseek-ai/DeepSeek-V4.1-Flash-1017` → `deepseek-flash` |
| 75 | 麦块 | openai | 0 | 1 | `deepseek-v4.1-flash-1017` → `deepseek-flash` |
| **76** | **讯飞** | openai | 0 | 1 | **`spark-x2.6`** → `deepseek-flash` |
| **77** | **moss** | openai | 0 | 1 | **`nex-n2.6-2026-11-05`** → `deepseek-flash` |
| 79 | WorkBuddy | workbuddy | 3 | 1 | `deepseek-v4-flash` → `deepseek-flash` |
| 298 | tokenrouter | openai | 0 | 1 | `deepseek/deepseek-v4.1-flash-1017-free` → `deepseek-flash` |
| 299 | qoder | qoder | 3 | 1 | `dfmodel` → `deepseek-flash` |

**状态：已由生产数据确认**

### 3.2 ⚠️ 这是「模型身份漂移」的结构性风险（高优先级）

**事实**：客户端请求 `deepseek-flash` 时，可能被路由到：

- 讯飞的 **`spark-x2.6`**（星火模型，不是 DeepSeek）
- moss 的 **`nex-n2.6-2026-11-05`**（另一个厂商的模型）
- qoder 的 **`dfmodel`**（内部代号，真实身份不明）
- AMD 的 **`DeepSeek-V4.1-Flash`**
- openrouter 的 **`openrouter/free`**（可能是任意免费模型）

**这直接对应您提的场景 A**：

> 「网关没有删除历史，但模型仍然失忆。可能是模型映射错了，
> 实际上切换到了能力较低的模型。」

**风险说明（推测，尚未验证）**：
客户端以为自己在用 DeepSeek，实际可能落到讯飞星火或 moss 的模型上。
不同模型的**能力、训练数据、上下文习惯**完全不同——用户感知就是「降智」。
而且这一切在客户端看来模型名始终是 `deepseek-flash`，完全无感知。

### 3.3 同一别名的能力配置差异（生产库实测）

| 源 | model_id（真名） | context_window | max_output_tokens | input_budget_tokens |
|---|---|---|---|---|
| 2 | deepseek-flash | 1,048,576 | 393,216 | 1,900,000 |
| 9 | deepseek-flash | 1,048,576 | 65,536 | 30,400 |
| 9 | deepseek-v4-flash | 1,048,576 | 65,536 | NULL |
| 11 | openrouter/free | 200,000 | NULL | NULL |
| 66 | deepseek-flash（别名行） | **NULL** | **NULL** | 290,796 |
| 66 | deepseek-v4-flash（真名行） | 256,000 | NULL | NULL |
| 72 | DeepSeek-V4-Flash | 1,048,576 | NULL | NULL |
| 72 | DeepSeek-V4.1-Flash | 1,048,576 | NULL | 1,900,000 |
| 75 | deepseek-flash（别名行） | **NULL** | **NULL** | 302,946 |
| 75 | deepseek-v4.1-flash-1017（真名行） | 128,000 | NULL | 972,800 |
| **76** | **spark-x2.6** | **NULL** | **NULL** | **1,900,000** |
| **77** | **nex-n2.6-2026-11-05** | **NULL** | **NULL** | **NULL** |
| 79 | deepseek-flash（别名行） | **NULL** | **NULL** | 295,631 |
| 79 | deepseek-v4-flash（真名行） | 1,000,000 | 50,000 | NULL |
| 298 | deepseek-flash（别名行） | **NULL** | **NULL** | 158,427 |
| 298 | deepseek/deepseek-v4.1-flash-1017-free | **NULL** | **NULL** | 1,900,000 |
| 299 | deepseek-flash（别名行） | **NULL** | **NULL** | 85,034 |
| 299 | dfmodel（真名行） | 180,000 | NULL | NULL |

**状态：已由生产数据确认**

**关键观察**：

1. **源 76（讯飞 spark-x2.6）与源 77（moss nex-n2.6）的能力完全未知**（窗口 NULL），
   且源 77 连 `input_budget_tokens` 都是 NULL → **零保护**。
2. **源 11（openrouter/free）窗口仅 200,000**，与 DeepSeek 的 1M 相差 5 倍。
3. 同一别名下，真实窗口从 **200,000 到 1,048,576 相差 5.2 倍**。

---

## 4. 逐个问题的源码核查

### 4.1 同一个模型别名能否映射到不同上游真名？

**能，且这是设计意图。** `model_alias.go:10-18` 明确说明：

```go
// 要解决的问题：同一个模型在不同上游的名字往往不一样。
//   - 日日新上游里它就叫 deepseek-flash
//   - 魔塔/魔搭上游里它叫 DeepSeek-V4.1-Flash-1017
//   - 官方上游可能又是另一个名字
//
// 这里的做法：在**源上**给某个模型填一个别名（对外统一名）。
//   api_sources.model_aliases = {"源内模型名": "对外别名"}
```

**状态：已由源码确认**

**但代码注释只举了「同一模型的别名」的例子，而生产库里实际混入了
`spark-x2.6`（讯飞星火）、`nex-n2.6`（moss）、`openrouter/free` ——
这些不一定是同一个模型。这是一个配置层面的问题，不是代码问题。**

### 4.2 故障转移后是否重新计算能力？

**结论：重新映射模型名，但「能力」在切换前就算好了，不重算。**

`failover_part3.go:86-95`（切备源）：

```go
backupBody := copyMap(body)
backupBody["model"] = SourceMapModel(next, clientModel)   // ★ 按新源重新映射模型名
keys := a.SourceKeysEnabled(intOf(next, "id"))
nextBctx := bctx
nextBctx.SourceID = intOf(next, "id")
r := a.trySource(ctx, next, backupBody, stream, clientModel, keys, false, time.Time{}, nextBctx, lastFail)
```

**关键事实（状态：已由源码确认）**：

- ✅ 模型名**按新源重新映射**（`SourceMapModel(next, clientModel)`）
- ❌ **但上下文预算 / max_tokens 封顶是在 `chatPrepare` 阶段（切源之前）算好的**
- 切换源时 `backupBody` 只是 `copyMap(body)`，**不会重新跑 `CtxApply` 或 `ClampMaxOutput`**

**这带来一个真实风险（推测，尚未验证）**：

| 场景 | 主源 A | 备源 B | 结果 |
|---|---|---|---|
| 窗口 | 1,000,000 | 200,000 | 按 1,000,000 算的预算发给 200,000 窗口的 B |
| max_output_tokens | 50,000 | NULL（兜底 8192） | 按 50,000 预留，B 上可能超限 |

**需要第二阶段用真实请求验证。**

### 4.3 不同协议是否存在独立模型映射？

**结论：模型映射是统一的（`SourceMapModel` 与协议无关），但各协议在 `BuildRequest` 里有独立分支。**

`upstream_part2.go:25-136` 的 switch 有 10 个分支：
`openai / anthropic / workbuddy / trae / kiro / qoder / qwen-code / iflow / doubao / gemini-cli`

每个分支都接收已经映射好的 `body`（含 `model`），**不再二次映射**。

**状态：已由源码确认**

### 4.4 别名归一化是否存在递归或重复映射？

**结论：不存在递归，最多两跳。**

`sources_part2.go:155-169`：

```go
func SourceMapModel(src map[string]any, model string) string {
	mapped := model
	// 第一跳：别名 → 真名（单次反查）
	if !SourceDeclaresRealModel(src, model) {
		if real, ok := SourceModelByAlias(src, model); ok {
			mapped = real
		}
	}
	// 第二跳：真名 → model_map 里的上游名（单次查表）
	m := jsonMap(strOf(src, "model_map"))
	if v, ok := m[mapped]; ok {
		return v
	}
	return mapped
}
```

**没有循环，没有递归调用。** 状态：已由源码确认

### 4.5 模型能力是否可能错误继承其他源的数据？

**结论：不会跨源继承。`model_meta` 主键是 `(source_id, model_id)`。**

```sql
SELECT <column> FROM model_meta WHERE source_id = ? AND model_id = ? LIMIT 1
```

**状态：已由源码 + 生产数据确认**（表结构 `UNIQUE KEY uk_source_model (source_id, model_id)`）

### 4.6 缓存是否导致旧模型能力继续生效？

**`ModelMetaAll()` 走 5 秒 L1 缓存**（`relay_effort_normalize.go:62` 注释）：

```go
// 走 ModelMetaAll 的内存缓存（5s L1），不在请求路径上加 DB 查询。
```

`ModelCapInt` 则**直接查 DB，不走缓存**（`contextmode.go:23-25`）。

**状态：已由源码确认**

| 函数 | 缓存 | 影响 |
|---|---|---|
| `ModelCapInt` / `ModelCapIntFor` | 无（每次查 DB） | 配置改动立即生效 |
| `ModelMetaAll()` | 5s L1 | 最多 5 秒延迟 |

### 4.7 ⚠️ 新发现：两处仍按别名查 `ModelMetaAll`

**（a）`prepare_part3.go:154-169` `effectiveThinkingMode`**

```go
func (a *App) effectiveThinkingMode(src map[string]any, model string) int {
	// 模型级：model_meta.thinking_mode
	if mm := a.ModelMetaAll()[intOf(src, "id")][model]; mm != nil {   // ★ model 可能是别名
		if mm.ThinkingMode == ThinkingModeOn || mm.ThinkingMode == ThinkingModeOff {
			return mm.ThinkingMode
		}
	}
	// 源级：api_sources.thinking_mode
	switch intOf(src, "thinking_mode") {
	case ThinkingModeOn:  return ThinkingModeOn
	case ThinkingModeOff: return ThinkingModeOff
	}
	return ThinkingModeAuto
}
```

**（b）`relay_effort_normalize.go:62-64` `effortJSONCapability`**

```go
func (a *App) effortJSONCapability(sourceID int, model string) (ThinkCapability, bool) {
	mm := a.ModelMetaAll()[sourceID][model]      // ★ model 可能是别名
	if mm == nil || strings.TrimSpace(mm.EffortJSON) == "" {
		return ThinkCapability{}, false
	}
	...
}
```

**这两处与已修复的 `ModelCapInt` 是同一类错位。**
状态：已由源码确认（是缺陷）；影响面：**推测，尚未验证**。

**生产库中 `thinking_mode` 的实际分布**（用于判断影响面）：

（见 07 文档的生产快照；本节先标注为待核实）

---

## 5. 模型名变换全表（客户端视角 vs 上游视角）

| 客户端请求 | 可能落到的源 | 上游真实模型 | 客户端是否感知 |
|---|---|---|---|
| deepseek-flash | 11 openruter | openrouter/free | ❌ |
| deepseek-flash | 66 Trae | DeepSeek-V4-Flash | ❌ |
| deepseek-flash | 72 AMD | DeepSeek-V4.1-Flash | ❌ |
| deepseek-flash | 73 魔塔 | deepseek-ai/DeepSeek-V4.1-Flash-1017 | ❌ |
| deepseek-flash | 75 麦块 | deepseek-v4.1-flash-1017 | ❌ |
| deepseek-flash | **76 讯飞** | **spark-x2.6** | ❌ |
| deepseek-flash | **77 moss** | **nex-n2.6-2026-11-05** | ❌ |
| deepseek-flash | 79 WorkBuddy | deepseek-v4-flash | ❌ |
| deepseek-flash | 298 tokenrouter | deepseek/deepseek-v4.1-flash-1017-free | ❌ |
| deepseek-flash | 299 qoder | dfmodel | ❌ |

**状态：已由生产数据确认**

---

## 6. 待深挖（移交后续）

| # | 疑点 | 需验证方式 |
|---|---|---|
| 1 | 源 76 / 77 的 `spark-x2.6` / `nex-n2.6` 到底是什么模型 | 直连上游查询 /models |
| 2 | `thinking_mode` 别名错位的实际影响面 | 查生产库 thinking_mode 分布 |
| 3 | 故障切换后预算不重算的实际风险 | 构造跨窗口差异的切换场景实测 |
| 4 | 客户端能否感知到换了模型 | 检查响应体 `model` 字段返回什么 |
