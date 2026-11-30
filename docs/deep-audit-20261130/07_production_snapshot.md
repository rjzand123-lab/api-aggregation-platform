# 07 · 生产数据库与运行情况快照

> 采集时间：2026-11-30 17:40 (Asia/Shanghai)
> **只读采集。以下所有敏感值已脱敏：API Key / access_token / 密码 / 签名密钥 / 用户对话内容一律不输出。**

---

## 1. 表结构（核心两表）

### 1.1 model_meta

```sql
CREATE TABLE model_meta (
  id int(10) unsigned NOT NULL AUTO_INCREMENT,
  source_id int(10) unsigned NOT NULL COMMENT 'api_sources.id',
  model_id varchar(191) NOT NULL COMMENT '模型ID（源内名称）',
  speed_ms int(11) NOT NULL DEFAULT '0',
  is_free tinyint(4) NOT NULL DEFAULT '0',
  vision tinyint(4) NOT NULL DEFAULT '0' COMMENT '多模态(图片):0=否 1=是',
  coding tinyint(4) NOT NULL DEFAULT '0',
  coding_ref smallint(6) NOT NULL DEFAULT '0',
  multiplier decimal(10,4) DEFAULT NULL,
  effort_json text COMMENT '思考档位声明JSON',
  thinking_mode tinyint(4) NOT NULL DEFAULT '0' COMMENT 'thinking注入覆盖：0跟随源 1注入 2不注入',
  chat tinyint(4) NOT NULL DEFAULT '1',
  context_window int(11) DEFAULT NULL COMMENT '模型上下文窗口(token)，NULL=未知',
  max_output_tokens int(11) DEFAULT NULL COMMENT '最大输出token，NULL=未知',
  supports_tools tinyint(4) DEFAULT NULL,
  supports_parallel_tools tinyint(4) DEFAULT NULL,
  supports_reasoning tinyint(4) DEFAULT NULL,
  context_mode tinyint(4) DEFAULT NULL COMMENT '上下文模式覆盖：NULL跟随源 0透明 1平衡 2保护',
  input_budget_tokens int(11) DEFAULT NULL COMMENT '覆盖计算出的输入预算(token)',
  PRIMARY KEY (id),
  UNIQUE KEY uk_source_model (source_id,model_id)
) ENGINE=InnoDB AUTO_INCREMENT=18293;
```

**关键事实**：
- **不存在 max_input_tokens 列**（外部若按此名查找会找不到）
- 唯一索引 (source_id, model_id) → **能力不跨源继承**
- input_budget_tokens 列仍存在但**代码已不再读它判定**

### 1.2 api_sources 关键列

| 列名 | 类型 | 可空 | 默认 |
|---|---|---|---|
| id | int unsigned | NO | — |
| name | varchar | NO | — |
| base_url | varchar(500) | NO | — |
| protocol | varchar(16) | NO | openai |
| models | text | YES | NULL |
| model_map | text | YES | NULL |
| model_aliases | text | YES | NULL |
| context_budget_chars | int | YES | NULL |
| context_mode | tinyint | YES | NULL |
| token_chars_ratio | decimal(6,3) | YES | NULL |
| thinking_mode | tinyint | NO | 0 |
| status | tinyint | NO | 1 |
| session_affinity | tinyint | NO | -1 |
| key_exclusive | tinyint | NO | -1 |

---

## 2. 上下文相关生产配置（全量）

| 配置键 | 值 | 含义 |
|---|---|---|
| context_guard_mode | **0** | 透明模式（预算 = 窗口全额） |
| context_guard_warn_tokens | 200000 | 超此值记告警 |
| context_trim_accept | **0** | **不裁剪（超限 400 拒绝）** |
| failover_max_sources | 3 | 最多试 3 个源 |
| model_identity_guard | 0 | 模型身份守卫（关） |
| param_guard | 0 | 参数分级拒绝（关） |
| payload_log | **1** | 请求载荷落盘（开） |
| payload_degraded | (空) | — |

**状态：已由生产数据确认**

