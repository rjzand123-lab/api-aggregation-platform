## 知识库定位事故（2026-11-22）
- **结论**：**事故（2026-11-22）：知识库把自己描述成「PHP 复刻版」+「PHP 当 oracle」，导致新会话被误导去写 PHP 代码**（另一对话在修功能时直接新建/修改了 PHP 文件）。根因：wiki 的 26 个文件通篇把项目定位为 PHP 项目的 Go 复刻版、把「对齐 PHP」写成编码纪律、把已删除的 aiapi.yiqit.top 写成站点根。已全量纠偏：项目定位改为「纯 Go 服务」、验证方式改为「真实 DB 断言 + 前后端契约比对 + 真实 HTTP」、路径改为 /www/wwwroot/api.yiqion.cn。**教训：知识库里的「历史定位」会被当成当前事实执行，定位变更时必须同步改写全部派生文档，不能只改代码。**
- **文件**：wiki/memory/PROJECT.md
- **文件**：wiki/zh/content/项目概述/项目介绍.md
- **文件**：wiki/zh/content/部署运维/部署与切换.md
- **文件**：go.mod
- **文件**：internal/httpsrv/server.go
- **更新**：2026-11-21

## 分支与远程仓库约定
- **结论**：**分支约定**：`go` 分支 = Go 重写版，**唯一活跃分支，所有开发与推送都只针对它**；`main` 分支 = 旧 PHP 版本，**已废弃**，仅作历史存档不再更新。远程有两个：`gitee`（git@gitee.com:yiqirq/api-aggregation-platform.git）与 `github`（git@github.com:yiqi3/api-aggregation-platform.git），**两边都要推**。本地分支只跟踪 `gitee/go`，直接 `git push` 只会推 Gitee、漏掉 GitHub，因此配了别名 `git pushall`（= push gitee go && push github go）一次推两边。
- **文件**：README.md
- **更新**：2026-11-21

## PHP 功能转 Go 迁移进度（2026-11-22）
- **结论**：2026-11-22 完成 4 批 PHP→Go 等价迁移（新增 11 个 Go 文件 / 约 2485 行 + 19 个测试全绿）：①流式协议转换 internal/app/anthropic_stream_out.go（chat SSE→Anthropic message_start/content_block_delta/message_stop）、responses_stream.go（→response.output_text.delta 等 10 类事件）、stream_frames.go（chat 末帧兜底，接进 PipeStreamProto 并新增 PipeStreamRep）②balance.go（granted_balance 真实拆分 + 过期清零，修掉硬编码 "0.00"）③repetition.go（复读熔断，client_keys.rep_detect 真正生效；单元最小 2 字符，12 字符起才检测）④payload.go（gzip 落盘 + 超 2MB 分段 request_payload_parts + 降级告警 + 保留期清理，修掉 UTF-8 切段丢字节的 bug）⑤quality.go、protocol_validate.go、param_profile.go、response_state.go、model_identity.go（5 个原本「只存不用」的开关真正生效，诊断列贯通到 LogParams.Quality→request_logs 38 列 INSERT）。关键教训：项目里既有 qualityMeta 结构不要另造一套；DB 为 nil 时 ModelCapInt 曾 panic，已加防护按「能力未知」处理。剩余未转：abilities 索引/route_use_abilities、config.php 载体去 PHP、死 PHP 文件清理。
- **依据**：internal/app 下对应的 11 个文件（anthropic_stream_out、responses_stream、stream_frames、balance、repetition、payload、quality、protocol_validate、param_profile、response_state、model_identity） 及对应 _test.go；go build/go vet 通过，19 个新测试全绿
- **文件**：internal/app/response.go
- **文件**：internal/app/logging.go
- **文件**：internal/httpsrv/chat.go
- **文件**：internal/app/payload.go
- **文件**：internal/app/quality.go
- **更新**：2026-11-21

## 请求日志落库的两个静默缺陷（2026-11-22 修复）
- **结论**：request_logs 的 tool_calls_count / model_identity_changed / reasoning_content_stripped 三列是 NOT NULL，但诊断袋 Quality==nil（=质量开关全关，默认状态）时早期实现写 NULL，导致整条 INSERT 报 1048 被 `if err != nil { return }` 静默吞掉：请求成功、日志一条都没有，后台看日志像「根本没请求」。已修为 qlInt() 缺值写 0，并给失败路径加 log.Printf（不再静默）。同一类坑：upstream_model 必须在拿到最终源后算（UpstreamModelName(res.Source, model)），不能在转发前用初始 src 算，否则切换源后会写出「source_id=A、upstream_model=B 的模型」的矛盾记录。
- **依据**：LogRequest 写库路径 + 线上实测（请求成功但 request_logs 一条都没有）
- **文件**：internal/app/logging.go
- **文件**：internal/httpsrv/chat.go
- **文件**：internal/app/model_identity.go
- **更新**：2026-11-22

