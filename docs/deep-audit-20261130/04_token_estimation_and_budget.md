# 04 · Token 估算与上下文预算系统

> 采集时间：2026-11-30 17:25 (Asia/Shanghai)
> **本阶段只读采集**

---

## 1. Token 估算算法（完整实现）

### 1.1 核心常量（`contextbudget.go:31-63`）

```go
// TokenMsgOverhead 每条消息的固定结构开销（role/分隔符等）
const TokenMsgOverhead = 4

// TokenCJKPerChar CJK 字符的 token 系数（token/字）
// 0.6 ≈ 1.67 字符/token，依据是线上实测 1.97 字符/token 再留约 20% 余量。
const TokenCJKPerChar = 0.6

const (
	CtxSafetyMargin     = 0.05     // 安全边际：窗口的 5%
	CtxMaxOutputCap     = 65536    // 输出预留硬上限
	CtxProtectRatio     = 0.6      // 保护模式预算比例
	CtxFallbackMaxOutput = 8192    // 输出上限通用兜底
	CtxProbeMaxAttempts = 3
)
```

### 1.2 文本估算（`contextbudget.go:79-94`）

```go
func EstTokensText(text string, ratio *float64) int {
	if text == "" {
		return 0
	}
	chars := runeCount(text)
	if chars == 0 {
		return 0
	}
	if ratio != nil && *ratio > 0 {
		return int(math.Ceil(float64(chars) / *ratio))    // 有校准系数：直接除
	}
	bytes := len(text)
	// UTF-8 多字节额外字节数的一半 ≈ CJK 字符数
	cjk := int(math.Max(0, math.Min(float64(chars), float64(bytes-chars)/2)))
	return int(math.Ceil(float64(cjk)*TokenCJKPerChar + float64(chars-cjk)*0.25))
}
```

**算法**：
- 有 `token_chars_ratio`（字符/token）→ `ceil(chars / ratio)`
- 无 → `ceil(cjk × 0.6 + (chars-cjk) × 0.25)`
- CJK 字符数用 `(bytes - chars) / 2` 反推

**状态：已由源码确认**

### 1.3 消息估算（`contextbudget.go:112-151`）

```go
func EstTokensMessage(m any, ratio *float64) int {
	mm, ok := m.(map[string]any)
	if !ok {
		return 0
	}
	return EstTokensText(messageText(mm), ratio) + TokenMsgOverhead
}

func messageText(mm map[string]any) string {
	var b strings.Builder
	if s, ok := mm["content"].(string); ok {
		b.WriteString(s)
	} else if arr, ok := mm["content"].([]any); ok {
		for _, part := range arr {
			if pm, ok := part.(map[string]any); ok {
				if t, ok := pm["text"].(string); ok {     // ★ 只取 text
					b.WriteString(t)
				}
			}
		}
	}
	if tcs, ok := mm["tool_calls"].([]any); ok {
		for _, tc := range tcs {
			tcm, ok := tc.(map[string]any)
			if !ok { continue }
			b.WriteString(strOf(tcm, "id"))
			if fn, ok := tcm["function"].(map[string]any); ok {
				b.WriteString(strOf(fn, "name"))
				b.WriteString(strOf(fn, "arguments"))
			}
		}
	}
	return b.String()
}
```

**计入的内容**：`content`（字符串或数组里的 `text`）、`tool_calls`（id/name/arguments）
**每条消息固定 +4 token**

---

## 2. 【重大发现】多模态内容完全不计入 Token 估算

### 2.1 源码证据

`messageText` 只提取 `text` 字段（`contextbudget.go:129-136`）：

```go
} else if arr, ok := mm["content"].([]any); ok {
	for _, part := range arr {
		if pm, ok := part.(map[string]any); ok {
			if t, ok := pm["text"].(string); ok {     // ← 只认 text
				b.WriteString(t)
			}
		}
	}
}
```

**`image_url` / `input_audio` / `video` / `audio` 全部被忽略。**

`messageChars`（`trae_part5.go:60-82`，裁剪用的字符预算）同样只算 `text`：

```go
func messageChars(m any) int {
	...
	} else if arr, ok := mm["content"].([]any); ok {
		for _, b := range arr {
			if bm, ok := b.(map[string]any); ok {
				if t, ok := bm["text"].(string); ok {    // ← 只认 text
					n += len(t)
				}
			}
		}
	}
	...
}
```

**状态：已由源码确认**

### 2.2 用 grep 验证

```bash
$ grep -n "image_url|input_audio|video|audio_url" internal/app/contextbudget.go
（无输出）
```

**状态：已由实际执行确认**

### 2.3 影响（推测，尚未验证，但风险很高）

