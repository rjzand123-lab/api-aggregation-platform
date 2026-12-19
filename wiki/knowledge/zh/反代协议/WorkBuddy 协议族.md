---
kind: module
name: WorkBuddy 协议族
category: 反代协议
scope:
  - internal/app/workbuddy*.go
source_files:
  - internal/app/workbuddy.go
  - internal/app/workbuddy_gateextras.go
  - internal/app/workbuddy_gatephrase.go
  - internal/app/workbuddy_login.go
  - internal/app/workbuddy_login.go
  - internal/app/workbuddy.go
  - internal/app/workbuddy.go
  - internal/app/workbuddy.go
  - internal/app/workbuddy_effort_alias.go
  - internal/app/workbuddy_probe.go
  - internal/app/workbuddy_busy.go
  - internal/app/workbuddy_tps_probe.go
  - internal/app/workbuddy_probe_effort.go
  - internal/app/workbuddy_probe_effort.go
  - internal/app/workbuddy_probe.go
  - internal/app/workbuddy_probe.go
  - internal/app/workbuddy_probe.go
  - internal/app/workbuddy_refresh.go
  - internal/app/workbuddy_refresh_loop.go
---

# WorkBuddy 协议族

## 一句话

WorkBuddy（腾讯 CodeBuddy / Copilot 系）上游是 **OpenAI 方言** `/v2/chat/completions`、标准 SSE，并且**强制 stream=true**；登录走 `/v2/plugin/auth/*` 的**无状态轮询**（state 由前端持有，服务端不落库），token 刷新与计费域名都跟 chat 不同。

## 请求 / 响应形状（标准 SSE）

- 上游只走 SSE，网关强制 `stream=true`（`workbuddy.go`）。
- 流式是标准 `data:` 帧，可直接走通用转换；与 Trae/Doubao 的私有帧不同。

## 鉴权 / 凭据

- `WorkBuddyCred` 字段：`AccessToken` / `RefreshToken` / `UID` / `Domain` / `EnterpriseID` / `ExpiresAtMs`（`workbuddy.go`）；接受完整 JSON（含 refreshToken 才能自动续期）或裸 accessToken。
- 登录：`POST /v2/plugin/auth/state?platform=CLI` → 扫码/短信 → `GET /v2/plugin/auth/token?state=…` → `GET /v2/plugin/login/account?state=…`；未授权时上游回 `HTTP 200 + {code:11217,"login ing..."}`，不存在的 state 响应完全相同，因此**过期只能由前端倒计时判断**（`workbuddy_login.go`）。
- 刷新：`X-Auth-Refresh-Source: workbuddy`、走 `X-Refresh-Token`、刷新路径**不带 Authorization**、UA 用 CLI 形态 `CLI/2.63.2 CodeBuddy/2.63.2`；照 App bundle 写 `plugin` 会全部刷新失败（`workbuddy_refresh.go`）。回写数据库必须 `KeyEncrypt`，并用 Redis 短锁防多 worker 同时刷新导致 refreshToken 轮换失效。

## 最容易改错的地方

- **计费 / 积分域名与 chat 不同**：国区 chat 走 `copilot.tencent.com`，积分 / 签到走 `www.codebuddy.cn`；把 chat 域名套到计费上会查错域（`workbuddy_probe.go`）。
- 设备身份用本机持久盐派生（`runtime/relay-device.json`），读不到就**整组不发设备头**，绝不现场造临时盐（`workbuddy.go`）。
- 思考档位不声明，只能用**哨兵拒绝法**实测：baseline 必须成功，再发随机哨兵判断是否校验，最后逐档扫描（`workbuddy_probe_effort.go`）。
- 上游认的档位名是 `low/medium/high/**max**`，**没有 xhigh**；本站对外声明四档含 xhigh，出站前必须把 xhigh 换成 max，否则上游静默按默认档处理（思考量比 high 还少，从响应里看不出异常）。换名只在出站做，不动字段形态（`workbuddy_effort_alias.go`）。
- 积分按套餐计：每个套餐的剩余额度必须**逐个 clamp 后再相加**，先加总再 clamp 会让一个异常负值扣掉别家额度（`workbuddy_probe.go`）。
- 积分只算 `CapacityUnit=credits` 的套餐；`CapacityUnit=point` 是云服务资源点，不能用于对话，单独汇总为 `ResourceTotal` / 接口字段 `resource_points`，不计入余额与总额（2026-12-15）。
- 模型目录按请求身份（UA）区分：国区要用插件 PRODUCT_UA（`WorkBuddy/5.8.3 WorkBuddy/5.8.3 CLI/2.161.0`）读 `/v3/config`，才拿得到含 `deepseek-v4.1-flash` 等模型的完整目录；桌面 UA 那份缺 v4.1（2026-12-19 实测 41 条 vs 66 条）。
- 目录模型要按插件 `selectCliModels` 过滤：只展示 `agents` 中 `cli` 清单里的模型，去掉路由模型 `auto` / `default-model`，并跳过 `disabled` 或没有输入/输出上限的条目；否则一堆实验/内部模型会全部列出来（`workbuddy_probe.go`）。
- 模型目录同时带回促销/档位标记（上游 `modelPromotions` / `modelTiers`，挂到 `promos`）与当前负载（`/v2/chat/busy`，`busy_level`，见 `workbuddy_busy.go`）；负载查询失败不阻塞目录返回。
- 渠道提示词拦截（11-128）是另一层，见《WorkBuddy 渠道校验拦截》。

## 关联

- 渠道校验拦截与提示词指纹改写：见《WorkBuddy 渠道校验拦截》
- 错误处理与调试：见《错误处理与调试》

## 复核记录

- 2026-12-07（Go 去重批）：本文件涉及的源码仅发生「工具函数改调统一实现」的机械替换（Itoa / TruncRunes / BoolToIntVal / IntPtrOf / OrDefault / MaxInt），逻辑与行为未变；本卡结论已按代码复核。
- 2026-12-12：核对 `internal/app/workbuddy.go`（`WorkBuddyCred` L73 字段、`copilot.tencent.com` L150、`www.codebuddy.cn` L167）、`internal/app/workbuddy_refresh.go`（`X-Auth-Refresh-Source` 等刷新头）、`internal/app/workbuddy_probe.go`（chat 与积分域名分离 L16-22）、`internal/app/workbuddy_effort_alias.go`（xhigh→max）、`internal/app/workbuddy_probe.go`（积分逐套餐 clamp）。结论与代码一致，未改动。
- 2026-12-15：`workbuddyParseCreditBody` 按 `CapacityUnit` 拆分 credits 与 point；单测 `workbuddy_credits_test.go` 钉住「资源点不算对话积分」。卡片结论已同步。
- 2026-12-19：客户端版本从 5.7.6 升到 5.8.3（聊天 UA、归属头、登录头同步），登录头 `X-Product` 改为与其它归属头同值；接口与字段形状未变。
- 2026-12-19：目录读取改用插件国区复合 UA（`workbuddyCatalogUA`）并补 `X-Agent-Purpose: conversation`；`extractModelItems` 增加 cli 清单过滤与路由模型/停用/无上限过滤，与插件 `selectCliModels` 对齐；新增 `workbuddy_catalog_test.go` 回归测试。

> **2026-12-19 复核（停用仍签到 + 账号级固定出口）**：本轮新增账号专属代理出口（按账号分配 mihomo 出口节点、专属本地监听端口）与停用账号仍进签到列表并继续自动签到的逻辑；本卡结论未受影响。
