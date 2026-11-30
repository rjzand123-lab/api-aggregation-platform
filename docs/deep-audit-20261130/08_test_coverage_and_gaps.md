# 08 · 测试覆盖与缺口

> 采集时间：2026-11-30 17:45 (Asia/Shanghai)
> **本阶段只读采集，未新增任何测试**

---

## 1. 测试总览

| 指标 | 数值 |
|---|---|
| 测试文件数 | **27** |
| 测试函数数 | **约 160** |
| 测试代码总行数 | **3,125** |
| 全量执行结果 | **全绿** |

### 1.1 测试文件清单

| 文件 | 行数 | 主题 |
|---|---|---|
| internal/app/abilities_test.go | 68 | 模型能力/别名展开 |
| internal/app/baseurl_test.go | 119 | base_url 归一化 |
| internal/app/contextcooldown_test.go | 221 | 上下文冷却 |
| internal/app/contextreserve_test.go | 97 | **输出预留** |
| internal/app/cooldown_sec_test.go | 117 | 冷却秒数 |
| internal/app/crosstier_test.go | 167 | 跨档位倍率 |
| internal/app/ctxreal_test.go | 54 | **真实场景超限拒绝** |
| internal/app/doubao_body_test.go | 154 | 豆包请求体 |
| internal/app/doubao_catalog_test.go | 69 | 豆包目录 |
| internal/app/doubao_test.go | 107 | 豆包流式 |
| internal/app/esttoken_test.go | 104 | **Token 估算** |
| internal/app/holiday_test.go | 141 | 节假日倍率 |
| internal/app/inputbudget_test.go | 99 | **输入预算推导** |
| internal/app/modelcap_for_test.go | 68 | **别名感知能力读取** |
| internal/app/qoder_stream_usage_test.go | 87 | qoder usage |
| internal/app/rating_test.go | 107 | 评分 |
| internal/app/relaycreditrecover_test.go | 151 | 反代积分恢复 |
| internal/app/sessionagent_test.go | 148 | 会话绑定 |
| internal/app/sessionbind_calib_test.go | 106 | 会话绑定校准 |
| internal/app/sessionfingerprint_test.go | 200 | 会话指纹 |
| internal/app/sourcekey_toggle_test.go | 47 | 密钥开关 |
| internal/app/tier_effective_test.go | 161 | 档位生效 |
| internal/app/tier_perms_test.go | 100 | 档位权限 |
| internal/app/trimctx_test.go | 107 | **裁剪开关传递** |
| internal/httpsrv/sessionobserve_test.go | 59 | 会话头观测 |
| internal/httpsrv/userlogs_test.go | 155 | 用户日志脱敏 |
| internal/httpsrv/userquota_test.go | 112 | 用户额度 |

---

## 2. 按主题分类的覆盖情况

### 2.1 上下文预算测试（覆盖良好）

| 测试 | 验证内容 |
|---|---|
| TestCtxApplyRejectsByDefault | 超限默认 400 拒绝 |
| TestCtxApplyTrimsWhenAccepted | 开关打开时裁剪 |
| TestCtxApplyUnknownWindowPasses | 窗口未知时放行 |
| TestCtxTrimAcceptedModes | 三种模式的裁剪口径 |
| TestCtxTrimKeyLevelOverride | 密钥级 trim_accept 覆盖 |
| TestCtxTrimAllowedForFallback | body 无私有键时的兜底 |
| TestTrimCtxRoundTrip | SetTrimCtx/StripTrimCtx 往返 |
| TestBudgetIgnoresProbeWhenWindowKnown | 窗口已知时忽略探测值 |
| TestProbeNeverDecidesBudget | 探测值不决定预算 |
| **TestRealWorldOverflowGetsRejected** | **真实场景（ctxreal_test.go）** |

### 2.2 Token 估算测试（覆盖中等）

