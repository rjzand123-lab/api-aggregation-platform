# WorkBuddy 批量注册机移植方案

> 来源：https://github.com/xue-y-su/wb2api（Python 实现，本方案为 Go 重写移植规划）
> 整理日期：2026-12-14；状态：待确认范围后开工

## 一、源项目的注册机是什么

注册机把「注册一个账号」拆成三件事，后台侧边栏是三个独立页面：

### 1. 代理池（从哪个出口出去）

- 三种形态：**固定代理**（长期单 IP）、**隧道代理**（一个入口换出多个出口，靠 URL 里的会话标识 {sid} 区分）、**提取式代理**（调接口批量拿、有过期时间，到期自动剔除）。
- 核心是「一号一出口」：每个号取号前锁一条代理并生成租约，整条流程（建会话→发码→等码→校验）走同一出口——中途换 IP 会被上游判成异常登录。
- 健康管理：连续失败 3 次自动冷却并指数退避（120s 起步、30min 封顶），可用「清理失效」一次性清掉死代理。
- 挑选策略：轮询 / 最少使用 / 随机 / 整批粘滞。

### 2. 接码平台（号码从哪来）

- 不内置任何平台身份，用一份**声明式 spec（JSON）**描述任意平台：base_url、鉴权方式（header/query/form/none）、四个动作端点（列出项目/取号/取码/释放）、返回字段映射路径与验证码正则、命中什么是「成功」、限流与超时参数。
- **保存即校验**：保存时校验 URL/端点/映射/正则/限流，坏配置不会半夜哭在批量任务里。
- 请求体支持 json / form / raw 三种编码，覆盖国内接码平台常见的表单提交 + token 走请求体形态。
- 内置 4 个模板：疾驰接码 / 通用·表单体 / 通用·JSON / 人工填码，另可自定义。
- **「人工填码」是零依赖兜底**：没接码平台也能用——指定自己的手机号，收到短信后把验证码投递进系统，批量任务照跑。
- 每次调用落库 sms_calls 留痕（响应体里的密钥字段会被抹掉再存），面板可查「到底谁没给码」。
- 平台连续失败 3 次自动熔断 10 分钟。

### 3. 批量注册（九步流水线）

选出口 → 取号 → 建立会话 → 下发短信 → 轮询验证码 → 上游校验 → 凭证入库 → 命名 → 归还号码

- **后台任务运行**，与浏览器连接解耦——关页面继续跑，重开自动接着看进度。同一时刻只允许一批（注册要花钱，不允许并发两批抢号码），并发上限 8（上游并发闸），批与批之间可设间隔。
- 每一步写 trace，失败按原因归类：配置问题 / 无平台 / 平台无号 / 收不到码 / 释放失败 / 登录链失败 / 发码被拒 / 等码超时 / 上游拒登 / 凭证非法 / 重复账号。批次结束逐号回看时间线。
- **号码必须释放**（无论成败）：不释放平台持续计费，finally 里保证归还、释放失败单独留痕。
- 号段策略三档：不限 / 仅实体号 / 仅虚拟号。取号前把诉求传给平台，取到后再本地过滤，虚拟段命中 3 次整池止损（避免一直扣费）。
- 环境指纹：每个号独立 UA（Windows Chrome 小版本池轮转）+ 语言偏好池，同一会话内不漂移。
- 取到的号码先归一化（剥 +86 / 0086 / 空格横线）再复用，一个号只注册一次。
- 外部总开关 ADMIN_REGISTER_ENABLED，默认关；关闭时配置照常读写，只有「开始注册」被拒。

## 二、与本项目（aiapigo）的关键差异

