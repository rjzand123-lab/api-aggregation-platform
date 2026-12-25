# 调度与会话管理（阶段 4）

> 状态：**阶段 4 实施中**（2026-12-25）。本文按 [p4 详细实施文档](../plan/phases/p4-scheduler-session.md) 与当前磁盘代码记录设计口径与已落盘事实；未落盘内容明确标注「阶段 4 实施中 / 待落盘」，不依赖最终函数签名。逐项进度以 [进度看板](../plan/progress.md) 为准。
> 关键决策：[ADR 0004](../adr/0004-phase4-dispatch-session.md)；模块职责与不变式：[modules.md](modules.md)；表与迁移：[数据库文档](../database/README.md)；后台接口：[API 文档](../api/README.md)；前置模型中心：[model-center.md](model-center.md)。

## 1. 范围与实现状态

阶段 4 把「选源 → 账号 → 重试」之间散落的规则收敛为一个可解释、可配置、多实例一致的调度与会话系统：统一候选构建、固定优先级策略、三态熔断、失败策略表、会话 ID 归一化与迁移、租约/分布式锁/计数器、调度审计与回滚。

| 类别 | 已落盘（2026-12-25） | 实施中 / 待落盘 |
|---|---|---|
| 调度引擎 | `dispatch.go`、`dispatch_candidate.go`、`dispatch_strategy.go`、`dispatch_strategy_*.go`、`dispatch_failure.go`、`dispatch_audit.go` | 与计数依赖的编译打通 |
| 熔断 | `circuitbreaker.go`、`circuitbreaker_store.go` | 半开/三态单测、按 scope 独立阈值 |
| 主动健康检查 | 表 `health_checks`、配置键、`healthcheck.go`（定时探测任务）、`scheduler_pool.go` 注册 | 账号级主动外呼扩展 |
| 会话 | `session_id.go`、`session_bindings_store.go`、`sessionroute_audit.go`、`sessionroute*.go` 扩展、`dispatch_strategy_session.go` | 请求流水线接入 |
| 多实例 | `lease.go`、`distlock.go`、`account_counter.go`（并发/RPM/TPM 计数）、轮询游标 `rr:ch:*`、`scheduler*.go` 已接入分布式锁 | 账号层轮询游标 `rr:acct:*` |
| 迁移与回滚 | `migrate_p4_tables.go`、`migrate_p4_cols.go`、`schema_gen.go`、`scripts/rollback-p4.sql`、`scripts/verify-p4.sh` | 测试库 `--apply` 演练 |
| 管理端 | `app` 侧查询函数（`ListDispatchDecisions`、`CircuitStatusList`、`DispatchStrategyNames`、`ListSessionBindings`） | `internal/httpsrv/admin-dispatch.go` 路由、页面 |
| 配置 | `internal/config/registry.go` 已登记调度/熔断/健康键 | `session_id_fallback_enabled` 登记 |

> 已知当前磁盘状态：`dispatch_strategy_common.go` 引用的 `AccountConcurrencyCurrent`、`AccountRPMHit`、`AccountTPMAllowed`、`ChannelConcurrencyAcquire/Release` 尚无定义（属计划中的 `account_counter.go`），`internal/app` 包在计数器落盘前暂不可编译。文档按设计记录，落地以最终代码与验收为准。

## 2. 调度链路

```
请求（公共模型 + 客户端密钥/用户/会话）
  → 引擎开关：DispatchEngineMode()（dispatch_engine，默认 legacy；仅 enabled 走新引擎）
  → 构造 DispatchRequest（选源包装 selector.go / failover 重新调度 / 单渠道账号重排）
  → newDispatchContext：读 dispatchConfig、随机源（可注入种子）、Now
  → ctx.init：补默认配置/元数据（ModelMetaAll）/已有会话绑定（SessionRouteGet → BoundRoute）
  → buildDispatchCandidates：渠道×账号候选 + 排除原因
  → 按固定 Order 依次执行启用的策略（配置只能启停/调参，不能改顺序）
  → 定稿：第一候选 → Chosen / UpstreamModel / Reason / CapabilitySnapshotID
  → 审计：dispatch_decisions（采样/失败 100%）+ request_logs 三个调度列
  → 发送；单次失败后 failover 按失败策略表与 ExcludeIDs/ExcludeAccountIDs 重新 Dispatch
```

