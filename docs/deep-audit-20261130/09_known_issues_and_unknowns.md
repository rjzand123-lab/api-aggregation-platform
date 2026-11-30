# 09 · 已知问题与未知项汇总

> 采集完成时间：2026-11-30 17:50 (Asia/Shanghai)
> 本文件是 8 份证据文档的**索引与结论汇总**，供外部架构审查 AI 交叉核对。
>
> **本阶段未修改任何业务代码、生产配置、数据库数据。**
> **本阶段未进行高 Token 上游探测。**

---

## 0. 证据强度标记说明

本汇总中每个结论都带标记：

| 标记 | 含义 |
|---|---|
| **[源码]** | 已由源码确认（有代码位置与片段） |
| **[生产]** | 已由生产数据确认（有 SQL 与结果） |
| **[实测]** | 已由实际测试确认（有执行记录） |
| **[推测]** | 推测，尚未验证（明确了验证方法） |

---

## 1. 本次采集的 9 份文档索引

| 文件 | 内容 | 关键发现数 |
|---|---|---|
| 01_git_changes.md | 三个提交的完整 diff 与关键函数 | 1 个测试缺陷 |
| 02_request_lifecycle.md | 从 handleChat 到 ForwardOnceCtx 全链路 | 6 个待深挖疑点 |
| 03_model_identity_and_capability.md | 模型身份与能力识别 | **别名组 10 源漂移** |
| 04_token_estimation_and_budget.md | Token 估算与预算 | **多模态算 0** |
| 05_protocol_fidelity.md | 协议转换保真 | **reasoning_content 删除 / Responses 丢图** |
| 06_failover_and_retry.md | 故障转移与重试 | **切源预算不重算** |
| 07_production_snapshot.md | 生产库快照 | **运行版本≠磁盘版本 / 319K 截断** |
| 08_test_coverage_and_gaps.md | 测试覆盖 | 16 个未覆盖环节 |
| 09_known_issues_and_unknowns.md | 本文件 | 汇总 |

---

## 2. 【最高优先级】可能直接解释「降智」的 5 个缺陷

### 缺陷 A：多模态内容 Token 估算恒为 0

| 项目 | 内容 |
|---|---|
| **证据强度** | **[源码]** + **[实测 grep]** |
| **位置** | internal/app/contextbudget.go:124-140（`messageText`）<br>internal/app/trae_part5.go:60-82（`messageChars`） |
| **事实** | 两个函数都只提取 `"text"` 字段；`image_url` / `input_audio` / `video` 完全忽略 |
| **影响** | 含图片/音频的对话，网关估算 token 远低于真实值 → 判定「未超预算」放行 → 上游超限截断或 400 |
| **生产数据** | 57 个模型标记 `vision=1`；`/v1/responses` 7 天零使用（但 Chat 端点可能传图） |
| **对应您的场景** | **B（token 没超限但回答变差）、D（成功但没看到完整历史）** |
| **验证方式** | 构造「1 张图 + 少量文本」请求，对比网关估算 vs 上游 `prompt_tokens` |

```go
// contextbudget.go:129-136 —— 只认 text，图片直接跳过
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

---

### 缺陷 B：同一别名指向 10 个不同真实模型

| 项目 | 内容 |
|---|---|
| **证据强度** | **[生产]** |
| **位置** | 10 个源的 `api_sources.model_aliases` |
| **事实** | `deepseek-flash` 被映射到：`openrouter/free`、`DeepSeek-V4-Flash`、`DeepSeek-V4.1-Flash`、`deepseek-v4.1-flash-1017`、**`spark-x2.6`（讯飞）**、**`nex-n2.6-2026-11-05`（moss）**、`deepseek-v4-flash`、`dfmodel` 等 |
| **影响** | 客户端请求 `deepseek-flash`，实际可能落到讯飞星火或 moss 的模型。**能力、上下文习惯完全不同** |
| **生产数据** | 同别名下 `context_window` 从 200,000 到 1,048,576（**差 5.2 倍**） |
| **对应您的场景** | **A（模型映射错了，实际切到能力较低的模型）** |
| **验证方式** | 对源 76/77 直连查询 `/v1/models`，确认 `spark-x2.6` / `nex-n2.6` 的真实身份 |

---

### 缺陷 C：Responses API 转换丢弃图片/音频

| 项目 | 内容 |
|---|---|
| **证据强度** | **[源码]** |
| **位置** | internal/app/responses.go:20-84（`ResponsesInputToMessages`）<br>internal/app/responses.go:87-125（`ResponsesToChatRequest`） |
| **事实** | content 数组**只取 text**，图片/音频丢弃；`developer`→`system`；白名单外参数全丢 |
| **影响** | 使用 `/v1/responses` 的客户端传图，模型**完全看不到** |
| **生产数据** | 7 天内 `protocol_in` 全是 `chat`，**该路径当前未被触发** |
| **对应您的场景** | **B、D** |
| **验证方式** | 用 `/v1/responses` 发带图请求，检查上游 payload |

```go
// responses.go:29-38 —— content 数组只取 text
case []any:
	texts := make([]string, 0, len(c))
	for _, part := range c {
		if pm, ok := part.(map[string]any); ok {
			if t := strOf(pm, "text"); t != "" {     // ← 只认 text
				texts = append(texts, t)
			}
		}
	}
	content = strings.Join(texts, "\n")