| 测试 | 验证内容 |
|---|---|
| TestEstTokensChineseNotUnderestimated | 中文不被低估 |
| TestEstTokensMatchesProductionCalibration | 与生产校准对齐（实测偏差 4%） |
| TestEstTokensASCIICheap | ASCII 便宜 |
| TestEstTokensMessageChineseContent | 中文消息 |
| TestEstTokensMessageToolCalls | tool_calls 计入 |
| TestEstTokensCalibrationRatioWins | 校准系数优先 |

### 2.3 输出预留测试（覆盖良好但实现有问题）

| 测试 | 验证内容 |
|---|---|
| TestReserveUsesClientValue | 客户端值优先 |
| TestReserveFallbackToModelCap | 未声明时用模型上限 |
| TestReserveClientExceedsModelCap | 超上限时以模型上限为准 |
| TestReserveHardCap | 65536 硬顶 |
| TestReserveMaxCompletionTokens | 三字段名 |

**⚠️ 但见第 4 节的实现缺陷。**

### 2.4 模型映射测试（覆盖良好）

| 测试 | 验证内容 |
|---|---|
| TestModelCapIntForResolvesAlias | 别名归一 |
| TestModelCapIntForRealNameUnchanged | 真名不改写 |
| TestModelCapIntForNoAliasUnchanged | 无别名表零影响 |
| TestModelCapIntForNilSrc | nil src 不 panic |
| TestModelCapIntForUnknownColumn | 非法列名拒绝（防注入） |
| TestAbilitiesWithAliases_AliasIncluded | 别名纳入能力索引 |
| TestAbilitiesWithAliases_NoAliasUnchanged | 无别名不变 |
| TestAbilitiesExpandModels_* | 模型展开（4 个） |

### 2.5 协议转换测试（覆盖**薄弱**）

| 测试 | 协议 | 验证内容 |
|---|---|---|
| TestDoubaoBody_* | 豆包 | 请求体（3 个） |
| TestDoubaoParseFrames_* | 豆包 | 帧解析（4 个） |
| TestDoubaoStream_* | 豆包 | 流式（4 个） |
| TestDoubaoNormalize_* | 豆包 | 归一化（2 个） |
| TestDoubaoCredentialError_* | 豆包 | 凭据错误 |
| TestDoubaoCatalogModels_* | 豆包 | 目录（2 个） |
| TestQoderStream* | qoder | 流式 usage（3 个） |

**⚠️ 只有豆包和 qoder 有协议测试。openai / anthropic / workbuddy / trae / kiro / gemini-cli 完全没有。**

### 2.6 故障转移测试（覆盖**薄弱**）

| 测试 | 验证内容 |
|---|---|
| TestExhaustedBatchFallsBack | 批次耗尽回退 |
| TestAllNoCreditRequiresEveryCandidate | 全部无积分判定 |
| TestEmptySet / TestBatchIndependence | 批次独立性 |
| TestUnlimitedBatch / TestDisabledBatchIgnored | 批次开关 |
| TestFIFOOrder | 顺序 |

**⚠️ 没有测试覆盖 `ProxyWithFailover` 本身、切源后预算重算、400 降级重试。**

---

## 3. 完全没有测试覆盖的环节（重要缺口）

| # | 环节 | 源码位置 | 风险 |
|---|---|---|---|
| 1 | **`UpstreamNormalizeOpenAIBody` 删 reasoning_content** | upstream_part2.go:142 | 高 |
| 2 | **`ResponsesToChatRequest` 丢多模态** | responses.go:87 | 高 |
| 3 | **`ResponsesInputToMessages` content 数组只取 text** | responses.go:20 | 高 |
| 4 | **多模态 token 估算（image/audio/video）** | contextbudget.go:124 | **极高** |
| 5 | **`ProxyWithFailover` 切源后预算不重算** | failover_part3.go:86 | 高 |
| 6 | **`effectiveThinkingMode` 按别名查 ModelMetaAll** | prepare_part3.go:154 | 中 |
| 7 | **`effortJSONCapability` 按别名查 ModelMetaAll** | relay_effort_normalize.go:62 | 中 |
| 8 | `ChatRequestToAnthropic`（anthropic 协议） | — | 中 |
| 9 | `WorkBuddyPrepareBody`（workbuddy 协议） | — | 中 |
| 10 | `TraeBuildRequest` / `TraeTrimMessages` | trae_part4.go | 中 |
| 11 | `KiroBuildRequest`（kiro 协议） | — | 低 |
| 12 | `GeminiCLIConvert`（gemini-cli 协议） | geminicli_convert.go | 中 |
| 13 | `retryWithSuggestedForm` / `retryWithDegradedBody` | failover_degrade.go | 中 |
| 14 | `sanitizeChatMessages` 丢弃空 assistant | failover_part7.go | 中 |
| 15 | 流式响应转换（各协议 `*_stream*.go`） | — | 中 |
| 16 | `ClampMaxOutput` 三字段封顶 | maxoutput_clamp.go:100 | 中 |