- **候选构建过滤顺序**（`dispatch_candidate.go`）：`ForceChannelID` → 已排除渠道 → 渠道停用 → 档位/权限/显式档位 → 模型不支持 → 响应侧协议不支持 → 渠道分钟限流 → 渠道冷却 → 供应商/渠道熔断 → 视觉能力（`HasVision`）→ 渠道并发 `max_conns` → 账号（停用/过期/降级 `consecutive_fail>=SourceKeyMaxFail`/限流冷却/额度冷却/积分用完/账号熔断/并发 `max_concurrency`/RPM/TPM）。渠道下无 `source_keys` 行时保留渠道级候选（兼容旧 `api_key` 渠道，由 failover 兜底）；有账号但全部被排除时追加 `no_capacity`。
- **空候选**：`Reason = "no_candidate:" + AggregateExcludedReasons(Excluded)`（按次数降序、原因名升序聚合为 `reason×n`），对外仍由 httpsrv 映射为既有 503/429 语义，不新增内部细节文案。
- **legacy 兼容**：`selector.go` / `failover*.go` 在 `dispatch_engine=legacy` 时走原逻辑；`enabled` 时才走 `Dispatch`，两条路径互不污染（阶段 4 实施中，回归待验）。

## 3. 请求与决策数据结构

实现文件：`internal/app/dispatch.go`（强类型结构）与 `internal/app/dispatch_strategy_common.go`（上下文/可注入依赖）。

| 结构 | 关键字段 | 说明 |
|---|---|---|
| `DispatchRequest` | `RequestID`、`ClientKeyID`、`UserID`、`PublicModel`、`TierMask`、`HasVision`、`SessionID`、`ExcludeIDs`、`Manual`（`*ManualTarget`）、`IsRetry`；兼容扩展 `KeyType`、`RelayAllowed`、`ExtraTierMask`、`TierHint`、`Fingerprint`、`MsgCount`、`ExcludeAccountIDs`、`Auto`、`ForceChannelID` | 来自选源包装与 failover 重新调度；零值等价旧行为 |
| `ManualTarget` | `ProviderID`、`ChannelID`、`AccountID`、`AccountKey` | 非零/非空字段全部命中才保留；全零视为未指定 |
| `DispatchCandidate` | `ProviderID`、`ChannelID`、`AccountID`、`AccountKey`、`Score`、`StrategyRank`、`Strategy`、`ChannelWeight`、`AccountWeight`、`Cost`、`LatencyMs`、`SuccessRate`、`Concurrency`、`UpstreamModel`、`Channel`/`Account`（原始行，不落审计） | 通过过滤的候选；`Channel`/`Account` 不序列化到审计 |
| `DispatchExcluded` | `Scope`（`provider|channel|account`）、`ID`、`Reason`（机器可读）、`Detail`（可读、脱敏） | 排除原因按 `scope+id+reason` 去重 |
| `DispatchChoice` | `ProviderID`、`ChannelID`、`AccountID`、`AccountKey`、`Score`、`Strategy`、`StrategyRank`、`UpstreamModel`、`Source`、`Account` | 最终选择 |
| `DispatchDecision` | `Candidates`、`Excluded`、`Chosen`、`Strategy`（生效策略链，逗号分隔）、`Reason`、`UpstreamModel`、`CapabilitySnapshotID`、`RequestID`、`SessionID`、`Failed` | 可解释、可审计；`Failed=true` 用于失败决策落库 |
| `Strategy` | `Name()`、`Order()`、`Apply(ctx,cands)`、`Enabled(cfg)` | 策略之间不互相调用，只做候选列表变换 |
| `StrategyConfig` | `Primary`（`dispatch_strategy`）、`WeightSource`（`dispatch_weight_source`）、`Disabled`、`ExtraEnabled` | 过滤类默认启用（仅 `Disabled` 关闭）；排序类默认只启用 `Primary`，额外启用走 `ExtraEnabled`（当前配置未暴露） |
| `DispatchContext` | `App`、`Req`、`Rand`、`Config`、`Now`、`Sources`、`Accounts`、`Meta`、`Stats`、`BoundRoute`、`Hooks`、`Excluded` | 测试可注入 `DispatchHooks`（冷却/熔断/并发/限额替身）、`DispatchStats`、种子与时间，实现可复现调度 |

- 决策定稿（`runDispatch`）：有候选时取 `cands[0]` → `Chosen`、`UpstreamModel`、`Reason`（`strategy=… channel=… account=… score=…`，仅 id 与分值，脱敏）；`CapabilitySnapshotID` 经 `ResolveModelIdentityFor` + `SnapshotForIdentity` 取（未命中/开关关闭为 0）。`Strategy` 记录本次实际执行过的策略名链。
- 可复现：默认随机种子由请求标识 + 时间派生（`dispatchSeedOf`），测试通过 `ctx.Rand` 注入固定种子。

## 4. 策略口径与固定 Order

注册表与内建策略在 `dispatch_strategy.go`、`dispatch_strategy_ability.go`、`dispatch_strategy_session.go`、`dispatch_strategy_health.go`、`dispatch_strategy_cost_weight.go`、`dispatch_strategy_roundrobin.go`、`dispatch_strategy_metrics.go`。`DispatchStrategies()` 按 `Order` 升序（同 Order 按名稳定排序），`DispatchStrategyNames()` 供查询/调试。

