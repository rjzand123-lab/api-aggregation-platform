## 项目定位与硬约束
- **结论**：本项目是**纯 Go 服务**（module aiapigo，go 1.27，零外部依赖）：nginx 全站 proxy_pass 到 127.0.0.1:23188，没有任何 fastcgi/PHP 解析，Go 进程即唯一运行时。**2026-11-22 起全仓库 0 个 .php 文件**（原 common/ 192 个 + proxy/ 5 个已全部删除，能力等价迁移为 Go）。配置载体是 common/config.json（标准 JSON），config.Load 仍兼容读旧 config.php 且 JSON 优先。**新功能一律写 Go**；硬约束是绝不改 nginx（配置片段放 deploy/ 由用户在宝塔操作）。
- **依据**：go.mod、internal/config/config.go、internal/httpsrv/server.go、/www/server/panel/vhost/nginx/go_api聚合站备案.conf
- **更新**：2026-11-18

## 复刻纪律与命名约束
- **结论**：协议名必须沿用既有键名（是 qwen-code/gemini-cli，不是 qwencode/geminicli），因为这些名字是**前端契约与数据库已有数据**的一部分，改名会打断存量配置；settings.skey 是 varchar(64)，哈希键统一用 sha1 而非 sha256。注意：这条纪律的由来是当年与 PHP 对齐，如今 PHP 已删除，**「对齐 PHP」不再是有效判据，以 Go 代码与数据库现状为准**。
- **依据**：internal/app/tiers.go、internal/app/qwencode.go、internal/app/trae_probe.go、internal/app/settings.go
- **更新**：2026-11-18

## 调试开关实现要点
- **结论**：调试开关用包级原子变量（internal/httpsrv/debug.go 的 SetDebug），三处同步：启动时 main.go 读 config.Debug||RuntimeDebugOn()、后台 debug_set 写库后立即 SetDebug、默认 false；只对 5xx 附 debug 字段（含 at 文件行号与 stack），4xx 不附。
- **依据**：internal/httpsrv/debug.go、cmd/aiapigo/main.go、internal/httpsrv/admincoresettings_part2.go
- **更新**：2026-11-18

## Trae 协议易错点
- **结论**：Trae 三个易错点：积分必须 POST /trae/api/v2/pay/ide_user_ent_usage（带 req_source 体），不是 GET /api/v1/credit/get_user_credit；账号网关按推理 gateway 推导（国际版 growsg-normal.trae.ai，写死 CN 会全 404）；倍率注册表不能当模型目录用（含 302 条 IDE 不显示的配置），只用它给兜底名单补 rate。
- **依据**：internal/app/trae_probe.go、internal/app/trae_rates.go、internal/app/traevault.go
- **更新**：2026-11-18

