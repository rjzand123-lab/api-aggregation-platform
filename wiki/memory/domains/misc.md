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
