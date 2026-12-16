---
kind: cross_cutting
name: 管理端 API 源管理
category: cross_cutting
scope:
    - 'internal/httpsrv/admin-sources*.go'
    - 'internal/httpsrv/adminsources.go'
    - 'internal/httpsrv/adminsourceproject.go'
    - 'static/js/admin-sources*.js'
source_files:
    - internal/httpsrv/adminsources.go
    - internal/httpsrv/admin-sources-list.go
    - internal/httpsrv/admin-source-health.go
    - internal/httpsrv/admin-sources-save.go
    - internal/httpsrv/admin-source-util.go
    - internal/httpsrv/admin-source-keys.go
    - internal/httpsrv/admin-source-test.go
    - internal/httpsrv/admin-source-key-test.go
    - internal/httpsrv/admin-source-probe-budget.go
    - internal/httpsrv/admin-import-budget.go
    - internal/httpsrv/adminsourceproject.go
    - static/js/admin-sources.js
    - static/js/admin-sources-actions.js
    - static/js/admin-sources-probe.js
    - static/js/admin-source-health.js
    - static/js/admin-sources-detail.js
    - static/js/admin-sources-row.js
    - static/js/admin-relay-expiring.js
---

## 概述

管理端 API 源（普通源 + 反代源）的增删改查、启停、克隆、测试、密钥管理与模型能力探测。adminSources（adminsources.go:15）是路由分发入口，逻辑按职责拆在 admin-sources-*.go。

## 核心机制

### 路由分发与保存

- adminSources（adminsources.go:15）分派：sources（列表）/ source_save / source_toggle / source_delete / source_clone。
- adminSourcesSave（admin-sources-save.go:15）：解析入参 → app.SaveUserSource（字段映射与钳负共用 sourceinput.go 的 parseSourceInput，管理端传 sourceInputOpts{Admin:true}）→ 高级字段单独 UPDATE（tier 夹 0..3 且反代 4 映射为 3 最高、thinking_mode 白名单 0/1/2、context_mode 三态 NULL/0/1/2、context_budget_chars 夹 0~200 万、额度耗尽识别/会话粘性/密钥独占）→ 反代源保存后立即 RelayInitAccountStates 建签到状态行 → 异步 ScheduleProbeNewSource + ScheduleInputBudgetProbe。
- 反代协议判定以库里刚写的 protocol 为准，不信前端传参（编辑普通源时 body 里也可能是 openai/anthropic）。

### 源测试

- adminSourceTest（admin-source-test.go:25）：source_test（渠道级取第一把启用密钥，firstEnabledKey :115）/ balance（ProbeBalance）/ source_fetch_models（ProbeModels，is_admin_test=1 写 request_logs 但不扣用户钱包）/ source_probe_thinking（ProbeThinkCapability，结果缓存 24h）/ source_probe_input_budget / source_speed_test（写 model_meta.speed_ms）。
- source_key_test（admin-source-key-test.go:23）：唯一允许「未保存新源」参与测试的接口——前端把弹窗当前配置（base_url/protocol/models）作为 source JSON 传上来，服务端拼内存态源（testSourceRecord :63），并对 base_url 做与保存路径一致的 UrlGuardError SSRF 白名单校验。
- adminSourceProbeInputBudget（admin-source-probe-budget.go:19）：dry_run=true 默认只用历史日志反推零成本；false 才落库并主动探测（BackfillInputBudgets + ProbeInputBudgetForSourceSync）。
- adminImportMeasuredBudget（admin-import-budget.go:16）：从 docs/ 历史探测记录导入实测输入预算（overwrite 用 BoolToIntVal 归一，因为前端实际发 {overwrite:1}）。

### 上游密钥管理（与客户端密钥区分）

- adminSourceKeyManage（admin-source-keys.go:17）统一入口：source_key_list / source_key_toggle / source_keys_toggle_all。与 adminkeys.go 的 key_toggle 区分：那个是客户端密钥 client_keys，这边是上游密钥 source_keys，id 空间不同。
- source_key_list 列出含已禁用的密钥（管理端要能重新启用），不返回明文；toggle 要求 enabled 显式传 true/false（不接受缺省取反）。

### 列表行投影

- adminsourceproject.go 的 sourceModelMeta（:20）与 sourceKeys（:72）给 sources 路由每行补解密凭据+账号标签+积分缓存、模型标签。sourceKeys 现场查 Redis 实时状态（cooldown_seconds/quota_seconds/busy/credit_seconds），keyHealthOf（:156）把实时状态归一成 level/label/seconds 供前端直接显示（额度耗尽优先于限流、降级优先于冷却的顺序语义在服务端算好，避免前后端口径漂移）。
- 明文凭据只在本次响应回到管理员的编辑弹窗，不写日志、不进其它列表接口。

### 通用小工具

- admin-source-util.go：nullableStrValue / nullableIntAny / defaultInt / clampTriState（三态夹到 -1/0/1）/ triState（字段缺省回落 -1 跟随全局而非 0 强制关闭）。

### 前端

- admin-sources.js：源列表主控；admin-sources-actions.js：行内交互（编辑/克隆/测试/检查/查余额/一键续期/删除）。源级「测试」点击后按钮进入「测试中…」禁用态，结果写在源下方新增的结果行（`tr[data-src-test-row]`），成功/失败按 `TestResult.describe` 着绿/红字；进行中与结果状态在列表重绘后由 `AdminSourcesActions.bind` 恢复。
- admin-sources-probe.js：协议自检折叠面板（relay_probe / relay_status），复用 RelayProbeRender。
- admin-source-health.js：渠道检查弹窗（源级冷却 + 每账号冷却原因/剩余时间）。

## 变更影响

- 保存路径与测试路径的 SSRF 白名单（UrlGuardError）必须保持一致——同一地址在保存被拒、测试也必须被拒。
- 修改源字段时先核对 sourceinput.go 是否已收口默认值，HTTP 层不要重复抄字段映射。
- keyHealthOf 的判定顺序是前端徽标的权威口径，改动需同步 admin-source-health.js 与密钥行渲染。

> 2026-12-16 复核：`admin-sources-actions.js` 新增 7 天内到期额度包弹窗入口，`admin-sources-detail.js` 汇总条显示临期数量；源管理与保存逻辑未变。