| 场景 | 实际 token 消耗 | 网关估算 | 低估倍数 |
|---|---|---|---|
| 一张 1024×1024 图片（OpenAI 口径约 765 token） | 765 | **0** | ∞ |
| 一段 60 秒音频（约 1,200 token） | 1,200 | **0** | ∞ |
| 20 张图片的对话 | ~15,300 | **0** | ∞ |

**这直接对应您提的场景 B**：

> 「Token 数量没有超限，但模型回答明显变差。可能是 reasoning_content、
> 工具调用历史或多模态内容在转换时丢失。」

也对应场景 D：

> 「请求显示成功，但模型没有看到完整历史。可能是上游截断。」

**具体风险**：用户发一张图 + 长文本，网关只算文本 token，判定「未超预算」放行；
上游实际 token 远超预算 → **上游静默截断或 400**。用户看到的就是「模型没看到图/失忆」。

### 2.4 是否影响当前生产？

需要核实：是否有源配置了 `vision_models`，以及实际有多少多模态请求。
（见 07 文档生产快照）

---

## 3. token_chars_ratio 配置现状

### 3.1 生产库实测

```sql
SELECT COUNT(*) total, SUM(token_chars_ratio IS NULL) null_cnt,
       SUM(token_chars_ratio IS NOT NULL) set_cnt FROM api_sources;
```

| total | null_cnt | set_cnt |
|---|---|---|
| 20 | **19** | **1** |

唯一设置了的是：

| id | name | token_chars_ratio |
|---|---|---|
| 66 | Trae（字节 Trae CN） | 1.750 |

**状态：已由生产数据确认**

### 3.2 后果（已由实际测试确认）

前次实测（见 `docs/上下文审计报告-20261130.md`）：

| 源 | 网关估算 | 上游实际 | 偏差 |
|---|---|---|---|
| 9 日日新 | 256,001 token | 159,631 token | **高估 60.4%** |

因为源 9 的 `token_chars_ratio` 是 NULL，只能按字符构成估算。
测试文本是重复英文，真实 6.41 字符/token，网关按 4.0 字符/token 估算。

**状态：已由实际测试确认**

### 3.3 ⚠️ 双向偏差风险

| 内容类型 | 网关估算 | 真实 | 方向 |
|---|---|---|---|
| 重复英文（低熵） | 4.0 字符/token | 6.41 字符/token | **高估 60%** → 误拒 |
| 中文（0.6 token/字） | 1.67 字符/token | 约 1.97 字符/token | 略高估 |
| **代码/JSON（高熵）** | 4.0 字符/token | 可能 3 字符/token | **可能低估** |
| **图片/音频** | **0** | 数百~数千 | **严重低估** |

**这是「同一套系数应对所有内容」的固有缺陷。**

---

## 4. 上下文预算计算公式

### 4.1 公式（`contextbudget_part2.go:93-107`）

```
budget = window
if mode == CtxProtect:
    budget = floor(window × 0.6)
budget = floor(budget - reserve - budget × 0.05)
if budget < 0: budget = 0

messages预算 = budget - EstTokensTools(tools)
```

其中 `reserve`（`contextbudget_part2.go:72-91`，修复后）：

```go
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
	reserve = maxOut                    // 客户端没声明 → 模型上限
} else if maxOut > 0 && reserve > maxOut {
	reserve = maxOut                    // 客户端要超上限 → 以模型上限为准
}
if reserve > CtxMaxOutputCap {          // 65536 硬顶
	reserve = CtxMaxOutputCap
}
```

**状态：已由源码确认**

### 4.2 四个配置项的去向（关键澄清）

| 配置 | 在哪读 | 如何参与 | 是否影响放行 |
|---|---|---|---|
| `context_window` | `ModelCapIntFor(src, model, "context_window")` | 预算基数 | **✅ 是（窗口为 NULL 则不判定）** |
| `max_output_tokens` | `ModelCapIntFor(src, model, "max_output_tokens")` | ① 预算里作 reserve 兜底 ② `MaxOutputLimit` 封顶实际 `max_tokens` | **✅ 是** |
| `input_budget_tokens` | **已不读取**（`1b08377` 移除） | 无 | **❌ 否** |
| `max_input_tokens` | **不存在此列** | — | **❌ 否** |

**状态：已由源码 + 生产数据确认**

**⚠️ 注意 `max_input_tokens` 在本项目中根本不存在。**
`model_meta` 表只有 `context_window` / `max_output_tokens` / `input_budget_tokens`。
外部审查若按 `max_input_tokens` 查找会找不到——这是**列名不存在**，不是遗漏。

---

## 5. NULL / 0 / 缺失 / 异常的处理

### 5.1 `context_window`

| 值 | 行为 | 代码 |
|---|---|---|
| NULL | 不产出预算 → 原样放行 | `contextbudget_part2.go:52-54` |
| 0 | 同 NULL（`<= 0` 判断） | 同上 |
| 负数 | 同 NULL | 同上 |
| 正常值 | 进入公式 | `:55-107` |

