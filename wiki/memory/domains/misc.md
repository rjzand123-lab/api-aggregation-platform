## 禁止给 common/ 下的 PHP 写功能
- **结论**：**全仓库已无任何 .php 文件**（2026-11-22 删除完毕，回退点 tag `pre-php-removal-20261122`）；改 bug 只改 Go，不要再去找或新建 PHP。docs/ 与 wiki 里任何「xxx.php 负责 yyy」的描述都是历史遗留，判断「谁在跑」要 ls 目录 + 看 crontab + 查 nginx，不能只读 docs。签到由 Go internal/app/relaycron.go 的 RelayCronRun 承担。
- **依据**：2026-11-22 复原事故：修 workbuddy 反代时误凭 docs/SWITCHOVER.md 的过时描述改了 3 个 PHP 文件（workbuddy-upstream/billing/relay-device），后经 ls 目录不存在 + crontab 无 PHP 任务确认属误改并回滚
- **文件**：wiki/memory/PROJECT.md
- **文件**：internal/app/relaycron.go
- **文件**：internal/config/config.go
- **更新**：2026-11-21

## 全新安装（install 包）
- **结论**：**全新安装已支持**：`./bin/aiapigo -install [-install-db] [-admin-user X] [-admin-pass Y] -root <站点根>` 可建库建表+初始化管理员后退出（不启动 HTTP）。DDL 由 internal/install/gen_schema.py 从生产库 SHOW CREATE TABLE 生成到 schema_gen.go，**禁止手写**（实测：手写的 rate_counters 猜成 (id,bucket,window_start,counter)，真实是 (ckey,period,count)）。实测验证：20 张表从零重建后与生产库结构 100% 一致。不建库用户、不写 config.php、不初始化业务数据。已有 install/.migrated 非空时不覆盖（保护 PHP 迁移版本号 46）。
- **文件**：internal/install/install.go
- **文件**：internal/install/schema_gen.go
- **文件**：internal/install/gen_schema.py
- **文件**：cmd/aiapigo/main.go
- **更新**：2026-11-21

## 安装向导（Web）
- **结论**：**安装方式（2026-11-22 重做）**：按历史 PHP 思路实现 Web 向导 `/install`：检测安装锁 → 填数据库信息 → 环境检查 → **用临时连接（不带库名）建库** → 建表 → **生成 common/config.php**（不是预置）→ 写 `install/.installed`。未安装时 main.go 只启动「安装向导模式」（不初始化 App，因为此时 config.php 还不存在），装完需重启进程。**「已安装」判定 = 安装锁存在 OR config.php 存在**——后者是兼容 PHP 时代部署（只有 config 没有锁），否则升级重启会误入向导把生产站点挡住。命令行 `-install` 仍保留。DDL 由 gen_schema.py 从生产库生成，禁手写。
- **文件**：internal/install/env.go
- **文件**：internal/install/dbparams.go
- **文件**：internal/install/installserver.go
- **文件**：internal/httpsrv/installserver.go
- **文件**：static/install.html
- **文件**：cmd/aiapigo/main.go
- **更新**：2026-11-21

## PHP 已全部删除（2026-11-22）
- **结论**：2026-11-22 **PHP 已全部删除，项目成为纯 Go**：全仓库 0 个 .php（原 common/ 192 + proxy/ 5）。删除前先补齐 Go 侧真实缺口（流式协议转换/余额拆分/复读熔断/载荷落盘/质量诊断 5 开关/abilities 索引/配置载体改 JSON），并打了回退 tag `pre-php-removal-20261122`。配置载体改为 common/config.json（标准 JSON），config.Load 仍兼容读旧 config.php 且 JSON 优先，安装向导已改为生成 JSON。**判断「谁在跑」的方法仍然有效：ls 目录 + crontab + nginx，不只看 docs**。迁移纪律：Go 已有等价实现的能力不再重写（否则同一上游跑两套代码无法排查），只补真实缺口再删 PHP。
- **依据**：2026-11-22 执行：find 确认全仓库 .php 计数为 0；go build ./... 通过；纯 Go 二进制在无任何 PHP 文件的环境下启动并完成 DB 结构自检、管理端/静态页/安装检测均正常
- **文件**：internal/config/config.go
- **文件**：internal/install/dbparams.go
- **文件**：README.md
- **文件**：docs/SWITCHOVER.md
- **更新**：2026-11-21