计划书「15 种策略」口径中，注册在策略表的为 13 个（Order 10~130）；主动健康检查/熔断/冷却作为候选构建与「健康度」策略的输入生效，故障转移不入策略表（由 failover 携带 `ExcludeIDs` 重新调度），二者为边界项：

| Order | 策略名（机器可读） | 类型 | 启用规则 | 作用与数据来源 | 落盘 |
|---|---|---|---|---|---|
| 10 | `capability`（能力匹配） | 过滤 | 过滤类默认开 | `HasVision` 要求视觉能力：优先 `EffectiveCapability`（`ResolveModelIdentityFor` 得能力归属模型），其次 `model_meta.vision`，最后 `vision_models`；能力未知不做判定；不满足记 `vision_unsupported` | 已落盘 |
| 20 | `manual`（手动指定） | 过滤 | 默认开 | 只保留与 `ManualTarget` 非零字段全部一致的候选；无命中记 `manual_unavailable` | 已落盘 |
| 30 | `session`（会话固定） | 过滤 | 默认开 | 有效绑定、非新会话（`ShouldTreatAsNewSession(bound, MsgCount)`，与账号层同一函数）、渠道启用粘性且绑定候选仍存活 → 只保留绑定账号；否则允许迁移；`Manual != nil` 时跳过 | 已落盘（绑定写入/迁移原因待补） |
| 40 | `tier`（用户等级路由） | 过滤 | 默认开 | `TierHint` 精确匹配 + `SourceRouteAllowedRelay`（无 App 时退化为 `KeyMaskAllowsTier`）；不满足记 `tier_denied` | 已落盘 |
| 50 | `health`（健康度） | 过滤 | 默认开 | 候选构建路径已做完整健康过滤并置 `healthChecked=true`（避免重复抢占半开探测名额）；对未检查候选再过滤停用/冷却/熔断（provider/channel/account）/过期/降级/额度/积分 | 已落盘 |
| 60 | `concurrency`（并发上限） | 过滤 | 默认开 | 渠道 `max_conns`、账号 `max_concurrency` 达限排除（计数来自 Redis，计划键 `conc:ch:*`/`conc:acct:*`）；计数不可用放行 | 已落盘（计数器待落盘） |
| 70 | `rate`（RPM/TPM） | 过滤 | 默认开 | 账号 `rpm_limit`/`tpm_limit` 超限排除（窗口 1 分钟）；Redis 不可用放行；构建阶段已检查的候选用 `rateChecked` 跳过重复 | 已落盘（计数器待落盘） |
| 80 | `cost`（成本优先） | 排序 | 排序类：默认仅 `Primary` | 按 `model_meta.multiplier`（价格代理指标）升序，无数据排后；`Score=1/(1+cost)`；真实价格计算留阶段 6 | 已落盘 |
| 90 | `weighted`（权重调度） | 排序 | 默认主策略 | 加权随机无放回排序；有效权重：`channel_then_account`=渠道权重×账号权重（缺省 100）、`channel`、`account`；正权重先抽，0 权重仅保底排后；全 0 保持原顺序；`Score=w/totalW`；`Manual != nil` 时不重排 | 已落盘 |
| 100 | `round_robin`（轮询） | 排序 | 排序类 | 按 Redis `INCR rr:ch:<anchor>`（anchor=候选最小渠道 id）取模旋转候选顺序；Redis 不可用退化为进程内计数；`Score=1-i/n`；`Manual != nil` 时不旋转 | 已落盘 |
| 110 | `least_concurrency`（最少并发） | 排序 | 排序类 | 按账号当前并发升序，`Score=1/(1+cur)` | 已落盘（计数器待落盘） |
| 120 | `lowest_latency`（最低延迟） | 排序 | 排序类 | 按历史延迟升序，无数据（<=0）排后；延迟取 `model_meta.speed_ms`（可经 `DispatchStats` 注入）；`Score=1/(1+ms/1000)` | 已落盘 |
| 130 | `success_rate`（成功率优先） | 排序 | 排序类 | 近 200 条 `request_logs` 成功率（样本 <10 用中性值 0.5，L1 缓存 `disp:sr:<channel>` 30 秒）；按成功率降序，`Score=rate` | 已落盘 |
| 边界 | 冷却/熔断/主动健康检查 | 输入 | — | 冷却与熔断在候选构建与 Order 50 生效；主动健康检查结果（计划）作为健康度输入与展示，连续失败达阈值触发渠道熔断（`healthcheck.go` 待落盘） | 部分（健康检查待落盘） |
| 边界 | 故障转移 | — | — | 不入策略表：单次尝试失败后由 failover 携带 `ExcludeIDs`/`ExcludeAccountIDs` 重新 `Dispatch`，失败动作查失败策略表 | 已落盘 |

**手动指定覆盖规则**（写死并有单测 `TestDispatchManualOverridesWeightAndHealthStillApplies`）：

