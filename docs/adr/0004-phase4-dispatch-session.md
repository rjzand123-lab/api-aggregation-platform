# ADR 0004: 阶段 4 智能调度与会话管理关键决策

- 状态：已接受
- 日期：2026-12-25
- 关联：[p4 文档](../plan/phases/p4-scheduler-session.md)、[调度与会话](../architecture/dispatch-session.md)、[模块边界](../architecture/modules.md)、[数据库](../database/README.md)、[API 文档](../api/README.md)、[进度看板](../plan/progress.md)

## 背景

阶段 4 把「选源 → 账号 → 重试」之间散落的规则收敛为可解释、可配置、多实例一致的调度与会话系统。既有代码存在以下问题：选源规则散落在 `selector.go`、`failover*.go`、`sessionroute*.go`、`cooldown.go`，缺少统一决策与排除原因；无熔断器与主动健康检查；会话绑定以指纹为主、缺少会话 ID 归一化与迁移审计；定时任务用进程内 `atomic.Bool` 与本地文件锁，多实例会重复执行；密钥租约只写 `"1"` 无法校验 owner；并发/RPM/TPM 计数与轮询游标缺失。

## 决策

1. **调度引擎默认 legacy、开关灰度**：新增 `dispatch_engine`（`legacy|enabled`，默认 `legacy`）。`legacy` 走原 `selector.go`/`failover*.go` 逻辑，行为与改造前一致；`enabled` 才走 `Dispatch` 新引擎（候选构建 → 固定顺序策略 → 决策/审计）。非法值回退 `legacy`，可随时热切换回退。
2. **策略注册表固定 Order**：策略以 `Strategy` 接口注册，固定优先级 10 能力匹配、20 手动指定、30 会话固定、40 用户等级路由、50 健康度、60 并发上限、70 RPM/TPM、80 成本优先、90 权重调度、100 轮询、110 最少并发、120 最低延迟、130 成功率优先。配置只能启停/调参，不能改顺序；策略之间不互相调用，只做候选列表变换。
3. **手动指定与健康策略覆盖规则**：手动指定（`ManualTarget` 非零字段全命中）只保留目标候选，但熔断/冷却/停用/过期/并发/限额等硬约束仍生效，不绕过健康状态；手动指定时权重（90）与轮询（100）不生效，且优先于历史会话绑定（30 跳过）；手动目标全不可用记 `manual_unavailable`。
4. **熔断器 Redis 权威 + 表留痕**：三态 `closed/open/half_open`，按 `provider|channel|account` 三档独立状态；Redis 键 `cb:<scope>:<id>` 为热状态（窗口 `cbw:`/`cbs:`、连续失败 `cbconsec:`、半开探测 `cbprobe:`），表 `circuit_breaker_state` 仅做异步快照留痕（写失败只告警一次，热路径不依赖表）。打开条件：窗口样本 ≥ `cb_min_requests` 且失败率 ≥ `cb_fail_rate`，或连续失败 ≥ 5；打开时长 `cb_open_seconds × 2^backoff`，封顶 `cb_open_max_seconds`；`half_open` 只放行 `cb_half_open_probes` 个探测，成功恢复 `closed`、失败退避加倍；管理员可手动恢复（`manual_override=1` 强制 `closed`，下一次自动打开清除）。
5. **Redis 故障降级放行**：Redis 不可用或熔断关闭时按 `closed` 放行；租约获取放行、计数不限流、分布式锁退化为进程内互斥并告警一次——不因协调设施缺失堵死全站，这是明确的可用性优先取舍。
6. **租约 owner token 化并兼容旧值**：`klease:<key_id>` 写入请求派生 token（`SET NX EX 600`），续期/释放用 Lua 校验 `GET==token`；旧值 `"1"` 视为无 owner，允许新请求覆盖（滚动升级兼容）；`dispatch_lease_token=0` 可退回旧 `"1"` 语义。failover 在 acquire 处生成一次 token，续期/释放复用同一 token。
7. **定时任务分布式锁**：`lock:<name>`（`SET NX EX` + Lua owner 校验释放/续期），替换 `scheduler.go`/`scheduler_relay.go` 的进程内防重入与本地文件锁；任务键 `lock:relay_cron`、`lock:coding_ref`、`lock:health_check`、`lock:log_cleanup`；获取失败跳过本轮。
8. **会话 ID 归一化与禁止项**：`NormalizeSessionID` 按固定优先级提取显式会话标识（客户端显式头 → 网关回传头 → 请求体会话字段 → Anthropic metadata 会话段 → `previous_response_id` → `(clientKeyID, fingerprint)` 降级并标注 `fingerprint_fallback`），清洗字符白名单与长度上限 191，避免 Redis 键注入。**禁止仅凭首条用户消息或 system prompt 文本哈希作为长期会话身份**（多用户/相似任务/子代理会碰撞）；降级绑定受 `session_id_fallback_enabled` 控制。
9. **会话绑定与迁移集中化**：Redis 绑定 + Lua CAS 仍为权威存储，`session_bindings` 表做审计/查询/迁移历史；迁移原因枚举（`key_gone`/`source_gone`/`circuit_open`/`expired`/`disabled`/`account_expired`/`quota`/`credit`/`unsupported_model`/`new_session`）集中在调度/会话层，不在 failover 零散判断；CAS 冲突保留先到，同一请求不因一次失败把绑定改到本轮已排除渠道；粘性不无限期打向不可用账号；选源层与账号层共用同一 `ShouldTreatAsNewSession` 判定。
10. **失败策略表显式化且 legacy 行为不变**：十类错误 × 动作（重试/换账号/换渠道/换供应商/熔断计数/冷却/计费/告警）写入 `FailurePolicyFor` 表；流式已输出后禁止换账号/换渠道/重试；策略表是既有 failover 行为的显式化，不改变 `legacy` 下既有测试期望。
11. **调度审计采样与失败全量**：`dispatch_audit_sample`（默认 1，0~100）控制成功请求采样，失败请求 100% 记录；`candidates_json`/`excluded_json` 超长截断并标记 `truncated:true`；审计不写任何凭据，查询结果做防御性脱敏。
12. **主动健康检查与冷却/熔断分工**：冷却为短期避开（账号/源 TTL），熔断为系统性故障三态断路器，主动健康检查写 `health_checks` 表并作为健康度输入与展示；连续 `dispatch_health_fail_threshold` 次失败才触发渠道级熔断，探测抖动不直接改冷却/熔断；探测任务用 `lock:health_check` 防多实例重复。

