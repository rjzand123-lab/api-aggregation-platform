// Trae 客户端身份常量（appId / 构建号 / 默认槽位）。
//
// 从 traevault_part2.go 按职责拆出（该文件加完构建号后 313 行，超 240 死线）。
// 本文件只放「常量与其取值依据」，不含任何逻辑；读取方仍走 traeAppIDFor 等函数。
package app

// traeDefaultAppID 现役 Trae CN IDE 的产品级 App 身份
//
// 取值来自官方客户端 product.json 的 bootConfig.hub.appId（与 agent.appId 同串），
// 实测依据见 DSH 插件 dsh-workbuddy-trae-qoder-connect 的 TRAE_PRODUCTS.cn。
//
// 历史踩坑（2026-11-26）：上一版是 "6e6f6b6d6a6b6f6e"（ASCII "nokmjkon"），
// 上游已注销该 appId 的 TCC 配置，任何请求都回 code 2001
// "failed to get TCC config for appId=...: record not found"，
// 表现为「HTTP 200 但没有任何内容产出」——很容易被误判成账号失效。
//
// 需要覆盖时改 settings.trae_app_id，见 traeAppIDFor。
const traeDefaultAppID = "6eefa01c-1036-4c7e-9ca5-d891f63bfcd8"

// traeDefaultVersionCode 现役 Trae CN 客户端的真实构建号
//
// 取值来自官方客户端 product.json 的 buildId 字段（2026-12-01 实测，
// 对应 appVersion 3.4.25 / tronBuildVersion 2.3.108162）。
//
// ## 为什么这个数字决定了「模型是不是真在干活」（2026-12-01 实测）
//
// 旧值 20250819 是一个随手编的「看起来像日期」的数字。用它发请求时：
//
//	任何模型名（deepseek-flash / deepseek-V3.1 / kimi-k2 …）
//	  → 上游 timing_cost 里的 provider_model_name 恒为 gemini-2.5-flash
//	  → 正文只有 10 个输出事件、reasoning_content 全为 null
//	  → 表现：回答又短又呆、像网页聊天、不思考
//
// 换成真实 buildId 1259727052546 后，同一账号同一个请求：
//
//	provider_model_name = ep-20261027202707-mg4wv（真实模型端点）
//	  → 372~502 个输出事件、reasoning_content 有 212~357 条
//	  → 回答完整、确实在推理
//
// 机制：上游把「版本号不认识」当成过旧客户端，降级到公共兜底通道
// （gemini-2.5-flash），完全不看我们请求里的 model_name。这不是模型不存在，
// 是我们的客户端身份被判成旧的。
//
// 注意：product.json 里同时存在 traeVersionCode=20250325，用它会被拒
// （实测 73ms 直接返回、无内容）。认的是 buildId。
const traeDefaultVersionCode = 1259727052546

// traeLegacyVersionCode 我们曾经写进默认凭据表的假版本号
//
// 它不是任何真实客户端的构建号，只是「看起来像日期」。解析存量凭据时
// 遇到它一律升级成 traeDefaultVersionCode——否则已经落库的账号会一直
// 被上游当成过旧客户端，表现为「Trae 的回答又短又呆」。
const traeLegacyVersionCode = 20250819

// traeDefaultFunction 默认槽位 —— **solo_agent**（2026-11-27 晚二次实测修正）
//
// ## 为什么从 chat_v3 改回 solo_agent
//
// 15:11 的提交 f59bdfe 把默认槽位从 solo_agent 改成 chat_v3，理由是
// solo_agent 会回 4011 限流。那次只验证了「响应里有 token 流」，
// **没验证「token 流的内容是不是真在干活」**。
//
// 18:40 用同一份真实请求（119 个工具定义 + 6 条消息、末尾是注入的时间上下文）
// 直连上游做对照，结果完全相反：
//
//	solo_agent → 1.8s，event:output 返回 tool_calls(skill)，prompt_tokens=22116 ✅
//	chat_v3    → 11.6s，逐字复读最后一条 user 的注入文本，连发 20000 个 output
//	              事件、**不发 token_usage**，正文 9.8 万字全是重复内容 ❌
//
// chat_v3 连测三次全部复读，稳定复现。这不是限流（限流会回 4011 错误帧），
// 是上游把「最后一条 user 消息」当成待续写文本接着往下抄。
//
// 表现就是用户看到的：会话里模型回答变成一长串
// 「Elapsed since the preceding model-visible message: unavailable.」。
const traeDefaultFunction = "solo_work_lite"

// traeChatFunctionFallbacks 可尝试的聊天槽位，按本账号实测可用性排序
//
// **顺序即优先级**，第一个可用的胜出。solo_agent 排首位（实测唯一正常）；
// chat_v3 保留在列表里，便于换账号/上游修复后直接切换验证。
//
// 2026-12-01 补测：solo_work_lite / solo_work_remote 在当前 appId 下回
// 2001 no function config found，未列入。
var traeChatFunctionFallbacks = []string{"solo_work_remote", "solo_work_lite", "solo_agent_remote", "chat_v3", "solo_coder"}