1. 手动只指定部分字段时，非零字段全部命中才保留；全零/空串的 `ManualTarget` 视为未指定（不过滤）。
2. 手动指定与健康过滤**并存**：熔断/冷却/过期/停用等硬约束（Order 50 及候选构建）仍然生效；手动目标全部不可用时记 `manual_unavailable`，不绕过健康状态。
3. 手动指定时**权重（90）与轮询（100）不生效**（只打标记，不重排/不旋转）。
4. 手动指定优先于历史会话绑定（Order 30 在 `Manual != nil` 时跳过，绑定的「会话固定」不覆盖手动）。
5. 能力匹配（10）、等级路由（40）、并发（60）、RPM/TPM（70）等过滤约束对手动目标同样生效。

**策略启用/归一规则**：`dispatch_strategy` 支持 `weighted`（默认）、`round_robin`（别名 `roundrobin`/`rr`）、`least_concurrency`（`min_concurrency`）、`lowest_latency`（`latency`）、`success_rate`（`success`/`successrate`）、`cost`（`price`），未知值回退 `weighted`；`dispatch_weight_source` 支持 `channel_then_account`（默认）、`channel`、`account`，未知回退默认。过滤类策略在 `StrategyConfig.Disabled` 下可停用（当前 `dispatchConfig()` 未从 settings 填充 `Disabled`/`ExtraEnabled`，策略启停的管理端配置属 T4.11 实施中）。

## 5. 配置键表（`settings`，默认值已登记在 `internal/config/registry.go`）

| 键 | 默认 | 类型/范围 | 说明 |
|---|---|---|---|
| `dispatch_engine` | `legacy` | string：`legacy|enabled` | `legacy` 走现有选源/轮询；`enabled` 走新调度引擎；非法值回退 `legacy` |
| `dispatch_strategy` | `weighted` | string | 默认排序策略（`weighted|round_robin|least_concurrency|lowest_latency|success_rate|cost`），未知回退 `weighted` |
| `dispatch_weight_source` | `channel_then_account` | string：`channel_then_account|channel|account` | 权重来源；未知回退默认 |
| `dispatch_audit_sample` | `1` | int 0~100 | 调度审计采样百分比（0=成功请求不记；失败请求恒记 100%） |
| `dispatch_circuit_enabled` | `1` | bool | 熔断总开关（关闭时 `CircuitAllow` 恒放行、不记失败） |
| `cb_fail_rate` | `0.5` | string 0~1 | 熔断失败率阈值（窗口样本达标才判） |
| `cb_min_requests` | `10` | int 1~10000 | 熔断窗口最小样本数 |
| `cb_open_seconds` | `30` | int 1~3600 | 熔断打开时长（指数退避基数秒） |
| `cb_open_max_seconds` | `600` | int 1~86400 | 熔断指数退避时长封顶秒数（额外已登记键） |
| `cb_half_open_probes` | `1` | int 1~100 | 半开状态放行探测数 |
| `dispatch_lease_token` | `1` | bool | 密钥租约 owner token 校验（阶段 4 默认开；关闭时退回旧 `"1"` 语义，保留键兼容） |
| `dispatch_health_check_enabled` | `1` | bool | 主动健康检查总开关 |
| `dispatch_health_interval` | `60` | int 5~86400 | 主动探测间隔（秒） |
| `dispatch_health_fail_threshold` | `3` | int 1~100 | 主动检查连续失败触发渠道熔断阈值（额外已登记键） |
| `session_id_fallback_enabled` | `1` | bool | 无显式会话标识时是否允许 `(clientKeyID, fingerprint)` 降级绑定；`registry.go` 已登记，值 `0/false/off/no` 关闭 |

## 6. 熔断、冷却与主动健康检查

实现：`circuitbreaker.go`（三态状态机）、`circuitbreaker_store.go`（Redis 权威状态与表快照）。

### 6.1 熔断三态

| 状态 | 准入 | 转出 |
|---|---|---|
| `closed` | 放行 | 窗口（`cbw`/`cbs`，TTL 60 秒）失败率 ≥ `cb_fail_rate` 且样本 ≥ `cb_min_requests`，或连续失败 `consecutive_fail ≥ cbConsecutiveOpen`（当前常量 5）→ `open`（`open_until = now + cb_open_seconds`，`Backoff=0`）；管理员手动恢复后 `manual_override=1` 时清窗口与连续失败重新观察 |
| `open` | 排除（`circuit_open`） | `now >= open_until` 时在准入路径转 `half_open`，清探测键并原子抢占探测名额；open 期间重复失败不延长；迟到的成功不提前恢复 |
| `half_open` | 只放行 `cb_half_open_probes` 个探测（Lua INCR `cbprobe:*` + 首次 EXPIRE 300 秒） | 成功 → `closed`（清窗口/连续失败/探测键/退避/手动标记并落快照）；失败 → `open` 且 `Backoff+1`（时长 = `cb_open_seconds × 2^backoff`，封顶 `cb_open_max_seconds`） |

