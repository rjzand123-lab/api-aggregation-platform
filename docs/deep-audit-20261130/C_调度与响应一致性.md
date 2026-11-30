# C · 渠道调度与会话粘性 + usage/计费一致性审计

> 仓库：/www/wwwroot/api.yiqion.cn（分支 go，HEAD 6e4c25c）
> 方式：纯只读代码审计，未改代码/未重启/未查库。所有结论以 HEAD 源码为准。
> 核查目标：546182c（原始请求不可变）、dffd36a（调度后能力解析）、63d8bf7/f740aae（全局会话粘性）三处声称修复是否真的生效。

---

## 1. 一次请求的选源顺序 / 会话绑定

### 1.1 渠道排序：集合缓存、排序每次重排（已证实）

- 源集合：`internal/app/sources.go:13-33` `SourcesEnabled` 走 L1 5s + Redis 60s 缓存。
- 排序：`internal/app/selector.go:34-82` `SourceCandidates` 每次调用现做过滤，末尾调 `SourceCandidatesSort`；
  `internal/app/sources_part3.go:31-88` 用 `sort.SliceStable` 按「额度优先→免费→速度→priority→id」**每次重排**，排序结果不缓存。
- 结论：候选集合有 5s/60s 级缓存，但**顺序每次请求重新计算**。因此「改 priority / 新增渠道」会立即影响未绑定会话的选源。

### 1.2 绑定优先插在排序之前（已证实，但有两处条件）

- `internal/httpsrv/chat_select.go:41-48`：`tier == nil` 时先 `tryBoundSource`，命中则直接返回，
  注释明确「绑定命中时不进入任何排序路径」；排序分支在其后（:51-77）。
- `internal/app/sessionroute_resolve.go:104-110`：全部校验通过后直接返回绑定源，**不看排序**。

条件（会导致绑定不生效）：
1. `chat_select_bound.go:53`：`fingerprint == ""` 或全局/任一无源开粘性 → 直接返回空，走普通调度。
2. `chat_select_bound.go:58-66`：`auto` 模式、带档位前缀（`tier != nil`）不参与绑定。
3. `chat_select_bound_part2.go:32-36` → `app/sessionfingerprint_content.go:148-160`：
   内容量 < 256 rune 且无 assistant 时指纹为空 → 不绑定（短对话/首轮不粘）。

### 1.3 绑定键构成 / TTL / CAS

- 键：`internal/app/sessionroute.go:38-40`
  `session_route:{clientKeyID}:{fingerprint}` —— **不含 sourceID**（这是 2026-11-30 改造的核心）。
- 值：`SessionRoute{Version,Generation,SourceID,KeyID,MessageCount,LastModel,...}`（sessionroute.go:77-107），
  `Valid()` 强制 SourceID>0 且 KeyID>0（:110-112），半绑定一律作废（sessionroute_cas.go:52-63）。
- TTL：`internal/app/sessionbind.go:59` `sessionBindTTL = 1800`（30 分钟），写入用 SETEX（sessionroute_lua.go:21/67/86）。
- CAS：`sessionroute_lua.go:60-88` 校验 `generation` + `source_id` + `key_id` 三重；
  三个脚本分工 create(NX) / refresh(仅续期) / cas(替换) 见 sessionroute_cas.go:18-30。
  `CommitSessionRoute` CAS 失败时**不覆盖**，只记日志（sessionroute_commit.go:44-53）→ 防「旧请求反向覆盖新绑定」成立。

### 1.4 绑定命中后是否仍按排序挑账号（粘性只锁 source 不锁 account）

**大部分情形已锁 account，但存在回退路径（已证实）**：

- 正常：`failover_keys.go:81-85` 用 `BoundRoute.KeyID`，`sessionbind_part3.go:70-80` `orderKeysBySession`
  **只保留该 key**（`return []map[string]any{k}`），不是「排到最前」。
- 回退 1：绑定 key 今日额度耗尽 / 积分耗尽 → 主动解绑，改用同源其它账号
  （`failover_keys.go:86-120`）。