## 后果

- 正向影响：调度决策可解释、可审计（候选/排除原因/策略/实际模型/能力快照）；`legacy` 默认保证上线零行为变化，按开关灰度；多实例下租约/锁/计数/轮询一致；会话迁移有审计与原因；Redis 故障不堵全站。
- 代价/风险/不承诺：新引擎在 `enabled` 下仍需回归验证，逐项行为差异以测试与验收为准；熔断阈值当前按三档共用同一套配置（按 scope 独立阈值待补）；账号级主动健康检查首版为凭据完整性 + 聚合降级，未主动外呼；`session_bindings`/`circuit_breaker_state`/`health_checks` 为留痕表，不承诺与 Redis 强一致；管理端页面与前端控件待补。
- 后续任务：`scripts/verify-p4.sh --apply` 测试库演练；管理端路由与页面（p4-admin）；`rr:acct:*` 账号层轮询游标；熔断按 scope 独立阈值；健康检查主动外呼扩展；阶段 5~12 继续。

## 备选方案

- 直接替换旧选源路径：风险大、无法灰度与回滚，未采用。
- 熔断状态只存表：热路径每次写库成本高且 DB 故障会放大，未采用；采用 Redis 权威 + 表留痕。
- 策略可自由配置顺序：组合爆炸难以验证与排障，未采用；固定 Order + 启停/调参。
- 会话身份用首条消息/系统提示哈希：碰撞与误粘性风险，未采用；显式 ID 优先 + 可关闭的指纹降级。
- 租约保持 `"1"`：无法防止误释放/误续期，未采用；token 化并兼容旧值过渡。

## 兼容性与回滚

- 配置级回退：`dispatch_engine=legacy`、`dispatch_circuit_enabled=0`、`dispatch_health_check_enabled=0`，热生效，旧选源路径恢复。
- 二进制回退：回到阶段 3 提交 `f2c7ad13`。
- Redis：`klease:*`、`cb*`、`lock:*`、`rr:*` 到期自然消失；租约旧值 `"1"` 兼容期内无需清理。
- 结构回退：备份后执行 `scripts/rollback-p4.sql`（删 8 列 + 1 索引、清 settings 迁移标记、DROP 4 张新表），顺序见 [调度与会话](../architecture/dispatch-session.md) §11；回滚后重启新二进制会再跑幂等迁移。
- 验证：`scripts/verify-p4.sh` 默认 dry-run，`--apply` 要求 `MYSQL_DB` 以 `_test` 结尾并校验迁移→回滚→再迁移；详见 [备份恢复文档](../operations/backup-restore.md)。