### 5.2 `max_output_tokens`

| 值 | 行为 |
|---|---|
| NULL | `maxOut = 0` → reserve 只看客户端值 |
| 0 | 同上 |
| 正常值 | 作 reserve 兜底 + `MaxOutputLimit` 封顶 |

### 5.3 `token_chars_ratio`

`contexttrim_calc.go:15-25`：

```go
func ctxCharsRatio(src map[string]any) *float64 {
	v, ok := src["token_chars_ratio"]
	if !ok || v == nil {
		return nil
	}
	f := floatOf(src, "token_chars_ratio")
	if f > 0.5 && f < 20.0 {        // ★ 范围守卫
		return &f
	}
	return nil                       // 越界视为无校准
}
```

**越界（≤0.5 或 ≥20）视为无校准**，回退到字符构成估算。

### 5.4 Token 估算失败如何处理？

**不会失败**。`EstTokensText` 是纯算术，任何输入都返回一个数。
- 空字符串 → 0
- 非 map 消息 → 0
- `content` 不是 string 也不是 []any → 0

**状态：已由源码确认**

**⚠️ 这意味着「估算失败」会被静默当作 0 token**——与多模态问题同源。

### 5.5 预算计算溢出如何处理？

`contextbudget_part2.go:103-105`：

```go
if budget < 0 {
	budget = 0
}
```

只有下溢保护（负数→0）。**上溢无保护**，但 Go `int` 是 64 位，
窗口值最大 1,048,576，乘 0.6/0.05 不可能溢出。

**状态：已由源码确认**

### 5.6 不同协议是否使用不同估算方式？

**不。** `CtxApply` 对 `body` 的 `messages` 做估算，与协议无关。
但 **Trae 协议有第二套字符预算**（`api_sources.context_budget_chars`）。

`trae_part4.go` 的裁剪受 `CtxTrimAllowedFor(body)` 控制（`1b08377` 修复后）。

---

## 6. 裁剪算法（TraeTrimMessages）

### 6.1 调用链

```
CtxApply (contexttrim.go:37)
  └─ ctxApplyWithBudget (:53)
       ├─ EstTokensMessages (:61)          ← 估算
       ├─ EstTokensTools (:62)
       ├─ if budget.Tokens == nil → 放行 (:66)
       ├─ if est <= msgBudget → 放行 (:74)
       ├─ if !CtxTrimAllowed → 400 拒绝 (:82)
       └─ ctxTrimToBudget (:89)
            ├─ sysTokens > msgBudget → 400 (:62)
            ├─ allowedChars = totalChars × msgBudget / est (:67)
            └─ TraeTrimMessages(msgs, allowedChars) (:72)
```

### 6.2 裁剪的关键特性（状态：已由源码确认）

1. **从最早的消息开始删**（`TraeTrimMessages` 按轮次从旧到新）
2. **system 消息必留**（`ctxTrimToBudget` 单独检查 `sysTokens > msgBudget`）
3. **按字符比例换算**：`allowedChars = totalChars × msgBudget / est`
4. **system 本身超预算 → 直接 400**，不裁剪

### 6.3 ⚠️ 裁剪的隐蔽风险（推测，尚未验证）

`allowedChars` 是按**估算比例**换算的字符数：

```go
allowedChars = int(math.Floor(float64(totalChars) * float64(msgBudget) / float64(est)))
```

若 `est` 因多模态问题被低估（图片算 0），则 `allowedChars` 会被算**偏大**，
裁剪后实际 token 仍超预算 → **上游静默截断**。

---

## 7. 生产配置快照（本节相关）

| 配置 | 值 |
|---|---|
| `context_guard_mode` | 0（透明） |
| `context_trim_accept` | **0（不裁剪）** |
| `context_guard_warn_tokens` | 200000 |
| 设置了 `token_chars_ratio` 的源 | **1 / 20**（仅 Trae 1.75） |

---

## 8. 小结：可能导致「上下文丢失/降智」的估算层原因

| # | 原因 | 证据强度 | 影响 |
|---|---|---|---|
| 1 | **多模态内容不计 token** | 已由源码确认 | 图片/音频对话超限无感知 |
| 2 | `token_chars_ratio` 仅 1/20 源配置 | 已由生产数据确认 | 估算偏差可达 ±60% |
| 3 | 估算偏差导致误拒（高估） | 已由实际测试确认 | 明明能过被拒 |
| 4 | 估算偏差导致漏判（低估） | 推测，尚未验证 | 上游静默截断 |
| 5 | `context_window` NULL 的源完全不判定 | 已由源码+实测确认 | 零保护 |
| 6 | 裁剪按字符比例换算，估算错则裁剪错 | 推测，尚未验证 | 裁了仍超限 |

**移交 09 汇总。**
