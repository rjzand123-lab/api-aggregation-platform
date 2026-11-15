# MODEL_QUALITY_GUARD_DESIGN

> **模型能力保障与请求管理 —— 总体设计 + 实施记录**
>
> 项目：AI API 聚合中转站（`aiapi.yiqit.top`）
> 文档版本：v2（2026-11-13，追加第 18 章实施记录）
> 状态：**P1–P4 已实施**（2026-11-13）。设计与实施差异见第 18 章「实施记录」。

---

## 0. 阅读约定

### 0.1 本文的证据来源

| 标记 | 含义 |
|---|---|
| 【代码确认】 | 已在本次审计中读到实际代码并给出文件与行号 |
| 【实测确认】 | 来自 `request_logs` 等真实数据的 SQL 统计 |
| 【本设计】 | 本文提出的新增设计，**当前代码中不存在** |
| 【未知】 | 现有材料无法判断，需实验或新增埋点才能确认 |

### 0.2 一条硬规则

本文所有"新增"内容都标注【本设计】。**凡未标注的，都是代码里已经存在的东西**，请勿重复建设。

### 0.3 本次审计已确认的关键事实（后续设计的出发点）

| 事实 | 数据 | 影响 |
|---|---|---|
| 当前真实失败率 | 最近 48h：**10/1187 = 0.84%** | 设计目标不是"降失败率"，而是"降能力损耗" |
| 主要延迟来源 | 日日新平均 TTFT **17.6s**（承载 32% 流量）；魔塔 2.9s | 渠道能力差异 >> 网关开销 |
| 上游缓存 | 日日新 97.3%、魔塔 97.7% 命中，**账号轮换不影响缓存** | "换号丢缓存"假设已证伪 |
| 账号轮换频率 | 相邻请求换账号 **36%**（1058/2939 对） | 高频但无害 |
| 同模型换渠道 | **1/2939**（0.03%） | 网关几乎不漂移渠道 |
| 上下文规模 | **77%** 请求 >128k token；**27%** >250k token；最高 516,803 | 这是能力损耗最可能的来源 |
| 上下文裁剪 | 仅 Trae 有（18000 字符），其余渠道**零裁剪** | `context_budget_chars` 对 6 条源是配置假象 |
| 模型身份 | DeepSeek 家族以 **6 个模型名挂在 6 家厂商** | 用户"换个名字就换个厂" |

---

## 1. 现有架构分析（第一阶段成果）

### 1.1 技术栈与运行时约束【代码确认】

| 项 | 实际值 | 来源 |
|---|---|---|
| 语言/运行时 | PHP 8 + PHP-FPM（**同步**，无异步运行时） | `/www/server/php/83/etc/php-fpm.conf` |
| `pm.max_children` | **300**（当前进程数 49） | 同上 |
| Web 服务器 | nginx，`fastcgi_read_timeout=300s` | 站点配置 |
| 数据库 | MySQL **5.7**（**不支持窗口函数**） | 实测 SQL 报错 |
| 缓存 | Redis + APCu（均非强依赖，取不到即降级放行） | `common/redis.php` |
| 流式 | SSE 同步转发，**一个流式请求全程占用一个 FPM worker** | `common/proxy-stream-pipe.php` |
| 用户规模 | 3 用户 / 5 把有效密钥 / 7 条启用渠道 / **27 个上游账号** | 实测 |

> 设计的含义：任何"每请求多次 DB 查询""流式过程中反复计算全上下文""引入阻塞等待"的方案都不可接受。

### 1.2 完整请求链路【代码确认】

```
POST /v1/chat/completions
└─ v1/index.php
   ├─ v1/routes.php                      路由解析 + Bearer 鉴权（密钥哈希 + 负缓存）
   ├─ client_used_today() → rate_hit()   每密钥日限额（client_keys.daily_limit）
   ├─ billing_gate($client)              余额闸门
   ├─ v1/protocol-convert.php:10         convert_to_chat_format()
   │     · /responses → responses_request_to_chat()
   │     · /messages  → anthropic_request_to_chat()
   │     · 其它       → return $body   （原样，不改 messages）
   ├─ v1/protocol-convert.php:21         validate_messages()（仅校验空消息）
   ├─ v1/model-selector.php:13           select_model() 选源
   │     └─ common/source-perms.php:57   source_supports($source,$model)
   ├─ common/user-levels.php:24          三维限速：账号 RPM / IP RPM / conc
   │     └─ common/rate-limit-redis.php:100  rl_conc_acquire()（Redis 原子槽位）
   ├─ v1/request-prep.php                prepare_upstream_request()
   │     · 模型名映射（api_sources.model_map → source_map_model）
   │     · thinking 注入（common/thinking-mode.php，源级 + 模型级）
   │     · max_tokens 三字段截断 65536（request-prep.php:47-51）
   │     · 按上游能力 unset tools / reasoning_effort / thinking
   ├─ common/proxy-failover.php          proxy_with_failover() → failover_try_source()
   │     └─ common/proxy-retry.php:32    try_source_keys()
   │         ├─ :78-80                   shuffle($keys)  ← 账号随机化（无亲和）
   │         ├─ common/key-cooldown.php  账号冷却跳过
   │         ├─ common/relay-credit-gate.php  账号积分耗尽跳过
   │         ├─ failover_attempt_call() → common/proxy-request-once.php:12
   │         │      └─ common/proxy-stream-pipe.php:25  make_stream_writer()
   │         └─ 429 → 冷却 + 挂起重试（流式发保活帧）
   ├─ v1/response-handler.php            输出 + 计费 + 写日志
   └─ common/proxy-logger.php:119        INSERT request_logs
```

### 1.3 现有数据表（真实结构，非假设）

| 表 | 关键列 | 备注 |
|---|---|---|
| `api_sources` | `id,user_id,name,base_url,protocol,api_key,balance_url,tier,models,vision_models,model_map,extra_headers,use_proxy,rate_limit_codes,context_budget_chars,thinking_mode,cooldown_until,cooldown_reason,priority,status,request_count,success_count,fail_count,last_used` | `models`/`vision_models`/`model_map`/`extra_headers` 为 **JSON 字符串** |
| `source_keys` | 上游账号池（一源多账号），含 `key_value,note,consecutive_fail,request_count,success_count,last_used` | 日日新 5 个账号 |
| `client_keys` | `id,user_id,name,key_value,key_type,key_tiers,ds_opt,rep_detect,prefer,enabled,daily_limit,quota_limit,quota_used,request_count` | `rep_detect` 当前**5 把全为 0（复读检测关闭）** |
| `model_meta` | `source_id,model_id,speed_ms,is_free,vision,coding,coding_ref,coding_ref_note,coding_ref_at,coding_manual,multiplier,effort_json,thinking_mode,chat,speed_at` | **唯一键 (source_id, model_id)**，已具备扩展基础 |
| `request_logs` | `client_key_id,source_id,source_key_id,source_key_note,model,stream,status,status_code,response_ms,ttft_ms,prompt_chars,error_message,prompt_tokens,completion_tokens,cached_tokens,request_body,upstream_error,payload_path,requested_at,recv_at,sent_at,resp_at,cost` | `request_body` **65535 字节截断**；`prompt_chars` 是**裁剪前**的值 |
| `settings` | `skey,svalue,updated_at` | 纯 KV，读写 `common/settings.php:9/21` |
| `abilities` | `model_name,channel_id,enabled,priority,weight` | 15 行；仅 `glm-5.3-flash` 挂双源 |
| `model_aliases` | 别名 → 真实模型 | 574 行 |
| `price_rules` / `balance_logs` / `usage_totals` | 计费链路 | 本设计不改动 |