- **手动恢复**：`CircuitManualReset(scope, targetID)` 写 `closed` + `manual_override=1`，清窗口/连续失败/探测键并落快照；返回空串成功，否则中文错误原因。`manual_override=1` 时 `CircuitAllow` 直接放行、`CircuitStateOf`/列表展示为 `closed`；下一次自动转态（再次 `open`）会清除该标记。
- **只读查询**：`CircuitStateOf` 不修改状态（open 已到期返回 `half_open`）；`CircuitStatusList(scope)` 用 `SCAN cb:<scope>:*` 返回状态/计数/退避/手动标记/剩余秒数（无凭据字段）。
- **范围**：`provider|channel|account` 三档独立状态；计划书要求按范围独立阈值，当前落盘阈值为全局共用（按 scope 覆盖阈值待补）。
- **降级**：Redis 不可用或未启用熔断 → 按 `closed` 放行（不因熔断设施缺失堵全站）；表快照写失败只告警一次（`cbSnapshotErrLogged`），热路径不依赖表。
- **Redis 键**：`cb:<scope>:<id>`（状态 JSON，TTL `cbStateMinTTL=600` 起，open 时覆盖到 `open_until+60`）、`cbw:<scope>:<id>`（失败窗口）、`cbs:<scope>:<id>`（成功窗口）、`cbconsec:<scope>:<id>`（连续失败）、`cbprobe:<scope>:<id>`（半开探测计数）；表 `circuit_breaker_state` 由 `cbSnapshot` 以 `ON DUPLICATE KEY UPDATE`（唯一键 `uk_scope_target`）异步留痕。

### 6.2 冷却 / 熔断 / 主动健康检查分工

| 层 | 触发 | 作用范围 | 存储 | 恢复 |
|---|---|---|---|---|
| 账号冷却（`kcd:`/`qcd:`/积分） | 429/额度/积分用完 | 单账号 | Redis 现有键（TTL） | TTL 到期 / 积分恢复 / 手动清除（现有） |
| 源冷却（`cooldown_until` 列 + Redis） | 5xx 连续 / 401/403 凭据失效 / 限流 | 整渠道 | Redis + `api_sources` 列（现有） | 退避阶梯到期 |
| 熔断器 | 失败率/连续失败（被动流量） | 供应商/渠道/账号 | Redis `cb*` + `circuit_breaker_state` 表快照 | open 到期 → half_open → 成功恢复；手动恢复 |
| 主动健康检查 | 定时探测失败 | 渠道/账号 | `health_checks` 表 | 下次探测成功 |

规则：冷却（「短期避开」轻量机制）与熔断（「系统性故障」三态断路器）**并存但职责不同**；候选过滤顺序为账号冷却 → 源冷却 → 熔断 → 健康检查结果（计划）→ 并发/限额/权重；同一账号同时命中时按上述顺序记录首要排除原因（`exclude` 按 `scope+id+reason` 去重，可多原因保留）。探测结果不直接改冷却/熔断（避免抖动误杀），只作健康度输入与展示；连续 `dispatch_health_fail_threshold` 次失败才触发渠道级熔断。主动健康检查由 `healthcheck.go` 与 `scheduler_pool.go` 注册的 `health_check` 任务实现，由分布式锁 `lock:health_check` 避免多实例重复探测；账号级首版为凭据完整性 + 聚合降级（未主动外呼）。

## 7. 失败策略表

实现：`dispatch_failure.go` 的 `FailurePolicyFor(kind)`、`classifyDispatchFailure`、`recordDispatchFailureSignals`、`FailureSwitchAllowed`；测试 `dispatch_failure_policy_test.go`。错误归类顺序：流式已输出 → `stream_interrupted`；风险拦截 → `client_reject`；账号到期 → `account_expired`；HTTP=0 时按超时文本区分 `timeout`/`connect`；额度耗尽（`QuotaExhausted`/标志）→ `quota`；400/413/422 → `client_reject`；401/403 → `auth`；429 或 `rate_limit_codes` → `rate_limit`；≥500 → `server`；2xx → `bad_response`；其他 ≥400 → `server`；否则 `unknown`。