**状态：已由源码 + 测试清单交叉确认**

---

## 4. 【重要】现有测试的缺陷

### 4.1 `contextreserve_test.go` 复刻逻辑而非调用生产代码

**问题**：第 38-57 行的 `reserveFor` 是**手工复刻**生产逻辑：

```go
// reserveFor 复刻生产逻辑，供纯函数测试
//
// 保持与 contextbudget_part2.go 的 reserve 段逐行同构；若生产逻辑变了，
// 下面的用例会立刻失败，提醒同步。
func reserveFor(window, maxOut int, body map[string]any) int {
	clientMax := 0
	for _, f := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens"} {
		...
	}
	reserve := clientMax
	if reserve == 0 {
		reserve = maxOut
	} else if maxOut > 0 && reserve > maxOut {
		reserve = maxOut
	}
	if reserve > CtxMaxOutputCap {
		reserve = CtxMaxOutputCap
	}
	return reserve
}
```

**后果**：
- 若生产代码的 reserve 逻辑被改错（如把 `else if` 改成 `if`），
  这些测试**仍然全部通过**
- 注释说「若生产逻辑变了，下面的用例会立刻失败」——**这是错的**，
  因为测试调用的是副本，不是生产代码

**状态：已由源码确认**

### 4.2 `budgetReserve` 是死代码

第 16-32 行的 `budgetReserve` 函数**未被任何测试调用**：

```go
// budgetReserve 用给定 body 算 reserve（走 CtxApplyWithBudget 的纯策略入口）
func budgetReserve(t *testing.T, window, maxOut int, body map[string]any) int {
	t.Helper()
	b := CtxBudget{...}
	...
	_ = b
	res := reserveFor(window, maxOut, body)
	_ = w
	return res
}
```

**状态：已由源码确认**

### 4.3 对比：`modelcap_for_test.go` 是有效测试

它调用**真实的** `SourceRequestModelName`：

```go
func TestModelCapIntForResolvesAlias(t *testing.T) {
	src := aliasTestSrc()
	if got := SourceRequestModelName(src, "deepseek-flash"); got != "deepseek-v4-flash" {
		t.Fatalf("别名归一失败：得到 %q，期望 deepseek-v4-flash", got)
	}
}
```

**这个测试是有效的**——如果 `SourceRequestModelName` 改错，它会失败。

### 4.4 为什么 `CtxBudgetFor` 难以直接测？

`CtxBudgetFor` 需要 `a.DB` 读 `model_meta`。当前测试基础设施没有 DB 夹具。

**改进方向**（供外部审查参考，本阶段不实施）：
把「reserve 计算」抽成纯函数 `computeReserve(maxOut int, body map[string]any) int`，
让 `CtxBudgetFor` 和测试都调用它。

---

## 5. 现有测试的实际执行结果

### 5.1 全量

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

### 5.2 上下文相关逐条