- 回退 2：绑定 key 已不在候选（被禁用/删除）→ `orderKeysBySession` 返回 nil →
  `failover_keys.go:121-127` 保持**洗牌顺序**重新挑一把（不是排序，是随机）。
  → 此时「只锁 source、不锁 account」成立，账号会漂移。

### 1.5 两处读取口径不一致（高度怀疑）

- `failover_raw.go:54-61` / `failover_part2.go:46-55` 的 `sessionLocked`（决定「主源失败是否允许切备源」）
  用的是**旧键** `SessionBindGet(ClientKeyID, SourceID, Fingerprint, MsgCount)`（sessionbind_part2.go:94）；
- 而 `failover_part2.go:136-141` 的 `BoundRoute` 用**新键** `SessionRouteGet`。
- 稳态下两者都写（failover_attempt.go:171-173 同时写新键与旧键），但 legacy 迁移/新键写失败场景下
  新键有值、旧键为空 → `sessionLocked=false` → 主源失败即切备源 → 换渠道换账号。

---

## 2. 故障转移：重试请求体与能力重算

### 2.1 原始请求不可变 + 每次独立构建：**仅 chat/responses 端点成立（已证实）**

- 快照建立：`internal/httpsrv/chat.go:41-42` `raw := app.NewRawRequest(body, clientModel, stream, isResponses)`，
  在选源**之前**（因为 chat_select 会原地改 `body["model"]`）；`rawrequest.go:110-118` 深拷贝。
- 每次重建：`internal/app/failover_raw.go:129-136`
  ```go
  built := a.BuildAttemptRequest(AttemptBuildInput{
      Raw: raw, Source: next, ClientModel: clientModel,
      Key: keyOf(client), AttemptNumber: attemptNo,
  })
  ```
- 构建内部：`attempt_build.go:71` `body := in.Raw.CloneBody()`（I1：绝不复用上次产物）→
  `ResolveModelIdentity`(:68) → `ClampMaxOutput(at.Body, src, id.CapabilityModelID)`(:93) →
  `CtxApply(at.Body, src, id.CapabilityModelID, in.Key)`(:97)。
  **目标源用自己的能力重算预算与输出上限——dffd36a/546182c 声称的点在 raw 路径确实落地。**

### 2.2 但旧路径仍在生产被调用（已证实，关键缺口）

- `internal/httpsrv/chat_part3.go:159`：`/v1/messages`（Anthropic 端点）调用的是 **`ProxyWithFailover`**（无 raw）。
- 该路径的备源构造：`internal/app/failover_part3.go:90-91`
  ```go
  backupBody := copyMap(body)
  backupBody["model"] = SourceMapModel(next, clientModel)
  ```
  → **继承主源已裁剪的 messages、已封顶的 max_tokens、已归一/注入的 thinking**，
  不重算预算、不重算能力。这正是 546182c 声称已修的行为，在 Anthropic 端点仍然存在。
- 同源换模型（auto 模式）同样：`failover_part3.go:31-33` `altBody := copyMap(body); altBody["model"] = SourceMapModel(...)`。
- 另：`failover_part2.go:104-172` `buildBindCtx` 用 `upBody`（已裁剪）算指纹与 msgCount，
  与 `chat_select_bound_part2.go:32-36` 用原始 `body` 算的口径不同，长对话裁剪后两处指纹可能不一致（可能存在）。

### 2.3 attempt_count

- chat 端点：`chat.go:64-67` 建 `AttemptCounter` 并注入 ctx；`failover_part5.go:74` `attemptCount(ctx)` 在
  `ForwardOnceCtx` 之前自增 → 与真实上游请求数一一对应（含换 key/换源/400 降级）。
- **Anthropic 端点漏记（已证实）**：`handleAnthropicMessages`（chat_part3.go:125-167）从未注入 counter，
  `attemptCount` 取不到 ctx 值 → `attempt_count` 恒为 0。

### 2.4 上游异常被包装成成功

- 非流式：`chat_write.go:125-132` `IsDefiniteErrorEnvelope` 严格结构判定（有 error 且无 choices/output），
  判失败不扣费。流式：`streamfail.go:40-42` `ErrMsg/Err` 非空即失败，且 `chatStreamFailure` 显式覆盖 response_state（:129-135）。