| 错误类别 | 重试 | 换账号 | 换渠道 | 换供应商 | 熔断计数（范围） | 冷却 | 计费 | 告警 |
|---|---|---|---|---|---|---|---|---|
| `connect` 连接/DNS/TLS | 是 | 是 | 是 | 是 | 是（channel） | 无 | 否 | 累计 |
| `auth` 401/403 凭据失效 | 否 | 是 | 是 | 是 | 是（channel） | `source_long`（沿用长冷却 1800s） | 否 | 是 |
| `account_expired` 账号过期 | 否 | 是 | 是 | 否 | 否 | `mark_expired`（本账号标记过期） | 否 | 累计 |
| `rate_limit` 429 限流 | 是（受预算约束） | 是 | 是 | 否 | 是（account） | `key`（`kcd`） | 否 | 无 |
| `quota` 额度耗尽（402/关键词） | 否 | 是 | 是 | 否 | 否 | `quota`（`qcd`，可锁到刷新点） | 否 | 累计 |
| `server` 5xx | 是 | 是 | 是 | 是 | 是（channel） | `source_backoff`（退避阶梯） | 否 | 累计 |
| `timeout` 请求超时（无响应） | 是 | 是 | 是 | 是 | 是（channel） | 无 | 否 | 累计 |
| `stream_interrupted` 流式中断（已向客户端输出） | 否 | 否 | 否 | 否 | 是（channel） | 无 | 是（按已产生用量） | 累计 |
| `client_reject` 上游明确拒绝（400 参数） | 否（走 400 修复链） | 否 | 否 | 否 | 否 | 无 | 否 | 无 |
| `bad_response` 响应格式异常/Usage 缺失 | 否 | 是 | 是 | 否 | 是（channel） | 无 | 否（缺口策略阶段 6） | 是 |
| `unknown` 未知 | 否 | 否 | 否 | 否 | 否 | 无 | 否 | 无 |

约束：

- **流式一旦向客户端输出内容，禁止换账号/换渠道/换供应商/重试**（`FailureSwitchAllowed(p, streamed) == false`），也禁止拼接重新生成（计划书 `:1424`）。
- 表内「是」均受现有重试预算约束（如 429 上限）；冷却动作映射到既有冷却键与长冷却语义，键名与时长不变。
- 熔断计数由 `recordDispatchFailureSignals` 按表执行（`circuit=account` 记账号，否则记渠道；`provider` 范围当前预留）；`CircuitRecordSuccess` 在 `onKeySuccess` 中仅当新引擎启用时记渠道与账号成功。
- 失败策略表已接线 failover 主流程（`failover.go`/`failover_attempt.go`/`failover_keys.go`/`failover_keyskip.go`/`failover_raw.go` 已修改）；逐项回归待阶段验收。

## 8. 会话管理

### 8.1 会话 ID 归一化

实现：`session_id.go` 的 `NormalizeSessionID` / `NormalizeSessionIDFor` / `sanitizeSessionID`。来源优先级固定如下（返回第一个非空且清洗后非空的显式标识）：

| 优先级 | 来源（`source` 取值） | 提取字段 |
|---|---|---|
| 1 | 客户端显式会话头（`client_header`） | `X-Session-Id`、`X-Conversation-Id`、`X-Chat-Id` |
| 2 | 网关下发、客户端回传（`gateway`） | `X-Aiapigo-Session-Id`、`X-Gateway-Session-Id` |
| 3 | 请求体会话字段（`client_body`） | `session_id`/`session-id`/`conversation_id`/`chat_id`/`thread_id`/`user`，以及嵌套 `conversation.id` |
| 4 | Anthropic metadata 会话段（`anthropic_metadata`） | `metadata.session_id`，否则 `metadata.user_id` 中 `_session_` 之后的段（Claude Code 形状） |
| 5 | Responses 链（`previous_response_id`） | `previous_response_id`（非空且长度 ≤128） |
| 6 | 降级绑定（`fingerprint_fallback`） | 无显式标识时按 `(clientKeyID, 现有 fingerprint)` 生成 `fb_<clientKeyID>_<清洗后的 fingerprint>`；受 `session_id_fallback_enabled` 控制（关闭时返回空） |

清洗规则（`sanitizeSessionID`）：trim；仅保留 `[A-Za-z0-9._-]`，其余字节（含 UTF-8 多字节与 `:`）逐字节转义为 `_XX`（小写十六进制），避免 Redis 键注入与旧键按冒号分段歧义；长度上限 191 字节（与 `varchar(191)` 对齐），超长截断。中文展示名由 `SessionIDSourceLabel` 提供。

**禁止项**：禁止仅凭首条用户消息或 system prompt 文本哈希作为长期会话身份（多用户/相似任务/子代理会碰撞）；`NormalizeSessionID` 不读取 `messages`，降级来源必须显式标记为 `fingerprint_fallback` 且可配置关闭。新会话判定统一走 `ShouldTreatAsNewSession`（选源层与账号层共用同一函数，测试 `TestDispatchAffinityAccountAndSourceLayerAgree` 断言一致）。

### 8.2 绑定记录与迁移规则