⚠️ 与 docs/降智问题诊断报告.md（2026-11-30 15:11 生成）记录的
context_trim_accept=1 **不一致** —— 现在实际是 **0**。

---

## 3. 模型能力配置全量统计

| total | cw_null | cw_zero | mo_null | ib_set |
|---|---|---|---|---|
| **642** | **96 (15.0%)** | 0 | **131 (20.4%)** | **16 (2.5%)** |

**多模态模型数**：vision=1 → **57**

**状态：已由生产数据确认**

### 3.1 全部 16 行 input_budget_tokens（已不参与判定）

| source_id | model_id | context_window | max_output_tokens | input_budget_tokens |
|---|---|---|---|---|
| 2 | deepseek-flash | 1048576 | 393216 | 1900000 |
| 3 | moonshotai/kimi-k3.1-pro | 1048576 | NULL | 121600 |
| **3** | **z-ai/glm-5.3-flash** | **NULL** | **NULL** | **60800** |
| 9 | deepseek-flash | 1048576 | 65536 | 30400 |
| 9 | sensenova-6.8-flash-lite | 262144 | 65536 | 1204600 |
| **66** | **deepseek-flash** | **NULL** | **NULL** | **290796** |
| 72 | DeepSeek-V4.1-Flash | 1048576 | NULL | 1900000 |
| 72 | glm-5.3-flash | 262144 | NULL | 145239 |
| 74 | glm-5.3-flash | 1048576 | 131072 | 37912 |
| **75** | **deepseek-flash** | **NULL** | **NULL** | **302946** |
| 75 | deepseek-v4.1-flash-1017 | 128000 | NULL | 972800 |
| **76** | **spark-x2.6** | **NULL** | **NULL** | **1900000** |
| **79** | **deepseek-flash** | **NULL** | **NULL** | **295631** |
| **298** | **deepseek-flash** | **NULL** | **NULL** | **158427** |
| **298** | **deepseek/deepseek-v4.1-flash-1017-free** | **NULL** | **NULL** | **1900000** |
| **299** | **deepseek-flash** | **NULL** | **NULL** | **85034** |

**加粗的 8 行是「窗口 NULL + 有预算」的组合**——当前预算不参与判定，
所以这 8 行等价于**零保护**。

**状态：已由生产数据确认**

### 3.2 4 行「预算 > 窗口」的数学矛盾

| source_id | model_id | context_window | input_budget_tokens | 倍数 |
|---|---|---|---|---|
| 2 | deepseek-flash | 1,048,576 | 1,900,000 | **1.8×** |
| 9 | sensenova-6.8-flash-lite | 262,144 | 1,204,600 | **4.6×** |
| 72 | DeepSeek-V4.1-Flash | 1,048,576 | 1,900,000 | **1.8×** |
| 75 | deepseek-v4.1-flash-1017 | 128,000 | 972,800 | **7.6×** |

输入预算大于窗口在数学上不可能，说明探测机制曾产生假值。
（当前不参与判定，故无即时危害，但**若将来重新启用会误判**）

---

## 4. 全部上游源的协议类型