### 1.4 已具备能力清单（**请勿重复建设**）

| 能力 | 位置 | 状态 |
|---|---|---|
| 多账号池 + 随机分摊 | `common/proxy-retry.php:78` | 已实现 |
| 429 挂起重试（保活帧） | `common/proxy-retry.php` | 已实现 |
| 账号冷却 / 源冷却 | `common/key-cooldown.php` / `source-cooldown.php` | 已实现 |
| 账号积分耗尽跳过 | `common/relay-credit-gate.php` | 已实现（本次补了 4008 needle） |
| 账号连续失败降级 | `SOURCE_KEY_MAX_FAIL` | 已实现 |
| 400 后消息清洗重试 | `common/upstream-sanitize.php:35` | 已实现（本次补了 needle） |
| thinking 两级开关 | `common/thinking-mode.php` + `api_sources.thinking_mode` + `model_meta.thinking_mode` | 已实现 |
| 流式复读熔断 | `common/proxy-repetition.php`（`REPETITION_TRIGGER=6`） | 已实现，**但 5 把密钥全关** |
| 零输出判定（新增） | `common/proxy-request-once.php:94/103/108` → `no_content` | 本次已加 |
| 协议双向转换（chat/responses/anthropic） | `v1/protocol-convert.php`、`responses-*.php`、`anthropic-*.php` | 已实现 |
| Trae 上下文裁剪（含轮次+工具成组） | `common/trae-trim.php:64` | 已实现，**仅 Trae** |
| TTFT 打点 | `common/proxy-stream-pipe.php:136` | 已实现 |
| 模型标签（免费/速度/编程参考/视觉） | `model_meta` + `common/model-meta.php` | 已实现 |
| 峰谷计费 | `common/billing-peak.php` + `price_rules.*_price_offpeak` | 已实现 |
| 三维限速 + 并发槽位 | `common/user-levels.php` + `common/rate-limit-redis.php` | 已实现 |
| 调试开关 | `common/debug.php` + `runtime/debug.on` | 已实现 |

### 1.5 真正的缺口（本次设计要补的）

| # | 缺口 | 现状证据 |
|---|---|---|
| G1 | **无通用上下文预算**，仅 Trae 生效 | `context_budget_chars` 只被 `common/trae-trim.php` 读 |
| G2 | **无模型上下文窗口元数据** | `model_meta` 无任何 window / max_output 列 |
| G3 | **无模型身份记录** | `request_logs` 无 `upstream_model`，无法回查实际模型 |
| G4 | **无消息结构校验** | `validate_messages()` 只检查"是否为空" |
| G5 | **无参数兼容性分级** | 现状是"按上游能力 unset"，无分级、无记录 |
| G6 | **无响应完整性分类** | 只有 `no_content` 雏形，未区分五类状态 |
| G7 | **无渠道/模型亲和** | 全仓库 grep `sticky|affinity` 零命中 |
| G8 | **诊断字段不足** | 无 `messages_count/tools_count/finish_reason/attempt_count` |
| G9 | **`prompt_chars` 语义误导** | 记录的是裁剪前值，实测 983k 字符与实际发送不符 |

---

## 2. 目标架构

### 2.1 分层

```
 ┌──────────────────────────────────────────────────────────────┐
 │ 客户端（OpenAI / Responses / Anthropic 三种协议）              │
 └───────────────────────────────┬──────────────────────────────┘
                                 ▼
 ┌──────────────────────────────────────────────────────────────┐
 │ 模块 C  协议与工具调用完整性（入站归一 + 结构校验）            │
 │   protocol-convert → validate_structure → 记录结构摘要         │
 └───────────────────────────────┬──────────────────────────────┘
                                 ▼
 ┌──────────────────────────────────────────────────────────────┐
 │ 模块 B  模型身份与渠道稳定（身份四元组 + 降级顺序）            │
 │   client_model → source_id → upstream_model → account_id       │
 └───────────────────────────────┬──────────────────────────────┘
                                 ▼
 ┌──────────────────────────────────────────────────────────────┐
 │ 模块 A  上下文质量管理（预算计算 → 三模式 → 轮次裁剪）         │
 └───────────────────────────────┬──────────────────────────────┘
                                 ▼
 ┌──────────────────────────────────────────────────────────────┐
 │ 模块 D  模型参数与能力适配（参数分级 → 转换/忽略/拒绝）        │
 └───────────────────────────────┬──────────────────────────────┘
                                 ▼
 ┌──────────────────────────────────────────────────────────────┐
 │ 现有转发层（不改动架构）：failover → 账号池 → curl → SSE       │
 └───────────────────────────────┬──────────────────────────────┘
                                 ▼
 ┌──────────────────────────────────────────────────────────────┐
 │ 模块 E  响应完整性（五类状态判定 + 完整性校验）                │
 └───────────────────────────────┬──────────────────────────────┘
                                 ▼
                 质量记录（request_logs 扩展列 + 结构摘要）
```

### 2.2 设计红线

1. **五个模块都是"插入式"的**，不改变 `v1/index.php` 的主干控制流，只在既有钩子点前后加逻辑。
2. **每个模块有独立开关**，`settings` 表一个键控制，置 0 即完全回到当前行为。
3. **模块之间不互相依赖**，任一模块关闭不影响其它模块运行。

---

## 3. 模块职责

| 模块 | 输入 | 输出 | 默认开关 | 关闭时的行为 |
|---|---|---|---|---|
| A 上下文质量 | `messages`、预算配置 | 裁剪后 `messages` + 裁剪报告 | **透明模式**（不裁剪） | 与当前一致 |
| B 模型身份 | 客户端 model、选源结果 | 身份四元组 + 稳定性判定 | **记录 only** | 与当前一致 |
| C 协议完整性 | 入站协议体 | 归一后 body + 结构校验结果 | **校验 only**（只记录不拦） | 与当前一致 |
| D 参数适配 | 上游 body + 模型能力 | 调整后 body + 参数档案 | **保留现状策略** | 与当前一致 |
| E 响应完整性 | 上游结果 + 流速状态 | 五类状态标签 + 失败分类 | **记录 only** | 与当前一致 |

> 五个模块的默认形态全部是"只观察不干预"。这满足"安全退化原则"：先有数据，再谈干预。

---

## 4. 请求完整处理流程（含钩子点）

```
① 鉴权 / 日限额 / 余额（现有，不改）
② 【C】协议归一 convert_to_chat_format()
③ 【C】结构校验 validate_structure()   ← 【本设计】只记录
④ 【B】选源 select_model() → 身份四元组
⑤ 【B】身份稳定性判定（同会话同一 public_model 是否换了 source/upstream）← 【本设计】记录
⑥ 用户侧限速（现有，不改）
⑦ 【D】参数适配 prepare_upstream_request()（现有逻辑 + 分级记录）← 【本设计】仅记录分级结果
⑧ 【A】上下文预算计算 + 三模式裁剪  ← 【本设计】
⑨ 转发（现有 failover / 账号池 / 冷却 / 挂起重试，不改）
⑩ 【E】响应完整性与失败分类（现有 no_content 扩展为五类）← 【本设计】
⑪ 计费 + 质量记录（现有 + 新增列）
```

