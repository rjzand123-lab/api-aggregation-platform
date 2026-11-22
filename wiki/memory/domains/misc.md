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