| id | 名称 | 协议 | tier | status | models | 别名 |
|---|---|---|---|---|---|---|
| 2 | DeepSeek | openai | 3 | **0（停用）** | deepseek-flash | {} |
| 3 | NVIDIA NIM | openai | 0 | 1 | moonshotai/kimi-k3.1-pro, z-ai/glm-5.3-flash | {} |
| 4 | Agents | openai | 0 | 0 | agnes-3.0-flash | NULL |
| 5 | 小米MiMo | openai | 3 | 0 | mimo-v2.5, mimo-v2.5-pro | NULL |
| 9 | 日日新 | openai | 0 | 1 | sensenova-6.8-flash-lite, deepseek-flash | {} |
| 10 | Claudeflare | openai | 0 | 0 | @cf/... | NULL |
| 11 | openruter | openai | 0 | 1 | openrouter/free | openrouter/free→deepseek-flash |
| 12 | groq | openai | 2 | 0 | groq/compound,... | NULL |
| 13 | b.ai | openai | 2 | 0 | glm-5.3-flash,... | NULL |
| 41 | 谷歌 | openai | 2 | 0 | （空） | NULL |
| 66 | Trae | **trae** | 3 | 0 | DeepSeek-V4-Flash | DeepSeek-V4-Flash→deepseek-flash |
| 72 | AMD | openai | 0 | 1 | DeepSeek-V4.1-Flash,... | DeepSeek-V4.1-Flash→deepseek-flash |
| 73 | 魔塔社区 | openai | 0 | 0 | deepseek-ai/DeepSeek-V4.1-Flash-1017 | →deepseek-flash |
| 74 | 超算中心 | openai | 0 | 1 | glm-5.3-flash | {} |
| 75 | 麦块 | openai | 0 | 1 | deepseek-v4.1-flash-1017 | →deepseek-flash |
| 76 | 讯飞 | openai | 0 | 1 | **spark-x2.6** | spark-x2.6→deepseek-flash |
| 77 | moss | openai | 0 | 1 | **nex-n2.6-2026-11-05** | nex-n2.6→deepseek-flash |
| 79 | WorkBuddy | **workbuddy** | 3 | 1 | deepseek-v4-flash | →deepseek-flash |
| 298 | tokenrouter | openai | 0 | 1 | deepseek/deepseek-v4.1-flash-1017-free | →deepseek-flash |
| 299 | qoder | **qoder** | 3 | 1 | dfmodel | dfmodel→deepseek-flash |

**状态：已由生产数据确认**

**协议分布**：openai 17 个 / workbuddy 1 / qoder 1 / trae 1
**启用中（status=1）**：3, 9, 11, 72, 74, 75, 76, 77, 79, 298, 299（共 11 个）

---

## 5. Token 估算系数配置

| total | null_cnt | set_cnt |
|---|---|---|
| 20 | **19** | **1** |

唯一设置：源 66（Trae）= **1.750** 字符/token

**状态：已由生产数据确认**

---

## 6. 相关配置默认值（代码内）

internal/app/quality.go:27-41：

```go
func QualityDefaults() map[string]string {
	return map[string]string{
		"context_guard_mode":        "0",
		"context_guard_warn_tokens": "200000",
		// 「接受降智」全局兜底：0 = 不裁剪（默认安全）。
		"context_trim_accept":  "0",
		"model_identity_guard": "0",
		"protocol_validate":    "0",
		"param_guard":          "0",
		"response_integrity":   "0",
		"quality_log_fields":   "1",
	}
}
```

**状态：已由源码确认**

---

## 7. 最近 7 天上下文相关日志（脱敏统计）

| n | trimmed | failed | zero_usage | reasoning_stripped |
|---|---|---|---|---|
| **2244** | **68 (3.0%)** | **624 (27.8%)** | **0** | **0** |

### 7.1 裁剪记录（按源）

| source_id | 裁剪次数 | 最少删 | 最多删 |
|---|---|---|---|
| **299 qoder** | **67** | 1 条 | **542 条** |
| 79 WorkBuddy | 1 | 356 条 | 356 条 |

**源 299 占 98.5% 的裁剪事件。**

### 7.2 response_state 分布

| state | n |
|---|---|
| ok | 1619 |
| NULL | 625 |
| client_write_failed | 2 |

**⚠️ 注意：zero_usage 为 0**，说明没有「200 但 usage 全零」的记录。

### 7.3 协议入口分布

| protocol_in | n |
|---|---|
| **chat** | 1620 |
| NULL | 624 |

**⚠️ 关键事实：/v1/responses 端点近 7 天使用量为 0。**
所以 05 文档中「Responses 丢图片」的问题当前**未在生产触发**，
但一旦有客户端使用就会触发。

**状态：已由生产数据确认**

### 7.4 各源请求量与成功率