## abilities 索引展开：models 列是 JSON 数组
- **结论**：api_sources.models 列存的是 JSON 数组文本（如 `["a","b"]`），不是逗号分隔。AbilitiesExpandModels 早期只按逗号/空白切分，把 `["a"` `"b"]` 这些不是模型名的片段写进 abilities 索引，真名反而进不去 → 开 route_use_abilities 时「配了模型却一直 503」。已修为优先按 JSON 解析、失败才退回切分；重建后索引里不应出现含方括号的 model_name。
- **依据**：abilities.go AbilitiesExpandModels 实现与索引实测
- **文件**：internal/app/abilities.go
- **更新**：2026-11-22

## 获取模型列表空白：字符串数组 vs 对象数组契约错位
- **结论**：**`source_fetch_models` 返回的是字符串数组，前端曾按对象数组读 → 模型列表全空白**。后端 `ProbeResult.Models` 是 `[]string`（纯上游 ID），而 `source-modal-models.js` 的 `mergeFromApi` 却读 `m.id`/`m.multiplier`/`m.vision`，于是每个模型都变成 `id=undefined` 的空壳，且因 `String(undefined)` 全等而互相折叠——**API源和反代渠道点「获取模型列表」都显示空白**，只有走协议专属按钮（wb_fetch_models 等，返回对象数组）才正常。修复：①前端 `mergeFromApi` 同时兼容字符串与对象（`typeof raw === 'string' ? {id: raw} : raw`），并跳过无 id 脏数据；②渲染层 `filter(m => m.id && ...)` 防 `toLowerCase` 抛错；③用户端 `user-source-modal.js` 同一缺陷一并修。**倍率另需结构化通道**：workbuddy/trae/qoder 的目录函数本就有 multiplier，但归一成 `[]string` 时被丢弃，故新增 `ProbeResult.Items []ProbeModelItem`（含 id/name/multiplier/vision/reasoning），路由额外返回 `items`，前端优先用 `items` 再回落 `models`。上游不提供倍率时（如 workbuddy 国区）不得编造，显示「—」。
- **文件**：static/js/source-modal-models.js
- **文件**：static/js/user-source-modal.js
- **文件**：static/js/user-source-modal-models.js
- **文件**：internal/app/probe.go
- **文件**：internal/app/probe_relay.go
- **文件**：internal/httpsrv/adminsources.go
- **更新**：2026-11-22

## 用户概览近7天图表字段错配
- **结论**：**用户概览「近7天用量图表」恒为空（2026-11-22 修复）：前后端字段名两层全错配**。后端 `route=overview` 返回 `{days:[{date,requests,tokens,cached,prompt,cost}]}`（日期已补齐连续 7 天、缺失补零、格式 YYYY-MM-DD），前端 `user-overview.js` 却读 `ov.trend` 以及 `r.d / r.tok / r.req` —— 顶层键和行内字段**全部对不上**，于是 map 恒空、每天补零，图表永远显示「近7天暂无用量记录」且**不报错**（最难排查的类型）。实测库里有数据（某天 230 请求 / 3135 万 token / 消费 ¥2.03）。修复：前端改读 `ov.days` + `r.tokens/r.requests`，并保留「后端未返回 days 时按本地日期构造 7 天零值」的降级分支；顺带把 overview 的 cost 解析从 `floatOfAny` 换成 `moneyOf`（前者遇 `-` 跳过符号会把扣费读成收入，当前 SQL 是 `SUM(-amount)` 已为正数才没出事）。**另注**：token/请求维度近几天为 0 是正常现象——`request_logs` 只有当天数据（管理员执行过 `logs_purge`，无自动轮转策略），而 `balance_logs` 保留完整历史，所以消费金额有 6/7 天、token 只有 1 天。新增回归测试锁死契约（断言顶层是 days、7 条、字段名逐字匹配、日期递增，并静态扫描 JS 禁止再出现 `ov.trend`/旧字段名；扫描时先剥掉注释避免误报）。
- **依据**：代码审查 + 真实后端响应实测 + 字段映射验证 + 契约回归测试
- **文件**：static/js/user-overview.js
- **文件**：internal/httpsrv/userapi.go
- **文件**：internal/httpsrv/userwallet.go
- **更新**：2026-11-22

