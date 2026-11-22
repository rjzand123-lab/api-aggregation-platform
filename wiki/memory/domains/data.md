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
- **结论**：2026-11-22 完成 4 批 PHP→Go 等价迁移（新增 11 个 Go 文件 / 约 2485 行 + 19 个测试全绿）：①流式协议转换 internal/app/anthropic_stream_out.go（chat SSE→Anthropic message_start/content_block_delta/message_stop）、responses_stream.go（→response.output_text.delta 等 10 类事件）、stream_frames.go（chat 末帧兜底，接进 PipeStreamProto 并新增 PipeStreamRep）②balance.go（granted_balance 真实拆分 + 过期清零，修掉硬编码 "0.00"）③repetition.go（复读熔断，client_keys.rep_detect 真正生效；单元最小 2 字符，12 字符起才检测）④payload.go（gzip 落盘 + 超 2MB 分段 request_payload_parts + 降级告警 + 保留期清理，修掉 UTF-8 切段丢字节的 bug）⑤quality.go/protocol_validate.go/param_profile.go/response_state.go/model_identity.go（5 个原本「只存不用」的开关真正生效，诊断列贯通到 LogParams.Quality→request_logs 38 列 INSERT）。关键教训：项目里既有 qualityMeta 结构不要另造一套；DB 为 nil 时 ModelCapInt 曾 panic，已加防护按「能力未知」处理。剩余未转：abilities 索引/route_use_abilities、config.php 载体去 PHP、死 PHP 文件清理。
- **依据**：internal/app/{anthropic_stream_out,responses_stream,stream_frames,balance,repetition,payload,quality,protocol_validate,param_profile,response_state,model_identity}.go 及对应 _test.go；go build/go vet 通过，19 个新测试全绿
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
- **文件**：internal/app/logging_test.go
- **更新**：2026-11-22

## abilities 索引展开：models 列是 JSON 数组
- **结论**：api_sources.models 列存的是 JSON 数组文本（如 `["a","b"]`），不是逗号分隔。AbilitiesExpandModels 早期只按逗号/空白切分，把 `["a"` `"b"]` 这些不是模型名的片段写进 abilities 索引，真名反而进不去 → 开 route_use_abilities 时「配了模型却一直 503」。已修为优先按 JSON 解析、失败才退回切分；重建后索引里不应出现含方括号的 model_name。
- **依据**：abilities.go AbilitiesExpandModels 实现与索引实测
- **文件**：internal/app/abilities.go
- **更新**：2026-11-22