**关键约束**：③⑤⑦⑧ 全部发生在**发起上游请求之前**，因此不增加任何流式期间的阻塞；
⑩ 发生在响应结束时（或首帧前），不阻塞首字节。

---

## 5. 模块 A：上下文质量管理

### 5.1 为什么需要它

【实测确认】77% 请求 >128k token、27% >250k token、最高 516,803 token，而载体是 flash 级免费模型。
【代码确认】除 Trae 外所有渠道**零裁剪**：`context_budget_chars` 只被 `common/trae-trim.php` 读取，
其余 6 条源配的 18000 是**配置假象**。

这是当前最可能造成"前后不一致、像换了一个人"的机制，优先级高于任何调度优化。

### 5.2 预算模型（**不用字符数代替 Token**）

输入预算的构成【本设计】：

```
可发送输入预算(input_budget_tokens)
  = 模型上下文窗口(context_window)
  - 输出预留(max_output_tokens 或 客户端 max_tokens，取较大者，封顶 65536)
  - 安全边际(safety_margin，默认 5%)
```

其中 **tools 定义占用**单独计算并计入：

```
实际可容纳的 messages 预算 = input_budget_tokens - estimated_tokens(tools) - estimated_tokens(system)
```

### 5.3 Token 估算策略（性能红线）

**禁止**在请求路径上调用远端 tokenizer。采用三级估算【本设计】：

| 级别 | 方法 | 成本 | 用于 |
|---|---|---|---|
| L1 | 字符数 × 系数（CJK ≈ 1.0，ASCII ≈ 0.25） | O(n) 一次遍历 | 预算判定 |
| L2 | 上游返回的真实 `prompt_tokens`（事后） | 0（已有） | 校准 L1 系数 |
| L3 | ASCII/UTF-8 混合加权（代码类文本系数更低） | O(n) 一次遍历 | 可选精化 |

L1 的实现参照现有 `common/trae-trim.php:25` `trae_msg_chars()` 的遍历方式（已实测可用）。
**系数校准**：用 `request_logs.prompt_chars / prompt_tokens` 的历史比例做回归，
按源分别维护一个校准值（写入 `api_sources` 或 `model_meta`），避免全局硬编码。

### 5.4 三种模式【本设计】

| 模式 | 行为 | 适用 |
|---|---|---|
| **透明（默认）** | 不裁剪；只计算预算并在超限时**记录 + 告警**，请求照常发出 | 上线初期、未知窗口的渠道 |
| **平衡** | 预算内原样传递；超预算时按"完整轮次"从旧到新裁剪 | 已验证窗口的渠道 |
| **保护** | 使用更严格的**模型级**输入预算（如窗口的 60%） | 已知指令遵循随上下文快速衰减的模型 |

切换粒度：`settings` 全局默认 + `api_sources` 覆盖 + `model_meta` 覆盖（三级降级）。

### 5.5 裁剪算法（泛化现有 Trae 实现）

【代码确认】`common/trae-trim.php:64 trae_trim_messages()` 已经实现了一套合格的算法：
- `:100-104` system 消息**无条件保留**并优先计入预算
- `:86-99` 把 `assistant(tool_calls)` 与其后连续的 `tool` 结果**归为一轮**
- 从最新往旧累加预算，装不下的**早期轮整轮丢弃**（保证 `tool_calls` 与 `tool` 不悬空）
- `:154` 输出时恢复**原始顺序**

【本设计】**不新写算法**，把该函数提升为通用实现：
- 新增 `common/context-budget.php`：`ctx_trim_messages(array $messages, int $budgetTokens, array $opts)`，
  内部复用 `trae_trim_messages()` 的轮次分组与保留策略，仅把"字符预算"换成"token 估算预算"。
- Trae 现有调用点（`common/trae-upstream.php:115`）保持不动，行为不变。

### 5.6 明确不做的事

| 不做 | 理由 |
|---|---|
| 自动摘要历史 | 摘要会丢失约束与事实，风险高于收益，且无法验证 |
| 随机删除消息省 token | 直接破坏语义 |
| 裁剪掉 system/developer | 改变模型行为 |
| 裁剪后不记录就发出 | 无法回滚、无法归因 |
| 拆散 tool_calls 与 tool 结果 | 产生非法消息结构 |

### 5.7 无法安全裁剪时的行为

【本设计】按"安全退化原则"：**明确报错，不伪装成功**。
返回 `400 context_budget_exceeded`，`error.message` 说明当前估算 token 数、预算值、以及建议
（缩短对话 / 换用更大窗口的模型）。**不允许**发出去让上游静默截断。

---

## 6. 模块 B：模型身份与渠道稳定

### 6.1 身份四元组【本设计】

每次请求记录：`public_model`（客户端传入） → `source_id` → `upstream_model`（`model_map` 映射后）
→ `account_id`（`source_keys.id`，**不记录密钥明文**）。

【代码确认】映射发生在 `v1/request-prep.php`（`source_map_model`），
`api_sources.model_map` 是 JSON 字符串（如源 66：`{"deepseek-v4-flash":"DeepSeek-V4-Flash"}`）。

### 6.2 现状与结论

【实测确认】
- 同一 `public_model` → 跨源：`deepseek-v4-flash` 99.5% 落源 66，`deepseek-flash` 99.1% 落源 9
- 相邻请求"模型没变但换渠道"：**1/2939**
- 相邻请求"模型渠道都没变、只换账号"：1058/2939（36%）

**结论：网关当前几乎不发生模型身份漂移。本模块的价值不是修 bug，而是"防止将来漂移"+"让漂移可归因"。**

### 6.3 规则

| 规则 | 实现方式 |
|---|---|
| 同一 `public_model` 优先保持原映射 | `abilities` 已是 1:1；不改动 |
| 同一会话尽量保持模型身份 | **不新增会话存储**，改为记录 + 告警（见 6.5） |
| 同渠道内可轮换账号 | 保持现有 `shuffle` 行为 |
| 账号轮换不得改变模型身份 | 天然满足（账号只在同源内轮换） |
| 渠道故障时优先找**已验证兼容**上游 | 现有 `failover_try_backups()` 已按 `source_supports()` 过滤 |
| 未验证兼容的模型不得自动替换 | 现状：仅 `autoMode` 允许同源换模型；需加显式记录 |
| 必须改变模型身份时记录原因 | 【本设计】新增 `model_identity_changed` + `identity_change_reason` |

### 6.4 故障降级顺序（与现有实现对照）

| 顺序 | 动作 | 现有实现 |
|---|---|---|
| 1 | 当前账号可用？ | `key_cooldown_active()` / `relay_credit_gate_blocked()` / `consecutive_fail` |
| 2 | 同渠道其他账号？ | `try_source_keys()` 内逐账号尝试 |
| 3 | 同模型身份的其他渠道？ | `failover_try_backups()` + `source_supports()` |
| 4 | 已验证的兼容替代模型？ | **现状仅 autoMode 允许**（`failover_try_source()` 的 `allowModelSwitch`） |
| 5 | 无安全替代 → 明确报错 | 现状已如此 |

【本设计】第 4 步补一个前置条件：`allowModelSwitch` 除 autoMode 外，**不得**因"提高成功率"而启用；
并在启用时写 `identity_change_reason='auto_mode_model_switch'`。

### 6.5 关于"会话身份"

必须澄清（与任务书一致）：**`conversation_id` 只负责关联请求，不代表服务端持有上下文。**
无状态 API 下客户端仍需每次提交完整历史。