- **残余缺口（可能存在）**：通用 openai 协议上游若在流里发 `data: {"error":...}` 帧，
  `pipeStream`（response_part2.go:131-149）只做 `collectFrameMetrics`，不解析 error 字段；
  `out.ErrMsg` 仍为空 → 判成功并扣费。只有 trae/doubao/qoder 的转换器会填 ErrMsg。

---

## 3. 故障转移的模型/档位切换与降级

### 3.1 会切到不同真实模型的别名目标（已证实）

- `failover_part3.go:80-83` / `failover_raw.go:117-121` 都用同一 `clientModel` 重新查 `SourceCandidates`，
  每个源再按 `ResolveModelIdentity` → `mapModelFromSourceModel`（model_identity_resolve.go:87-110）
  映射到**该源自己的真实模型名**。`model_alias.go:120-129` 的别名表是**按源配置**的。
  → 同一别名 `deepseek-flash` 在源 A 是 `deepseek-v4.1-flash`、源 B 可能是另一版本，切换后真实模型变了。
- auto 模式还允许**同源换模型**：`failover_part3.go:30-40` `sourceOtherModels` + `r.Model = alt`。

### 3.2 档位约束不漂移（已证实，dffd36a 相关修复有效）

- `failover_part3.go:80-83` 把 `TierHint` 传进 `SourceCandidates`，注释（:72-79）记录了
  「deepseek-flash 档位=2 → 备源切到 tier=0」的实测事故与修复。
- 但 `ResolveBoundSource` 也校验 `ctx.TierHint`（sessionroute_resolve.go:86-88），双保险。

### 3.3 failover_degrade.go 的降级条件与「功能性降智」（已证实）

触发条件（`failover_degrade.go:17-38 / 57-81`，仅在 `at.HTTP == 400` 时）：

1. `retryWithSuggestedForm`：上游错误里点名了正确思考形态（如 `Use "reasoning_effort"`）→ 转换后重试。
2. `retryWithDegradedBody`：① `sanitizeChatMessages` 清洗（删 reasoning_content、丢空 assistant）；
   ② `StripUnsupportedFields` 剥离非标准字段；成功后 `markUnsupportedFields` 记入 Redis。

**降智点**：`upstream_fields.go:44-70` 的 `nonStandardFields` 含
`thinking / preserve_thinking / thinking_token_budget / enable_thinking / return_reasoning / include_reasoning / reasoning`。
一旦某源剥离成功，`markUnsupportedFields` 写入 Redis（TTL 3600s），后续同源请求在
`PreStripKnownFields`（upstream_fields.go:151-170）**直接预剥离**，连试都不试。
→ 该源上「关闭思考/保留思考」能力被**永久（1 小时）剥夺**，且是源级、跨会话的。
另外 `ClampMaxOutput`（maxoutput_clamp.go:100-127）会把 `max_tokens` 压到探测值，
若探测偏小（如 50000）则回答被截短 —— 属输出长度层面的降智。

---

## 4. usage 记账一致性

| 项 | 结论 | 证据 |
|---|---|---|
| prompt_tokens 来源 | **上游返回值**，网关不自估（例外见下） | `response.go:30-50` `ExtractUsageTokens`；`chat_write.go:139-141` 从 `up["usage"]` 取 |
| 例外：豆包 | 网关按字符自估，且 `Prompt` 刻意留 0 | `doubao_stream_meta.go:39-46` |
| 多次尝试累加 | **不会**。只记最终成功那次的 usage | `chat_write.go:104/146` 单次 `outcome.Usage`/`usage` |
| 失败尝试的 usage | 不扣费也不记录（平台侧吃亏，方向安全） | `chat_write.go:241-257` 仅 success 分支扣费 |
| attempt_count 漏记 | **Anthropic 端点恒为 0** | `chat_part3.go:125-167` 未注入 AttemptCounter |
| cached_tokens | 采集（4 种写法）并入库、参与计价 | `response.go:40-45`；`billing_part2.go:235-238` 单独按 Cached 单价 |
| reasoning_tokens | **完全丢弃**：无采集、无列、无计价 | 全仓仅 `geminicli_convert_part3.go:112` 出站构造，无入站解析 |
| 流式 usage 累加方式 | **覆盖**而非累加 | `response_part3.go:17-19` `out.Usage = ExtractUsageTokens(u)` |