| source_id | 名称 | 协议 | 请求数 | 成功 | 成功率 |
|---|---|---|---|---|---|
| 79 | WorkBuddy | workbuddy | **1901** | 1374 | 72.3% |
| 299 | qoder | qoder | 249 | 163 | 65.5% |
| 74 | 超算中心 | openai | 43 | 40 | 93.0% |
| 72 | AMD | openai | 24 | 20 | 83.3% |
| 75 | 麦块 | openai | 15 | 12 | 80.0% |
| 9 | 日日新 | openai | 9 | 9 | 100% |
| 2 | DeepSeek | openai | 3 | 2 | 66.7% |

### 7.5 失败原因 Top

| 错误 | 次数 | 分类 |
|---|---|---|
| context canceled | **575** | **客户端断开（非上游错误）** |
| 源内密钥均暂不可用（连续失败已临时降级） | 42 | 密钥冷却 |
| 上游请求失败（无可用密钥） | 3 | 配置 |
| rate_limit_exceeded | 1 | 429 |
| 源内密钥均暂不可用（限流冷却） | 1 | 429 |
| client_error: The input... | 1 | **上游输入过长** |
| invalid_request_error | 1 | 上游参数错 |

**状态：已由生产数据确认**

**⚠️ 624 个 failed 中 575 个是 context canceled（92%）** —— 这是**客户端主动断开**，
不是网关或上游故障。这解释了为什么失败率看起来高达 27.8%。

---

## 8. 源 79 的 ~319K usage 异常记录（重点）

| id | 时间 | messages | prompt_chars | prompt_tokens | 字符/token | completion | finish |
|---|---|---|---|---|---|---|---|
| 70898 | 11-29 22:14:23 | 523 | **615,111** | **319,829** | **1.92** | 838 | tool_calls |
| 70883 | 11-29 22:13:26 | 521 | **614,634** | **319,346** | **1.92** | 322 | tool_calls |
| 70871 | 11-29 21:49:07 | 496 | **627,892** | **319,180** | **1.97** | 1244 | tool_calls |
| 70719 | 11-29 21:06:18 | 435 | **428,469** | **319,458** | **1.34** | 965 | tool_calls |
| 70717 | 11-29 21:05:54 | 431 | **433,400** | **319,840** | **1.36** | 733 | tool_calls |
| 70223 | 11-29 18:18:31 | 648 | **548,896** | **319,426** | **1.72** | 199 | tool_calls |

### 8.1 异常判定依据（状态：已由生产数据确认）

**关键矛盾**：字符数从 428,469 到 627,892（相差 **46%**），
但 prompt_tokens 全部落在 **319,180 ~ 319,840** 这个 660 token 的窄带内。

正常 tokenizer 对同样内容会产生与字符数近似线性的 token 数。
字符数差 46% 而 token 数几乎不变 → **上游把超出部分静默丢弃了**。

**对照组**：源 79 近 7 天平均字符/token = **2.27**；
而这 6 条的比值是 1.34 ~ 1.97（**明显偏低**），说明「字符大部分没变成 token」。

### 8.2 源 79 与源 299 的 7 天对比

| source | 请求数 | 成功 | 裁剪 | 最大 prompt_tokens | 最大字符 | 平均字符/token |
|---|---|---|---|---|---|---|
| 79 | 1901 | 1374 | 1 | **319,840** | 629,483 | 2.27 |
| 299 | 251 | 164 | **67** | 299,897 | 550,458 | 2.41 |

**源 79 最大 token 恰好卡在 319,840**，与 6 条异常记录完全吻合。

**推测（尚未验证）**：源 79（WorkBuddy）的上游存在约 **320,000 token** 的硬上限，
超过即静默截断，而网关因 context_window 为 NULL 而完全不判定。

---

## 9. 服务启动 / 重启 / 退出记录

### 9.1 当前进程

```
PID     STARTED                    ELAPSED   COMMAND
2992264 Mon Nov 30 16:48:45 2026   25:42     /www/wwwroot/api.yiqion.cn/bin/aiapigo
                                             -root /www/wwwroot/api.yiqion.cn -addr 0.0.0.0:23188
```