- **权威存储**：会话绑定仍以 Redis 现有 `session_route:{clientKeyID}:{fingerprint}` + Lua CAS 为准；`session_bindings` 表用于审计、过期/失效原因查询、管理端列表与迁移历史（`session_bindings_store.go` 已落盘）。
- **绑定字段**：`session_id`、`user_id`、`client_key_id`、`channel_id`、`provider_id`、`account_id`、`account_key`（阶段 3）、`upstream_model`、`public_model`、`capability_snapshot_id`、`created_at`、`last_used_at`、`expires_at`、`bind_generation`、`invalidated_reason`、`is_active`（表定义见 [数据库文档](../database/README.md)）。
- **调度时行为**（已落盘）：`applySessionStrategy` 在存在有效绑定、非新会话、渠道启用粘性且绑定目标仍存活于候选时只保留绑定账号；绑定目标已不在候选（停用/冷却/熔断/排除/迁移）时返回全部候选，允许迁移到其余候选——即「不为粘性无限期打向不可用账号」。手动指定优先于绑定。
- **迁移触发**（计划书 §6.3，集中到调度器，不在 failover 零散判断）：账号禁用/过期/额度耗尽/积分用完；渠道禁用/不支持模型；熔断 `open` 超过阈值；绑定过期；新会话判定成立。
- **迁移动作**：CAS 写新绑定（`bind_generation + 1` + 新原因）；CAS 失败（他实例已迁移）→ 重读绑定沿用胜出者；同一请求内不会把绑定改写到本轮已排除的渠道。
- **粘性上限**：连续失败达到阈值强制迁移并记录原因；渠道/账号进入熔断、冷却、禁用时迁移。
- **过期**：TTL 沿用现有 `sessionroute` 语义；活跃会话续期，过期后清空绑定（新会话重新调度），过期时间写入绑定记录 `expires_at`。
- **迁移/失效原因枚举**：`invalidated_reason` 字段取值按计划与表注释为 `key_gone`（账号不存在）、`source_gone`（渠道不存在/下架）、`circuit_open`（熔断）、`expired`（绑定过期）、`disabled`（停用）、`account_expired`（账号到期）、`quota`/`credit`（额度/积分）、`unsupported_model`（渠道不支持模型）、`new_session`（新会话判定）；**最终枚举与写入点见 `session_bindings_store.go` 与 `sessionroute_audit.go`**。
- **兜底**：账号层与选源层共用 `ShouldTreatAsNewSession` 判定；`account_session_guard` / `messages_bound_priority` 开关保留，默认值在 `enabled` 下统一为 `1`、`legacy` 下保持原默认（实施中）。

## 9. 多实例一致性

| 机制 | 键 / 常量 | 落盘事实 |
|---|---|---|
| 密钥租约 | 键 `klease:<key_id>`，TTL `keyLeaseTTL=600` 秒，续期间隔 `keyLeaseRenewEvery=60` 秒 | `lease.go`：`KeyLeaseAcquireToken` 用 Lua 读旧值，空或旧值 `"1"` 时写 `<token>` 并设 EX；`KeyLeaseReleaseToken` Lua `GET==token` 才 `DEL`；`KeyLeaseRenewToken` Lua `GET==token` 才 `EXPIRE`；`KeyLeaseRenewLoopToken` 持续续期，租约丢失即退出；token 由 `NewLeaseToken(requestID)` 生成（`req:<requestID>`，缺失时 `lease:<随机hex>`）。`KeyLeaseActive` 仅检查键存在，语义不变；旧值 `"1"` 视为无 owner，允许新请求覆盖（过渡期兼容）；Redis 不可用放行。`dispatch_lease_token=0` 时退回旧 `"1"` 语义。failover 已接入（`failover_keyskip.go`） |
| 定时任务分布式锁 | 键 `lock:<name>`，默认 TTL 300 秒；任务键 `lock:relay_cron`、`lock:coding_ref`、`lock:health_check`、`lock:log_cleanup` | `distlock.go`：`DistLockAcquire/Release/Renew`，Redis `SET NX EX` + Lua `GET==token` 释放/续期；Redis 不可用退化为进程内互斥并告警一次；已接入 `scheduler.go`/`scheduler_pool.go`/`scheduler_relay.go`（`keepDistLock` 续期） |
| 并发/RPM/TPM 计数 | 键：`conc:acct:<account_id>`、`rpm:acct:<account_id>:<minute>`、`tpm:acct:<account_id>:<minute>`、`conc:ch:<channel_id>` | `account_counter.go`：Redis 原子 INCR/DECR、释放 Lua 校验 owner（`concown:*`）、超时 TTL 兜底；计数不可用放行；限流判定在 Order 60/70 |
| 轮询游标 | 键 `rr:ch:<anchor>`（anchor=候选最小渠道 id） | `dispatch_strategy_roundrobin.go`：Redis `INCR` 取模保证多实例轮询一致；Redis 不可用退化进程内按 App+anchor 计数（`rr:acct:*` 计划语义未落盘） |
| 冷却/熔断状态 | 冷却沿用现有 Redis 键；熔断 `cb:*` 系列键 | Redis 为唯一热状态（现有键语义保留），`api_sources`/`source_keys` 冷却列与 `circuit_breaker_state` 表只做留痕/展示，不作热路径数据源 |
| 健康检查 | — | `healthcheck.go` 定时探测走 `lock:health_check` 分布式锁，结果写 `health_checks` |

## 10. 调度审计与查询