- 语言：wb2api 是 Python（FastAPI + SQLAlchemy + httpx），本项目是**纯 Go 单二进制** → 全部重写，不搬运代码，按行为对齐。
- 登录链：wb2api 程序自动建会话 → 铺 Keycloak/OneID 授权链 → **自动发短信** → **自动收码** → 校验换凭证；本项目 workbuddy_login.go 是**扫码/手动短信**、无状态轮询 → **缺「自动收码+自动登录」这一段，是最大新工作量，也是上游风控最盯的一段**。
- 账号体系：wb2api 注册产物直接进自带 Account 表；本项目有 source_keys / 来源管理，WorkBuddy 是已调通的反代协议 → 注册出的凭证可复用现有来源/密钥链路，号直接能用（需接一条「入库」适配）。
- 后台任务：本项目无同名能力，但 internal/app/relaycron_* 已有定时调度/后台任务的成熟模式 → 用 Go goroutine + 状态表 + 轮询进度实现，语义对齐。
- 代理池：本项目只有 mihomo 节点控制，**无出口代理池** → 全新模块。
- 前端：wb2api 单页三面板（register-panel.js 898 行）；本项目 yqapi/ 后台每页一个 html、调 /api/admin?route= → 按 yqapi 现有风格做三个页面。
- 管理 API：wb2api /api/register/* ；本项目 /api/admin?route=xxx 表驱动分发（adminapi_handlers.go，100+ 路由）→ 新路由加进分发表。

## 三、移植范围（四块活）

### 1. 数据表（新增 5 张，按本项目 schema_gen 风格）

- reg_proxies：代理端点（形态/URL/会话模板/租约数/成败计数/冷却时间/健康状态/过期时间/地区标签）
- reg_proxy_sources：动态提取源（URL/格式/TTL/最后提取时间）
- reg_sms_providers：接码平台（名称/类型/加密 Token/spec JSON/启用/熔断）
- reg_sms_calls：平台调用留痕（动作/成败/耗时/错误分类/应答头部）
- reg_batches + reg_items：批次与单号流水（九步 trace、失败归因、耗时）
- 凭证 → 现有 source_keys（注册产物直接入来源）

### 2. 后端模块（internal/app 下，Go）

- reg_proxy_pool.go：解析/导入/挑选/租约/冷却/提取源轮询
- reg_sms_provider.go：spec 校验 + 通用 REST 适配器 + 人工填码（照 sms_provider.py 行为）
- reg_workbuddy_login.go：**自动登录收码链**（本项目唯一新链，风险最高，建议独立模块+开关）
- reg_engine.go：九步流水线后台任务 + 进度/停止/批次汇总
- reg_env.go：UA/语言池/号码归一化/号段过滤/去重
- 总开关走 common/config.json 配置（adminRegisterEnabled，默认 false）

### 3. 管理端 API（/api/admin?route=，加进分发表）

- overview / proxies CRUD+check+clear-dead+export / sources CRUD+pull / providers CRUD+validate+probe+logs+inbox / sms-templates / sms-test / start / stop / progress / batches / batch-detail
- 全部要求后台登录态；写操作带 X-CSRF-Token（现有收口已统一）

### 4. 前端（yqapi/ 三个页面 + 菜单）

- register.html：批量注册面板（参数表单、九步实时进度、批次列表、逐号 trace 回看）
- reg-proxies.html：代理池配置（固定/隧道/提取源、测试、清理失效）
- sms.html：接码平台配置（模板选择、Token、测试连接不花钱、卡池选择、调用日志）
- 菜单加入口；样式复用现有 admin-theme

## 四、分两期做

### 方案 A：全量移植（推荐）

代理池 + 接码平台 + 九步批量流水线 + 三页面一次到位。代价：自动登录收码链要新写，第一次跑通前需要接真实的接码平台调试（用户自备平台 Token）。

### 方案 B：最小闭环先跑通

先只做「批量流水线 + 接码平台配置（含人工填码）+ 注册面板」，用自己的手机号注册跑通一条完整链，看到九步进度。代理池和自动收码以后再补。代价：功能不全，但最快看到东西。

## 五、开工前需要确认

1. **范围**：A 全量 还是 B 最小闭环？
2. **接码平台**：有没有自备的接码平台？哪一家 / 什么形态（表单 / JSON / 自定义头）？没有就先走「人工填码」自己能先跑通。
3. **邀请码**：wb2api 注册时会给每号带邀请码（workbuddy_invite_code）。我们需不需要带？有邀请码链接吗？
4. **注册出的号放哪**：直接进现有来源/密钥（可立刻被反代使用），还是先隔离成「待验」？建议直接进来源，另加备注标记。
5. **自动登录链的风险提示**：程序自动批量注册会撞上游风控（号段质量、单出口频繁发码、设备指纹），源项目自己也写了「上游风控与号段质量不由本项目控制」。先以低并发（1~2 号）跑通验证，再决定是否放大。

## 六、源项目文件对照表（照抄行为，不照抄代码）

- admin/register_job.py（721 行）九步流水线、归因、止损、批次调度 → internal/app/reg_engine.go
- admin/sms_provider.py（859 行）spec 校验 + 通用 REST 适配器 + 人工填码 → internal/app/reg_sms_provider.go
- admin/sms_templates.py（218 行）4 个内置模板 → 同文件或 reg_sms_templates.go
- admin/proxy_pool.py 代理池/租约/冷却/提取 → internal/app/reg_proxy_pool.go
- admin/register_env.py（157 行）UA/语言/号码归一化/号段过滤 → internal/app/reg_env.go
- admin/wb_login.py 自动登录收码链（第 604 行起是关键段）→ internal/app/reg_workbuddy_login.go（新写，风险最高）
- admin/routers/register.py（857 行）27 个 /api/register/* 端点 → 分发表加 ~27 条 route
- admin/routers/accounts.py 凭证导入/去重/健康检查 → 本项目已有来源/密钥管理，复用
- admin/console/register-panel.js（898 行）三面板前端 → yqapi/register.html 等
- admin/models.py（ProxyEndpoint/SmsProvider/SmsCall/RegisterBatch/RegisterItem）5+ 张表 → schema 增量

## 附：已确认的项目现状

- 本项目为纯 Go（配置 common/config.json，管理 API /api/admin?route= 表驱动，100+ 路由）。
- 本项目已有 workbuddy_login.go：扫码/短信手动登录（无状态、前端轮询），凭据可直接入库。
- 本项目已有 relaycron 后台调度模式可参考；无代理出口池、无接码/注册能力。
- 仓库 git 身份 yiqit <776799053@qq.com>，git 工作区干净。