```

---

### 缺陷 D：故障切换后上下文预算不重算

| 项目 | 内容 |
|---|---|
| **证据强度** | **[源码]**（缺陷存在）+ **[推测]**（实际影响） |
| **位置** | internal/httpsrv/chat_prepare.go:44（预算在此算一次）<br>internal/app/failover_part3.go:86-95（切源只改 model） |
| **事实** | 预算在 `chatPrepare` 阶段一次算好；切备源时只做 `backupBody["model"] = SourceMapModel(next, ...)`，**不重跑 `CtxApply` / `ClampMaxOutput`** |
| **影响** | 主源窗口 1,000,000、备源 200,000 时，按 1M 算的预算发给 200K 的源 |
| **生产数据** | 源 79（1,000,000）与源 11（200,000）同属 `deepseek-flash` 别名组 |
| **对应您的场景** | **C（直接调上游正常、过网关不正常）、D** |
| **验证方式** | 构造「主源失败 + 备源窗口小」场景，观察 `prompt_tokens` 是否超备源窗口 |

```go
// failover_part3.go:90-95 —— 只改模型名，不重算预算
backupBody := copyMap(body)
backupBody["model"] = SourceMapModel(next, clientModel)   // ← 只改这里
keys := a.SourceKeysEnabled(intOf(next, "id"))
nextBctx := bctx
nextBctx.SourceID = intOf(next, "id")
```

---

### 缺陷 E：源 79 上游静默截断（~320K 天花板）

| 项目 | 内容 |
|---|---|
| **证据强度** | **[生产]** |
| **位置** | internal/app/contextbudget_part2.go:52（窗口 NULL 不判定） |
| **事实** | 字符数从 428,469 到 627,892（差 46%），`prompt_tokens` 全卡在 319,180~319,840 |
| **影响** | 超 32 万 token 的部分被上游静默丢弃，网关 HTTP 200 无感知 |
| **生产数据** | 6 条精确记录（见 07 文档第 8 节）；源 79 占 1901/2244 请求（85%） |
| **对应您的场景** | **D（请求显示成功，但模型没看到完整历史）** |
| **验证方式** | 直连 WorkBuddy，逐步增大输入找精确边界（需私有协议实现） |

| id | prompt_chars | prompt_tokens | 字符/token |
|---|---|---|---|
| 70898 | 615,111 | **319,829** | 1.92 |
| 70871 | 627,892 | **319,180** | 1.97 |
| 70717 | 433,400 | **319,840** | 1.36 |
| 70223 | 548,896 | **319,426** | 1.72 |

---

## 3. 【中优先级】其他已确认缺陷

### 缺陷 F：reasoning_content 被无条件删除

| 项目 | 内容 |
|---|---|
| **证据强度** | **[源码]** |
| **位置** | upstream_part2.go:156-158 / trae_part3.go:51 / failover_part7.go:23-24 |
| **事实** | `delete(mm, "reasoning_content")` **原地修改**（`copyMap` 是浅拷贝） |
| **影响** | 历史 assistant 消息的思考链被剥离；且**首次 attempt 后不可恢复**（后续重试也拿不回） |
| **对应场景** | **B** |
| **生产数据** | `request_logs.reasoning_content_stripped` 7 天全为 0（说明客户端未传该字段，或该列未记） |

### 缺陷 G：两处仍按别名查 ModelMetaAll

| 项目 | 内容 |
|---|---|
| **证据强度** | **[源码]**（缺陷存在）+ **[推测]**（影响面） |
| **位置** | prepare_part3.go:156（`effectiveThinkingMode`）<br>relay_effort_normalize.go:63（`effortJSONCapability`） |
| **事实** | `ModelMetaAll()[sid][model]` 直接用 `model`（可能是别名） |
| **影响** | 别名请求的 `thinking_mode` / `effort_json` 配置读不到 → 回退到源级/自动 |
| **生产数据** | `thinking_mode` 全库为 0（无覆盖配置），**当前无实际影响**；但 `effort_json` 未统计 |

### 缺陷 H：输出预留测试是无效测试

| 项目 | 内容 |
|---|---|
| **证据强度** | **[源码]** |
| **位置** | internal/app/contextreserve_test.go:38-57 |
| **事实** | `reserveFor` 是**手工复刻**生产逻辑，不调用 `CtxBudgetFor` |
| **影响** | 生产 reserve 逻辑被改错时，测试**仍会通过** |
| **生产影响** | 无（只是测试保障失效） |

### 缺陷 I：单次请求最多打上游 5+ 次

| 项目 | 内容 |
|---|---|
| **证据强度** | **[源码]** |
| **位置** | failover_degrade.go:17-38, :57-80 |
| **事实** | 原始 1 次 + 形态转换 1 次 + 清洗 1 次 + 剥离 1 次 + 换密钥/换源 |
| **影响** | 成本与重复计费风险 |
| **对应场景** | 成本（非降智） |

### 缺陷 J：Token 估算系数仅 1/20 源配置

| 项目 | 内容 |
|---|---|
| **证据强度** | **[生产]** |
| **事实** | 20 个源中仅源 66（Trae）配了 `token_chars_ratio=1.750` |
| **影响** | 其余源按固定系数估算，偏差可达 ±60%（前次实测源 9 高估 60.4%） |
| **对应场景** | B（误拒）/ D（漏判） |

---

## 4. 【重要前提】运行版本与源码不一致

| 项目 | 值 |
|---|---|
| 生产进程启动 | 2026-11-30 **16:48:45** |
| 磁盘二进制 mtime | 2026-11-30 **16:55:56** |
| 磁盘 md5 | `bace3484aabc95cd254954e9a1842fa3` |

**证据强度：[实测]**（ps + stat 实际执行）

**结论**：进程加载的是 16:48 之前编译的二进制。

**⚠️ 外部审查必须注意**：
- 本次审计分析的源码 = HEAD `904c98b`
- 提交 `dbf7fd5`（别名归一 + 输出预留修复）已编译进磁盘二进制
- 但**运行中的进程可能仍是修复前逻辑**
- 因此**生产实测数据反映的可能是修复前行为**

**这解释了为什么 07 文档中源头 79/299 的别名行仍是「窗口 NULL → 不判定」**——
如果修复已生效，源 79 应该按真名行（1,000,000）判定。

---

## 5. 【未知项】需要第二阶段定向采集

| # | 未知项 | 为什么重要 | 采集方法 |
|---|---|---|---|
| 1 | **源 76 `spark-x2.6` / 源 77 `nex-n2.6` 的真实身份** | 可能根本不是 DeepSeek 模型 | 直连上游 `GET /v1/models`，或发探针请求看响应特征 |
| 2 | **源 79 WorkBuddy 的精确输入上限** | 32 万是推测值 | 需实现 WorkBuddy 私有协议（现有 `WorkBuddyPrepareBody` 可复用），做二分探测 |
| 3 | **源 299 qoder 的精确输入上限** | 同上 | 需 COSY 签名 + `Encode=1`，可复用 `QoderBuildRequest` |
| 4 | **切源后预算不重算的实际触发频率** | 判断缺陷 D 的严重程度 | 查 `request_logs` 中 `attempt_count>1` 且源窗口差异大的记录 |
| 5 | **多模态请求的实际占比** | 判断缺陷 A 的严重程度 | 查 `request_logs.request_body` 中含 `image_url` 的比例（载荷已落盘） |
| 6 | **`effort_json` 在别名行的配置情况** | 判断缺陷 G 的影响面 | `SELECT source_id, model_id FROM model_meta WHERE effort_json IS NOT NULL` |
| 7 | **各协议的多模态处理细节** | anthropic/workbuddy/doubao/trae 是否丢图 | 逐个读 `*BuildBody` / `*Convert` 函数 |
| 8 | **流式 vs 非流式的字段差异** | 流式是否丢 reasoning | 对比 `*_stream.go` 与 `*_aggregate.go` |
| 9 | **上游返回的 `model` 字段客户端能否看到** | 用户是否能发现换了模型 | 检查 `chatWriteOnce` 是否改写响应 `model` |
| 10 | **429 重试是否导致重复计费** | 成本风险 | 查同一 `session` 短时间内多次 `attempt` 的记录 |

---

## 6. 三个「为什么」的初步回答（供审查参考）

### 6.1 为什么网关没删历史，模型仍然失忆？

**两条独立路径**：

1. **模型被换掉了**（缺陷 B）——客户端请求 `deepseek-flash`，实际落到
   `spark-x2.6`（讯飞）或 `nex-n2.6`（moss）。这是完全不同的模型，
   自然「不记得 DeepSeek 的对话风格」。
2. **上游静默截断**（缺陷 E）——源 79 超 32 万 token 被上游丢弃，
   网关 HTTP 200 无感知。

**证据**：生产数据同时显示这两点（10 源别名组 + 319K 卡点）。

### 6.2 为什么 Token 没超限，回答却变差？

**三个可能**：

1. **估算低估**（缺陷 A/J）——图片算 0，或系数不准 → 实际符号数远超估算
2. **切源后预算失效**（缺陷 D）——按大窗口算的预算发给小窗口源
3. **reasoning_content 被删**（缺陷 F）——模型少了思考链上下文

### 6.3 为什么直连上游正常，过网关不正常？

**四个可能**：

1. **切源**（缺陷 D）——直连固定一个源，网关会切
2. **参数被改**——`ClampMaxOutput` 缩短 `max_tokens`；`CapMaxOutputTokens` 截断
3. **reasoning_content 被删**（缺陷 F）
4. **多模态被丢/被低估**（缺陷 A/C）

---

## 7. 生产环境关键指标速查

| 指标 | 值 | 来源 |
|---|---|---|
| 模型配置总数 | 642 | [生产] |
| 窗口 NULL | 96（15.0%） | [生产] |
| 输出上限 NULL | 131（20.4%） | [生产] |
| input_budget 已配 | 16（**不参与判定**） | [生产] |
| 多模态模型 | 57 | [生产] |
| 配了 token_chars_ratio | **1/20** | [生产] |
| 源的协议分布 | openai 17 / workbuddy 1 / qoder 1 / trae 1 | [生产] |
| 7 天请求数 | 2244 | [生产] |
| 7 天裁剪 | 68（源 299 占 67） | [生产] |
| 7 天失败 | 624（其中 575 是客户端断开） | [生产] |
| `context_trim_accept` | **0（不裁剪）** | [生产] |
| `context_guard_mode` | 0（透明） | [生产] |
| 源 79 最大 prompt_tokens | **319,840** | [生产] |
| `/v1/responses` 使用量 | **0** | [生产] |

---

## 8. 本阶段合规声明

### 8.1 未做的事

- ❌ 未修改任何业务代码（`git status` 干净）
- ❌ 未修改任何生产配置（`settings` 表未动）
- ❌ 未修改任何数据库数据
- ❌ 未进行高 Token 上游探测
- ❌ 未新增测试代码

### 8.2 做过的事

- ✅ 读取源码 40+ 个文件
- ✅ 执行 `go test ./...`（只读）
- ✅ 执行 `go build` 到 `/tmp`（不影响生产）
- ✅ 执行只读 SQL 查询 60+ 条
- ✅ 读取生产日志与进程状态

### 8.3 脱敏保证

输出的所有内容**不含**：
- API Key 明文 / access_token / 密码 / 签名密钥
- 用户完整对话内容
- 任何可用于直接调用上游的凭据

---

## 9. 建议的下一阶段（供外部审查决定）

| 优先级 | 动作 | 目的 |
|---|---|---|
| 1 | **确认生产运行版本** | 重启到最新二进制后重新采集 07 快照，避免「测的是旧版」 |
| 2 | **定向采集未知名 1/2/3** | 确认源 76/77 真实身份、源 79/299 精确上限 |
| 3 | **构造切源场景实测** | 验证缺陷 D 的真实影响 |
| 4 | **多模态请求采样** | 验证缺陷 A 的实际占比 |
| 5 | **读剩余协议构造函数** | 补全 05 文档的「待核实」项 |

**本阶段到此为止，等待外部审查交叉核对后再决定修复顺序。**
