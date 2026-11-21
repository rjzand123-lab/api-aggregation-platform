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