【实测确认】客户端几乎不提供会话标识：2958 条请求中 `user` 字段 **0 条**、`session` 18 条、`metadata` 5 条。

因此【本设计】**第一阶段不引入会话级亲和**，只做：
1. 记录身份四元组；
2. 当同一 `client_key_id + public_model` 在**短时间内**发生 source 变化时记录告警。

> 理由：缓存未因轮换失效【实测确认 97%+ 命中】，而会话亲和会让长对话集中于单账号（实测最长 671 次请求），
> 收益不明确、风险明确。留到有"客户端提供会话 ID"或"身份漂移被证实"之后再议。

---

## 7. 模块 C：协议与工具调用完整性

### 7.1 现状

【代码确认】
- `v1/protocol-convert.php:18`：chat 路由 `return $body;` —— messages **原样透传**
- `v1/request-prep.php`：**全文无 `messages` 字样**，不碰消息
- `common/proxy-upstream.php:84-97` `upstream_normalize_openai_body()`：只做
  `unset(reasoning_content)` 与 assistant `content:null → ''`，**不增删/不重排消息**
- `common/upstream-sanitize.php:35` `sanitize_chat_messages()`：`developer→system`、丢弃空 assistant，
  **仅在 400 重试时调用**
- `/responses` 与 `/messages` 各有独立转换模块（`responses-request.php`、`anthropic-request.php`、`anthropic-tools.php`）

【实测确认】工具调用实际使用极少：14 天内 body 含 `tools` 仅 5 条、含 `tool_call` 仅 9 条。

### 7.2 结构化校验机制【本设计】

新增 `common/protocol-validate.php`：**只读校验，不修改请求**。

| 校验项 | 判定规则 | 违规后果（默认） |
|---|---|---|
| system/developer 是否丢失 | 转换前角色序列包含 system/developer，转换后必须仍有等价项 | 记录 + 告警 |
| 消息顺序 | 转换前后角色序列（忽略 developer→system）应保持相对顺序 | 记录 |
| assistant 结构 | 含 `tool_calls` 时 `content` 允许为 null；否则应有 content | 记录 |
| `tool_calls[].id` 唯一且非空 | 逐个检查 | 记录 |
| `tool_call_id` 可匹配 | 每条 `role=tool` 的 `tool_call_id` 必须出现在此前某条 assistant 的 `tool_calls` 中 | **拦截**（结构非法） |
| tool arguments 完整性 | 每条 `tool_calls[].function.arguments` 为合法 JSON 字符串（或对象）且非空 | 记录 |
| 并行工具调用 | 同一 assistant 多条 `tool_calls` 时，后续 tool 消息数量应一致 | 记录 |
| 多模态内容块 | `content` 为数组时，块类型必须在模型能力表允许范围内 | 记录 |

默认全部"记录 + 告警"，只有 `tool_call_id` 无法匹配这一项按"拦截"处理（因为非法结构必然导致上游 400 或语义错乱）。

### 7.3 不能无损转换时的行为

【本设计】按任务书要求：
1. 优先保留原协议路径（例如 Anthropic 的 `tool_use` 直接走 `anthropic-upstream.php`，不做 chat 往返）；
2. 无法无损转换的特殊功能，**明确标记不支持**并返回 400，不静默丢弃。

### 7.4 回归测试（工具调用全链路）

必须覆盖：模型请求工具 → 返回 `tool_calls` → 客户端执行 → `tool` 结果回传 → 模型继续回答。
三种协议各一遍，且必须包含"并行工具调用"与"工具结果为空字符串"两个边界。

---

## 8. 模块 D：模型参数与能力适配

### 8.1 参数分级【本设计】

| 等级 | 含义 | 处理 |
|---|---|---|
| **P0 透传** | 客户端明确给出且上游支持 | 原样发送，不覆盖 |
| **P1 安全转换** | 字段名/格式差异，语义等价 | 转换（如 `max_completion_tokens`→`max_tokens`） |
| **P2 安全忽略** | 该模型确定不支持且忽略不影响任务 | 忽略并**记录**，不静默 |
| **P3 必须拒绝** | 不支持且忽略会改变任务意图 | 返回 400，说明原因 |
| **P4 需实测** | 能力未知 | **不推断**，按 P0 透传，失败后记录 |

### 8.2 已知问题对照表

| 参数 | 现状 | 归属 |
|---|---|---|
| `max_tokens` / `max_completion_tokens` / `max_output_tokens` | `v1/request-prep.php:47-51` 统一截断 65536（**已修**，注释引用了实测 request_logs 37723/37725/37727） | P1 |
| `thinking` / `reasoning_effort` | `common/thinking-mode.php` 两级开关（源级 + 模型级，三态） | P1，**已实现** |
| `developer` 角色 | 正常透传；400 后 `developer→system` 重试 | P1，**已实现** |
| `reasoning_content` 回传 | `upstream_normalize_openai_body()` **无条件剥离** | ⚠ 见 8.3 |
| `tools` / `tool_choice` / `parallel_tool_calls` | 按上游能力 `unset` | P1（需补分级记录） |
| `response_format` | 未做适配 | P4 |
| `temperature` / `top_p` | 客户端值优先；`ds_opt=1` 时注入 temperature=0.1 | P0/P1（需补记录） |

### 8.3 一处需要复核的现有行为

【代码确认】`common/proxy-upstream.php:84-97`：**所有 openai 协议渠道的每个请求**都会
`unset($m['reasoning_content'])`，而不只是 400 重试时。

影响：客户端回传的思考链路一律被丢弃。对多数模型是必需的清理（否则 400），
但对依赖 `reasoning_content` 的思维模型可能改变行为。

【本设计】不做改动，但**先记录**：在质量记录里加 `reasoning_content_stripped` 计数，
观察是否有模型因此表现异常，再决定是否按模型分级。

### 8.4 能力配置载体（关键设计决策）

**不新建模型能力表**。理由：`model_meta` 已是 `(source_id, model_id)` 唯一、已有读写与缓存
（`common/model-meta.php`：`model_meta_for_source` / `model_meta_all` / `model_meta_save`），
新建表会造成两套模型属性视图，违背"单一来源"原则。

【本设计】在 `model_meta` 上新增列：

| 新列 | 类型 | 用途 |
|---|---|---|
| `context_window` | INT NULL | 模型上下文窗口（token），NULL=未知 |
| `max_output_tokens` | INT NULL | 最大输出 token，NULL=未知 |
| `supports_tools` | TINYINT NULL | 三态：NULL 未知 / 0 不支持 / 1 支持 |
| `supports_parallel_tools` | TINYINT NULL | 同上 |
| `supports_reasoning` | TINYINT NULL | 同上 |
| `context_mode` | TINYINT NULL | 上下文模式：NULL 跟随源 / 0 透明 / 1 平衡 / 2 保护 |
| `input_budget_tokens` | INT NULL | 覆盖计算出的输入预算 |

三态设计（NULL=未知）是为了满足"未知能力不得自行推断"。

---

## 9. 模块 E：响应完整性保障

### 9.1 五类状态区分【本设计】