## 验证方式（PHP oracle 已失效）
- **结论**：**PHP oracle 已失效**——原 PHP 站已删除，「拿 PHP 逐字段对拍」不再是可行或有效的验证手段，任何引用该路径的测试（17 个 _test.go 硬编码 aiapi.yiqit.top）都会因连不上旧库而失败，**这是测试环境缺失，不代表业务代码有错**。当前有效的验证方式：① 直接对真实数据库/上游断言（如 internal/httpsrv 的契约测试）；② 前后端字段契约双向比对（前端 Api.call 的 body 键 vs 后端 decodeJSONBody 读取的键）；③ 真实 HTTP 打服务端口 23188 验行为。代码审查可发现字段错位类缺陷，但不能替代运行时验证。
- **依据**：internal/httpsrv/*_test.go 实测结果、wiki/memory/PROJECT.md 本条的修订过程
- **更新**：2026-11-18

## 禁止给 common/ 下的 PHP 写功能（硬红线）
- **结论**：**全仓库已无任何 .php 文件**（2026-11-22 删除完毕，回退点 tag `pre-php-removal-20261122`）；改 bug 只改 Go，不要再去找或新建 PHP。docs/ 与 wiki 里任何「xxx.php 负责 yyy」的描述都是历史遗留，判断「谁在跑」要 ls 目录 + 看 crontab + 查 nginx，不能只读 docs。签到由 Go internal/app/relaycron.go 的 RelayCronRun 承担。
- **依据**：2026-11-22 复原事故：修 workbuddy 反代时误凭当时切换文档中的过时描述改了 3 个 PHP 文件（workbuddy-upstream/billing/relay-device），后经 ls 目录不存在 + crontab 无 PHP 任务确认属误改并回滚
- **文件**：wiki/memory/PROJECT.md
- **文件**：internal/app/relaycron.go
- **文件**：internal/config/config.go
- **更新**：2026-11-21

## 知识库定位事故（2026-11-22）
- **结论**：**事故（2026-11-22）：知识库把自己描述成「PHP 复刻版」+「PHP 当 oracle」，导致新会话被误导去写 PHP 代码**（另一对话在修功能时直接新建/修改了 PHP 文件）。根因：wiki 的 26 个文件通篇把项目定位为 PHP 项目的 Go 复刻版、把「对齐 PHP」写成编码纪律、把已删除的 aiapi.yiqit.top 写成站点根。已全量纠偏：项目定位改为「纯 Go 服务」、验证方式改为「真实 DB 断言 + 前后端契约比对 + 真实 HTTP」、路径改为 /www/wwwroot/api.yiqion.cn。**教训：知识库里的「历史定位」会被当成当前事实执行，定位变更时必须同步改写全部派生文档，不能只改代码。**
- **文件**：wiki/memory/PROJECT.md
- **文件**：wiki/zh/content/项目概述/项目介绍.md
- **文件**：wiki/zh/content/部署运维/部署与切换.md
- **文件**：go.mod
- **文件**：internal/httpsrv/server.go
- **更新**：2026-11-21

## 全新安装（install 包）
- **结论**：**全新安装已支持**：`./bin/aiapigo -install [-install-db] [-admin-user X] [-admin-pass Y] -root <站点根>` 可建库建表+初始化管理员后退出（不启动 HTTP）。DDL 由 internal/install/gen_schema.py 从生产库 SHOW CREATE TABLE 生成到 schema_gen.go，**禁止手写**（实测：手写的 rate_counters 猜成 (id,bucket,window_start,counter)，真实是 (ckey,period,count)）。实测验证：20 张表从零重建后与生产库结构 100% 一致。不建库用户、不写 config.php、不初始化业务数据。已有 install/.migrated 非空时不覆盖（保护 PHP 迁移版本号 46）。
- **文件**：internal/install/install.go
- **文件**：internal/install/schema_gen.go
- **文件**：internal/install/gen_schema.py
- **文件**：cmd/aiapigo/main.go
- **更新**：2026-11-21

## 安装向导（Web）
- **结论**：**安装方式（2026-11-22 重做）**：按历史 PHP 思路实现 Web 向导 `/install`：检测安装锁 → 填数据库信息 → 环境检查 → **用临时连接（不带库名）建库** → 建表 → **生成 common/config.json**（不是预置）→ 写 `install/.installed`。未安装时 main.go 只启动「安装向导模式」（不初始化 App，因为此时 config.php 还不存在），装完需重启进程。**「已安装」判定 = 安装锁存在 OR config.php 存在**——后者是兼容 PHP 时代部署（只有 config 没有锁），否则升级重启会误入向导把生产站点挡住。命令行 `-install` 仍保留。DDL 由 gen_schema.py 从生产库生成，禁手写。
- **文件**：internal/install/env.go
- **文件**：internal/install/dbparams.go
- **文件**：internal/httpsrv/installserver.go
- **文件**：static/install.html
- **文件**：cmd/aiapigo/main.go
- **更新**：2026-11-21

## 分支与远程仓库约定
- **结论**：**分支约定**：`go` 分支 = Go 重写版，**唯一活跃分支，所有开发与推送都只针对它**；`main` 分支 = 旧 PHP 版本，**已废弃**，仅作历史存档不再更新。远程有两个：`gitee`（git@gitee.com:yiqirq/api-aggregation-platform.git）与 `github`（git@github.com:yiqi3/api-aggregation-platform.git），**两边都要推**。本地分支只跟踪 `gitee/go`，直接 `git push` 只会推 Gitee、漏掉 GitHub，因此配了别名 `git pushall`（= push gitee go && push github go）一次推两边。
- **文件**：README.md
- **更新**：2026-11-21

## PHP 功能转 Go 迁移进度（2026-11-22）
- **结论**：2026-11-22 完成 4 批 PHP→Go 等价迁移（新增 11 个 Go 文件 / 约 2485 行 + 19 个测试全绿）：①流式协议转换 internal/app/anthropic_stream_out.go（chat SSE→Anthropic message_start/content_block_delta/message_stop）、responses_stream.go（→response.output_text.delta 等 10 类事件）、stream_frames.go（chat 末帧兜底，接进 PipeStreamProto 并新增 PipeStreamRep）②balance.go（granted_balance 真实拆分 + 过期清零，修掉硬编码 "0.00"）③repetition.go（复读熔断，client_keys.rep_detect 真正生效；单元最小 2 字符，12 字符起才检测）④payload.go（gzip 落盘 + 超 2MB 分段 request_payload_parts + 降级告警 + 保留期清理，修掉 UTF-8 切段丢字节的 bug）⑤quality.go/protocol_validate.go/param_profile.go/response_state.go/model_identity.go（5 个原本「只存不用」的开关真正生效，诊断列贯通到 LogParams.Quality→request_logs 38 列 INSERT）。关键教训：项目里既有 qualityMeta 结构不要另造一套；DB 为 nil 时 ModelCapInt 曾 panic，已加防护按「能力未知」处理。剩余未转：abilities 索引/route_use_abilities、config.php 载体去 PHP、死 PHP 文件清理。
- **依据**：internal/app/{anthropic_stream_out,responses_stream,stream_frames,balance,repetition,payload,quality,protocol_validate,param_profile,response_state,model_identity}.go 及对应 _test.go；go build/go vet 通过，19 个新测试全绿
- **文件**：internal/app/response.go
- **文件**：internal/app/logging.go
- **文件**：internal/httpsrv/chat.go
- **文件**：internal/app/payload.go
- **文件**：internal/app/quality.go
- **更新**：2026-11-21

## PHP 已全部删除（2026-11-22）
- **结论**：2026-11-22 **PHP 已全部删除，项目成为纯 Go**：全仓库 0 个 .php（原 common/ 192 + proxy/ 5）。删除前先补齐 Go 侧真实缺口（流式协议转换/余额拆分/复读熔断/载荷落盘/质量诊断 5 开关/abilities 索引/配置载体改 JSON），并打了回退 tag `pre-php-removal-20261122`。配置载体改为 common/config.json（标准 JSON），config.Load 仍兼容读旧 config.php 且 JSON 优先，安装向导已改为生成 JSON。**判断「谁在跑」的方法仍然有效：ls 目录 + crontab + nginx，不只看 docs**。迁移纪律：Go 已有等价实现的能力不再重写（否则同一上游跑两套代码无法排查），只补真实缺口再删 PHP。
- **依据**：2026-11-22 执行：find 确认全仓库 .php 计数为 0；go build ./... 通过；纯 Go 二进制在无任何 PHP 文件的环境下启动并完成 DB 结构自检、管理端/静态页/安装检测均正常
- **文件**：internal/config/config.go
- **文件**：internal/install/dbparams.go
- **文件**：README.md
- **更新**：2026-11-21

## 调试与错误可见性（2026-11-22 修复）
- **结论**：错误信息可见性有三处断点，已全部修复：①后端 apiErr 只在 5xx 附 debug，但前端 api.js 把 debug 字段整个丢弃 → 现在挂到 Error.debug 并由 AdminCommon.apiErr 用弹窗展示（文件:行号/原因/堆栈）；②网关失败路径 logFailure 从不写 upstream_error，日志页「查看请求载荷」看不到原文 → 已传 at.Body；③log_payload 前端用 GET?&id=N 传参而后端只读 JSON body，logID 恒为 0 → 已兼容 query。另：UpstreamFailHint 的 "tool" 宽泛关键词会把 429 并发满误判成「工具定义不被上游接受」，已改为精确短语优先（model_concurrency_rate_limit / is at capacity 等在前）。
- **依据**：internal/httpsrv/debug.go、internal/httpsrv/chat.go、internal/httpsrv/admin-logs-maintain.go、internal/app/failover.go、static/js/api.js、static/js/admin-common.js
- **文件**：internal/httpsrv/chat.go
- **文件**：internal/httpsrv/admin-logs-maintain.go
- **文件**：internal/app/failover.go
- **文件**：static/js/api.js
- **文件**：static/js/admin-common.js
- **更新**：2026-11-22

## 前后端接口契约核对要点
- **结论**：前后端字段/参数契约不一致是本项目高频 bug 类型，排查套路：①后端返回字段名必须与前端读取键逐字一致（users 路由曾只回 keys，前端读 key_n → 密钥数/接入源两列永远空）；②同一语义的参数名前端可能用 uid 也可能用 user_id，后端只认一种就静默忽略筛选（key_quotas/balance_logs 曾如此）→ 已提取 queryUserID 统一收口；③GET 路由别只读 JSON body（log_payload、user_sources 都踩过）。新增/改动接口时必须同时看前端调用点。
- **依据**：internal/httpsrv/adminutil.go、static/js/admin-users.js、static/js/admin-logs-render.js
- **文件**：internal/httpsrv/adminutil.go
- **文件**：static/js/admin-users.js
- **文件**：static/js/admin-logs-render.js
- **更新**：2026-11-22

## 调试面板形态（顶栏锚定浮层）
- **结论**：调试面板已改为「顶栏按钮 + 锚定浮层」（#dbg-btn / #dbg-pop，position:fixed，点外部或 Esc 收起，非弹窗）。**绝不要再让调试面板参与 .main 的文档流**：旧实现把面板塞进 .main 并把 body 设成 overflow:hidden，导致 .main 内 #app-view / #register-view / 面板三者抢高度，#register-view 无 flex 约束把 #app-view 压成 0 高 → 管理员用户列表整块空白且控制台无任何报错（这类"布局塌陷"型故障调试面板抓不到，因为它不是 JS 异常）。新增顶栏按钮时注意 yqapi/index.html 与 panel.html 没有 .maintop-right，脚本需安全退出。
- **依据**：static/js/debug-overlay.js、static/css/admin-layout-base.css
- **文件**：static/js/debug-overlay.js
- **文件**：static/css/admin-layout-base.css
- **更新**：2026-11-22

## 请求日志诊断列字段（logs 路由）
- **结论**：请求日志「诊断」列曾整体失效：logs 路由的 SELECT 只查 22 列，漏掉全部质量保障诊断字段（upstream_model / trim_applied / attempt_count / response_state / protocol_findings / model_identity_changed / parameter_profile / messages_count / protocol_out / tool_calls_count / recv_at / sent_at / resp_at / payload_path），而前端 admin-logs-diag.js 正是读这些键，于是诊断列永远只显示「—」。已补齐到 40 列。另：has_payload 之前恒写 0，导致日志列表「查看请求」按钮永不出现，已改为按 payload_path 是否非空判定。
- **依据**：internal/httpsrv/adminlogs.go（adminLogs 的 logs 分支）
- **文件**：internal/httpsrv/adminlogs.go
- **更新**：2026-11-22

## 调试信息安全收敛（身份+路径）
- **结论**：调试详情已做双重收敛：①身份——只有「来自管理端」的响应才附 debug 字段，普通用户触发 5xx 只拿友好文案（实现：handleAdminAPI 入口用 markAdminResponse 把 w 包成 adminMarkWriter，apiErr 用 isAdminWriter 类型断言判断，避免给 248 处 apiErr 调用加参数）；②路径——堆栈里的站点绝对路径由 trimStackPaths 裁成相对路径（internal/httpsrv/debug.go 的 trimStackPaths，站点根由 SetDebugRoot 登记），行号函数名全保留。panic 路径因在最外层中间件拿不到管理端标记，改为堆栈只写日志、响应体始终只给收敛文案。开关：SetDebugAdminOnly(true) 在 main.go 启动时设置。
- **依据**：internal/httpsrv/debug.go、internal/httpsrv/userapi.go（apiErr）、internal/httpsrv/adminapi.go（markAdminResponse）、cmd/aiapigo/main.go
- **文件**：internal/httpsrv/debug.go
- **文件**：internal/httpsrv/userapi.go
- **文件**：internal/httpsrv/adminapi.go
- **文件**：cmd/aiapigo/main.go
- **更新**：2026-11-22
## 模型别名（跨上游同名故障转移，模块 F）
- **结论**：源级别名：api_sources.model_aliases 存 JSON `{源内模型名: 对外别名}`；多个源填同一别名即组成故障转移组（某条密钥限流/用满时 failover 自动切另一条）。真名永远优先于别名（SourceDeclaresRealModel 拦截劫持）；计费按源内真名、真名无费率时回落别名费率；/v1/models 用别名对外展示并跨源合并为一条。改别名必须重建 abilities 索引（AbilitiesRebuild），否则开 route_use_abilities 时索引里没有别名 → 候选一开始就空 → 表现为「配了别名仍 503」。
- **依据**：代码实现 + 线上端到端验证（源9/75 配同一别名 deepseek-flash，停用源9密钥后请求自动切到源75）
- **文件**：internal/app/model_alias.go
- **文件**：internal/app/sources.go
- **文件**：internal/app/sourcemanage.go
- **文件**：internal/app/abilities.go
- **文件**：internal/app/models.go
- **更新**：2026-11-22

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

## 窄屏表格溢出与背景断裂（table-scroll 容器）
- **结论**：窄屏「表格溢出卡片、背景只有一小块」的根因：背景/圆角/边框画在 .card 上，而 table 的最小内容宽由 th（white-space:nowrap）+ 单元格决定，窗口更窄时 table 直接溢出父容器 → 右侧变成无背景的裸表格。修法：static/js/table-scroll.js 用 MutationObserver 自动给所有卡片内表格套 .table-scroll（width/max-width 100% + overflow-x:auto），内容在盒内横向滚动、背景始终包住内容。22 个页面已引入该脚本；已包过/带 .no-scroll 的表格跳过（幂等）。
- **依据**：static/js/table-scroll.js + admin-layout-components.css 的 .table-scroll 规则
- **文件**：static/js/table-scroll.js
- **文件**：static/css/admin-layout-components.css
- **更新**：2026-11-22

## 上游 400：客户端 tools:null 被透传（2026-11-22 修复）
- **结论**：上游 400「ZodError expected array received null path:["tools"]」的根因：客户端把「没有工具」写成 "tools":null，而 prepare.go 的条件是 `ok && tools != nil`，键存在值为 null 时整段跳过 → null 原样发上游，严格校验的网关（AMD）直接拒。修法两层：①prepare.go 改成只看 `ok`，归一后为 nil 就 delete；②BuildRequest 出口统一 StripNullFields 剔顶层 null（嵌套 null 有语义如 content:null 不动）。验证方法：发带 "tools":null 的请求，400 变 429 即说明 null 已剔除。
- **依据**：线上事故 2026-11-22 AMD 源 400 ZodError + 代码修复
- **文件**：internal/app/prepare.go
- **文件**：internal/app/upstream.go
- **更新**：2026-11-22

## 冷却拒绝的 error.type 必须与状态码一致
- **结论**：冷却拒绝（源级/密钥级全在冷却）时曾把 error.type 硬编码成 no_source_available，而 HTTP 状态可能是 429，导致「HTTP 429 + type=no_source_available」自相矛盾；客户端 SDK 多按 error.type 决定是否退避重试，类型错会误判（该退避的直接失败）。已修为按状态码映射：429 → rate_limit_exceeded，其余 → no_source_available（chat.go 的 cooldownErrType）。
- **依据**：chat.go cooldownErrType + 线上实测响应
- **文件**：internal/httpsrv/chat.go
- **更新**：2026-11-22

## 费率价格组（同价折叠 + 勾选模型）
- **结论**：费率「价格组」：不新增表，在管理界面层把同价规则折叠成组（PriceGroups.build 按「范围+三项主价+三项谷价+启用态」分键），改价整组生效。PriceGroupSave 的删除语义必须是「只删**原本属于本价位**且本次取消勾选的成员」——早期写成「本范围内不在勾选里的全删」，导致保存全站默认价那一组时把同范围其它 10 条不同价位的规则一并清空（deepseek-flash、glm-5.3-flash 等静默掉回默认价，资损）。价位匹配要用 <=> 做 NULL 安全比较（谷价常为 NULL）。另：测试必须用独一无二的价位（不能复用线上常见的 1/2/0.1），否则测试也会按「同价即同组」删掉线上数据。
- **依据**：pricegroup.go 实现 + 2026-11-22 线上误删事故复盘
- **文件**：internal/app/pricegroup.go
- **文件**：internal/httpsrv/adminpricegroups.go
- **文件**：static/js/admin-prices-groups.js
- **更新**：2026-11-22

## 包装 ResponseWriter 必须实现 Flush/Hijack（否则流式全 500）
- **结论**：**包装 http.ResponseWriter 的中间件必须显式实现 Flush() 与 Hijack()**，否则流式（SSE）请求全部 500。Go 的**内嵌接口只提升接口自身声明的方法**，`http.ResponseWriter` 上并没有 `Flush`/`Hijack`（它们在同名的可选接口 `http.Flusher`/`http.Hijacker` 上），所以 `statusRecorder{http.ResponseWriter}` 包装后 `w.(http.Flusher)` 断言必然失败。本项目曾因此让 `/v1/chat/completions` 的 `stream:true` 全部返回「500 服务器不支持流式响应」，而**非流式完全正常**，只测非流式永远发现不了。修复见 internal/httpsrv/debuglog.go：`statusRecorder` 显式实现 `Flush()`/`Hijack()` 并透传（Flush 需先断言底层是否支持）。今后新增任何 ResponseWriter 包装器都要照此处理。
- **文件**：internal/httpsrv/debuglog.go
- **文件**：internal/httpsrv/chat.go
- **文件**：internal/httpsrv/server.go
- **更新**：2026-11-22

## 金额与日期字段的读写陷阱（moneyOf / 真实日历校验）
- **结论**：**金额类字段禁止用 floatOfAny 读取**：它遇 `-` 直接跳过符号，会把扣费 `-1.234567` 读成 `+1.234567`（用户看到消费全是正数，比报错更难发现）。DECIMAL 列经 mydb 以**字符串**返回，读金额一律用 `moneyOf`（strconv.ParseFloat，保留负号）。同理**日期参数必须按真实日历校验**：只查「长度10 + 第5/8位是'-'」会放过 `2026-13-99`、`2026-02-30`，SQL 里 `DATE(created_at)='2026-13-99'` 恒为假，前端把「日期非法」误显示成「当天没有记录」。用 `time.ParseInLocation("2006-01-02", ...)` 校验。钱包这些字段曾因 Go 迁移只返回 {balance,granted_balance,logs} 而整页崩（Cannot read properties of undefined reading 'total'），前端 user-wallet.js 需要 spent 全部 12 分项 + days/page/pages/granted/topped_up。
- **文件**：internal/httpsrv/userwallet.go
- **文件**：internal/httpsrv/userwalletlogs.go
- **文件**：internal/app/billingspendparts.go
- **文件**：internal/httpsrv/userapi.go
- **文件**：static/js/user-wallet.js
- **更新**：2026-11-22

## 静态资源 403（属主权限）与根目录文件泄露
- **结论**：**静态资源的属主/权限会静默变成 403**：服务以 `www` 运行，用 root 身份编辑过的文件默认 `600`，浏览器拿到 403（不是 404，容易误判成文件不存在）。已发生两次：2026-11-22 有 8 个文件（含被几乎所有页面引用的 `static/js/table-scroll.js`，等于全站表格滚动残缺）；2026-11-27 是 `static/js/admin-logs-{rounds,payload-core,payload-heavy,payload-view}.js` 四个（日志页「请求载荷」对话视图整块打不开），成因相同。**巡检判据必须用「以运行用户去试」，不要用 `find ! -perm -o=r`**——后者已实测证伪：文件 `www:www 750` 时属主本就有 rwx、HTTP 全 200、功能完全正常，却被 o+r 判成「不可读」（误报）；反过来目录少 x 时文件自身可能仍是 644，o+r 判通过而实际整棵子树 403（漏报）。正确做法：`bash scripts/asset-audit.sh`（内部 `su` 到 `RUNAS_USER` 跑 `test -r`/`test -x`，并逐个发 HTTP 请求验证被引用资源；失败退出码 1，可直接接 CI），权限判定库在 `scripts/lib-permcheck.sh`，`security-audit.sh` 的 `[3.5]` 节复用它做汇总。处理方式：`chmod 644` + `chown www:www`。**另注**：属主非 www 但权限够用时访问正常，不算故障，只是「下次被覆盖成 600 就 403」的隐患（当前有 51 个）。另外 `static.go` 的 `blockedPrefixes` 只拦目录前缀，**根目录单文件全放行**，曾导致 `/go.mod`、`/README.md`、`/run.sh` 可被公网下载（run.sh 含绝对路径/端口/部署结构），需靠 `blockedFiles` 逐个收口。
- **文件**：internal/httpsrv/static.go
- **文件**：static/js/table-scroll.js
- **文件**：scripts/security-audit.sh
- **文件**：scripts/asset-audit.sh
- **文件**：scripts/lib-permcheck.sh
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

## family 模式跨档同名不该报 model_tier_ambiguous
- **结论**：**family（模型族）模式下同名模型跨档必须能直接调用，不得要求档位前缀**。原 `SelectFamilyModel` 在 `len(reachable)>1` 时返回 400 `model_tier_ambiguous`「在多个档位都有可用源，无法确定档位；请改用带档位前缀调用」——等于把 family 模式打回档位语义：管理员明明设了「模型族」（对外 ID 形如 `deepseek/deepseek-flash`，本身不带档位），却被要求写「免费/xxx」。**报错本身是误判**：能进 `reachable` 的档位都已被 `SourceRouteAllowed(keyType/tierMask)` 按密钥权限过滤过，任选其一都合法；且 `PickSource` 本就按 priority 排序。修复：多档时取**最小档位**（最宽松/最便宜）作 `TierHint` 让结果可预测，若该档此刻全在冷却则放开档位重选一次（避免把「换一档就能成功」误报 503）。显式档位前缀（`免费/`、`free/`、`高级/`）语义不变，仍严格按该档过滤——这两条路径互不影响（带档位词前缀走 tier!=nil 分支，不进 SelectFamilyModel）。
- **文件**：internal/app/resolve.go
- **文件**：internal/app/selector.go
- **文件**：internal/httpsrv/chat.go
- **更新**：2026-11-22

## 用户端「我的API源」越权泄露管理端全局源
- **结论**：**事故（2026-11-22）**：用户端 `/api/user?route=sources` 曾用 `SourcesForUser(&uid)` 返回「本人源 + **全部全局源**」，而全局源是管理员后台配置的（`api_sources.user_id IS NULL`），含上游 `base_url`、真实模型名、`model_map`、`model_aliases`——普通用户打开「我的API源」页面即看到管理端整份渠道清单。**双重缺陷**：① 后端用错了查询口径（路由视角 vs 管理视角），② 前端过滤器写 `!s.is_relay` 但后端**从不返回 `is_relay` 字段**，`undefined` 恒为假值 → 过滤静默失效、反代源照样列出。**修复**：新增 `app.OwnSources(userID)` 只按 `user_id = 本人` 查（并**刻意不过滤 status**，否则用户停用的源会从列表消失、误以为被删），`userSourcesList` 改用它；同时补上 `is_relay` 字段由 `app.RelayProtocols()` 判定。注入点检查：`source_save/toggle/delete/probe` 早已有 `WHERE user_id = ?` 归属校验（防 IDOR），本次泄露只在「读列表」这一处。
- **依据**：代码实现 + 线上库实测（api_sources 20 条全局源 user_id 全为 NULL）+ 接口层回归测试通过
- **文件**：internal/app/sources.go
- **文件**：internal/httpsrv/userapi.go
- **文件**：static/js/user-sources.js
- **更新**：2026-11-22

## 反代密钥（key_type=6）提权漏洞
- **结论**：**反代密钥存在提权漏洞（2026-11-22 发现并修复，疑长期存在）**。用户端 `key_create` 完全不读 `body.key_type`，只按 `key_tiers` 掩码推导类型；而前端勾「反代渠道」发的是 `{"key_type":6}` 且**纯反代不带 key_tiers** → `mask=0` 被 `if mask==0{mask=allowed}` 补成 15 → `KeyTypeFromMask(15)=5`（全权限），`key_type=6` 被丢弃。这不是「反代不生效」而是**提权**：`SourceAllowedFor` 对 5 是反代源+普通源全放行，而真正的 6 走普通源还受 tierMask 限制。同类第二处：`key_tiers_update` 曾直接采信客户端 `key_type`（`keyType=appInt(body,"key_type")`），传 5 即可自改全权限。**修复**：① key_create 显式读 key_type==6，纯反代 mask 保持 0 不补 allowed，并校验 `level>=4`（前端 can_relay 只是渲染控制，可见性≠权限）；② key_tiers_update 只接受「6」或「非6→按掩码重新推导」，拒绝客户端指定 5 并校验等级。**教训**：凡「前端传 key_type/用户等级」的字段，后端必须独立校验并做白名单收敛，不能原样入库。
- **依据**：代码审查 + 接口层实测复现（修复前 key_type=6 提交入库变 5）+ 回归测试通过
- **文件**：internal/httpsrv/userapi.go
- **文件**：internal/app/tiers.go
- **文件**：internal/app/sources.go
- **文件**：static/js/key-tiers.js
- **文件**：static/js/user-keys-dialogs.js
- **更新**：2026-11-22

## 权限矩阵验证与 failover 档位漂移修复
- **结论**：**全量权限矩阵已验证（2026-11-22）**：8 种密钥类型（nil/0-6）× 16 种档位掩码 × 11 个源 = 1408 组合，`SourceAllowedFor` 越权 0 处；模型列表 vs 可达源一致性 0 处不一致。**另发现并修复第三处权限缺陷**：`failover.go` 的 `tryBackups` 构造 `SelectCtx` 时**漏传 `TierHint`**——`tierHint` 参数一路传到函数签名却从未使用，导致「高级/xxx」请求在主源失败后，备源会在**所有**可达档位里重排，实测 `deepseek-flash` 请求档位=2 时备源漂到 tier=0（免费档），反向也漂。这既是语义错误（档位前缀表达的意图是「只要这一档」）也可能造成计费差异。已修为传 `TierHint: tierHint`。**测试陷阱（重要）**：`SourceRateLimited` 每调用一次就 Redis `INCR`（默认 60/分钟），大规模矩阵测试会把源推过限流线导致后续候选全空、产生大量**假阳性**；写权限测试时必须用 `SourceAllowedFor`（不含限流/冷却）作判据，或在每次 `SourceCandidates` 前清 `rate:source:*`。另一坑：`ModelsList` 行的 `mid` 是**源内真名**不是请求名（配别名时不同），比对要用 ID 去前缀后的裸名。
- **依据**：穷举测试 1408+240 组合 0 违规；failover 对照实验证明修复必要
- **文件**：internal/app/failover.go
- **文件**：internal/app/sources.go
- **文件**：internal/app/tiers.go
- **文件**：internal/app/selector.go
- **文件**：internal/app/cooldown.go
- **更新**：2026-11-22

## 503「没有可用API源」根因：限流查询被写成计数
- **结论**：**答案：不是「没兜底」，而是限流计数被写成了「查询即计数」，一次请求消耗 N 个源的配额**。`SourceRateLimited`（名字是查询）实现为 `Redis INCR 后返回是否超限`，而它唯一的调用点在 `selector.SourceCandidates` 的**候选源循环内部** → 一次用户请求会给该请求可见的**每个源**各 +1。别名 `deepseek-flash` 挂 5 个源兜底时：60 次请求 → 5 个源全部到 61，同时越过 60/分钟上限 → 第 61 次候选为空 → 503「模型没有可用的 API 源」。**兜底源越多耗尽越快**，正好抵消别名故障转移的设计目的（实测复现：第 60 次请求 5 个源计数全是 61）。另有放大因素：计数键 `rate:source:<id>` **只按源不区分模型**，同名下挂的所有模型共享同一 60/分钟额度。**修复**：拆成两个函数——`SourceRateLimited` 改纯只读（Redis GET / DB SELECT），新增 `RateHitSource` 显式计数，只在 `failover.attempt()`（唯一的真实上游出口）调用。修复后 100 次选源候选恒为 6、计数为 0。同步改造了限流回归测试（原假设查询即计数），新增「降级路径查询也只读」断言。
- **依据**：代码分析 + 线上 503 日志 + 复现实验（60次请求耗尽5源） + 修复后回归测试
- **文件**：internal/app/cooldown.go
- **文件**：internal/app/selector.go
- **文件**：internal/app/failover.go
- **文件**：common/config.json
- **更新**：2026-11-22

## 用户概览近7天图表字段错配
- **结论**：**用户概览「近7天用量图表」恒为空（2026-11-22 修复）：前后端字段名两层全错配**。后端 `route=overview` 返回 `{days:[{date,requests,tokens,cached,prompt,cost}]}`（日期已补齐连续 7 天、缺失补零、格式 YYYY-MM-DD），前端 `user-overview.js` 却读 `ov.trend` 以及 `r.d / r.tok / r.req` —— 顶层键和行内字段**全部对不上**，于是 map 恒空、每天补零，图表永远显示「近7天暂无用量记录」且**不报错**（最难排查的类型）。实测库里有数据（某天 230 请求 / 3135 万 token / 消费 ¥2.03）。修复：前端改读 `ov.days` + `r.tokens/r.requests`，并保留「后端未返回 days 时按本地日期构造 7 天零值」的降级分支；顺带把 overview 的 cost 解析从 `floatOfAny` 换成 `moneyOf`（前者遇 `-` 跳过符号会把扣费读成收入，当前 SQL 是 `SUM(-amount)` 已为正数才没出事）。**另注**：token/请求维度近几天为 0 是正常现象——`request_logs` 只有当天数据（管理员执行过 `logs_purge`，无自动轮转策略），而 `balance_logs` 保留完整历史，所以消费金额有 6/7 天、token 只有 1 天。新增回归测试锁死契约（断言顶层是 days、7 条、字段名逐字匹配、日期递增，并静态扫描 JS 禁止再出现 `ov.trend`/旧字段名；扫描时先剥掉注释避免误报）。
- **依据**：代码审查 + 真实后端响应实测 + 字段映射验证 + 契约回归测试
- **文件**：static/js/user-overview.js
- **文件**：internal/httpsrv/userapi.go
- **文件**：internal/httpsrv/userwallet.go
- **更新**：2026-11-22

## 密钥日限额daily_limit失效与限流体系排查
- **结论**：**密钥日限额（daily_limit）完全失效（2026-11-22 修复）**。`handleChat` 在请求开头检查 `ClientUsedToday(c.KeyID) >= daily_limit`，但**请求链路上没有任何地方向 `rate_counters` 写入 `ckey='client:<id>'` 的计数**。`RateHit` 此前只在 `ThrottleFail`（用户端动作节流，如签到/兑换）里被调用，与 API 请求无关。实测库中 `client:*` 计数器为 **0 条**，证实该缺陷——daily_limit 设成任何值都不生效，形同虚设。**修复**：① `handleChat` 检查通过后立即 `RateHit("client:"+itoa(c.KeyID), today)`；② 补上 `/v1/messages`（Anthropic 端点）**完全缺失**的日限额检查——此前同一把密钥走 `/v1/messages` 可绕过 `/v1/chat/completions` 的限额。`daily_limit=0`（不限）的密钥不写入计数以节省 DB 写入。新增五个回归测试覆盖：计数写入、达到限额拦截、不限密钥不计数、Anthropic 端点拦截与计数。**排查限流问题的方法论**：本项目限流分三层——① 源级每分钟（source_minute，按源计量、不区分模型，所有用户共享）；② 密钥级日限额（daily_limit，按密钥计量，**检查了但从未计数**）；③ 密钥级额度封顶（quota_limit）。另有密钥级冷却（上游 429 后到下一分钟）与源级冷却（401/403→30min，5xx→退避阶梯 60/300/900s，限流码→≤60s）。排查 503 时先看源级冷却状态，再看密钥级冷却。
- **依据**：代码审查 + 数据库实测（client:* 计数器为 0 条） + 5 个回归测试通过
- **文件**：internal/httpsrv/chat.go
- **文件**：internal/app/limit.go
- **文件**：internal/app/cooldown.go
- **文件**：internal/app/failover.go
- **更新**：2026-11-22

## 流式SSE与上游适配修复（2026-11-23）
- **结论**：chat 客户端转发必须丢弃空 data 帧与命名事件帧（否则严格客户端 JSON.parse('') 报 malformed server-sent event JSON）；错误文案须分 Error（落日志）与 ClientMessage（脱敏给客户端），不得暴露源名/密钥id/上游真名；非标准字段（preserve_thinking 等）按源探测自适应剥离，成功结果记 redis src_nostd:<id> TTL 1h 供后续预剥离。
- **依据**：线上事故排查与修复：moss 严格校验导致 400、错误文案泄露内部信息、余额调整字段名不匹配
- **文件**：internal/app/response.go
- **文件**：internal/app/failover.go
- **文件**：internal/app/upstream_fields.go
- **文件**：internal/httpsrv/chat.go
- **文件**：internal/httpsrv/adminbilling.go
- **文件**：internal/app/cooldown.go
- **更新**：2026-11-23

## Go 侧幂等自动迁移（migrate.go，2026-11-23 新增）
- **结论**：PHP 删除后新增 internal/app/migrate.go 承担增量迁移：只做「新增表/列/索引」（先查 information_schema 判断，从不 DROP/MODIFY），失败仅告警不阻启动，成功后写 settings.schema_migration_version + Redis 标记；currentSchemaVersion 每次新增迁移须 +1（**2026-12-05 起标记值改为「版本号 + 清单指纹」**，覆盖表名/表.列/表.索引：方案 A 只加迁移项没 bump 常量，DB 标记与常量相等 → 整轮迁移被静默跳过 → client_keys.grant_exhaust_action 缺失 → 用户端 keys 列表 500；清单数据已独立到 migrate_corecols.go，指纹兜住遗忘但版本号仍须维护）。启动顺序：RunMigrations() 必须在 CheckSchema() 之前（自检要求新列已存在）。
- **依据**：schemacheck 只自检不迁移；新功能（额度刷新、赠送批次、会话粘性）需要新列
- **文件**：internal/app/migrate.go
- **文件**：cmd/aiapigo/main.go
- **更新**：2026-11-23

## Redis EVAL 前缀陷阱（DoPrefixed 不可用于 EVAL）
- **结论**：redisclient 的 EVAL 类调用必须手动给 KEYS[1] 加前缀（`p.Do("EVAL", script, 1, p.cfg.Prefix+key, ...)`），**绝不能用 DoPrefixed**：DoPrefixed 会给 args[1] 加前缀，而 EVAL 的 args[1] 是 Lua 脚本本身，加前缀后脚本编译失败、函数永远返回 false。IncrWithTTL/IncrWithTTLReset 是正确写法，SetNXEx 曾有此 bug（2026-11-23 修复，kiro refresh 锁与密钥独占租约因此长期失效）。
- **依据**：租约/锁类 Redis 调用曾因 EVAL 前缀而全部静默失效
- **文件**：internal/redisclient/redis.go
- **文件**：internal/app/sessionbind.go
- **文件**：internal/app/kiro_upstream.go
- **更新**：2026-11-23

## 前端「点了没反应」根因：函数无人调用（mount 内自动接线）
- **结论**：前端「功能点了没反应」的高频根因是「函数写好了但没有任何调用点」（实测：SourceAccountInfo.bindCreditButtons 全项目从未被调用，导致每行「查积分」按钮是死控件）。防法：把接线放进 mount() 内部自动执行（SourceAccountInfo.mount(protocol, srcId, call, route) 内部调 bindCreditButtons），让调用方没有"忘记调用"的机会；不要依赖调用方手动接线。
- **依据**：前端写了函数但没人调用这类 bug 的通用防法
- **文件**：static/js/source-modal-account-info.js
- **文件**：static/js/source-modal-relayentry.js
- **更新**：2026-11-23

## 一次请求可能打多次上游的 5 条路径（反代风控成因）
- **结论**：「一次客户端请求 = 一次上游请求」只在正常路径成立。会打多次上游的路径共 5 条：①换密钥重试（429/401/403/5xx/网络错误，会跨**不同账号**）②换源/换模型 ③400 字段降级重试 ④后台能力探测（异步）⑤流式挂起重试。反代渠道（WorkBuddy 等）因此有风控风险：trySourceKeys 每轮随机打乱密钥顺序，同一对话会在多账号间来回切换。缓解手段：会话粘性（internal/app/sessionbind.go）+ 密钥独占，两开关默认关、可按源三态覆盖。
- **依据**：一次客户端请求可能打多次上游的路径清单，风控相关
- **文件**：internal/app/failover.go
- **文件**：internal/app/sessionbind.go
- **更新**：2026-11-23

## 赠送额度分批记账（user_grant_batches，FIFO 过期）
- **结论**：赠送额度过期改为**分批记账**（user_grant_batches 表，2026-11-23）：每笔赠送入账单独成批（amount/remain/expire_at），扣费按 FIFO（先到期先扣），读钱包时结算已过期批次并下调 users.granted_balance。users.granted_balance 仍是权威总额（余额门/扣费拆分读它），users.granted_expire_at 同步为「未过期批次里最晚的」仅供展示。历史迁移（GrantBatchMigrateLegacy）：已兑换的赠送卡密按各自 used_at + grant_expire_days 补批次；存量 granted_balance 与批次之和的差额补一条「永不过期」批次。
- **依据**：赠送额度分批记账的语义与既有单字段的关系
- **文件**：internal/app/grantbatch.go
- **文件**：internal/app/balance.go
- **文件**：internal/app/logging.go
- **文件**：internal/app/redeem.go
- **更新**：2026-11-23

## 反代弹窗「查积分」不显示套餐的根因（明细被丢弃）
- **结论**：**「查积分只出数字、看不到套餐」是三层各丢一次套餐明细导致的**：① `app.RelayAccountCredits` 的 workbuddy 分支只填 `Remain`，WorkBuddyFetchCredits 返回的 `Accounts`（套餐名/CycleCapacitySize/CycleCapacityRemain/CycleEndTime）被就地丢弃；② `relay_credits_refresh` 只回 remain/total/consumed/ratio，前端 `fetchCreditsForRow` 也只读 `r.accounts`，统一路由回的明细无人接；③ 缓存表没有套餐列，`credits_packages` 是 2026-11-23 新增列（迁移版本 2026112303），没它则关掉弹窗再打开只剩合计。修复：`RelayCreditsResult` 加 `Packages`，workbuddy 分支同时回填 `Packages` 与 `Total`（各套餐容量之和），`wb_credits`/`relay_credits_refresh` 统一回 `packages` 并落库，前端 `source-modal-account-info.js` 改为 `r.accounts || r.packages`，且明细显示条件从 `pkgs.length > 1` 改为 `>= 1`（单套餐账号以前整块隐藏）。
- **依据**：读代码确认链条：workbuddy 分支丢 Accounts → 前端只读 r.accounts
- **文件**：internal/app/relaycron.go
- **文件**：internal/app/relaystate.go
- **文件**：internal/httpsrv/adminrelay.go
- **文件**：internal/httpsrv/admin-relay-credits.go
- **文件**：internal/httpsrv/adminrelaysources.go
- **文件**：static/js/source-modal-account-info.js
- **更新**：2026-11-23

## 反代弹窗「最近签到时间」不显示的根因（只回写积分）
- **结论**：**弹窗「最近签到时间」不显示的根因是「前端拿了结果却只回写积分」**：`relay_checkin_all` 早期只回 `account_key/state/message/next_at/credits`，前端 `SourceAccountBulk.run()` 也只调 `SourceAccountInfo.applyBulk()` 写积分，**从不更新行上的 `data-checkin-at`** → 刚签完到，行内时间仍是打开弹窗时的旧值，新账号更是永久空白。另有两处放大问题：`checkinText()` 在时间戳为空时返回空串且 `refresh()` 整块 `display:none`（分不清「今天没签」「从没签过」「界面坏了」）；`.skey-checkin` 全项目没有 CSS。修复：后端 items 增加 `last_at`/`last_date`（用 `s.App.Loc()` 时区）；前端新增 `SourceAccountDevice.applyCheckin(items)` 写回 `dataset.checkinAt/checkinState` 并 `refresh()`，空时间戳显示「未签到」不再隐藏，未保存行显示「保存后可见」，补 `[data-signed]` 绿/橙徽标样式。另：`source-modal-account-device.js` 曾因属主 root + 600 权限被服务器 403（该文件缺失时签到时间与设备身份整块失效），巡检命令见「静态资源 403」条目。
- **依据**：对比后端 items 字段与前端 applyBulk 的写入范围
- **文件**：internal/httpsrv/admin-relay-checkin_part2.go
- **文件**：static/js/source-modal-account-bulk.js
- **文件**：static/js/source-modal-account-device.js
- **文件**：static/js/source-modal-relayentry.js
- **文件**：static/css/source-modal.css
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


## 目录约定偏差：管理端目录名是 yqapi/（不是 admin/，显式例外）
- **结论**：全局规则要求「admin/ 与 user/ 下各有首页」，本项目**管理端目录名是 `yqapi/`**（`yqapi/index.html` 标题即「管理后台 - 正在校验登录状态…」），全仓库**没有 admin/ 目录**；用户端是 `user/`（`user/index.html`），另有根目录 `index.html`（官网落地页）与 `404.html`。因此：① 跑全局规则检查清单时「admin/ 有首页」应判为**通过（映射到 yqapi/）**，不要报缺失；② 路径直映射规则照旧适用——`IP/yqapi` 直达管理端登录页（`yqapi/login.html`），改目录名即换后台路径；③ 新增管理端页面一律放 `yqapi/`、公共组件按角色分（管理端 admin-*、用户端 user-*），**禁止**为了迎合规则去新建一个空的 admin/ 目录。
- **依据**：ls 根目录实测（无 admin/，有 yqapi/ 与 user/）；yqapi/index.html 的 title；yqapi/login.html
- **文件**：yqapi/index.html
- **文件**：yqapi/login.html
- **文件**：user/index.html
- **更新**：2026-11-23

## 用户额外额度（临时提档 + token 封顶）
- **结论**：用户额外额度独立成 internal/app/usergrant 包（grant.go 判定 / level.go 等级折扣 / store.go 读写 / store_util.go 值转换），**原 UserAllowedTierMask 一行未改**。核心是 Client.EffectiveTierMask = key_tiers & (等级掩码 | 有效额外掩码)：额度失效时 ExtraTierMask=0，超出等级的位被自动剔除 = 自动回落，库里 key_tiers 不动，额度恢复后无需数据修复。回落不靠定时任务而靠读时计算，出错方向永远是「少放行」。三张表：user_extra_grants（user_id 唯一键）。扣费：等级折扣 1.0/0.9/0.8/0.7/0.6 与额度模式（0白送/1全价/2半价默认）**取最低值不叠加**，且仅对「源 tier 超出 BaseTierMask」的调用生效（由 BillingCharge 内 UsedExtraTier 按实际源判定，不靠调用方传参）。额度耗尽**不阻断请求**，只加 X-Extra-Grant-Status/Remain/Notice 响应头（中文需 urlEncode，HTTP 头只能 ASCII）。管理端路由 user_grant_get/save/reset/del/usage，用户端 docs 路由（登录后可见）。
- **依据**：2026-11-24 需求实现，9 组回归测试全通过
- **文件**：internal/app/usergrant/grant.go
- **文件**：internal/app/grantbridge.go
- **文件**：internal/app/auth.go
- **文件**：internal/app/logging.go
- **文件**：internal/httpsrv/adminusergrant.go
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

## 静态资源 403 根因与排查口径（补：不只看权限位，要 curl 实测）
- **结论**：**新建前端文件必须以 www 属主 + 644 落盘，否则服务读不到（403）**：写文件工具以 root 身份创建，默认 600 root:root；服务以 www 运行 → 浏览器加载该 JS 失败 → 前端判断 `typeof 模块 === 'undefined'` 弹出「模块未加载，请刷新页面」。用户「Ctrl+F5 强制刷新仍不生效」即此因。修复：`chown www:www` + `chmod 644`，再用 curl 实测 200（只看权限位不够，644 root:root 是可读的、600 root:root 不是）。排查口径：`find static user yqapi -type f ! -perm -o=r`（会 403 的文件）、`find ... -type d ! -perm -o=x`（无法遍历的目录）、`ps -o user= -p <pid>` 确认服务真实身份。
- **依据**：2026-11-24 全面权限排查：find static user yqapi -type f ! -perm -o=r 为空；但 curl /static/selfuse/*.js 返回 200 证实可直读
- **文件**：internal/httpsrv/static.go
- **文件**：static/js/admin-user-grant.js
- **更新**：2026-11-23

## 自用模式 selfuse 目录信息泄露（已修复）
- **结论**：**`static/selfuse/` 目录必须在 blockedPrefixes 里拦截**（2026-11-24 补）。该目录只存放「自用模式下替换原文件」的副本（精简版前端，无余额/注册/卡密/费率菜单），由 staticHandler 内部按 SelfUseAssetOverride 读取并输出，**本不该被直接请求**。不拦截的后果：任何人访问 /static/selfuse/ 就能拿到那套精简版文件，据此推断本站存在「自用模式」切换机制并反推完整形态有哪些运营功能——这正是自用模式要隐藏的东西。拦截后不影响替换功能：内部走 os.Stat + http.ServeFile，不经 HTTP 路由。
- **依据**：curl /static/selfuse/sidebar-data.js 返回 200 且内容可读，证实未拦截
- **文件**：internal/httpsrv/static.go
- **文件**：internal/app/selfuse.go
- **更新**：2026-11-23

## Api.call 已自动解包 data（前端禁止再取 .data）
- **结论**：**`Api.call()` 返回的已经是 `data` 本身，前端禁止再取 `.data`**（static/js/api.js 末尾 `return j.data ?? {}`）。写成 `const res = await Api.call(...); res.data.xxx` 会得到 `Cannot read properties of undefined (reading 'xxx')`。正确写法：`const d = await Api.call(...); d.xxx`。例外：用原生 `fetch` 的地方（api.js 内部的 getCsrf、debug-overlay.js、admin-logs.js 的 csrf 请求）必须自己取 `j.data.token`，那些是对的，不要一并改。
- **依据**：static/js/api.js:86 `return j.data ?? {}` —— Api.call 已解包，前端再用 res.data 必为 undefined
- **文件**：static/js/api.js
- **文件**：static/js/admin-user-grant.js
- **更新**：2026-11-23

## .then().catch() 吞掉渲染错误（调试面板看不到的原因）
- **结论**：**`.then(渲染函数).catch(apiErr)` 会把渲染阶段的编程错误一并吞掉，导致调试面板也看不到**。原因：catch 消化异常后，该 Promise 不再 rejected，既不会触发 window.onerror 也不会触发 unhandledrejection（debug-overlay.js 只监听这两个）。实测症状：界面弹一句笼统「接口错误」，开发者以为是接口问题，而真实 TypeError 完全不可见。正确写法：拆成两段——接口调用包 try/catch 只处理接口失败，渲染调用放在 catch 之外（渲染函数需为 async 时记得加 async 关键字，否则 await 报语法错）。排查口诀：凡是 `.then(fn).catch(...)` 且 fn 会操作 DOM/取属性，都是潜在吞错点。
- **依据**：admin-user-grant.js 原用 .then(render).catch(apiErr)，render 内 TypeError 被 catch 吞掉
- **文件**：static/js/admin-user-grant.js
- **文件**：static/js/debug-overlay.js
- **更新**：2026-11-23

## 额外额度支持反代权限（bit4=16，含回落与记账区分）
- **结论**：**额外额度可授予「反代」权限，位值用 bit4=16（不是 TierRelay=4）**。关键区分：TierRelay=4 是「档位值」，掩码里用位语义，用 4 会与 bit2 高级档冲突，故反代取 bit4=16，`GrantMaskAll = 0x0F|16 = 31`。回落机制与四档完全一致：`UserExtraRelayAllowed` 每次实时判「启用 && 未过期 && 未用尽 && mask&16」，失效即 false。**权限收口在 `SourceRouteAllowed` 内部自动解析 relay**（按 userID 查等级+额度），因此 10+ 个既有调用点（选源/备源/冷却扫描/模型列表/族名解析）无需改签名就同时生效，避免「有的接口能用反代、有的不能」。Client 上必须区分 `RelayAllowed`（含额度授予）与 `RelayOwned`（密钥类型6/全权限5/等级>=4）：**记账只对 RelayOwned=false 的调用扣额度**，否则老用户调反代会被无故扣掉赠送额度。`UsedExtraTier` 对反代源原先是直接 return false，导致额度永远用不尽、永不回落 = 永久白送，已修。用户端 `can_relay` 与建密钥门槛从硬编码 `level>=4` 改为 `UserRelayAllowed`。
- **依据**：vrelay 系列端到端验证：无额度 false → 有额度 true → 用尽 false 全部通过；12 个单元测试含 3 个反代专项
- **文件**：internal/app/grantbridge.go
- **文件**：internal/app/auth.go
- **文件**：internal/app/sources.go
- **文件**：internal/httpsrv/adminusergrant.go
- **文件**：static/js/admin-user-grant.js
- **更新**：2026-11-23

## 静态资源缓存策略
- **结论**：静态资源统一由 internal/httpsrv/static.go 的 staticHandler 输出，已设 Cache-Control: no-cache（配合 Last-Modified 走 304 协商）：未修改返回 304、修改后立刻拿到新内容。此前完全不发缓存头导致浏览器启发式缓存数天，是「改了前端但用户看不到」的根因（已踩坑三次）。项目引用处普遍无版本号参数，因此不做长缓存。
- **文件**：internal/httpsrv/static.go
- **更新**：2026-11-23

## 首页内容拆分到 pricing.html
- **结论**：公开页 /pricing.html 承载支持模型、价格（含峰谷）、特性、FAQ 四块；首页只留 Hero、数据条、接入方式。新页必须同步加入 selfuse.go 的 selfUseHiddenPages（自用模式下返 404），否则绕过首页替代版直接访问该页会泄露完整费率。自用模式对内网 IP 自动绕过（SelfUseBypassActive），本机测试看不到隐藏效果，需伪造 X-Real-IP 公网地址验证。
- **文件**：pricing.html
- **文件**：index.html
- **文件**：internal/app/selfuse.go
- **更新**：2026-11-23

## 额外额度必须优先消耗（额度优先选源，2026-11-24 修复）
- **结论**：**额外额度（user_extra_grants）必须「优先消耗」，不能只是叠加档位**。原实现有三个反向点：①选源排序是「免费→速度→priority→id」，完全不看额度，导致免费档有同名模型时永远选免费档；②family 模式同名跨档明确取**最小档位**；③`UsedExtraTier` 只在「源档位超出 BaseTierMask」时才算用到额度。结果：免费用户持高级额度调同名模型时，额度一个 token 都不消耗、响应头 `X-Extra-Grant-Used: 0`，用户体感「它根本没用我的赠送额度」。修法：新增 `Client.ExtraOnlyTierMask()`（= `EffectiveTierMask &^ BaseTierMask`，天然含回落语义），`SelectCtx.ExtraTierMask` 贯穿 6 处选源调用点，`SourceCandidatesSort` 把额度解锁档位排最前，`SelectFamilyModel` 有额度时取**最高**额度档、无额度时才取最小档。额度用尽后 ExtraOnlyTierMask=0 → 排序与取档自动回落，无需补偿逻辑。`UsedExtraTier` 改用 ExtraOnlyTierMask 而非 `c.TierMask`，否则额度用尽后密钥仍勾着高档会「花完了还在扣额度」。反代档(tier=4)不参与位掩码排序。测试见 TestGrantsExtraTierWithExtraOnlyMask。
- **依据**：用户反馈「有赠送额度时却优先请求本来的额度，体验极差」，读码定位到选源排序/取档/记账三处口径反向，已修复并测试
- **文件**：internal/app/auth.go
- **文件**：internal/app/sources.go
- **文件**：internal/app/selector.go
- **文件**：internal/app/resolve.go
- **文件**：internal/app/grantbridge.go
- **更新**：2026-11-24

## 看板精简口径（用户端与管理端分工，2026-11-24）
- **结论**：**管理端看板与用户端概览的信息密度必须反向设计**——管理端要「一屏看全站」，用户端要「一屏看自己那几件事」，把管理端的拆解维度搬到用户端只会变成噪音。定案口径：①用户端「今日总 Token」卡片**只显示总数**，分项挪到命中率卡片（三项：命中/未命中/输出，短标签不带「输入·」前缀，靠 `.dx-kpi-f` 的 flex-wrap 换行）；②用户端趋势图**只画一条总 Token 线**，用 legend 追加一行说明文字（MiniChart 不支持图内注释，说明放 legend 是唯一不侵入图表库的位置）；③管理端「总 Token」卡片主数字=今日、脚注=全站累积（`tokens_all` 优先读 `usage_totals`，为 0 时回退 `SUM(usage_daily)`）；④管理端趋势图 Token 维度排第一、请求数第二，Token 只画一条总 Token 线，悬停时用 `extraTip` 回调追加「用户 · 模型 → token」明细；⑤**删除**管理端「今日缓存命中率」KPI 卡片（命中率要具体到每个账户才有意义，放在全站看板只会臃肿）与用户端整个「Token 用量」页（柱形图与概览趋势图重复）。
- **依据**：用户 2026-11-24 明确 8 条要求，逐条实现并端到端验证
- **文件**：static/js/user-overview.js
- **文件**：static/js/admin-dashboard.js
- **文件**：static/js/chart.js
- **文件**：internal/httpsrv/admindashroute.go
- **文件**：internal/httpsrv/userapi.go
- **更新**：2026-11-24

## MiniChart.area 的 extraTip 回调（悬停附加明细）
- **结论**：`MiniChart.area` 的提示卡只由 `series` 生成（一条线一个数值），**装不下「用户×模型」这类二维明细**。为此新增可选 `o.extraTip(idx)` 回调：调用方按当前索引返回一段 HTML，追加在系列数值之后。要点：①调用方**必须自己转义**（用户名/模型名来自数据库与请求参数，属不可信内容，直接拼 innerHTML = 存储型 XSS）；②提示卡 max-width 从 260px 放宽到 300px 以容纳明细；③明细样式用 `.mc-tip-sep / .mc-tip-hd / .mc-tip-x`，与系列行 `.mc-tip-r` 区分。
- **依据**：需求「悬停展现每个用户调用的哪个模型产生了多少总 token」，series 表达不了
- **文件**：static/js/chart.js
- **文件**：static/css/dashboard-chart.css
- **文件**：static/js/admin-dashboard.js
- **更新**：2026-11-24

## usage_daily_model 必须存 token（不只是次数）
- **结论**：`usage_daily_model` 原本只有调用次数 `n`，**无法回答「某用户某模型产生了多少 token」**。2026-11-24 补 `prompt_tokens / completion_tokens / cached_tokens` 三列（迁移版本 2026112404）。分钟桶字段用后缀区分指标：`m:<模型名>` = 次数、`m:<模型名>:pt/ct/cache` = 三种 token；解析时**只认结尾这三个精确后缀**，模型名本身可含冒号（如 ollama 的 `llama3:8b`）不会被误切。老库升级靠 schemaMigrations 加列 + `UsageDailyBackfill` 回填（回填用覆盖式 UPSERT `=` 而非 `+=`，重复执行不翻倍）。注意：回填只能补齐「模型表已有行」的 token；今日仍在实时累加的部分与明细存在小幅差异（分钟桶未刷完），属预期。
- **依据**：端到端验证：回填后模型表与明细表逐日核对，历史日完全一致；今日差额来自未刷完的分钟桶
- **文件**：internal/app/migrate.go
- **文件**：internal/app/usagedaily.go
- **文件**：internal/httpsrv/admindashboard.go
- **更新**：2026-11-24

## 删除页面必须清理的 5 个位置
- **结论**：删一个用户端页面（例如已经下线的 Token 用量页）不止删 HTML，**必须同时清理 5 处**，漏一处就留死链或死代码：①页面 HTML；②其专属 JS（`static/js/user-tokens*.js`）；③`static/js/sidebar-data.js` 的 nav 菜单项与 `SELFUSE_HIDDEN` 清单（自用模式隐藏表）；④`internal/app/selfuse.go` 的 `selfUseHiddenPages`；⑤后端对应 `route=` 分支 + `userRoutes` / `userReadOnlyRoutes` 登记。验证：删后 `curl` 该页与 JS 应 404，请求旧路由应返回「未知接口」。
- **依据**：2026-11-24 删除 Token 用量页，逐处清理并 curl 验证
- **文件**：static/js/sidebar-data.js
- **文件**：internal/app/selfuse.go
- **文件**：internal/httpsrv/userapi.go
- **更新**：2026-11-24

## 用户端概览新增三块（余额预警/模型排行/最近调用）
- **结论**：用户端概览原先只有「今日汇总 + 趋势图」，功能过少。2026-11-24 新增：①**余额预警条**——按近 7 天日均消费推算「还能用几天」，`days_left < 0`（无消费记录）或 `>= 14`（余额充足）时不渲染，避免变成常驻噪音，`<= 3` 转红色告警；②**我最常用的模型**——读 `usage_daily_model` 按 **token 降序**（不是次数：次数多但短请求不耗额度）；③**最近调用**——读 `request_logs` 最近 8 条，**必须按 `client_keys.user_id` 过滤**，漏掉就是把全站调用记录泄露给任意用户。三块都先渲染再画趋势图：趋势图接口失败时有 `return`，顺序反了会把新块一起吞掉。
- **依据**：用户 2026-11-24 第7条「用户后台功能太少」，选定加用量预警、调用明细速查、模型用量排行三项（消费结构分析在钱包页已有）
- **文件**：static/js/user-overview.js
- **文件**：internal/httpsrv/userapi.go
- **更新**：2026-11-24

## 公开站版式分工（首页营销 / pricing.html 文档 / 各自 CSS 边界）
- **结论**：pricing.html 是「文档中心」（左目录 Scrollspy + 窄正文），用 docs-layout.css / docs-toc.css / docs-content.css / docs-content-2.css，不再引用 home-sections.css 与营销类（section/sec-head/grid-feat/faq-item/price-table）；index.html 只保留 Hero + 信任带 + 数据条 + 接入示例 + 能力三条 + CTA，用 home-theme.css / home-sections.css / home-sections-pricing.css / home-trust.css；平台特性六宫格由 doc-features.js 一份渲染、两页共用（自用版传 sectionClass:'section'）。改版式的入口是这三组文件的边界，不是往单页里塞样式。
- **依据**：2026-11-25 首页重构：用户反馈「文档页设计得像首页」，根因是 pricing.html 直接复用了首页营销 CSS。
- **文件**：pricing.html
- **文件**：index.html
- **文件**：static/css/docs-layout.css
- **文件**：static/css/docs-toc.css
- **文件**：static/css/docs-content.css
- **文件**：static/css/docs-content-2.css
- **文件**：static/css/home-trust.css
- **文件**：static/js/doc-features.js
- **文件**：static/js/docs-toc.js
- **更新**：2026-11-25

## Scrollspy 必须实时测量（IntersectionObserver entry 是快照）
- **结论**：文档页目录 Scrollspy 不能用 entry.boundingClientRect.top 累积判断：IO 只在状态翻转时回调，entry 的 rect 是那一刻快照，累积使用会拿到过期位置（表现为滚到 FAQ 高亮仍停在 pricing、或跳回首节）。正确做法是 IO 只当触发信号，回调里对全部 section 实时 getBoundingClientRect()；判定取「top 最大且 ≤ 顶栏阈值」的那一节（写成取最小是反的）。
- **依据**：2026-11-25 重构时发现并修复；IntersectionObserver 快照陷阱为通用前端知识。
- **文件**：static/js/docs-toc.js
- **文件**：pricing.html
- **更新**：2026-11-25

## 页面样式错乱先查 CSS 是否加载（本项目两处漏引）
- **结论**：「页面看起来没样式/长得不对」先查 CSS 是否真的被加载，而不是先改样式：本项目实测 pricing.html 只引用了 home-theme.css + home-sections.css，而价格表、FAQ、模型清单的规则分别住在 home-sections-price-table.css / home-sections-faq.css / home-sections-pricing.css —— 那三份从未被该页引用，价格表与 FAQ 一直吃浏览器默认样式。同理自用版首页也漏引 home-sections-pricing.css 与 home-sections-faq.css。核对方法：把页面里用到的 class 与「已加载 CSS 里定义的选择器」做集合差。
- **依据**：2026-11-25 重构时实测：旧 pricing.html 只引 home-theme + home-sections，价格表/FAQ 样式在另两个文件里从未加载。
- **文件**：pricing.html
- **文件**：static/selfuse/index.html
- **文件**：static/css/home-sections-pricing.css
- **更新**：2026-11-25

## 首页 JS 两个已修复缺陷（未定义 grid / renderPipe 无人调用）
- **结论**：公开首页两个既存前端缺陷已在 2026-11-25 重构中修复：①home.js 的 models 请求 catch 里引用了已删除的 grid 变量（模型网格搬走后变量删了但 catch 没删），该请求一旦失败就抛 ReferenceError 把后续逻辑全带崩；②home-selfuse.js 的 renderPipe 定义了却从未被调用，导致自用版 Hero 右侧渠道面板永远停在「加载中」。改首页 JS 时注意这两个点别再退回。
- **依据**：2026-11-25 修复 home.js 与 home-selfuse.js 两处实际缺陷。
- **文件**：static/js/home.js
- **文件**：static/js/home-selfuse.js
- **更新**：2026-11-25

## 仅反代额度被三处逻辑漏掉（ExtraOnlyTierMask / extraOn / 账号粒度）
- **结论**：反代档（tier=4 / 反代协议）不参与位掩码，导致「仅反代额度」被三处逻辑漏掉（2026-11-25 修复）：①Client.ExtraOnlyTierMask 原本只算 EffectiveTierMask&^BaseTierMask，而反代权限走 RelayAllowed 独立通道、不在 EffectiveTierMask 里 → 免费用户持 tier_mask=16 时该值恒为 0；修法：当 RelayAllowed && !RelayOwned 时补 TierRelayBit。②SourceCandidatesSort 的 extraOn 原本把 tier>3 一律排除 → 反代源永远排普通源之后；修法：tier==TierRelay 或 IsRelaySource 时按 TierRelayBit 判定。③额度记账表 user_extra_grants 只有 user_id 粒度，**不记录消耗在哪个反代账号**，查账只能靠 request_logs.source_key_id 反推。
- **依据**：2026-11-25 排查用户反馈「给了反代额度却不优先消耗」定位并修复。
- **文件**：internal/app/auth.go
- **文件**：internal/app/sources_part3.go
- **文件**：internal/app/grantbridge.go
- **文件**：internal/app/tiers.go
- **更新**：2026-11-25

## 调试浮层无原始错误的两处采集缺口
- **结论**：调试浮层「看不到原始错误」不是前端问题，是后端两处从未采集（2026-11-25 修复）：①debugCapture 中间件调用 logRequestError 时 raw 恒传 ""，而前端 debug-overlay-render.js 有 e.raw 分支 → 「原始：」永不显示；修法：传响应体原文（truncRunes 截 4KB）。②recoverPanic 捕获了 stack 却用 `_ = stack` 丢弃，只打 stdout → panic 类错误在浮层里只有「服务器内部错误」；修法：logRequestError 写入 stack（截 4KB），仍不放进响应体。另注意 debug.log 只有调试开关打开且发生 4xx/5xx 才有内容，文件为 0 字节时先查开关（common/config.json 的 debug 字段 / 后台按钮）。
- **依据**：2026-11-25 用户反馈「调试模式内容列表不显示原始错误」，定位到两处采集缺口。
- **文件**：internal/httpsrv/debuglog_part3.go
- **文件**：internal/httpsrv/debug.go
- **文件**：static/js/debug-overlay-render.js
- **更新**：2026-11-25

## 日志自动过期 / 错误来源标记 / 钱包性能优化（2026-11-25）
- **结论**：日志过期与错误来源（2026-11-25 新增）：①自动过期在 internal/app/logretention.go，settings 键 log_retain_days（默认 7）/ balance_log_retain_days（默认 15），调度器 maybePurgeExpiredLogs 用 Redis 日期标记保证每日一次；只删 request_logs 与 balance_logs，**绝不删** usage_daily/usage_totals/user_grant_batches（前者是「清明细后图表仍在」的基础）。越界值回落到默认而非边界值。②request_logs.error_source（upstream/platform/network）由 chat_part2.go 的 classifyErrorSource 判定，判据是 at.HTTP（上游真实状态码）而非对外 code——因为 chatWriteFailure 会把 code<400 改写成 502。502/429 本站和上游都会产生，不区分会导致排查方向反。③钱包性能：BillingPrice 加 2 秒 TTL 缓存（价表仅 32 行，6 处写入点逐个失效易漏故用自然过期）+ BillingSpendPartsTriple 把三次聚合合并为一次 + balance_logs 加 (user_id,type,created_at) 索引。
- **依据**：2026-11-25 实施日志自动过期 + 错误来源标记 + 钱包性能优化。
- **文件**：internal/app/logretention.go
- **文件**：internal/httpsrv/adminsettings-logretention.go
- **文件**：internal/httpsrv/chat_part2.go
- **文件**：internal/app/billing_part2.go
- **文件**：internal/app/billingspendparts.go
- **文件**：static/js/admin-logs-retention.js
- **更新**：2026-11-25

## 用户额外额度改为多批次独立记账（2026-11-25）
- **结论**：额外额度从「一个用户一份」改为「多份、每份独立到期」。表 user_extra_grants（user_id 唯一键）已被 user_extra_grant_batches（user_id 普通索引）取代，老数据由 app.GrantBatchMigrateExtra 幂等搬迁（只搬新表里还没有该用户的记录，避免幽灵额度）。核心类型是 usergrant.GrantSet：Active(now) 过滤出「enabled && 未过期 && 未用尽」并按到期升序排列（= FIFO 扣减顺序，永不过期排最后）；TierMask 取各有效批次的并集；RemainingTokens 是各批剩余之和（任一不限量返回 -1）；Aggregate 产出「虚拟单份」让既有 20+ 处 a.UserGrant(uid) 调用点零改动。扣量 usergrant.Store.AddUsed 按 FIFO 分配到各批次（先到期的先扣，有限量批次扣满后溢出到下一批），不能简单对单行自增。路由：新增 user_grant_add（纯 INSERT 追加），user_grant_save/reset/del 改为必须传 batch_id 才能精确操作某一份，不传则作用于全部；batch_id 一律校验归属防越权。关键不变式：旧批到期只让旧批失效，绝不拖垮新批（TestBatchIndependence 钉死）；一批失效不参与档位并集也不影响其它批（TestUnionNotAllRequired）。
- **文件**：internal/app/usergrant/grantset.go
- **文件**：internal/app/usergrant/store.go
- **文件**：internal/app/usergrant/store_part2.go
- **文件**：internal/app/grantbridge.go
- **文件**：internal/httpsrv/adminusergrant.go
- **文件**：internal/app/migrate_part2.go
- **更新**：2026-11-25

## 弹窗「测试」按钮必须走线上同一管线（2026-11-26 重做）
- **结论**：**弹窗「测试」按钮曾另开影子管线，是「千奇百怪 bug」的根因，已收敛到 attempt 同一出口**。旧实现（internal/app/source_keytest.go 的 TestSourceKey）自己拼 BuildRequest+ForwardOnce，与线上真实转发有 5 处分叉：①绕过 sendAndRepair → 字段兼容/400 降级/思考纠偏全不生效 → 线上能通测试报 400；②没注入 _key_id → WorkBuddy/Kiro/Qoder/Qwen 的 token 续期回写失效；③不抢密钥独占租约 → 与线上并发撞上游限制；④响应只认 choices[0].message.content → Anthropic 的 content[] 与反代恒 SSE 全被判失败；⑤反代路由硬编码 trae_test_account → 其余 6 协议一律回「Trae 凭据不完整」。现统一走 app.TestSourceKey → AttemptOnce → sendAndRepair（source_test_pipeline.go / source_test_attempt.go / credential_check.go / response_normalize.go），非流式归一逻辑从 httpsrv 下沉为 app.NormalizeNonStream 供线上与测试共用。另有三个前端契约缺陷同批修复：普通源传 source_id 而后端读 id（必然 400）、pickModel 用 Math.random 导致同账号两次结论不一致（改固定取第一个启用模型）、结果 appendChild 到 4 列 grid 的第 3 行像没显示。副作用口径：写 request_logs 且 is_admin_test=1、client_key_id=NULL，**不调 BillingCharge（不扣任何用户钱包）**；request_logs.cost 列本就从未被写入，消费权威来源仍是 balance_logs。测试支持未保存配置（前端 SourceModalTestConfig.collect 上传弹窗当前配置，服务端拼内存态源）。
- **文件**：internal/app/source_test_pipeline.go
- **文件**：internal/app/credential_check.go
- **文件**：internal/app/response_normalize.go
- **文件**：internal/httpsrv/admin-source-key-test.go
- **文件**：internal/httpsrv/adminrelay-trae-test.go
- **文件**：static/js/source-modal-account-test.js
- **更新**：2026-11-26

## 反代渠道权限只看 tier，不看协议（2026-11-26 修正）
- **结论**：**反代「协议」不再自动等于反代「档位」，访问权限只由 api_sources.tier 决定**：tier=4 才要求反代密钥/全权限/超级密钥/额度授予；tier=0..3 的反代协议渠道（workbuddy/trae/kiro…）与普通渠道同一套档位规则，弹窗「模型分类」选高级就高级密钥可调。判定收口在 internal/app/sources_part2.go 的 SourceAllowedForRelay（旧实现用 `IsRelaySource(src) || tier==4`，导致反代渠道的分类下拉形同虚设）；sources_part3.go 的 SourceCandidatesSort.extraOn 与 grantbridge.go 的 UsedExtraTier 同步改为只看 tier=4，否则「高级档额度+高级档反代渠道」会被误记成反代额度消费。IsRelaySource 保留但只用于渠道形态归类（列表页分组、账号/积分机制），不再参与权限判定。另：admin-sources-save.go 对 tier 做 0..4 夹紧——tier>4 的源对任何密钥都不可达（KeyMaskAllowsTier 对 >3 恒 false，tier!=4 又进不了反代放行分支），表现为「源启用了但谁都调不到」。
- **依据**：internal/app/sources_part2.go、internal/app/sources_part3.go、internal/app/grantbridge.go、internal/httpsrv/admin-sources-save.go
- **文件**：internal/app/sources_part2.go
- **文件**：internal/app/sources_part3.go
- **文件**：internal/app/grantbridge.go
- **文件**：internal/httpsrv/admin-sources-save.go
- **更新**：2026-11-26

## 日志列表筛选维度与实现结构（2026-11-26 扩展）
- **结论**：**日志筛选扩展为 11 个维度，后端拆成 logCond* 一族、前端拆成独立表单文件**：后端 internal/httpsrv/admin-logs-filters.go 每个函数只造一个 WHERE 片段（logCondModel/Status/SourceKey/Time/StatusCode/ErrorSource/Protocol/Stream/Attempt/Diag），admin-logs-query.go 的 logFilter 只做拼接——空片段直接跳过，所以「乱传参数」表现为条件不生效而不是 500。安全口径：全部参数绑定；枚举走白名单（error_source 限 upstream/platform/network，proto 限小写字母数字连字符，diag 限 trim/identity/any）；时间经 logTimeLiteral 归一成 `YYYY-MM-DD HH:MM:SS` 再落库；状态码支持 429 / 500-599 / 5xx 三种写法。前端 static/js/admin-logs-filter-form.js 用 LogsFilterForm.html/read/queryParts 三段式，admin-logs.js 只调这三处。注意：internal/httpsrv/adminutil.go 已有同名 parseLogTime 返回 Unix 秒，新函数必须叫 logTimeLiteral，重名会编译失败。
- **依据**：internal/httpsrv/admin-logs-filters.go、static/js/admin-logs-filter-form.js
- **文件**：internal/httpsrv/admin-logs-filters.go
- **文件**：internal/httpsrv/admin-logs-query.go
- **文件**：static/js/admin-logs-filter-form.js
- **更新**：2026-11-26

## 源优先级排序链路与 2026-11-26 重排结果
- **结论**：**源优先级已重排（2026-11-26，数据改动不是代码）**：魔塔社区=1、WorkBuddy=2、Trae=3，其余按原 priority,id 顺序顺延 4..19（日日新4 超算中心5 智谱GLM6 NVIDIA NIM7 Claudeflare8 openruter9 Agents10 DeepSeek11 小米MiMo12 谷歌13 麦块14 moss15 AMD16 讯飞17 groq18 b.ai19）。表备份在 /tmp/api_sources_backup_20261126144222.sql。注意 priority 只是排序链路 `SourceCandidatesSort` 的**第四顺位**，前面还有 ①额度解锁档优先 ②免费优先（model_meta.is_free）③速度优先（model_meta.speed_ms，0 视为最慢）。当前 model_meta 全表 is_free=0、speed_ms=0（同一 key 下所有源打平），所以 priority 实际生效；一旦有人给某个源标了「免费」或测了速，它会先于 priority 被选中——调优先级不生效时先查这两个字段。
- **依据**：数据库 api_sources 表当前排序；internal/app/sources_part3.go 排序链路
- **文件**：internal/app/sources_part3.go
- **更新**：2026-11-26

## 用户端额度包展示（grants 路由 + 钱包页卡片）
- **结论**：**用户端「我的额度包」已上线（2026-11-26）**：原先后台只有管理员能看到额外额度批次，用户遇到「高级档突然不能用了」无从判断是耗尽/过期/被收回。现 route=`grants`（只读，登记在 userRoutes + userReadOnlyRoutes）返回 batches（复用管理端 grantBatchesView，剔除 remark）+ base_tiers/extra_tiers/effective_tiers/relay_allowed/server_now。前端 static/js/user-wallet-grants.js 挂在钱包页 #grants-box，不新增菜单项（用户查额度先看钱包）；生效中批次直出、失效批次折叠到 details。关键口径：effective = UserAllowedTierMask(level) | UserExtraTierMask(uid)，额度失效时 extra 变 0 自动回落。**注意**：会话存进程内存（internal/httpsrv/session.go 的 s.data map），无法从外部伪造 cookie 做端到端验证，改动涉及登录态时只能代码层验证或让用户在浏览器实测。
- **依据**：internal/httpsrv/userapi-grants.go、static/js/user-wallet-grants.js、internal/app/usergrant/grantset.go
- **文件**：internal/httpsrv/userapi-grants.go
- **文件**：static/js/user-wallet-grants.js
- **文件**：internal/app/usergrant/grantset.go
- **更新**：2026-11-26

## 用户可建反代渠道 + 越权防护收口（relay-owner.go）
- **结论**：**用户可建自己的反代渠道（2026-11-26），权限由 users.relay_enabled 逐用户开通**：该列早已存在于 schema（注释即「是否允许创建反代类型密钥，管理员逐用户启用」）但此前无任何代码读取，现由 app.UserCanCreateRelaySource 收口判定，后续改付费功能只需改这一个函数。**两个语义别混**：UserRelayAllowed = 能用反代密钥消费；UserCanCreateRelaySource = 能建反代源（托管自己的上游凭据）。**越权防护是本次核心**：原先这些接口一律写 `WHERE id = ? AND user_id IS NULL`（只认全局源，不可能越权也不可能给用户用），开放后必须放宽成「全局源 或 本人源」，统一收口在 internal/httpsrv/relay-owner.go 的 relaySourceFor(sourceID, ownerUID)/relaySourceForUser，ownerUID=0 表示管理端、>0 表示用户端只能碰自己的源；「不存在」与「无权」必须返回同一句「渠道不存在或无权操作」404，否则可枚举他人 source_id。**最危险的坑**：relayCredential / relayCredentialWithKey 在传 source_id 时会解密该源的上游凭据，不改就是「用户传别人 source_id 直接拿到别人账号凭据」；两者已改为可变参数 ownerUID（缺省 0 = 管理端，11 个既有调用点无需改动，漏传只退化为管理端语义而不会变成「谁都能读」）。用户端刻意不开放 relay_checkin_settings / relay_credits_settings（改全局配置）与 trae_test_account（运维成本）。
- **依据**：internal/httpsrv/relay-owner.go、internal/app/grantbridge.go、internal/httpsrv/userapi.go、internal/httpsrv/userapi_part6.go
- **文件**：internal/httpsrv/relay-owner.go
- **文件**：internal/httpsrv/admin-relay-dispatch.go
- **文件**：internal/app/grantbridge.go
- **文件**：internal/httpsrv/userapi_part6.go
- **更新**：2026-11-26

## 反代授权按渠道多选 + 全局源越权修复（2026-11-26）
- **结论**：**反代授权改为按渠道多选（2026-11-26）+ 修复了一处严重越权**。①越权修复：relay-owner.go 的 relaySourceFor 曾对全局源（user_id IS NULL）**无条件 return true**，而所有 handler 都调它（relaySourceForUser 只写在注释里、从未被调用），等于用户端能操作管理员的 Trae/WorkBuddy 全局渠道，且 relayCredential 会解密返回**管理员的上游凭据**。现已改为 `if userID != 0 { return false }`——全局源只有管理端(ownerUID=0)可操作。②按渠道授权：新增 users.relay_protocols（逗号分隔协议 id），app.UserRelayProtocols 三态语义——relay_enabled=0→空；enabled=1+白名单空→**全部协议**（兼容旧数据，不能静默收回）；enabled=1+有白名单→仅白名单（非法协议过滤、去重、大小写归一）。建源校验改用 UserCanCreateRelayProtocol 精确到渠道。**关键一致性**：保存时若白名单为空必须同时把 relay_enabled 置 0，否则「开关开+白名单空」会被解释成全部授权（权限放大而非收回）。app.RelayProtocolList() 与 tiers.go 的 RelayProtocols() 是两份手写清单，必须同集合（有测试守护）。
- **依据**：internal/httpsrv/relay-owner.go、internal/app/grantbridge.go、internal/httpsrv/adminusers.go
- **文件**：internal/httpsrv/relay-owner.go
- **文件**：internal/app/grantbridge.go
- **文件**：internal/httpsrv/adminusers.go
- **更新**：2026-11-26

## 反代渠道账号列显示口径（备注名优先）
- **结论**：「已配置的反代渠道」表里账号列**必须显示管理员填的备注名**（source_keys.note，如「主账号」「备用」），不能显示凭据派生标识（Trae uid / 邮箱前缀 / Key 前 4 位）——后者管理员认不出是哪个号。口径单一来源在 static/js/admin-relay-account-name.js（RelayAccName.display/title/hasNote）：备注名 > 派生标识 > 「—」；同账号多把凭据时主显示第一条备注，全部备注 + 派生标识进 title；明细账号块有备注时把派生标识降为次要信息仍可对照。列表主行（accountCell）与展开明细（accountBlock）必须走同一口径，否则同一个号显示成两个名字。改完要同步 yqapi/sources.html 的 ?v= 版本号。
- **依据**：internal/httpsrv/adminrelaysources.go 的 accounts[] 同时下发 account（派生标识）与 keys[].note（备注名）；渲染层原用 a.account 展示
- **文件**：static/js/admin-relay-account-name.js
- **文件**：static/js/admin-relay-accounts-render.js
- **文件**：yqapi/sources.html
- **更新**：2026-11-26

## 反代账号行额度包显示开关（渠道级两开关）
- **结论**：反代渠道弹窗的「额度包」显示由**渠道级**两个开关控制（不是账号级）：①`api_sources.credits_pkg_show`（是否显示额度包，默认1=开）②`api_sources.credits_pkg_hide_used`（是否隐藏已用完的包，默认1=开，且必须在①打开时才可操作——关①时②置灰禁用但保留勾选值）。两者放在弹窗第3节「账号凭据」标题下，逻辑单一来源 `static/js/source-modal-credit-pkg.js`（html/bind/init/filterPackages）：`source-modal-account-info-sync.js` 渲染 `[data-credit-detail]` 前用 `filterPackages()` **在渲染前过滤**（不是 CSS 隐藏，否则留空白），`remain<=0` 判为用完、`remain` 缺失(null)不算用完。保存链：submit 用 `name="credits_pkg_show"/"credits_pkg_hide_used"` 回传 0/1 → admin-sources-save 仅在 body 带该键时 UPDATE（普通源弹窗无此控件，无条件写会把默认「开」改成「关」）→ admin-sources-list 投影回前端。迁移项拆到 `internal/app/migrate_relaypkg.go`（migrate.go 已近 200 行上限），由 migrate_part3 合并 `schemaMigrationsCore`+`schemaMigrationsRelayPkg` 执行，版本号 2026112604。
- **依据**：source-modal-credit-pkg.js 为单一来源；sync 渲染明细前调用 filterPackages；api_sources 两列经 migrate_relaypkg.go 添加
- **文件**：static/js/source-modal-credit-pkg.js
- **文件**：static/js/source-modal-account-info-sync.js
- **文件**：internal/app/migrate_relaypkg.go
- **文件**：internal/httpsrv/admin-sources-save.go
- **更新**：2026-11-26

## 反代账号积分用完的健康判定与转发跳过
- **结论**：反代账号「积分用完」曾显示「可用」——根因是 health 徽标只看 Redis 冷却键（kcd:/qcd:），而积分耗尽是上游按账号记账的事实，不会自动留冷却键；同时代码里「积分用完就跳过」的 skipNoCredit **从未被赋值**（死字段），转发链路根本不读积分。修复（2026-11-26）：新增 `internal/app/relaycreditrecover.go` 作为「何时恢复」单一来源 `RelayCreditRecover(src, st, now)`，口径按弹窗第5节设置：开自动签到→下次签到时刻，否则→源 quota_reset_hour（默认次日0点）；积分 nil（未知）返回0不判定（否则新渠道全被锁死），恢复点已过返回60秒兜底（返回0会被上层当已恢复）。徽标 `keyHealthOf` 新增 level=`ncredit`「积分已用完」，必须在 relay 分支补完 credit_seconds **之后**才算（顺序错就仍显示可用）；转发 `keySkippable(src, sk)` 新增 ncredit 跳过，且 ncredit 同时累加 skipNoCredit 与 quotaHits（让挂起重试别白等55秒）。前端倒计时单一来源 `admin-relay-recover-text.js`（humanize/usedUpHtml），徽标分档 s/m/h/d 用 part() 拼单位（`(0||'')+'h'` 会拼出「1hm」「2dh」）。
- **依据**：relaycreditrecover.go 为恢复时刻单一来源；keySkippable 新增 ncredit 分支；keyHealthOf 新增 credit_seconds 判定；单元测试 7 例覆盖边界
- **文件**：internal/app/relaycreditrecover.go
- **文件**：internal/app/relaycreditrecover_test.go
- **文件**：internal/httpsrv/adminsourceproject.go
- **文件**：internal/app/failover_keys.go
- **文件**：static/js/admin-relay-recover-text.js
- **更新**：2026-11-26

## 数字输入 step 不匹配导致保存被静默拦截
- **结论**：**数字输入框的 step 必须与「值的语义」匹配，否则原生校验静默拦截整个表单提交**。HTML 规范要求 `type=number` 的值 = min + n*step；写 `step="256"` 而管理员填 50000（50000/256=195.3125）或 `step="1000"` 填 65536，表单即判定 invalid，浏览器**静默阻止 submit**——若该控件还在折叠区/不可聚焦，连「请填写有效值」气泡都弹不出来，控制台只留一句 `An invalid form control with name='' is not focusable`，表现为「保存按钮点了完全没反应、零提示」。凡语义是「任意整数」（token 数、阈值、字符数）一律用 `step="any"`，min/max 保留做范围校验；只有真有步进语义（价格 step=0.01、天数 step=1）才写具体步长。已踩过的三处：`context_budget_chars`、`mi-ctxw-input`（上下文窗口）、`mi-maxout-input`（最大输出）、`quality-warn-tokens`（超限告警阈值）。排查「点保存没反应」时，先看控制台有无 `invalid form control ... not focusable`，再看 `form.checkValidity()`。
- **依据**：model-capability-ui.js 两个 token 输入框 step 改为 any；同坑历史见 context_budget_chars
- **文件**：static/js/model-capability-ui.js
- **文件**：static/js/admin-settings-quality.js
- **文件**：static/js/source-modal-relayentry-frag3.js
- **更新**：2026-11-26

## 反代账号签到状态行的创建与幂等规则
- **结论**：**反代账号签到状态行的创建时机**：`relay_account_state` 行由两处创建——①每分钟一轮的 `RelayCronRun`（`relaycron_part3.go`，判据 `st.Protocol == ""` 即「首次发现」）②保存渠道后主动调 `App.RelayInitAccountStates(sourceID, protocol)`（`internal/app/relayinit.go`）。②是 2026-11-26 为解决「新增账号后要手动点一键签到」加的：只靠 ① 时，保存完立刻打开明细会看到「自动签到未勾选、无下次签到时间」，因为 cron 还没跑到。两处口径必须一致（`checkin_enabled=1` + `RelayScheduleNext(now,"00:00","23:59")` 随机排期）。**幂等铁律**：`RelayInitAccountStates` 遇到已有状态行（`st.Protocol != ""`）只补协议，绝不覆盖 `checkin_enabled` —— 管理员手动关掉的签到不能被一次保存重新打开。`RelayStateDefaults().CheckinEnabled` 已改为 1（未建行时的展示默认值，让前端首次渲染就显示已勾选），但 `relaycron_part3.go` 的入队条件 `CheckinEnabled==1 && NextCheckinAt!=nil` 中 `NextCheckinAt` 才是真正的门闩，故默认值改 1 不会导致误签。协议参数须以库里实际值为准，不能信前端 body（普通源弹窗也发 protocol=openai/anthropic）。
- **依据**：relayinit.go 新增 RelayInitAccountStates；RelayStateDefaults.CheckinEnabled 改 1
- **文件**：internal/app/relayinit.go
- **文件**：internal/app/relaystate.go
- **文件**：internal/app/relaycron_part3.go
- **文件**：internal/httpsrv/admin-sources-save.go
- **更新**：2026-11-26

## 请求日志判读陷阱（Trae 源指标 / upstream_error 语义 / 工具调用计数）
- **结论**：request_logs 有三处会让排查方向跑偏的陷阱，2026-11-27 已全部修复（提交 c929842）：① 此前 Trae 流式路径在 traeConv 分支 `continue`，绕过 collectFrameMetrics/scanChatFrames，导致 protocol_out=trae 的记录 finish_reason 恒 NULL、tool_calls_count 恒 0——判读时不能据此说「Trae 不调工具」，同客户端同模型换源对比（WorkBuddy 正常）才是有效对照；② tool_calls_count 原用 `+= len(calls)` 累加，而 OpenAI 流式 tool_calls 的 arguments 分片下发、每片带相同 index，于是出现 857/6159 这类虚高数字，真实调用数只有 1~2 个，正确语义是 max(index)+1；③ finishLog 原无条件 `ErrorBody: at.Body`，成功时 at.Body 就是正常 chat.completion，于是 payload 文件里 upstream_error 塞满成功响应（实测 36 条解压全是 finish_reason=tool_calls 的正常体），现改为成功写 NULL。结论：看日志时「upstream_error 有值」不等于上游报错（历史数据尤其如此），判断一次请求成败以 status/finish_reason 为准。
- **文件**：internal/app/response_part2.go
- **文件**：internal/app/response_part3.go
- **文件**：internal/httpsrv/chat_part2.go
- **更新**：2026-11-26

## 余额三分（充值/赠送）展示口径与额度互转（2026-11-27）
- **结论**：users.balance 是总余额，granted_balance 是其中赠送部分，充值额 = balance - granted（无独立列）。前端三处必须用 topupOf() 做 clamp ≥0 再显示（admin-users-render.js / admin-user-settings-form.js / admin-user-billing-util.js 各一份，因 render 加载早于 billing-util 不能互相依赖）。额度互转 route=balance_convert（internal/app/balanceconvert.go + balanceconvert_part2.go）：双向 grant_to_topup/topup_to_grant，amount=0 表示全部，超额必须报错不可静默夹上限，只允许转未过期赠送批次，总额 balance 恒定不变，审计写 type=convert 且 amount=0 的流水（方向与金额记 remark）。
- **依据**：实现与实测验证（部分/全额/双向/超额/过期不可转，总额恒不变）
- **文件**：internal/app/balanceconvert.go
- **文件**：internal/app/balanceconvert_part2.go
- **文件**：internal/httpsrv/adminbillingconvert.go
- **文件**：static/js/admin-user-billing-convert.js
- **更新**：2026-11-26

## 资金审计账本 balance_audit_logs（永不清理，2026-11-27）
- **结论**：balance_audit_logs 是资金审计账本，与 balance_logs 分工明确：balance_logs=逐笔流水（含模型调用消费、按 balance_log_retain_days 自动清理）；balance_audit_logs=只记资金事件（checkin/redeem/adjust/convert/grant_expire）、**永不自动清理**、不含消费。核心字段是变动前后各三项余额快照（balance/granted/topup_before 与 _after 共6列），只存变动额不够——排查时要看「这笔之后有多少钱会过期」。写入走 internal/app/auditlog.go 的 AuditWrite/AuditWriteAfter，是旁路（失败只记日志不影响主流程）。接入点4处：CheckinDo、RedeemTry（卡密号存 ref_id，卡密表删了也能搜）、BalanceAdjustPart、BalanceConvert；BalanceAdjust 已改为委托 BalanceAdjustPart 避免绕过审计。历史回填 AuditBackfillFromBalanceLogs 幂等（按 balance_log_id 去重）、必须传原始 created_at，赠送快照只能近似反推故 remark 标「历史回填（赠送快照为近似值）」。管理端查询 route=audit_logs（internal/httpsrv/adminauditlogs.go），前端弹窗 admin-user-billing-audit.js。
- **依据**：实现与实测验证（回填12条历史事件、实时写入各类型快照正确、互转总额恒定）
- **文件**：internal/app/auditschema.go
- **文件**：internal/app/auditlog.go
- **文件**：internal/app/auditbackfill.go
- **文件**：internal/httpsrv/adminauditlogs.go
- **文件**：static/js/admin-user-billing-audit.js
- **更新**：2026-11-26

## 跨档倍率生产对账验证（2026-11-27）
- **结论**：跨档倍率已在生产环境生效并对账验证无误：余额「今日消费」高于「按费率原价估算」不是金额计算 bug，而是用户调用高于自己等级档位的源时按 crossTierFactors（跨1档×1.3 / 跨2档×1.6 / 跨3档×2.0）加价。排查套路：balance_logs 逐笔按 (prompt-cached)×输入价+cached×缓存价+completion×输出价÷1e6 重算基础价，再按源分组对比 charged/base 比值即可还原倍率；比值分组后逐源恒定即计费正确。实例：aaa（初级 level=0）2026-11-27 消费 6.2749 元，原价 4.9898 元，差额全部来自「日日新」源（tier=2，跨 2 档 ×1.6，3.4269/2.1418）；麦块/tokenrouter/AMD 均 tier=0 按原价 ×1.0。注意 request_logs.cost 恒为 0 不落库，真实扣费只在 balance_logs（含 prompt/cached/completion_tokens 可重算）。
- **依据**：生产库逐笔对账：charged/base 比值按源分组恒定（日日新=1.6，其余=1.0），总额 6.274927 与 balance_logs 汇总分毫不差
- **文件**：internal/app/crosstier.go
- **文件**：internal/app/logging_part3.go
- **文件**：internal/app/billing_part2.go
- **更新**：2026-11-27

## 钱包消费去向（按档位拆分 + 跨档加价说明，2026-11-27）
- **结论**：钱包「消费去向」按源档位拆分消费（2026-11-27 新增）：internal/app/billingspendtiers.go 的 SpendTiers 按 TierEffective 归一的档位聚合 balance_logs，返回金额/原价估算/倍率/笔数/是否跨档；倍率必须**按档各自校准**（Amount/Base 每档独立），全局等比缩放会把真实倍率抹平（实测把 1.6 和 1.0 算成 1.27 和 0.80）。源已删除时档位记为 -1「未知档位」而非 tier=0，否则无法归属的消费会伪装成免费档。前端 static/js/user-wallet-spend-tiers.js 渲染「钱花在哪了（今日）」，跨档加价>0 时才提示。同时废弃表 user_extra_grants 正式下线：migrate_part2.go 的 CREATE TABLE IF NOT EXISTS 必须一并删除（只 DROP 表会让它在下次启动复活），GrantBatchMigrateExtra 已删。钱包页已拆成 user-wallet.js(198行)+spend-tiers/checkin/balance-api/redeem 四个独立部件。
- **依据**：实测：aaa 今日高级档 3.426891/原价 2.141807=1.6，初级档 2.848036/原价 2.848038=1.0，跨档加价 1.285084 与退款金额一致
- **文件**：internal/app/billingspendtiers.go
- **文件**：internal/httpsrv/userwallettier.go
- **文件**：static/js/user-wallet-spend-tiers.js
- **文件**：internal/app/migrate_part2.go
- **更新**：2026-11-27

## Trae 零 token 根因：context_window 取错（max vs dev）
- **结论**：Trae 零 token 请求根因（2026-11-27 定位并修）：上游 context_window_tokens 返回 {dev:256000, max:1000000}，代码原取 max 填进 model_meta.context_window → 预算模块判定 56 万字符安全 → 原样发给上游 → 上游 400~800ms 返回 status 200 空流、不发 token_usage 事件 → prompt_tokens/completion_tokens 双 0（BillingCharge 见 cost<=0 直接 return，不计费也看不出失败）。真实可用上限是 dev=256000（当日 188 条按字符分档：<10万 0%失败、30-40万 50%、>50万 52.5%，分界正好在 25.6 万）。修复三处：①traeContextWindow 改取 dev；②DB 里 9 条 model_meta.context_window 1000000→256000；③api_sources id=66 配 context_budget_chars=1200000（TraeTrimMessages 的 budgetChars<=0 时完全不裁剪，之前是 0 所以这个为 Trae 定制的截断功能从未生效）、token_chars_ratio=1.75、context_mode=1。注意 messageChars 用 len(s) 算**字节**不是字符，中文 3 字节/字，配预算值必须按字节。另新增 response_state=zero_usage 状态（成功有内容但 token 全 0），此前只能落 ok 与正常请求无法区分；该列还受 settings.response_integrity 开关控制（默认 0 不写，已置 1）。param_profile 记录的是归一后 OpenAI 形状参数，私有协议源（trae/qoder）转换后上游并无 max_tokens/thinking，看到 maxtok 别误判为编造。
- **依据**：实测：188条Trae请求中38条零token；>50万字符失败率52.5%，分界落在dev=256000；真实字符/token比稳定1.75
- **文件**：internal/app/trae_rates_part2.go
- **文件**：internal/app/trae_part4.go
- **文件**：internal/app/trae_part5.go
- **文件**：internal/app/response_state.go
- **文件**：internal/app/param_profile.go
- **更新**：2026-11-27

## Trae 槽位选择与复读伪成功（2026-11-27 二次修正）
- **结论**：Trae 默认槽位必须是 solo_agent，不是 chat_v3：chat_v3 会把请求里最后一条 user 消息当待续写文本复读（HTTP 200 + 大量 output 事件 + 不发 token_usage + 正文 9.8 万字重复），靠状态码完全看不出问题。判定槽位可用不能只看「有 token 流」，必须看正文是否在干活。已新增 trae_echo.go 做复读检测（echoed_user_message），口径是回复里重复「最后一条 user 前 48 字符」3 次以上。
- **依据**：18:40 用真实凭据直连上游对照实测：solo_agent 1.8s 返回 tool_calls；chat_v3 11.6s 复读注入文本，连测三次稳定复现。提交 9de243c。
- **文件**：internal/app/traevault_part2.go
- **文件**：internal/app/trae_echo.go
- **文件**：internal/app/response_state.go
- **更新**：2026-11-27

## Trae 签到 9074 的真实语义与设备号口径
- **结论**：Trae 签到 9074 的真实含义是「这个设备号今天已经用过」，不是上游排队。规则：设备号必须是 16 位纯数字（32 位十六进制回 9004），一个号一天只能签一次，换全新号立刻 code:0。所以 9074/9095 时应**换新号重试并把新号写回设备覆盖档**（一个账号一个设备号），而不是原地等待。这也解释了「新账号能签、老账号签不了」：老账号的号当天已用掉。三个易踩的坑：① traeDeviceID 原来用 userId 查覆盖档，而多数凭据 userId 为空，导致覆盖档永远读不到，必须支持传 account_key；② traeDigitsFromHex 会对已是 16 位数字的覆盖值二次哈希，写回白写，需先判形状直接用；③ RelayAccountCheckin 对 TraeCheckin 做了二次状态映射，第二遍 case 写 already-claimed/disabled 匹配不上第一遍产出的 already/unsupported，全部落 default→failed，表现为「今天已签到却显示签到失败」。业务码须分开报：9074/9095 换号、1001 重导凭据、9004 号形状不对。
- **依据**：2026-11-27 实测：同一账号全新 16 位数字号 A/B/C 三次全 code:0 success，再用号 A 回 9074；32 位十六进制形状回 9004（早先误判「换号无效」就是用了这个形状）。提交 20f194c（初版误判）→ 64d61f9（换号+写回+修三个缺陷）。
- **文件**：internal/app/trae_checkin_device.go
- **文件**：internal/app/trae_account.go
- **更新**：2026-11-27

## 签到失败的指数退避（对齐官方插件）
- **结论**：签到退避必须与插件 4.19.3 逐字对齐：step = min(1800, 30 * 2^min(failures,6)) 秒，即 60→120→240→480→960→1800 秒封顶（首次失败是 60 秒不是 30 秒；写成 30*2^(n-1) 会整体差一档），另叠加 0~20% 正向抖动（RETRY_SPREAD_RATIO=0.2，只加不减以免退避变热循环），MaxShift=6。本项目原为固定 1800 秒，导致 9074「没抢到名额」这类几分钟内就恢复的情况白等到名额被抢完。已用 relay_account_state.checkin_failures 记连败次数（成功即清零）。插件 tick 为每 30 秒一次。4.19.3 的「9074 换号重试按轮次换新」不移植：该路径由 busyRetry 驱动，仅在 perAccountCheckinDevice=true 时注入，而该开关默认 false 与本站一致；且本站实测签到设备号必须用聊天路径那个号，换陌生号只会把 9074 变成 9004。
- **依据**：插件 4.19.3 源码：foldCheckin 的 step=min(1800,30000*2**min(failures,6))（毫秒，60s 起）、RETRY_SPREAD_RATIO=0.2、tick 每 3e4 毫秒、checkinRetryDeviceIdOf 加 round 盐但由 busyRetry 驱动而 busyRetry 仅在 perAccountCheckinDevice=true 时注入（默认 false）。提交 c156d05（初版，口径差一档）→ be78248（校正为 60s 起 + 抖动）。
- **文件**：internal/app/relayschedule.go
- **文件**：internal/app/relaycron_part3.go
- **文件**：internal/app/relaystate_part2.go
- **更新**：2026-11-27

## 签到不执行的根因：cron 选源按 status 过滤
- **结论**：签到「不重试、文案不更新」的根因是 cron 选源 SQL 带了 `status = 1`：源停用后整批账号从不进入签到队列，所以 next_checkin_at 不推进、checkin_failures 恒为 0、界面永远显示上一次失败。判别方法：看 credits_at 是否也停滞（积分刷新与签到同在 RelayCronRun，一起停即证明任务没跑）。已改为选源不过滤 status（只保留 user_id IS NULL + 协议白名单），停用源仅跳过积分刷新、签到照做——status 是流量开关，签到是收益动作，必须解耦。前端此前丢弃了服务端下发的 next_at/message，现补显示「已连续失败 N 次 + 下次自动签到 HH:MM + 上游原话」。
- **依据**：实测：api_sources id=66（Trae）status=0，cron 选源 SQL 带 status=1 导致整批 Trae 账号从未入队；next_checkin_at 过期两小时未推进、credits_at 停在 19:36（TTL 5 分钟）、checkin_failures 恒 0。修复提交 de7c1bb：选源去掉 status 过滤，停用源只跳过积分刷新、签到照做；前端补齐 next_at/message/failures 显示。
- **文件**：internal/app/relaycron_part3.go
- **文件**：internal/httpsrv/adminrelaysources_part2.go
- **文件**：static/js/source-modal-account-device-checkin.js
- **更新**：2026-11-27

## 上游错误码与对外错误契约
- **结论**：上游业务码经 app.UpstreamCodeOf 取原值、NormalizeUpstreamCode 归一成固定对外码；客户端 error.type 由 httpsrv.errcodeTable 单一登记表派生（upstreamFailType 优先归一码，否则 errorTypeForStatus 按状态码）；流式错误只能走流内事件帧（responses/anthropic 必须有顶层 type:error），并须显式 bag.State(RespErrEnvelope)，否则会因 at.OK=true 落成 ok 被当成功扣费。
- **依据**：2026-11-28 改造：此前 outcome.ErrMsg 全仓无人读取，流式上游报错被当成功扣费；错误码文档与实际返回长期漂移。
- **文件**：internal/app/upstream_code.go
- **文件**：internal/app/upstream_code_norm.go
- **文件**：internal/httpsrv/errcodes.go
- **文件**：internal/httpsrv/streamfail.go
- **文件**：internal/httpsrv/errorwrite.go
- **文件**：internal/httpsrv/anthropicfail.go
- **更新**：2026-11-28

## 弹窗关闭语义：用 onClose 回调，不要给 close.root 挂 click
- **结论**：App.modal 返回的 close.root 是**遮罩层**，弹窗内容全是它的子节点，点弹窗内部任何位置事件都会冒泡到遮罩层。因此不能用 close.root 的 click 事件判断「弹窗是否关闭」——2026-11-28 设置页据此把卡片节点搬回隐藏仓库，导致点一下输入框弹窗就变白板。关闭语义改由 App.modal(html, backdropClose, onClose) 的 onClose 回调表达（点遮罩/点×/点[data-close] 三条路径都触发，且幂等只触发一次）。
- **依据**：2026-11-28 修复系统设置弹窗变白板；弹层实现已从 common.js 拆到 common-modal.js，24 个页面均已在其后加载该文件。
- **文件**：static/js/common-modal.js
- **文件**：static/js/common.js
- **文件**：static/js/admin-settings-layout.js
- **更新**：2026-11-28

## Trae 思考不生效：网关已正确下发，是上游不产出 reasoning_content
- **结论**：Trae 源「开了思考却没思考」不是网关 bug。实测（2026-11-29，直连 trae-api-cn.mchost.guru）：请求体里 custom_model.reasoning_effort_level 已正确写入 high/extra_high，function=solo_agent；但上游返回的 SSE 中 reasoning_content 片段恒为 0，且传档位与不传档位的响应完全一致。四个模型（DeepSeek-V4-Flash / DeepSeek-V4-Pro / glm-5.3 / kimi-k3）全部零思考产出。chat_v3 槽位同样零思考且会复读正文，不可用。effort_json 的 support_thinking/options 只是「上游接受哪些档位值」的能力声明，不代表上游真的产出思考内容。排查这类问题必须先看 request_logs.parameter_profile（本例为 effort:high 证明网关侧正确），再看上游真实响应，不要先改网关。
- **依据**：2026-11-29 排查用户报障「Trae 有思考字段但没进思考模式」。逐层验证：parameter_profile=effort:high → payload 落盘 custom_model.reasoning_effort_level=high → 直连上游多模型多档位对照，结论为上游不产出。
- **文件**：internal/app/trae_part4.go
- **文件**：internal/app/trae_part2.go
- **文件**：internal/app/trae_stream_part2.go
- **文件**：internal/app/relay_effort_normalize.go
- **文件**：internal/app/prepare_part3.go
- **更新**：2026-11-29

## 限流时挂起等待而非立即 429（2026-12-01 修复）
- **结论**：会话粘性锁定账号撞 429 时，不再立即返回 429，而是在 SourceKeyRetryMax 预算内挂起等到最早恢复的密钥。三处必须同时成立：① prepareKeyCandidates 对「限流冷却中」的绑定账号不锁定（否则候选只剩一把冷却的 key→tried=0）；② finishRoundNoTried 只把「额度耗尽/积分用完」当不可等待终态；③ retryDeadlineFor 的预算判定必须与会话锁定一致——锁定时不切备源，预算不得置 0。生产实证 request_logs 76606–76610：attempt_count=0 而源内 11 个账号有 10 个健康。
- **依据**：request_logs 76606-76610（2026-12-01 20:25:41）attempt_count=0；外层无 WriteTimeout、nginx proxy_read_timeout 86400s 故挂起不断连
- **文件**：internal/app/failover_nokey_wait.go
- **文件**：internal/app/failover_keys.go
- **文件**：internal/app/failover_round.go
- **文件**：internal/app/failover_part2.go
- **更新**：2026-12-01

## 会话指纹必须在选源与转发两阶段共用同一份（2026-12-01 修复）
- **结论**：转发阶段不得用 upBody 重算会话指纹。upBody 经上下文裁剪后 messages 与原始请求不同，而内容指纹取「system+首条 user」，被裁掉就变成另一个值→读不到选源阶段刚写的绑定→重新洗牌换账号并把新绑定写到另一个指纹键下（表现为「切源再切回来会话数据错乱」）。正确做法：httpsrv 层用原始 body 调 SessionIdentityOf 算一次，chat 与 anthropic 两条端点都透传给 ProxyWithFailover/Raw。
- **依据**：近 2 天 trim_applied=1：源 66 共 43 次、源 299 共 147 次、源 79 共 1 次；客户端密钥 76 的 trim_accept=1
- **文件**：internal/app/failover_bindctx.go
- **文件**：internal/httpsrv/chat_select.go
- **文件**：internal/httpsrv/chat.go
- **更新**：2026-12-01

## 会话绑定从按源改成全局（2026-11-30）
- **结论**：会话绑定键已从 sess:{clientKeyID}:{sourceID}:{fingerprint} 改成 session_route:{clientKeyID}:{fingerprint}：源 ID 从键里挪到值里，与 keyID 组成原子组合。旧设计把 sourceID 掺在键上，导致「换源=换键=读不到原绑定」——管理员调整渠道 priority 或新增更高优先级的渠道，已绑定会话就会迁移到别的渠道，违背「同一有效会话必须持续使用首次成功建立的 channel+account 组合」这条产品规则。旧键只读不写，由 SessionRouteGet 兼容：一条有效则迁移、多条同源取消息数最大、多条不同源返回 LegacyConflict 不猜（TTL 1800s 自然过期，兼容层可在上线满 48 小时后移除）。改绑定时必须先看 sessionroute.go 的 SessionRoute 结构（Generation 用于 CAS，LastModel 仅审计不作绑定条件），不要只看 sessionbind.go 的旧函数名。
- **依据**：2026-11-30 审计确认渠道排序会打断已绑定会话；新键保证渠道层排序只影响新会话
- **文件**：internal/app/sessionroute.go
- **文件**：internal/app/sessionroute_commit.go
- **文件**：internal/app/sessionroute_legacy.go
- **文件**：internal/app/sessionbind.go
- **更新**：2026-12-01

## 路由表驱动：新增接口只加一行（2026-11-30）
- **结论**：管理端与用户端路由已合并为单张表：adminHandlers（adminapi_handlers.go 31 条 + _part2 124 条，registerAdminRoutes 在 init 合并，重名/空处理器直接 panic）与 userHandlers（userapi_handlers.go L46，init 校验 h 非空）。表项同时承载存在性/分发去向/只读 ro/免登录 pub，用 type alias 让 method expression 直接赋值。改造前「存在性」与「分发」分属两张表、靠人工同步，漏登不编译报错只让线上接口静默 404/503——真实事故：key_limit_update（用户端漏登 switch，保存密钥偏好必失败）、user_set_relay_enabled / key_compat_set / trae_login_complete（管理端漏登，前端在调后端 404）、以及一次分表未合并导致管理端 123 条路由全部 404。新增接口只在对应表加一行，没有第二处要登记；写回旧的「在 adminRoutes map 里登记 + 在 switch 里加 case」三步法就是退回事故。
- **依据**：2026-11-30 用脚本比对两表差集查出的线上已坏路由；当前管理端 155 条、用户端 62 条
- **文件**：internal/httpsrv/adminapi_handlers.go
- **文件**：internal/httpsrv/adminapi_handlers_part2.go
- **文件**：internal/httpsrv/userapi_handlers.go
- **文件**：internal/httpsrv/userapi_handlerfns.go
- **更新**：2026-12-01

## 上下文超限处置只看 context_trim_accept（2026-11-29 解耦）
- **结论**：超限是「拒绝」还是「裁剪放行」只看 settings.context_trim_accept（默认 0=拒绝），与 context_guard_mode 完全无关——guard_mode 现在只决定预算怎么算（保护模式=窗口 60%）。此前写成「平衡/保护模式直接放行裁剪」，等于让开关不参与判定：用户历史被静默砍掉还照常扣费。判定顺序：密钥级 trim_accept 显式设了就以密钥为准，否则看全局。窗口未知时仍然放行（不知道上限就无从判断，拒绝等于一刀切掉所有未配窗口的渠道）。裁剪算法不是「按 user+assistant 成对删除」，而是 TraeTrimMessages 的保头保尾：保留首条 system、其余从尾部往前保留到预算、始终保留最新一条（否则当前问题被裁掉，表现为答非所问）。新增质量开关要同时登记 quality.go 的 QualityDefaults() 与 adminsettings.go 的 qualitySpec 表（不在 spec 里的键后台根本改不了）。
- **依据**：线上实测 request_logs 65037：prompt_chars 494037 / prompt_tokens 214005 → 1.97 字符/token，故 CJK 系数取 0.6 而非 1.0
- **文件**：internal/app/contextaccept.go
- **文件**：internal/app/contextmode.go
- **文件**：internal/app/contextbudget.go
- **文件**：internal/app/contexttrim_calc.go
- **文件**：internal/app/trae_part5.go
- **文件**：internal/httpsrv/adminsettings.go
- **更新**：2026-12-01

## 知识库快照被 runtime/.gocache 污染导致漏报变更（2026-12-01）
- **结论**：新的 wiki 图谱服务（/root/wiki-knowledge-graph）在 2026-12-01 22:20 重建快照后，8804 条里 7857 条是 runtime/.gocache 的 Go 编译缓存（ignore.mjs 的 IGNORE_DIRS 不含 runtime/），于是 kb_check_changes 只报 runtime/debug.log 一个变更，把 11-28 之后 51 个 commit、178 个源码文件的真实变更全部吞掉；kb_stats 的 coverage 0.9% 也是被污染的分母（8804 而非真实约 900）。判断知识库是否过期不能只看 kb_check_changes，要用「知识产物最新 mtime vs git log --since 该时间 --name-only」自己算增量集。runtime/ 已在 .gitignore 里但索引器不读 .gitignore，需要时在 ignore.mjs 的 IGNORE_DIRS 补 runtime。
- **依据**：2026-12-01 实测：快照 old 357 条 → new 8804 条，added 8522 中 7857 为 runtime/.gocache；知识产物最新 mtime 为 2026-11-28T13:00
- **文件**：wiki/.meta/file-snapshot.json
- **文件**：wiki/knowledge/zh/_index.yaml
- **更新**：2026-12-01

## 模型变呆的静默缺陷清单(2026-12-02修复)
- **结论**：一组让模型'变呆'的静默缺陷已修复，核心不变式：1)thinking.type只表达开关,强度必须另行叠加reasoning_effort(thinking_render_part2.go的FormThinkingObject分支曾丢effort);2)无能力数据时不得凭猜改用户请求(max_tokens的8192兜底曾静默截断长文,改为返回0保持原值);3)上下文裁剪必须保护所有system消息而非仅首条,且裁后要清理孤儿tool消息(否则上游400);4)思考控制类字段(thinking/preserve_thinking/sem:thinking)绝不能写进1小时预剥离缓存,否则该源1小时内静默降智(两条路径:字段名过滤漏网+sem:前缀漏网);5)备源路径必须透传key.ds_opt(applyThinkingMode签名曾用client*Client导致备源传nil丢思考注入);6)不得静默注入temperature=0.1等无依据参数;7)reasoning_content必须计入上下文预算估算,否则低估导致静默截断;8)思考吃光输出预算致正文为空(空回答)时应改判失败给可操作文案而非返回空。HEAD曾预存CtxTrimAllowed三态失效(全局context_trim_accept开关不生效),恢复-1跟随全局/0拒绝/1接受。
- **依据**：生产实证+子代理审计报告:模型回答明显变笨、空回答、截断、agent规则丢失;git提交749d1db部署PID238439;全量go test通过
- **文件**：internal/app/thinking_render_part2.go
- **文件**：internal/app/maxoutput_clamp.go
- **文件**：internal/app/trae_part5.go
- **文件**：internal/app/responses.go
- **文件**：internal/app/upstream_fields.go
- **文件**：internal/app/attempt_build.go
- **文件**：internal/app/prepare_part3.go
- **文件**：internal/app/contextaccept.go
- **文件**：internal/app/response_empty.go
- **文件**：internal/app/contextbudget.go
- **更新**：2026-12-02

## 复读熔断判据：数连续重复字符数，不数次数（2026-12-02 重写）
- **结论**：复读检测判据从「同一单元重复N次(默认6)」换成「连续重复覆盖的字符总长度(默认300)」。旧判据对短单元过于敏感，实测12个典型输出里8个合法结构被误砍(md表格分隔行|---|---|、分隔线、ASCII边框、连续空行)；新判据下正常输出连续重复恒为0、死循环迅速累积到几百字符，两者无灰色地带，因此不再需要「正文占比」护栏。同时检测从只读 delta.content 改为 content+reasoning_content 双通道独立判定——旧实现思维链一个字都不看，用户实际故障(思维链反复「好，这么做。」烧光预算)完全拦不住。中止时 finish_reason 发 length(三方协议都认的截断)，日志仍记 repetition 以便区分「真到长度上限」与「被网关砍掉」；并向客户端发中文说明帧。Trae 源此前直接 continue 绕过检测，现已接入。
- **依据**：用户 2026-12-02 报告思维区反复输出「好，这么做」直到预算烧光、正文空白；实测旧算法 12 个典型输出 8 个误判；15 个用例回归测试通过
- **文件**：internal/app/repetition_run.go
- **文件**：internal/app/repetition_detect.go
- **文件**：internal/app/repetition_abort.go
- **文件**：internal/app/repetition_trae.go
- **文件**：internal/app/repetition_config.go
- **更新**：2026-12-02

## Responses 协议转换器必须转 tool_calls，否则 agent 只回两三句话就结束（2026-12-05 修复）
- **结论**：responses_stream.go 的 handleDelta 原本只认 delta.content / delta.reasoning_content，把 delta.tool_calls 整段吞掉，/v1/responses 的 agent 客户端拿不到 function_call → 本轮无工具可执行直接收尾；表现为「模型只回两三句话就结束」而网关 200、completion_tokens 正常、finish_reason 可能 stop，服务端完全静默。判据：request_logs.protocol_in=responses 的 key 中招，chat 客户端不受影响。修法：新增 responses_stream_tool.go（按 index 归并分片，产出 function_call 的 added/arguments.delta/arguments.done/output_item.done 并并进 response.completed.output）与 responses_toolitems.go（非流式 message.tool_calls → function_call 项）；工具项 output_index 从 toolBaseIndex=10 起，message 项恒 0，收尾时 msgIdx 必须在追加工具项之前取。
- **依据**：生产实证：key 266（user 22 免费用户）21 条请求全为 protocol_in=responses，日志显示 tool_calls_count>0 但客户端未执行任何工具；修复前 handleDelta 只读 content/reasoning_content（该实现已迁至 responses_stream_part2.go / responses_stream_tool.go）；go build + go test 通过
- **文件**：internal/app/responses_stream.go
- **文件**：internal/app/responses_stream_part2.go
- **文件**：internal/app/responses_stream_tool.go
- **文件**：internal/app/responses_toolitems.go
- **文件**：internal/app/response_part3.go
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

## Token Plan 合计池口径（2026-12-07 反转，2026-12-16 更新数值）：PlanBaseUnit 0.17400 与 PlanBasePrice 0.316 不可混用
- **结论**：Token Plan 2026-12-07 口径反转：24 个在售包改单一合计池（tokens_hit/miss/out 全 0），对比基准改官方峰价。**当前（2026-12-16）两个数不可混用**：PlanBaseUnit=0.17400（额度标定基准，internal/app/planbaseunit.go:63，官方原价 × 95%命中/4.4%未命中/0.6%输出），PlanBasePrice=0.316（EquivalentTokens 的分母，internal/app/usergrant/grant_parts.go:73，92/7/1 口径，旧值 0.2905/0.398 已作废），两者相差约 1.82 倍。合计池扣减必须逐项乘跨模型倍率（planBilledTokens）；锚模型倍率 1/1/1 时退化为 TokenPlanTokens，逐 token 相同。四档包倍率当前为 0.5217/0.6087/0.6522/0.6957（internal/app/planparams_const.go:31-34）。
- **依据**：代码事实：internal/app/planbaseunit.go:63 PlanBaseUnit=0.17400；internal/app/usergrant/grant_parts.go:73 PlanBasePrice=0.316（:171-178 记录旧值 0.398/0.2905 对应 90/8.5/1.5、93/6/1 口径）；billing_uncovered.go 的 planBilledTokens 逐项乘倍率；2026-12-16 按代码复核。
- **文件**：internal/app/planbaseunit.go
- **文件**：internal/app/planparams_const.go
- **文件**：internal/app/usergrant/grant_parts.go
- **文件**：internal/app/billing_uncovered.go
- **更新**：2026-12-07

## response_ms 只到上游响应头，流式慢要看 created_at-recv_at（2026-12-09）
- **结论**：request_logs.response_ms/resp_at 是拿到上游响应头的耗时，不是完整流式回答耗时；2026-12-09 Trae 正常响应头约2秒，但2k–6k token回答平均约51秒、6k以上约116秒。排查“慢”必须同时看完整时长与completion_tokens。超时口径（2026-12-09 最终实现）：流式响应头30秒；流式/非流式总上限均180秒；响应体60秒无新内容断开；非流式不套30秒响应头超时；无响应超时且有其它可用账号时，本次请求额外立即换号一轮（最多一轮），已输出内容后不重发。
- **依据**：生产 request_logs 24小时统计与 internal/app/upstream.go、upstream_part3.go、upstream_part4.go 代码复核。
- **文件**：internal/app/upstream.go
- **文件**：internal/app/upstream_part3.go
- **更新**：2026-12-09

## 库存测试禁止全表快照还原：并发覆盖正式商品数量（2026-12-09 修复）
- **结论**：商品批量库存测试不得直接 UPDATE 全表后按快照还原；并发测试会互相覆盖中间值。2026-12-09 已改为 ProductRestockByIDs / ProductDeductByIDs / ProductStockSumByIDs，只操作 newTestProduct 的临时 id；All 系列仅后台整架使用。事故中 51 个商品数量被改乱、11 个归零，已恢复 49 个 10 份 + 6151/6162/6167 各 9 份，订单与已发额度未动。
- **依据**：binlog 显示多个测试线程同时执行 ProductDeductAll 与全表 stock=N 还原；商品表当前值、订单发货记录与 2026-12-08 备份交叉核对。库存测试 7 项通过，测试前后正式库存合计 517 不变。
- **文件**：internal/app/productstock_bulk.go
- **文件**：internal/app/productstock_bulk_test.go
- **文件**：wiki/knowledge/zh/横切主题/商品系统与库存.md
- **更新**：2026-12-09

## 额度包定价三约束与验证方法
- **结论**：2026-12-11 利润优先定稿（**2026-12-16 数值已重定**）：四档 R=0.5217/0.6087/0.6522/0.6957（=该档按量百分比÷1.15）；约束1要求同额套餐量>本站按量量>官方量，且最低等级跨档买家也要满足；约束2为一半 Q 全部在高峰走官方仍不亏，已无「初级豁免」；约束3全官方仅记录。**当前画像统一为 95%命中/4.4%未命中/0.6%输出**（旧的 92/7/1、97/2.5/0.5、97/2.4/0.6 三套已收敛）；全峰基准 B=0.17400，均衡初/中 0.15138、均衡高/最 0.13050、谷价 0.08700。按当前参数手算 R 下界（O/(2B)）：全峰 0.5004、均衡初/中 0.5752、均衡高/最 0.6672；约束1上界按各档百分比：0.6005/0.7006/0.7506/0.8006。跨档系数仍为 1.0/1.24/1.24/1.24，但**实扣已由档位百分比取代跨档加价**，仅展示与旧校验脚本仍读它。48个在售包按新口径由 MigratePlanBaseUnitV5 重算。
- **依据**：2026-12-16 按 internal/app/planbaseunit.go、planparams_const.go、crosstier.go、logging_part3.go 复核；scripts/plan-margin-check.py 仍为旧常量，更新前不能拿它的输出当现行结论
- **文件**：scripts/plan-margin-check.py
- **文件**：internal/app/planmultiplier_tier.go
- **文件**：internal/app/planbaseunit.go
- **文件**：internal/app/crosstier.go
- **文件**：wiki/knowledge/zh/横切主题/额度包定价三约束.md
- **更新**：2026-12-11

## Trae 可以自动续期：旧版 ExchangeToken 实测有效（2026-12-11 纠正）
- **结论**：Trae token 过期不是死路：`POST {accountBase}/cloudide/api/v3/trae/oauth/ExchangeToken` 用 refreshToken 换新 token 实测对生产账号全部返回 200 并轮换 refreshToken；官方客户端虽已迁到 `/trae/api/v3/oauth/ExchangeToken`（强制 DeviceProof 六段换行签名），但旧版仍有效，故实现顺序为「先旧版→失败再新版」。旧代码读的响应字段 `ExpiredAt` 上游根本不返回，正确字段是 `TokenExpireAt`（毫秒），这是历史凭据 expiresAtMs 恒空、过期判定失效的根因；现在过期判定退一步读 JWT exp。入口收口在 `TraeResolveCredential`（转发/积分/签到/探活/后台全走它），实现见 trae_refresh.go + trae_refresh_contract.go。
- **依据**：2026-12-11 实测：生产库 4 个已过期账号（764/765/766/767）全部续期成功并恢复积分与签到；模拟过期凭据走通自动恢复路径；internal/app/trae_refresh.go、trae_refresh_contract.go、trae_resolve.go 单测覆盖过期判定与刷新令牌轮换。
- **文件**：internal/app/trae_refresh.go
- **文件**：internal/app/trae_refresh_contract.go
- **文件**：internal/app/trae_resolve.go
- **文件**：internal/app/trae.go
- **更新**：2026-12-11

## Trae 账号昵称来源：回调 userInfo + GetUserInfo 旧版路径
- **结论**：Trae 账号昵称有两处来源，按权威性：①扫码回调 `userInfo` 参数（JSON 字符串，经**两层** URL 编码，只解一层得乱码，字段 UserID/ScreenName）；②`POST {accountBase}/cloudide/api/v3/trae/GetUserInfo`（body {ReqSource:"IDE",IDEVersion}、header X-Cloudide-Token），返回 Result.UserID / Result.ScreenName。注意新版路径 `/trae/api/v3/oauth/GetUserInfo` 是 404，只有旧版路径存在。实现见 trae_identity_fill.go；TraeFillIdentity 只在字段为空时写，已有值不动（上传凭据的 userId 更权威）。
- **依据**：2026-12-11 实测：GetUserInfo 对生产账号 823 返回 UserID=1945470076989146、ScreenName 正常；7 个 Trae 账号昵称已全部补齐。
- **文件**：internal/app/trae_identity_fill.go
- **文件**：internal/app/trae_login_callback.go
- **文件**：internal/app/trae_login_poll.go
- **更新**：2026-12-11

## 反代状态行 account_key 迁移：补 userId 后旧 k: 行要合并
- **结论**：relay_account_state 的 account_key 口径是「有 userId 用 userId，否则用 k:<sha256(protocol\0plain)[:24]>」（RelayAccountKey）。存量 Trae 凭据补上 userId 后 account_key 会从 `k:xxx` 变成纯数字，状态行会分裂成两行。迁移办法：按**积分值唯一匹配**建立配对（积分是账号强特征），并核对凭据 deviceId 与状态行 device_machine 一致才敢搬；设备覆盖档必须 **machine 与 session 成对**搬运（relayDeviceOverride 只在两者都非空时生效，只搬 device_seed 无效）。无主的 `k:` 历史行保留不删。迁移前必须 mysqldump 备份 relay_account_state。
- **依据**：2026-12-11 迁移执行：备份 runtime/backup/relay_account_state_20261211_171710.sql；配对依据是积分值唯一匹配 + 凭据 deviceId 与状态行派生值一致；5 组完成迁移，7 个账号状态行无缺失；3 条无主历史行保留未删。
- **文件**：internal/app/relaycron.go
- **文件**：internal/app/relaydevice.go
- **文件**：internal/app/relaystate.go
- **更新**：2026-12-11

## Trae 选模型靠顶层 config_name，不是 model_name（2026-12-11 实测）
- **结论**：Trae 聊天端点选模型靠**顶层 config_name**（逐字等于该 function 目录里的 config_info_list[].config_name，大小写敏感），不是 model_name。只发 model_name 时上游静默忽略它、落到该 function 的默认兜底管线（实测 provider 恒为 ep-20261202171509-c84zk）；model_name 与 config_name 并存会回 4023 model is unknown。正确形态是顶层 `model` + `config_name`（两者同值），custom_model 只是思考档位等附加参数的容器、不负责选模型。模型还必须属于请求的 function 的 roster，否则 4001。
- **依据**：2026-12-11 实测（账号 823，网关 trae-api-cn.mchost.guru）：只发 model_name=DeepSeek-V4-Flash → provider=ep-20261202171509-c84zk；改发顶层 config_name → provider=ali-deepseek-v4-flash；config_name=glm-5 → provider=glm-5；model_name 与 config_name 并存 → 4023 model is unknown。官方插件 prepareSoloBody 发的是 model + config_name，没有 model_name。
- **文件**：internal/app/trae_part4.go
- **文件**：internal/app/trae.go
- **更新**：2026-12-11

## 额度包批次备注缺版本标记（峰时上限从未生效）
- **结论**：2026-12-11 确认的存量缺陷：额度包批次备注（user_extra_grant_batches.remark）从不含版本标记（线上 0 条含「峰谷各半版」/「谷价版」），而 usergrant.PeakCapped 恰恰读批次备注——均衡版「峰时最多用一半」上线以来从未生效过；修复要落在 productdeliver_level.go 的 grantRemarkOf 把版本标记写进批次备注。
- **文件**：internal/app/productdeliver_level.go
- **文件**：internal/app/usergrant/peak_cap.go
- **更新**：2026-12-11

## Qoder 10605 是排队不是凭据失效
- **结论**：Qoder 的 dfmodel 在套餐容量紧张时回 HTTP 200 + 流内 statusCodeValue 403，正文套两层字符串 JSON 里写 code=10605/subCode=RESOURCE_LIMIT/isQueued=true/retryAfterSeconds=30。外层 403 只是网关状态回显，真实语义是「本次没执行、等 N 秒再来」，必须按排队处理（冷却该账号 N 秒 + 对外 429 + Retry-After + error.type=upstream_queued），不能判凭据失效锁源 30 分钟。
- **依据**：request_logs 124499/124500 真实原文；改前只取到外层 403 → 归一为空 → 对外 502 且不冷却/不换号。
- **文件**：internal/app/upstream_queue.go
- **文件**：internal/app/upstream_code.go
- **文件**：internal/httpsrv/queuefail.go
- **更新**：2026-12-13