## 调试与错误可见性（2026-11-22 修复）
- **结论**：错误信息可见性有三处断点，已全部修复：①后端 apiErr 只在 5xx 附 debug，但前端 api.js 把 debug 字段整个丢弃 → 现在挂到 Error.debug 并由 AdminCommon.apiErr 用弹窗展示（文件:行号/原因/堆栈）；②网关失败路径 logFailure 从不写 upstream_error，日志页「查看请求载荷」看不到原文 → 已传 at.Body；③log_payload 前端用 GET?&id=N 传参而后端只读 JSON body，logID 恒为 0 → 已兼容 query。另：UpstreamFailHint 的 "tool" 宽泛关键词会把 429 并发满误判成「工具定义不被上游接受」，已改为精确短语优先（model_concurrency_rate_limit / is at capacity 等在前）。
- **依据**：internal/httpsrv/debug.go、internal/httpsrv/chat.go、internal/httpsrv/admincore.go、internal/app/failover.go、static/js/api.js、static/js/admin-common.js
- **文件**：internal/httpsrv/chat.go
- **文件**：internal/httpsrv/admincore.go
- **文件**：internal/app/failover.go
- **文件**：static/js/api.js
- **文件**：static/js/admin-common.js
- **更新**：2026-11-22

## 调试面板形态（顶栏锚定浮层）
- **结论**：调试面板已改为「顶栏按钮 + 锚定浮层」（#dbg-btn / #dbg-pop，position:fixed，点外部或 Esc 收起，非弹窗）。**绝不要再让调试面板参与 .main 的文档流**：旧实现把面板塞进 .main 并把 body 设成 overflow:hidden，导致 .main 内 #app-view / #register-view / 面板三者抢高度，#register-view 无 flex 约束把 #app-view 压成 0 高 → 管理员用户列表整块空白且控制台无任何报错（这类"布局塌陷"型故障调试面板抓不到，因为它不是 JS 异常）。新增顶栏按钮时注意 yqapi/index.html 与 panel.html 没有 .maintop-right，脚本需安全退出。
- **依据**：static/js/debug-overlay.js、static/css/admin-layout-base.css
- **文件**：static/js/debug-overlay.js
- **文件**：static/css/admin-layout-base.css
- **更新**：2026-11-22

## 调试信息安全收敛（身份+路径）
- **结论**：调试详情已做双重收敛：①身份——只有「来自管理端」的响应才附 debug 字段，普通用户触发 5xx 只拿友好文案（实现：handleAdminAPI 入口用 markAdminResponse 把 w 包成 adminMarkWriter，apiErr 用 isAdminWriter 类型断言判断，避免给 248 处 apiErr 调用加参数）；②路径——堆栈里的站点绝对路径由 trimStackPaths 裁成相对路径（internal/httpsrv/xxx.go:120），行号函数名全保留。panic 路径因在最外层中间件拿不到管理端标记，改为堆栈只写日志、响应体始终只给收敛文案。开关：SetDebugAdminOnly(true) 在 main.go 启动时设置。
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

## 上游 400：客户端 tools:null 被透传（2026-11-22 修复）
- **结论**：上游 400「ZodError expected array received null path:["tools"]」的根因：客户端把「没有工具」写成 "tools":null，而 prepare.go 的条件是 `ok && tools != nil`，键存在值为 null 时整段跳过 → null 原样发上游，严格校验的网关（AMD）直接拒。修法两层：①prepare.go 改成只看 `ok`，归一后为 nil 就 delete；②BuildRequest 出口统一 StripNullFields 剔顶层 null（嵌套 null 有语义如 content:null 不动）。验证方法：发带 "tools":null 的请求，400 变 429 即说明 null 已剔除。
- **依据**：线上事故 2026-11-22 AMD 源 400 ZodError + 代码修复
- **文件**：internal/app/prepare.go
- **文件**：internal/app/upstream.go
- **文件**：internal/app/tools_null_test.go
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
- **文件**：internal/app/pricegroup_test.go
- **更新**：2026-11-22