风险补充：
- `collectFrameMetrics` 每帧覆盖，若上游把 prompt_tokens 与 completion_tokens 分在不同帧（非 OpenAI 标准），
  后者会覆盖前者 → prompt_tokens 归零、少计费（可能存在）。
- `stream_options.include_usage` 被明确列入「故意不剥离」清单（upstream_fields.go:50），
  即不主动补发该字段；上游若不发 usage 就落 `zero_usage`（response_state.go:103-106），
  此时计费为 0（billing_part3 的 cost<=0 早退）。
- `ttft` 计算恒为 ~0：`chat_write.go:78-79` `start := time.Now()` 后立刻 `time.Since(start)`，
  流式 TTFT 指标失真（仅日志问题）。

---

## 5. 多账号模型版本与账号漂移

- 同一渠道内多账号：`sources_part2.go:74-99` `SourceKeysEnabled` `SELECT * FROM source_keys WHERE source_id=? AND enabled=1`，
  **没有账号级模型映射**（无 per-key model 覆盖字段；`ParseKeyCompat` 只处理 client_keys 的字段兼容策略）。
  → 同一源内所有账号共享源的 models/model_map，**理论上**模型版本一致（已证实）。
- 但账号级能力差异确实存在：某账号未开通某模型时上游回 404，`isUpstreamNonClientError`（failover_part5.go:27-38）
  把 404 当作「换 key 可能有效」→ 换账号。此时同一会话可能落到「能力不同」的账号（可能存在，需查库验证）。
- 账号漂移的三条确定路径：
  1. 额度/积分耗尽主动解绑（failover_keys.go:86-120）；
  2. 绑定 key 不在候选 → 洗牌重选（failover_keys.go:121-127）；
  3. `sessionLocked` 用旧键判空 → 主源失败即切备源（failover_raw.go:54-61, 85-89）。
- 冷却只跳过不漂移：绑定 key 若仅「限流冷却」→ `orderKeysBySession` 已锁单把 → `keySkippable` 跳过 →
  `tried=0` → 429（`failover_round.go:11-49`），**不会换账号**。这一条是符合设计的。

---

## 6. 明确判断：调度是否可能造成用户感知的模型能力变化

**会，且有三条确定性通道 + 两条条件通道。**

确定性（已证实）：

1. **跨源别名指向不同真实模型**（model_alias.go:120-129 + model_identity_resolve.go:60-110）。
   主源失败切备源后，同一别名落到不同上游真名——用户看到「同名模型回答风格/能力变了」。
2. **同源换模型**（failover_part3.go:30-40，仅 auto 模式）：直接换 `r.Model = alt`，对外仍报客户端名。
3. **400 降级永久剥离思考字段**（failover_degrade.go:71-77 + upstream_fields.go:44-70 + PreStripKnownFields）：
   一旦某源被标记，后续同源请求不再携带 thinking 控制，思考能力静默消失 1 小时。

条件性（高度怀疑）：

4. **Anthropic 端点仍走旧 failover**（chat_part3.go:159 → failover_part3.go:90-91）：
   备源继承主源的裁剪与封顶，长对话切源后上下文被截、max_tokens 被压低 → 回答变浅/截断。
5. **绑定失效时随机换账号**（failover_keys.go:121-127）与**旧键/新键口径不一致导致的误切源**
   （failover_raw.go:54-61 vs failover_part2.go:136-141）：同一会话可能落到不同账号/渠道。

不会造成能力变化的部分（已排除）：档位跨档漂移（TierHint 已传，failover_part3.go:80-83）、
绑定命中后的账号排序漂移（orderKeysBySession 严格锁单把）、多次尝试 usage 累加（不存在）。

**净判断**：调度层的「降智」主因不在排序本身（排序每次重排只影响未绑定会话），
而在**换源时的模型身份漂移**与**400 降级的思考能力剥夺**；Anthropic 端点未接入 raw 重建是当前最明确的结构性缺口。
