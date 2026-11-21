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
- **依据**：internal/httpsrv/debug.go、cmd/aiapigo/main.go、internal/httpsrv/admincore.go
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
- **依据**：2026-11-22 复原事故：修 workbuddy 反代时误凭 docs/SWITCHOVER.md 的过时描述改了 3 个 PHP 文件（workbuddy-upstream/billing/relay-device），后经 ls 目录不存在 + crontab 无 PHP 任务确认属误改并回滚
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
- **结论**：**安装方式（2026-11-22 重做）**：按历史 PHP 思路实现 Web 向导 `/install`：检测安装锁 → 填数据库信息 → 环境检查 → **用临时连接（不带库名）建库** → 建表 → **生成 common/config.php**（不是预置）→ 写 `install/.installed`。未安装时 main.go 只启动「安装向导模式」（不初始化 App，因为此时 config.php 还不存在），装完需重启进程。**「已安装」判定 = 安装锁存在 OR config.php 存在**——后者是兼容 PHP 时代部署（只有 config 没有锁），否则升级重启会误入向导把生产站点挡住。命令行 `-install` 仍保留。DDL 由 gen_schema.py 从生产库生成，禁手写。
- **文件**：internal/install/env.go
- **文件**：internal/install/dbparams.go
- **文件**：internal/install/installserver.go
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
- **文件**：docs/SWITCHOVER.md
- **更新**：2026-11-21