## Go 侧幂等自动迁移（migrate.go，2026-11-23 新增）
- **结论**：PHP 删除后新增 internal/app/migrate.go 承担增量迁移：只做「新增表/列/索引」（先查 information_schema 判断，从不 DROP/MODIFY），失败仅告警不阻启动，成功后写 settings.schema_migration_version + Redis 标记；currentSchemaVersion 每次新增迁移须 +1（**2026-12-05 起标记值改为「版本号 + 清单指纹」**，覆盖表名/表.列/表.索引：方案 A 只加迁移项没 bump 常量，DB 标记与常量相等 → 整轮迁移被静默跳过 → client_keys.grant_exhaust_action 缺失 → 用户端 keys 列表 500；清单数据已独立到 migrate_corecols.go，指纹兜住遗忘但版本号仍须维护）。启动顺序：RunMigrations() 必须在 CheckSchema() 之前（自检要求新列已存在）。
- **依据**：schemacheck 只自检不迁移；新功能（额度刷新、赠送批次、会话粘性）需要新列
- **文件**：internal/app/migrate.go
- **文件**：cmd/aiapigo/main.go
- **更新**：2026-11-23

## 用户与财务合并 + 操作列收敛 + 表头吸顶实现要点
- **结论**：**用户页与财务页已合并（2026-11-23），财务不再是独立页**：`admin-billing.js`、`admin-billing-dialogs.js` 已删除，侧边栏「财务」菜单项移除，`users.html` 标题改为「用户与资金」。职责拆分：`admin-users-render.js`（纯 HTML 片段）/`admin-users.js`（取数+事件+批量+新建用户，198 行）/`admin-user-settings.js`（设置弹窗：等级/启停/重置密码/资金/API源）/`admin-user-billing.js`（充值/流水/封顶，上下文由 `init({reload,apiErr})` 注入，不再靠 window.BillingCtx）/`admin-user-sources.js`（接入源只读）。操作列只剩「设置」「删除」，等级降为用户名下方灰字。**表头吸顶的关键：滚动容器必须是表格的父层** —— 表格放进 `.pane-scroll` 而 `.table-scroll` 自身不滚时，`th` 的 sticky 以外层为参照，表头照样滚走；正确结构是 `.pane-fill`（撑满、不滚动）> `.table-scroll.table-sticky`（内部双向滚动）。另需 `border-collapse: separate` + `box-shadow: inset 0 -1px 0`（`border-bottom` 在 sticky 时会滚走），表头背景必须不透明。**不要给整页滚动的表格加 sticky th**：那类表格被 `table-scroll.js` 自动包进限高容器后会出现双重滚动，桌面端滚轮会卡住。
- **依据**：实施用户页合并财务 + 操作列收敛 + 表头吸顶，验证 sticky 参照物要求
- **文件**：static/js/admin-users.js
- **文件**：static/js/admin-users-render.js
- **文件**：static/js/admin-user-settings.js
- **文件**：static/js/admin-user-billing.js
- **文件**：static/js/admin-user-sources.js
- **文件**：static/css/admin-layout-responsive.css
- **文件**：static/js/sidebar-data.js
- **文件**：yqapi/users.html
- **更新**：2026-11-23

## 日用量 token 图表分三路（命中/未命中/输出）
- **结论**：日用量图表的 token 维度必须拆成三条线（输入·命中 / 输入·未命中 / 输出），三路互不重叠且相加等于原总量。usage_daily 表本就有 prompt_tokens/completion_tokens/cached_tokens 三列，但 dashTrend 与用户端 overview 的 SQL 原先只返回 SUM(prompt+completion) 合计，前端因此只能画一条总量线，看不出「总 token 里多少是缓存命中」——而命中单价远低于未命中，这是判断成本结构的关键指标。**SQL 别名禁用 out/in 等 MySQL 保留字**：写成 `AS out` 会报 1064，且 Go 原始字符串用反引号定界，不能用反引号包裹别名，统一用 out_n 这类安全别名。
- **依据**：SQL 验证：SUM(cached+GREATEST(prompt-cached,0)+completion) 与原 SUM(prompt+completion) 逐日完全相等
- **文件**：internal/httpsrv/admindashboard.go
- **文件**：internal/httpsrv/userapi.go
- **文件**：static/js/admin-dashboard.js
- **文件**：static/js/user-overview.js
- **更新**：2026-11-23