| 状态 | 判定依据 | 处理 |
|---|---|---|
| `ok` | 收到正常结束帧（`finish_reason` 或 `[DONE]`）且有内容 | 返回客户端 |
| `empty_no_content` | HTTP 2xx 但**零字节发给客户端**（已实现：`no_content`，由 TTFT 打点判定） | 允许换号重试 |
| `upstream_error_envelope` | HTTP 2xx 但上游用错误信封（Trae 4026/4008） | 按错误码分类处理（4026 裁剪重试 / 4008 标记账号） |
| `parse_failed` | 上游有输出但网关解析失败 | **不重试**，记录 + 明确报错 |
| `client_write_failed` | 网关正常但客户端断开（`connection_aborted()`） | 立即停止，不重试 |

【代码确认】`no_content` 已于本次实现，判定依据是 `stream_ttft_get() === null`
（`common/proxy-stream-pipe.php:136`，TTFT 只在首帧真正发给客户端时打点）。

### 9.2 禁止项（与任务书一致，现状已满足）

| 禁止 | 现状 |
|---|---|
| 无故丢弃有效内容 | 未发现 |
| 错误拼接流式内容 | 有复读熔断（默认关） |
| 把错误事件当正常完成 | **本次已修复**（`no_content` + 短路条件） |
| 把工具调用转成普通文本 | Trae 路径有专门 `tool_calls` 分帧（`common/trae-stream.php:67-74`） |
| 已输出内容后透明切换上游 | **本次已保证**（仅 `no_content=true` 才换号） |

### 9.3 `finish_reason` 落库【本设计】

现状【代码确认】`finish_reason` **未入库**，只在流式扫描时用 `$frSeen` 判断是否已出现。
新增记录列后可识别"被截断"（`length`）与"复读中止"。

---

## 10. 性能与并发评估

### 10.1 各模块的请求内开销【本设计】

| 模块 | 额外开销 | 量级 | 是否增加 DB 查询 |
|---|---|---|---|
| C 结构校验 | 一次 O(n) 遍历 messages | < 1ms（100 条消息） | **0** |
| B 身份记录 | 纯内存赋值 | 微秒级 | **0** |
| A 预算计算 | 一次 O(n) 遍历 + 字符估算 | 1–3ms（30 万字符） | **0**（配置走缓存） |
| A 裁剪（仅在超预算时） | 一次分组 + 拼接 | 5–15ms（30 万字符） | **0** |
| D 参数分级 | 纯内存查表 | 微秒级 | **0** |
| E 状态判定 | 结束时的常量判断 | 微秒级 | **0** |
| 质量记录 | 随现有 `INSERT request_logs` 一起写 | 0（同一条 INSERT） | **0 额外查询** |

**结论：全部模块合计 < 5ms（裁剪触发时 < 20ms），相对当前 TTFT（3000–17600ms）可忽略。**

### 10.2 配置读取策略

| 数据 | 读取方式 | 缓存 |
|---|---|---|
| `settings` 开关 | `setting_get()` | 沿用现有 |
| 源配置 | `sources_enabled()`（`common/source-cache.php:27`，APCu→Redis→DB） | 已有 |
| `model_meta` 能力列 | `model_meta_for_source()`（已有按源读） | 沿用；若需全局，用 `model_meta_all()` |
| 校准系数 | 随源配置一起缓存 | 已有 |

### 10.3 明确禁止的做法

1. 在 SSE `WRITEFUNCTION` 回调（每个数据块执行一次）里做任何 DB / Redis 操作
2. 流式过程中反复重算整个上下文
3. 为了监控额外保存完整 prompt 或 Authorization
4. 在首字节发出前引入同步等待（除现有的上游请求本身）

### 10.4 PHP-FPM 风险评估

【实测】`pm.max_children=300`，当前 49 进程；3 用户并发上限为 2/3/4（等级 0/1/2）与**不限**（等级 4）。
【本设计】不改变并发模型，因此 worker 占用不变。**但建议补充**（不在本设计范围，仅记录风险）：
等级 4 的 `conc=0`（不限）缺少兜底上限，属既有隐患。

---

## 11. 故障降级策略矩阵

| 场景 | 处理 | 开关 |
|---|---|---|
| 预算未知（`context_window` 为 NULL） | 透明模式：不裁剪，只记录 | `context_guard_mode` |
| 预算超限且无法安全裁剪 | 400 明确报错，不发上游 | 同上 |
| 模型身份将改变（autoMode 换模型） | 允许但记录 `identity_change_reason` | `model_identity_guard` |
| 非 auto 场景要求换模型 | **拒绝**，返回原失败 | 同上 |
| 协议校验发现结构非法（tool 配对断裂） | 400 拦截 | `protocol_validate` |
| 协议校验发现可疑但不非法 | 记录 + 继续 | 同上 |
| 参数为 P3（必须拒绝） | 400 说明原因 | `param_guard` |
| 上游 2xx 零输出 | 换号重试（已实现） | 现有行为 |
| 上游 2xx 错误信封 4026 | 二次裁剪后重试一次（**【本设计】待实现**） | `context_guard_mode` |
| 上游 2xx 错误信封 4008 | 标记账号耗尽并换号（本次已实现 needle） | 现有行为 |
| 已输出内容后上游报错 | **不切换**，按结束处理并记录 | 现有行为 |
| Redis 不可用 | 全部降级放行（现有约定） | — |
| 配置读不到 | 走"透明模式 + 不裁剪"最保守路径 | — |

---

## 12. 数据库与缓存设计

### 12.1 数据库变更（最小集）

**A. `request_logs` 新增列（诊断用，全部可空或带默认值，向后兼容）**

| 列 | 类型 | 说明 |
|---|---|---|
| `upstream_model` | VARCHAR(100) NULL | 实际上游模型名（G3） |
| `messages_count` | INT NOT NULL DEFAULT 0 | 请求消息条数 |
| `tools_count` | INT NOT NULL DEFAULT 0 | 工具定义个数 |
| `tool_calls_count` | INT NOT NULL DEFAULT 0 | 响应中的工具调用个数 |
| `prompt_chars_sent` | INT NOT NULL DEFAULT 0 | **裁剪后**的实际发送字符数（修正 G9） |
| `trim_applied` | TINYINT NOT NULL DEFAULT 0 | 是否发生裁剪 |
| `trimmed_messages_count` | INT NOT NULL DEFAULT 0 | 被裁掉的消息条数 |
| `attempt_count` | INT NOT NULL DEFAULT 0 | 本次请求实际打了几次上游 |
| `finish_reason` | VARCHAR(32) NULL | 结束原因 |
| `protocol_in` | VARCHAR(16) NULL | chat / responses / anthropic |
| `protocol_out` | VARCHAR(16) NULL | 实际发往上游的协议 |
| `model_identity_changed` | TINYINT NOT NULL DEFAULT 0 | 模型身份是否改变 |
| `identity_change_reason` | VARCHAR(64) NULL | 改变原因 |
| `parameter_profile` | VARCHAR(191) NULL | 参数档案摘要（如 `think:1,maxtok:65536,tools:keep`） |
| `reasoning_content_stripped` | INT NOT NULL DEFAULT 0 | 被剥掉 reasoning_content 的消息数 |

> 这些列**不改变现有查询语义**，现有后台日志页可逐步接入。

**B. `model_meta` 新增列**：见 8.4（7 列）。

**C. `api_sources` 新增列**

| 列 | 类型 | 说明 |
|---|---|---|
| `context_mode` | TINYINT NOT NULL DEFAULT 1 | 0 透明 / 1 平衡 / 2 保护（源级覆盖） |
| `token_chars_ratio` | DECIMAL(6,3) NULL | 该源的"字符/token"校准系数（L1 估算用） |