- **落库**：`dispatch_audit.go` 的 `WriteDispatchDecision(req, dec)` 写 `dispatch_decisions`（列见 [数据库文档](../database/README.md)）。采样由 `dispatch_audit_sample`（默认 1，0~100）控制，读取走 `config.SpecOf` 校验；**失败请求 100% 记录**（`dispatchAuditSampled(true, …)` 恒真），成功请求按百分比（`roll ∈ [0,100)`）。采样未命中/DB 不可用/表缺失返回 0，不阻断请求。
- **脱敏与截断**：候选清单仅写 `provider_id`/`channel_id`/`account_id`/`score`/`strategy`/`strategy_rank`/权重/成本/延迟/成功率/并发/上游模型，不写任何凭据；排除原因 `detail` 截断 200；`candidates_json`/`excluded_json` 超过 `dispatchAuditJSONLimit=16384` 字节时截断为 `{"truncated":true,"items":[...]}`；`reason` ≤255、模型/会话 ≤191、请求 id ≤64。
- **与 `request_logs` 关联**：`request_logs` 新增 `dispatch_decision_id`、`session_id`、`dispatch_strategy`（见数据库文档）；写入在 `logging.go`/`logging_rowvals.go`，经 `logging_dispatch_columns.go` 的列就绪探测（白名单列名、已存在列缓存；缺列自动降级不报错）。成功路径 `recordDispatchSuccess` 按采样写决策并回填 `FailoverResult.DispatchDecisionID`/`DispatchStrategy`/`SessionID`；失败路径 `dispatchNextSource`/`recordFinalDispatchFailure` 写失败决策（100%），全部失败时 `Chosen=nil`、`Reason="failed:…"`。
- **查询**：`ListDispatchDecisions(filter)` 白名单过滤 `request_id`、`strategy`、`session_id`、`public_model`、`channel_id`、`account_id`、`client_key_id`、`from`、`to`，`limit` 默认 50、上限 200，`offset` 非负；结果经 `dispatchSanitizeRow` 防御性剔除含 `key_value`/`api_key`/`authorization`/`secret`/`password`/`token` 的字段。策略列表可经 `DispatchStrategyNames()`/`DispatchStrategies()` 查询，熔断状态经 `CircuitStatusList(scope)` 查询。
- **管理端**：策略配置、健康状态、熔断状态、手动恢复、调度审计查询、会话查询/清理的后台路由与页面**阶段 4 实施中**（`internal/httpsrv/admin-dispatch.go` 待落盘，当前无新增 route）；规划见 [API 文档](../api/README.md)。

## 11. 回滚步骤

1. **配置级回退**（热生效）：`dispatch_engine=legacy`、`dispatch_circuit_enabled=0`、`dispatch_health_check_enabled=0`；新引擎停止产生熔断/新审计，旧选源路径恢复。
2. **回退二进制**到阶段 3 提交 `f2c7ad13`。
3. **Redis 键**：租约旧值兼容期内无需清理，`klease:*`、`cb*`、`lock:*`、`rr:*` 到期自然消失；`dispatch_lease_token` 保持默认开。
4. **结构回退**（先备份相关表：`api_sources`、`source_keys`、`request_logs`、`settings` 与 4 张新表）：执行 `scripts/rollback-p4.sql`，顺序为删 `request_logs.idx_session_id` 与 8 个新增列（`request_logs` 3 列、`source_keys` 3 列、`api_sources` 2 列）→ 清 `settings` 中 `schema_migration_version`、`p4_backfill_v1` 标记 → `DROP` 4 张新表（`health_checks`、`session_bindings`、`dispatch_decisions`、`circuit_breaker_state`）；不删既有列/旧表，不动阶段 3 对象。回滚后重启新二进制会再跑幂等迁移把结构加回来。
5. **验证**：`scripts/verify-p4.sh` 默认 dry-run；`--apply` 要求完整 `MYSQL_*` 环境变量且 `MYSQL_DB` 以 `_test` 结尾、与 `APS_ROOT` 指向配置的库名一致，经维护入口 `-maintenance backfill-usage -value 1` 触发 `RunMigrations`，校验「迁移（4 表/8 列/1 索引）→ 回滚（全部消失）→ 再迁移（一致）」。**尚未在真实测试库 `--apply` 演练（阶段 4 实施中）**。
6. 备份、恢复与校验细节见 [备份恢复文档](../operations/backup-restore.md)。

## 12. 关联文档

- 实施计划：[p4-scheduler-session.md](../plan/phases/p4-scheduler-session.md)
- 决策记录：[ADR 0004](../adr/0004-phase4-dispatch-session.md)
- 模块边界与文件职责：[modules.md](modules.md)
- 数据库表与迁移：[../database/README.md](../database/README.md)
- 后台/用户端接口：[../api/README.md](../api/README.md)
- 前置模型中心：[model-center.md](model-center.md)
- 进度看板：[../plan/progress.md](../plan/progress.md)