## 统计图表数据源（日用量汇总）
- **结论**：所有趋势/统计图表读 usage_daily（日期×用户×源）与 usage_daily_model（日期×用户×模型），不再聚合 request_logs 明细，因此清理日志不影响任何历史图表；写入经 Redis 分钟桶（键 usage:min:<分钟起点秒>，半开区间 [n,n+1)）由调度器每分钟只刷已完成分钟，当前分钟不刷；消费金额仍读 balance_logs（request_logs.cost 是死列从未写入）。
- **文件**：internal/app/usagedaily.go
- **文件**：internal/httpsrv/admindashboard.go
- **文件**：internal/app/migrate.go
- **文件**：internal/httpsrv/admindashroute.go
- **更新**：2026-11-23

## 日志清理接口字段名
- **结论**：logs_purge 前端发 keep_days、后端曾只读 days，字段不匹配导致「保留 N 天」被当成清空全部执行；现同时兼容两个字段名，缺失才按全部清空处理，保留期上限 365 天。
- **文件**：internal/httpsrv/admin-logs-maintain.go
- **文件**：static/js/admin-logs.js
- **更新**：2026-11-23

## 峰谷计费口径与文案
- **结论**：峰谷时段：高峰=工作日（周一至周五）9:00-12:00、14:00-18:00，左闭右开；周末与法定节假日全天空闲。空闲价由各模型费率表决定（多数为半价，部分为 0 即免费），不存在固定比例，前端文案不得写死“一半”。
- **文件**：internal/app/billing.go
- **文件**：index.html
- **文件**：static/js/user-docs.js
- **更新**：2026-11-23

## 日志列表筛选维度与实现结构（2026-11-26 扩展）
- **结论**：**日志筛选扩展为 11 个维度，后端拆成 logCond* 一族、前端拆成独立表单文件**：后端 internal/httpsrv/admin-logs-filters.go 每个函数只造一个 WHERE 片段（logCondModel/Status/SourceKey/Time/StatusCode/ErrorSource/Protocol/Stream/Attempt/Diag），admin-logs-query.go 的 logFilter 只做拼接——空片段直接跳过，所以「乱传参数」表现为条件不生效而不是 500。安全口径：全部参数绑定；枚举走白名单（error_source 限 upstream/platform/network，proto 限小写字母数字连字符，diag 限 trim/identity/any）；时间经 logTimeLiteral 归一成 `YYYY-MM-DD HH:MM:SS` 再落库；状态码支持 429 / 500-599 / 5xx 三种写法。前端 static/js/admin-logs-filter-form.js 用 `LogsFilterForm` 的 `html()` / `read()` / `queryParts()` 三段式，admin-logs.js 只调这三处。注意：internal/httpsrv/adminutil.go 已有同名 parseLogTime 返回 Unix 秒，新函数必须叫 logTimeLiteral，重名会编译失败。
- **依据**：internal/httpsrv/admin-logs-filters.go、static/js/admin-logs-filter-form.js
- **文件**：internal/httpsrv/admin-logs-filters.go
- **文件**：internal/httpsrv/admin-logs-query.go
- **文件**：static/js/admin-logs-filter-form.js
- **更新**：2026-11-26

## Responses 协议转换器必须转 tool_calls，否则 agent 只回两三句话就结束（2026-12-05 修复）
- **结论**：responses_stream.go 的 handleDelta 原本只认 delta.content / delta.reasoning_content，把 delta.tool_calls 整段吞掉，/v1/responses 的 agent 客户端拿不到 function_call → 本轮无工具可执行直接收尾；表现为「模型只回两三句话就结束」而网关 200、completion_tokens 正常、finish_reason 可能 stop，服务端完全静默。判据：request_logs.protocol_in=responses 的 key 中招，chat 客户端不受影响。修法：新增 responses_stream_tool.go（按 index 归并分片，产出 function_call 的 added/arguments.delta/arguments.done/output_item.done 并并进 response.completed.output）与 responses_toolitems.go（非流式 message.tool_calls → function_call 项）；工具项 output_index 从 toolBaseIndex=10 起，message 项恒 0，收尾时 msgIdx 必须在追加工具项之前取。
- **依据**：生产实证：key 266（user 22 免费用户）21 条请求全为 protocol_in=responses，日志显示 tool_calls_count>0 但客户端未执行任何工具；responses_stream.go:24-25 只读 content/reasoning_content；go build + go test 通过
- **文件**：internal/app/responses_stream.go
- **文件**：internal/app/responses_stream.go
- **文件**：internal/app/responses_stream_tool.go
- **文件**：internal/app/responses_toolitems.go
- **文件**：internal/app/response.go
- **更新**：2026-12-05