**D. 不新增表**。不引入会话表、不引入项目表、不引入摘要表。

### 12.2 Redis 键（可选，非强依赖）

| 键 | 用途 | TTL | 缺省行为 |
|---|---|---|---|
| `cm:<source_id>` | `model_meta` 能力列批量缓存 | 300s | 回源 DB；Redis 不可用直接读 DB |

**不为每请求写 Redis**；不新增 `context` 相关键（预算计算全在内存完成）。

---

## 13. 配置项设计

### 13.1 `settings` 新增键

| 键 | 取值 | 默认 | 作用 |
|---|---|---|---|
| `context_guard_mode` | `0` 透明 / `1` 平衡 / `2` 保护 | **`0`** | 上下文模块总开关与模式 |
| `context_guard_warn_tokens` | 整数 | `200000` | 超此值记录告警（透明模式下唯一动作） |
| `model_identity_guard` | `0` 记录 only / `1` 记录 + 阻断非法换模型 | **`0`** | 模块 B |
| `protocol_validate` | `0` 只记录 / `1` 记录 + 拦截非法 tool 配对 | **`0`** | 模块 C |
| `param_guard` | `0` 现有策略 / `1` 分级策略（P3 拒绝） | **`0`** | 模块 D |
| `response_integrity` | `0` 现有 / `1` 五类状态落库 | **`0`** | 模块 E |
| `quality_log_fields` | `0` / `1` | **`1`** | 是否写第 12.1 节新增的诊断列（纯增列，默认开） |

### 13.2 灰度粒度

每个开关的三级降级顺序：`model_meta` 覆盖 → `api_sources` 覆盖 → `settings` 全局默认。
与现有 `thinking_mode` 的两级降级保持一致（`common/thinking-mode.php`）。

### 13.3 后台入口

在现有 `admin/settings.html` 增加一组"质量保障"配置（沿用现有设置页表单模式），
每项配说明文案与"当前生效值"。

---

## 14. 测试方案

### 14.1 直连 vs 网关对照（核心方法）

**这是唯一能证明"能力损耗是否由网关造成"的方法。**

| 组 | 路径 | 控制变量 |
|---|---|---|
| A 组 | 直连上游（用 `source_keys` 同一账号） | 模型、账号、输入、参数、工具定义全一致 |
| B 组 | 经网关 | 同上 |

对比指标：`finish_reason`、`tool_calls` 结构、输出长度、TTFT、`cached_tokens`、内容逐字节差异。
**注意**：上游有采样随机性，需固定 `temperature=0` 或多次重复取分布，不能凭单次回答判断。

### 14.2 测试集（固定夹具）

按任务书七节，每个能力维度至少 3 个用例，全部用固定输入文本（不入库用户数据）：

| 维度 | 用例 |
|---|---|
| 理解 | 多条件约束、长文提取、多步规划 |
| 执行 | 复杂代码生成、错误定位、按约束改代码 |
| 工具 | 单调用、多调用、指定工具、自动选择、参数生成、结果回传、连续多轮 |
| 上下文 | 短/中/长/工具密集/早期与近期指令并存 |

### 14.3 上下文模块专项测试（**无需上游**）

纯本地单测，用合成 messages：

| 用例 | 期望 |
|---|---|
| 预算内请求 | 原样返回（字节级相同） |
| 超预算且含 system | system 保留，早期轮次整轮丢弃 |
| 超预算且含 tool 链 | `tool_calls` 与 `tool` 结果不被拆散 |
| 单条消息超预算 | 该条被截断并打标记，不删除 |
| 无法安全裁剪（只有一轮但超预算） | 返回 400，不发上游 |
| 100 次连续调用 | 无内存泄漏、耗时线性 |

（本次审计中已用合成数据实测过现有 `trae_trim_messages`：100 万字符 → 3 条 12037 字符，system 保留 ✓）

### 14.4 性能回归测试

每次改动后测：请求额外耗时（目标 <5ms）、TTFT 变化（目标 ±3% 内）、FPM worker 占用不变。

---

## 15. 风险清单

| # | 风险 | 保护措施 |
|---|---|---|
| 1 | 上下文裁剪误删重要信息 | 默认透明模式；只在超预算时按完整轮次裁剪；system 永不删；裁剪前后记录条数 |
| 2 | 模型身份固定导致不可用 | 不做会话级固定；只记录不干预；换模型仅 autoMode 且记录原因 |
| 3 | 参数适配改变模型行为 | 客户端参数优先；三级降级；P3 拒绝而非静默删除 |
| 4 | 协议转换损坏工具调用 | 结构化校验 + 三协议全链路回归；非法配对直接拦截 |
| 5 | 管理层增加请求耗时 | 全部前置、O(n) 一次遍历、零额外 DB；实测门槛 <5ms |
| 6 | 质量监控误报 | 区分结构性错误与主观表现；不把单次回答差异当故障 |
| 7 | 与现有系统冲突 | 每模块独立开关；置 0 即回到当前行为；按源/模型灰度 |
| 8 | `context_window` 填错导致误裁剪 | 未知一律 NULL→透明模式；只对已实测窗口的源启用平衡模式 |
| 9 | 新增列增加日志表体积 | 全部定长小字段，每行约 +80 bytes；可随日志保留策略一并清理 |
| 10 | 估算系数不准 | 用历史 `prompt_chars/prompt_tokens` 校准，按源维护；估算偏差只影响裁剪点，不影响未超限请求 |

---

## 16. 分阶段开发计划

> 原则：**每一阶段都可独立上线、独立回滚、且默认不改变现有行为。**

### 阶段 P1：可观测性（零行为变化）

| 项 | 内容 |
|---|---|
| 文件 | `common/migrate.php`（或 `migrate-columns.php`，沿用现有迁移模式）、`common/proxy-logger.php`、`v1/request-prep.php` |
| 新增文件 | `common/quality-record.php`（收集诊断字段并交 `proxy-logger` 写入） |
| DB 变更 | 第 12.1 节 A 组 15 列 |
| 影响 API | 无 |
| 影响并发 | 无（随现有 INSERT 一并写） |
| 验证 | 跑真实请求，确认新列有值且现有页面不报错 |
| 回滚 | `quality_log_fields=0`，或回滚迁移（列可保留不用） |

### 阶段 P2：协议与参数（只记录不拦）

| 项 | 内容 |
|---|---|
| 新增文件 | `common/protocol-validate.php`、`common/param-profile.php` |
| 文件 | `v1/protocol-convert.php`、`v1/request-prep.php`（只加调用与记录） |
| DB 变更 | 无（用 P1 的新列） |
| 验证 | 用 14.2 测试集跑三种协议，检查校验结果无误报 |
| 回滚 | `protocol_validate=0`、`param_guard=0` |

### 阶段 P3：上下文预算（透明 → 平衡，按源灰度）

| 项 | 内容 |
|---|---|
| 新增文件 | `common/context-budget.php`（预算计算 + 泛化的轮次裁剪） |
| 文件 | `v1/request-prep.php`（插入裁剪调用）、`common/migrate.php`（`model_meta` 7 列 + `api_sources` 2 列） |
| DB 变更 | 第 12.1 节 B、C 组 |
| 验证 | 14.3 全部用例 + 14.4 性能回归；先在**一条非 Trae 源**上启用平衡模式观察 3 天 |
| 回滚 | `context_guard_mode=0` |

### 阶段 P4：模型身份与响应完整性