```
=== RUN   TestCtxApplyRejectsByDefault              --- PASS (0.42s)
=== RUN   TestCtxApplyTrimsWhenAccepted             --- PASS (0.46s)
=== RUN   TestCtxApplyUnknownWindowPasses           --- PASS (0.46s)
=== RUN   TestCtxTrimAcceptedModes                  --- PASS (0.00s)
=== RUN   TestCtxTrimKeyLevelOverride               --- PASS (0.00s)
=== RUN   TestReserveUsesClientValue                --- PASS (0.00s)
=== RUN   TestReserveFallbackToModelCap             --- PASS (0.00s)
=== RUN   TestReserveClientExceedsModelCap          --- PASS (0.00s)
=== RUN   TestReserveHardCap                         --- PASS (0.00s)
=== RUN   TestReserveMaxCompletionTokens             --- PASS (0.00s)
=== RUN   TestEstTokensChineseNotUnderestimated      --- PASS (0.00s)
=== RUN   TestEstTokensMatchesProductionCalibration  --- PASS (0.01s)  估算 204300，真实约 195939，偏差 4%
=== RUN   TestEstTokensASCIICheap                   --- PASS (0.00s)
=== RUN   TestEstTokensMessageChineseContent        --- PASS (0.00s)
=== RUN   TestEstTokensMessageToolCalls             --- PASS (0.00s)
=== RUN   TestEstTokensCalibrationRatioWins         --- PASS (0.00s)
=== RUN   TestModelCapIntForResolvesAlias           --- PASS (0.00s)
=== RUN   TestModelCapIntForRealNameUnchanged       --- PASS (0.00s)
=== RUN   TestModelCapIntForNoAliasUnchanged        --- PASS (0.00s)
=== RUN   TestModelCapIntForNilSrc                  --- PASS (0.00s)
=== RUN   TestModelCapIntForUnknownColumn           --- PASS (0.00s)
=== RUN   TestBudgetIgnoresProbeWhenWindowKnown     --- PASS (0.00s)
=== RUN   TestTrimCtxRoundTrip                      --- PASS (0.00s)
=== RUN   TestCtxTrimAllowedForFallback             --- PASS (0.00s)
PASS
ok  	aiapigo/internal/app	1.373s
```

---

## 6. 覆盖缺口优先级建议（供外部审查判断）

| 优先级 | 缺口 | 理由 |
|---|---|---|
| **P0** | 多模态 token 估算 | 当前算 0，图片对话完全无保护 |
| **P0** | Responses→Chat 转换保真 | 图片/音频被丢弃 |
| **P0** | 切源后预算重算 | 跨源窗口差 5 倍 |
| **P1** | reasoning_content 删除的影响 | 上下文保真 |
| **P1** | openai/anthropic/workbuddy 协议转换 | 无任何测试 |
| **P1** | `contextreserve_test.go` 改调真实函数 | 当前测试无效 |
| **P2** | 400 降级重试 | 影响请求次数 |
| **P2** | 流式响应转换 | 各协议独立 |
| **P3** | kiro / gemini-cli 协议 | 使用量低 |

---

## 7. 可执行的只读测试（本阶段已做）

本阶段**已执行**的只读测试：

| 测试 | 命令 | 结果 |
|---|---|---|
| 全量单元测试 | `go test ./...` | 全绿 |
| 上下文相关测试 | `go test -run 'TestCtx|TestBudget|...'` | 全绿 |
| 编译校验 | `go build -o /tmp/... ./cmd/aiapigo` | 通过 |
| go vet | `go vet ./internal/app/ ./internal/httpsrv/` | 无输出 |

**本阶段未进行**（按任务要求）：
- ❌ 高 Token 上游探测
- ❌ 生产数据写入
- ❌ 新增测试代码

---

## 8. 小结

| 维度 | 评价 |
|---|---|
| 单元测试数量 | 充足（160+ 函数） |
| 上下文预算测试 | **良好**（10 个专门用例） |
| Token 估算测试 | 中等（只测文本，不测多模态） |
| 模型映射测试 | **良好**（8 个） |
| 协议转换测试 | **薄弱**（只有豆包 + qoder） |
| 故障转移测试 | **薄弱**（无 ProxyWithFailover 级测试） |
| 测试实现质量 | **1 个文件无效**（contextreserve_test.go 复刻逻辑） |

**最需要补的三块**：多模态估算、Responses 转换、切源预算重算。