### 9.2 ⚠️ 重要：运行版本与磁盘版本不一致

| 项目 | 值 |
|---|---|
| 进程启动时间 | 2026-11-30 **16:48:45** |
| 磁盘二进制 mtime | 2026-11-30 **16:55:56** |
| 磁盘二进制 md5 | bace3484aabc95cd254954e9a1842fa3 |
| 二进制大小 | 16,085,279 bytes |

**结论：进程加载的是 16:48 之前编译的二进制，磁盘上 16:55 编译的新版本尚未生效。**

**状态：已由实际运行环境确认**

**这意味着**：本次审计分析的源码（HEAD 904c98b）与**生产实际运行的行为**
可能存在差异——具体来说，dbf7fd5（别名归一 + 输出预留修复）已编译进磁盘二进制，
但**运行中的进程可能仍是修复前的逻辑**。

**⚠️ 这是外部审查必须知道的前提**：生产实测数据反映的可能是修复前的行为。

### 9.3 service.log 尾部

```
== AIAPIGO 启动自检 ==
项目根：/www/wwwroot/api.yiqion.cn
二进制：/www/wwwroot/api.yiqion.cn/bin/aiapigo
监听  ：0.0.0.0:23188

步骤 1：二进制存在且可执行
  [ OK ] 14616116 字节，属主 www:www
...
步骤 4：监听端口未被占用
  [FAIL] 端口 23188 已被占用
         → 修复：ss -tlnp | grep 23188 然后 kill 掉旧进程，或修改本脚本 LISTEN_ADDR

启动中止：端口冲突
```

**解读**：上一次尝试启动时因端口被占用而中止（说明是「先起新进程失败，
旧进程继续跑」的模式，或手动重启时旧进程未及时退出）。

### 9.4 debug.log

- 路径：runtime/debug.log
- 大小：1,881,477 bytes
- 最后写入：2026-11-30 17:14
- 内容：主要是 session_headers 观测记录（会话指纹），未见 panic/fatal

**未发现进程崩溃或 OOM 记录。**

### 9.5 消息大小上限

internal/app/upstream_part3.go:130：

```go
body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))   // 32 MB
```

**非流式响应体上限 32 MB**。请求体无显式上限（受其他中间件约束，待核实）。

---

## 10. 脱敏说明

本次采集**未输出**：
- 任何 source_keys.key_value 明文 / 解密值
- 任何 client_keys.key_value（本身就是 h:sha256 哈希）
- common/config.json 的 db.pass / redis / gemini_cli.client_secret
- 用户对话正文（request_logs.request_body 未导出）

导出的仅：表结构、计数统计、数值型配置、脱敏后的错误消息前缀。

---

## 11. 生产数据小结（供交叉审查）

| # | 事实 | 证据 |
|---|---|---|
| 1 | 642 个模型配置，96 个窗口 NULL，131 个输出上限 NULL | 已由生产数据确认 |
| 2 | 16 行 input_budget_tokens 全部不再参与判定 | 已由生产数据确认 |
| 3 | 4 行「预算 > 窗口」数学矛盾 | 已由生产数据确认 |
| 4 | 10 个源共享 deepseek-flash 别名，指向不同真实模型 | 已由生产数据确认 |
| 5 | 生产 context_trim_accept=0（不裁剪） | 已由生产数据确认 |
| 6 | 7 天 2244 请求，68 次裁剪（源 299 占 67 次） | 已由生产数据确认 |
| 7 | 源 79 最大 token 卡在 319,840 | 已由生产数据确认 |
| 8 | /v1/responses 端点 7 天零使用 | 已由生产数据确认 |
| 9 | zero_usage 7 天零记录 | 已由生产数据确认 |
| 10 | **运行进程 ≠ 磁盘二进制**（16:48 vs 16:55） | 已由实际环境确认 |
| 11 | 575/624 失败是客户端 context canceled | 已由生产数据确认 |
| 12 | 仅 1/20 源配置 token_chars_ratio | 已由生产数据确认 |