| 项 | 内容 |
|---|---|
| 新增文件 | `common/model-identity.php`、`common/response-state.php` |
| 文件 | `v1/model-selector.php`（记录四元组）、`common/proxy-request-once.php`（五类状态） |
| DB 变更 | 无（P1 已备列） |
| 验证 | 构造 4026/4008/断流/零输出/正常五类场景各一例 |
| 回滚 | `model_identity_guard=0`、`response_integrity=0` |

### 阶段 P5：评测闭环（可选，最后做）

固定测试集 + 定期跑（复用现有 cron 机制，如 `proxy/keepalive.sh` 的日期标记模式），
把每个源×模型的通过率写入 `model_meta`，供选源排序使用。

### 明确不在本期范围

| 项 | 理由 |
|---|---|
| 会话级账号亲和 | 缓存未因轮换失效【实测】，收益不明、风险明确（长对话占满单账号） |
| 自动摘要 | 会丢约束与事实，无法验证 |
| 消息队列 / 异步运行时 / 微服务 | 规模不需要（3 用户），违反"不重构"约束 |
| 重写协议转换层 | 现有模块已分层，只补校验 |

---

## 17. 回滚方案

### 17.1 逐模块开关（首选，秒级回滚）

| 模块 | 回滚动作 | 需要发版 |
|---|---|---|
| A 上下文 | `settings.context_guard_mode=0` | 否 |
| B 身份 | `settings.model_identity_guard=0` | 否 |
| C 协议校验 | `settings.protocol_validate=0` | 否 |
| D 参数 | `settings.param_guard=0` | 否 |
| E 响应完整性 | `settings.response_integrity=0` | 否 |
| 诊断字段 | `settings.quality_log_fields=0` | 否 |

### 17.2 代码回滚

每阶段独立提交（建议一阶段一提交）。回滚 `git revert <阶段提交>` 即可，
**新增列保持不动**（旧代码会忽略未知列，不影响运行）。

### 17.3 数据回滚

- 新增列全部有默认值，旧代码写入不受影响
- 不删除任何现有列、不修改任何现有列语义
- `model_meta` 新列默认 NULL = "未知"，最保守路径

### 17.4 最坏情况处置

若出现无法解释的质量下降：
1. 六个开关全部置 0 → 回到本次改造前的行为；
2. 用 P1 的 `upstream_model` / `trim_applied` / `finish_reason` 列定位是哪一环；
3. 若为裁剪问题，把对应源的 `context_mode` 置 0（透明）。

---

## 附录 A：本文引用的代码位置索引

| 主题 | 位置 |
|---|---|
| 请求入口 | `v1/index.php` |
| 协议归一 | `v1/protocol-convert.php:10-19`、`v1/protocol-convert.php:21` |
| 选源 | `v1/model-selector.php:13`、`common/source-perms.php:57` |
| 参数准备 | `v1/request-prep.php:47-51` |
| 消息归一（openai） | `common/proxy-upstream.php:84-97` |
| 消息清洗（400 重试） | `common/upstream-sanitize.php:21`、`:35`、`:49` |
| 账号轮换 | `common/proxy-retry.php:78-80`、`:147` |
| 账号冷却 | `common/key-cooldown.php` |
| 积分闸门 | `common/relay-credit-gate.php:115-121` |
| 单次上游请求 | `common/proxy-request-once.php:12`、`:94/103/108` |
| 流管道 / TTFT | `common/proxy-stream-pipe.php:25`、`:136` |
| Trae 裁剪 | `common/trae-trim.php:25`、`:64`、`:100-104`、`:154`；`common/trae-upstream.php:115` |
| 复读熔断 | `common/proxy-repetition.php`（`REPETITION_TRIGGER=6`） |
| 限速 / 并发 | `common/user-levels.php:24`、`common/rate-limit-redis.php:100` |
| 配置读写 | `common/settings.php:9/21`、`common/redis.php:53`、`common/source-cache.php:27` |
| 模型属性 | `common/model-meta.php`（`model_meta_for_source` / `model_meta_all` / `model_meta_save`） |
| 日志写入 | `common/proxy-logger.php:119` |

## 附录 B：本次设计依赖的实测数据

| 指标 | 数值 | 窗口 |
|---|---|---|
| 总请求 | 1187 | 最近 48h |
| 失败 | 10（0.84%） | 最近 48h |
| TTFT > 30s | 110 / 1113（9.9%） | 最近 48h |
| 上下文 > 128k token | 2074 / 2685（77%） | 最近 14 天 |
| 上下文 > 250k token | 719 / 2685（27%） | 最近 14 天 |
| 最大上下文 | 516,803 token | 最近 14 天 |
| 缓存命中率 | 日日新 97.3%、魔塔 97.7%、Agents 93.3% | 最近 48h |
| 相邻请求换账号 | 1058 / 2939（36%） | 最近 7 天 |
| 相邻请求换渠道 | 182 / 2939（6.2%） | 最近 7 天 |
| **同模型换渠道** | **1 / 2939（0.03%）** | 最近 7 天 |
| 客户端提供会话标识 | 0 条 `user` / 18 条 `session` / 2958 条 | 最近 14 天 |
| 工具调用请求 | `tools` 5 条 / `tool_call` 9 条 | 最近 14 天 |

---

**设计正文结束。实施情况、与设计不同的 5 处、性能与测试证据见第 18 章。**

---

## 18. 实施记录（P1–P4 已落地，2026-11-13）

> 本节由实施阶段追加。上面第 0–17 章保持原样（设计意图），本节只记录**实际做了什么、与设计哪里不同、为什么**。

### 18.1 阶段与文件对照

| 阶段 | 新增文件 | 改动的既有文件 | 默认行为 |
|---|---|---|---|
| P1 可观测性 | `common/quality-config.php`、`common/quality-record.php`、`common/quality-request.php`、`common/quality-log.php`、`common/migrate-quality.php` | `common/migrate.php`（版本 44→45）、`common/proxy-logger.php`、`common/proxy-request-once.php`、`install/schema.sql` | 只多写诊断列，请求路径不变 |
| P2 协议/参数 | `common/protocol-validate.php`、`common/protocol-validate-rules.php`、`common/param-profile.php`、`common/model-capability.php` | `v1/index.php`、`v1/request-prep.php`、`common/thinking-mode.php` | 只记录，不拦截 |
| P3 上下文预算 | `common/token-estimate.php`、`common/context-budget.php`、`common/context-trim.php` | `common/trae-trim.php`（加 `$notePrefix` 参数）、`v1/index.php` | **透明模式**：只估算 + 超限告警，不裁剪 |
| P4 身份/响应 | `common/model-identity-record.php`、`common/response-state.php` | `v1/index.php`、`v1/response-handler.php`、`common/stream-frames.php` | 只记录状态与身份变更 |
| 后台入口 | `api/admin-routes/settings-quality.php`、`static/js/admin-settings-quality.js`、`static/js/model-capability-ui.js` | `api/admin.php`、`api/admin-routes/settings.php`、`admin/settings.html`、`admin/sources.html`、`user/sources.html`、`static/js/{admin-settings,source-modal,source-modal-models,user-source-modal,user-source-modal-models}.js`、`common/model-meta.php` | 开关默认全关/只读 |

### 18.2 与设计字面不同的 5 处（均有理由）