## Anthropic 接口用不了的根因：入向转换漏 tools/tool_use/tool_result（2026-12-05 修复）
- **结论**：AnthropicToChat 只搬 model/stream/max_tokens/temperature/top_p，完全没搬 tools/tool_choice，也把 content 块里的 tool_use/tool_result 丢成空文本 → 上游收不到工具定义（模型答「我没有 bash 工具」）、多轮历史工具调用全消失。另有一处直接 400：为承载 tool_result 的 user 消息也生成了 role=user content="" 的空消息，讯飞 spark 实测 HTTP 400。修法：新增 internal/app/anthropic_request_in.go（input_schema→parameters、any→required、tool_use→tool_calls 且 input 字符串化、tool_result→独立 role=tool 消息、thinking 块丢弃），httpsrv 侧把消息组装拆成 anthropicMessagesToChat，判据改为「有正文或有 tool_calls 才保留消息」。出向 chat→anthropic 一直是完整的，缺的只有入向——两份实现必须对称。
- **依据**：生产实证：/v1/messages 带 tools 时模型回答「我没有 bash 工具」；临时测试实例实测 三种请求对比（无工具单轮 OK / 带工具单轮 OK / 带工具多轮 400）；修复后多轮 tool_result 回灌正常，模型读到 pwd 结果并发起 ls
- **文件**：internal/httpsrv/anthropic_to_chat.go
- **文件**：internal/app/anthropic_request_in.go
- **文件**：internal/app/anthropic.go
- **文件**：internal/app/anthropic_stream_out.go
- **更新**：2026-12-05

## 内容库整页存 HTML 会把 script 骨架一起冻结，文件 bump ?v= 后线上引用旧 JS（2026-12-06）
- **结论**：content_blocks 按整页存 HTML 时，页面里的 <script src> 也被存进库。导入是 INSERT IGNORE（只补缺不覆盖），所以 bump-asset-version.sh 改了文件里的 ?v= 后，库里的旧副本永不更新：25 个页面的 asset 版本号落后、user/shop.html 与 yqapi/settings.html 直接缺了后来新增的 script（线上缺功能）。内容层与骨架层必须分开，script/link 标签属于骨架，不该随正文进库。
- **依据**：2026-12-06 排查「首页只输出一个 b」时逐条比对 content_blocks.body 与磁盘文件发现：28/38 条不一致，其中 25 条仅 asset ?v= 不同，3 条缺 script。index.html 那条是 updated_by=test、version=3、body='b' 的测试写入，把首页钉死。
- **文件**：internal/app/contentimport.go
- **文件**：internal/httpsrv/static_content.go
- **文件**：internal/app/contentblock_write.go
- **更新**：2026-12-06

## 反代状态行 account_key 迁移：补 userId 后旧 k: 行要合并
- **结论**：relay_account_state 的 account_key 口径是「有 userId 用 userId，否则用 k:<sha256(protocol\0plain)[:24]>」（RelayAccountKey）。存量 Trae 凭据补上 userId 后 account_key 会从 `k:xxx` 变成纯数字，状态行会分裂成两行。迁移办法：按**积分值唯一匹配**建立配对（积分是账号强特征），并核对凭据 deviceId 与状态行 device_machine 一致才敢搬；设备覆盖档必须 **machine 与 session 成对**搬运（relayDeviceOverride 只在两者都非空时生效，只搬 device_seed 无效）。无主的 `k:` 历史行保留不删。迁移前必须 mysqldump 备份 relay_account_state。
- **依据**：2026-12-11 迁移执行：备份 runtime/backup/relay_account_state_20261211_171710.sql；配对依据是积分值唯一匹配 + 凭据 deviceId 与状态行派生值一致；5 组完成迁移，7 个账号状态行无缺失；3 条无主历史行保留未删。
- **文件**：internal/app/relaycron.go
- **文件**：internal/app/relaydevice.go
- **文件**：internal/app/relaystate.go
- **更新**：2026-12-11