| # | 设计原文 | 实际实现 | 理由 |
|---|---|---|---|
| 1 | `api_sources.context_mode TINYINT NOT NULL DEFAULT 1` | **NULL**（跟随全局） | 默认 1（平衡）会让源级覆盖掉全局默认 0（透明），上线即开始裁剪，违背第 3 章「默认只观察不干预」。 |
| 2 | 12.1 A 组列清单 | 追加 `protocol_findings`、`response_state` 两列 | 第 7 章要求记录校验结果、第 9 章要求五类状态落库，但 12.1 没有载体。 |
| 3 | 13.1 `model_identity_guard`=「记录 + 阻断非法换模型」 | 已实现阻断（仅 `headers_sent()==false` 时） | 不实现就等于开关无效；已在「已开始流式输出」时降级为只记录，避免撤回半截回答。 |
| 4 | 5.2 `messages 预算 = input_budget - tools - system` | 实现为 `input_budget - tools` | 裁剪算法（5.5）已把 system 计入 messages 预算，再减一次就是重复扣减。 |
| 5 | 9.1 五类状态 | 追加 `upstream_http_error`、`transport_error` 两类 | 否则「上游 500」会被误记成 `parse_failed`，归因失真。 |

### 18.3 性能实测（第 10 章红线的验证）

合成 201 条消息 / 约 41 万字符（贴近实测最大上下文量级）：

| 环节 | 耗时 |
|---|---|
| `quality_record_request`（结构统计） | 0.002 ms |
| `protocol_validate_body`（8 条规则） | 0.14 ms |
| `quality_record_upstream`（字符统计） | 0.79 ms |
| `param_profile_record` | 0.003 ms |
| `ctx_apply` 透明模式（含 token 估算） | 2.49 ms |
| **默认开关下合计** | **3.5 ms** |
| `quality_log_fields=0` 时合计 | 0.26 ms |

结论：默认路径 < 5 ms，达成第 10.1 节目标；`quality_log_fields=0` 时几乎零开销（且落库语句与改造前完全一致）。

### 18.4 测试覆盖（设计与实际）

| 类别 | 用例数 | 结果 |
|---|---|---|
| 上下文模块单测（14.3） | 13 | 全过：预算公式、透明不裁剪、system 保留、早期轮丢弃、tool 链不拆散、system 超预算拒绝 |
| 协议校验 + 响应状态单测 | 16 | 全过：orphan/dup/非法参数/system 丢失/顺序、七种状态判定 |
| `model_meta` 能力列读写往返 | 9 | 全过：写入、部分覆盖、显式清空为 NULL |
| 前端渲染/提交（Node 桩） | 19 | 全过：卡片、开关回显、能力控件三态、0 与 null 区分 |
| 真实请求（chat / anthropic / 流式 / tools） | 5 | 全过；诊断列均有值，`attempt_count`/`prompt_chars_sent`/`finish_reason`/`tool_calls_count` 与真实行为一致 |
| 开关回滚（`quality_log_fields=0`、`protocol_validate=1`、`param_guard=1`、`context_guard_mode=1`） | 4 | 全过：关=回到原行为；开=按设计拦截；均已恢复默认 |

> P5（评测闭环）按第 16 章「可选，最后做」未实施。

### 18.5 后台入口

- 系统设置页新增「质量保障」卡片：上下文模式三选、告警阈值、5 个开关，切换即保存（`route=quality_settings` / `quality_set`，POST + CSRF，值域白名单校验）。
- API 源弹窗「模型列表」每行新增：上下文窗口、最大输出、工具支持（三态）、上下文模式（跟随/透明/平衡/保护）——admin 与 user 两端共用 `model-capability-ui.js`，空值一律存 NULL = 未知。

### 18.6 前后端适配清单（2026-11-15 补）

| 环节 | 前端 | 后端 | 状态 |
|---|---|---|---|
| 开关配置 | `admin/settings.html` + `admin-settings-quality.js` | `settings-quality.php`（`quality_settings`/`quality_set`） | ✅ |
| 模型能力录入 | 源弹窗每行（`model-capability-ui.js`，admin + user 两端） | `model_meta_save()` → `model_meta` 7 列 | ✅ |
| 能力读回 | `source-list.php` → `model_meta_for_source()` | 同上 | ✅ |
| 诊断落库 | — | `proxy-logger.php` + `quality-log.php`（同一条 INSERT） | ✅ |
| 诊断查看 | `admin/logs.html` + `admin-logs-diag.js`（「诊断」列） | `logs.php` 的 SELECT 已带回 16 个诊断字段 | ✅ |
| 上下文裁剪 | 由「窗口 + 上下文模式」驱动，无独立 UI | `ctx_apply()` | ✅ |
| `/v1/models` 暴露窗口 | — | 未输出 `context_window` | ⏸ 设计未要求，客户端需要时再补 |

> 日志页列数约定（改列必同步）：展开模式 **14 列**（新增「诊断」在 Token 之后、错误之前）；
> 合并模式明细弹窗 **13 列**（无「操作」列）。`LogsDiag` 未加载时用 `empty()` 兜底保持对齐。

### 18.7 补齐「半成品」的四处（2026-11-15）

上一轮交付后复核出四处「写了但没生效」，已补：

| # | 症状 | 根因 | 修复 |
|---|---|---|---|
| 1 | `reasoning_content_stripped` 永远是 0 | 列建了，但没有任何代码写它 | `common/proxy-upstream.php` 的 `upstream_normalize_openai_body()` 统计被剥掉的消息数并 `quality_record`（只记录，不改行为，符合 8.3） |
| 2 | 上下文裁剪永不触发 | `model_meta.context_window` 全为 NULL → 预算未知 → 永远走透明 | 新增 `scripts/fetch-context-window.php`：从 OpenRouter 官方目录（已有历史依赖）取 `context_length` / `max_completion_tokens` 填入，**10 个模型已填** |
| 3 | 客户端拿不到窗口 | `/v1/models` 的 labels 不含能力字段 | labels 增加 `context_window` / `max_output_tokens`（未知输出 null，不让客户端推断） |
| 4 | 日志页看不到诊断 | `logs.php` 的 SELECT 未取新列、前端无「诊断」列 | 见 18.6（`admin-logs-diag.js`） |

**窗口填充规则（宁可留空不猜）**：四级匹配（全名 → 去前缀 → base 唯一 → 同家族），
同家族多写法时**逐字段判断一致性**——所有候选在 `context_length` 上取值一致才采信，
`max_completion_tokens` 不一致就只填窗口、输出上限留 NULL。只写 `NULL` 的行，管理员手工填过的值永不被覆盖。
当前未填的 5 个（厂商不在 OpenRouter 目录）：`agnes-2.5-flash`、`agnes-image-2.5-flash`、
`agnes-3.0-flash`、`sensenova-6.8-flash-lite`、`hy4free` —— 在源弹窗手工填窗口即可，填完即可参与裁剪。

**已开启**：`context_guard_mode=1`（平衡）。因为窗口按官方目录填的是 1,048,576，
实际可用输入预算约 **992k token**，而历史最大请求 516k —— 对现有流量等价于「不裁剪」，
只有未来超过 ~93 万 token 时才会真正裁剪并避免上游 4026。回滚：把该键置 0 即可（秒级，无需发版）。

**端到端验证**（真实请求，非单测）：临时把 `model_meta.input_budget_tokens=1200` 后发 26 条消息
（5,851 字符）→ 上游 200，日志 `trim_applied=1 / trimmed_messages_count=20 / prompt_chars_sent=991`，
system 保留、tool 链未拆散；验证后临时值已撤销。
