## 前端侧边栏架构
- **结论**：左侧导航已抽为公共组件 static/js/sidebar.js：各 HTML 只留 <aside class="sidebar" data-sidebar="admin|user"> 占位，导航清单/版本号/active 高亮全部集中维护；改导航只改 sidebar.js 一处即可。
- **依据**：2025 重构 admin 6 页 + user 4 页；wiki/knowledge/zh/前端/公共组件.md 与 管理后台页面结构.md 已同步

## 上游密钥轮询与429挂起
- **结论**：上游密钥每次请求随机起始顺序（shuffle），负载均匀分摊，避免单 Key 先被限流。429 时自动挂起重试：Retry-After 头优先，无头时**首轮只等 5s（SOURCE_KEY_RETRY_FIRST_WAIT）快速重试**（新对话第一条撞上随机密钥 429 不白等），之后每 10s 探测（SOURCE_KEY_RETRY_PROBE_WAIT），总预算 240s（SOURCE_KEY_RETRY_MAX），流式发 SSE 注释行保活。失败日志记录最后尝试的密钥备注，便于溯源。
- **依据**：common/proxy.php（define SOURCE_KEY_RETRY_FIRST_WAIT=5 / SOURCE_KEY_RETRY_PROBE_WAIT=10 / SOURCE_KEY_RETRY_MAX=240）、common/proxy-retry.php（使用处）

## 用户注册策略
- **结论**：前台注册入口展示已改为常显（2026-09-09）：登录页 user/login.html 恒定显示「没有账号？立即注册」链接，不再轮询 register_status 条件显示；注册页 user/register.html 自带开关关闭提示（「注册已关闭，请联系管理员开通账号」，由 user-register.js 查询开关隐藏表单）。register_enabled 开关仍为硬保障（settings 表直查无缓存，路由首行 403）。
- **依据**：user/login.html（去掉 register_status 轮询 JS，常显注册链接）+ user-register.js:18-23 + common/register.php

## 后台目录名动态化
- **结论**：后台入口已彻底目录名无关（2026-08-29）：go_local 白名单按「当前脚本所在目录」动态识别后台目录名并支持相对路径；后台内部跳转、侧边栏导航、登出、api.js 401 重定向全部改为相对路径；前台首页/登录页已移除后台入口链接。改名 admin 目录即可换入口，代码零改动。注意 /api/admin.php 在文件夹外、路径固定（有会话+CSRF+限速保护）。
- **依据**：common/functions.php go_local、common/auth.php admin_require、admin/index.php、static/js/{sidebar,admin-common,admin,api}.js、index.html、user/login.html

## install目录内网IP白名单守卫
- **结论**：install/ 目录来源 IP 守卫 install/_guard.php 仅放行 192.168.0.0/16（用户局域网固定为 192.168 段），其他私网段（10/8、172.16/12）、公网与回环 127.0.0.1（CF 内网穿透转发来源）一律 403；因此经 Cloudflare 内网穿透无法访问安装向导，安装只能在局域网内设备进行。
- **依据**：install/_guard.php 收紧为仅放行 192.168.0.0/16；单测 10 例全 PASS，线上 loopback 来源 HTTP 403；install/index.php + install/do.php（declare 后 require）

## Trae客户端对DeepSeek的特调参数
- **结论**：Trae 客户端发 deepseek 模型时带特调参数 thinking={"type":"enabled"} + reasoning_effort=xhigh + temperature=0.1 + 大 max_tokens；日志 request_logs.request_body 因 65535 截断（common/proxy.php:510）会丢失 JSON 尾部的这些特调字段，大请求需从同源小请求交叉验证。
- **依据**：request_logs id 9690/9691（2026-08-29 23:43，trae/deepseek-v4-flash）与其他同源请求的 request_body 分析

## 密钥级DeepSeek优化开关(ds_opt)
- **结论**：已实现密钥级 DeepSeek 优化开关 client_keys.ds_opt（默认0=关）：后台/用户端 key_ds_toggle 切换，网关对该密钥发往 deepseek* 模型（去前缀裸名判断）的请求缺省注入 thinking={"type":"enabled"}+temperature=0.1，客户端显式值不覆盖；切开关后 cache_clear('keys') 清 auth:* 缓存，APCu/Redis 最长 10-15s 后生效。
- **依据**：本次实现：common/migrate.php(版本14)、api/admin.php、api/user.php、v1/index.php、static/js/{admin,user}-keys.js、install/schema.sql

## 代理转发功能
- **结论**：API源「走代理」功能：api_sources.use_proxy 开关 + 后台「代理设置」页。支持 mihomo（Clash订阅+本地mihomo自动测速选节点，国内直连/国外走代理）和 manual 两种模式。关键架构限制：FPM禁用exec，mihomo完全由cron每分钟保活（keepalive.sh），PHP 的 proxy_config 只读本地代理地址不启动进程，后台通过标记文件控制启停。

## 代理节点切换204bug与多订阅
- **结论**：mihomo PUT 切换节点成功返回 HTTP 204 空 body，旧 mihomo_api() 对空 body json_decode 得 null 导致 mihomo_select() 误判失败；已修复为 2xx 空 body 返回空数组。代理列表已去掉旗帜 emoji 过滤（信息节点如剩余流量/套餐到期也显示）。订阅支持多个（proxy-providers 按订阅分分组，AI服务 分组引用所有订阅分组）。走代理请求连接失败/超时(http==0)自动切换节点重试最多3次，仍失败返回「无法连接上游（代理节点不可用）」；上游明确错误(http>0)不切换节点。
- **依据**：common/proxy-mihomo.php、common/proxy-config.php、common/proxy-failover.php、proxy/gen-config.php、api/admin.php、static/js/admin-proxy.js

## 代理分组树与多订阅合并
- **结论**：代理功能重构：gen-config.php 单订阅原样保存订阅商完整分组（宝可梦/AI服务/各国节点等），多订阅用 gen-config-merge.php 纯文本解析合并（分组加前缀如「订阅1-宝可梦」，生成总 AI服务 分组引用所有订阅）。mihomo_nodes() 的 groups 增强为 [分组名=>['now','all']] 供前端分组树。mihomo_delay() 多地址测速取中位数（gstatic/cloudflare/google 204）。前端 admin-proxy-nodes.js 实现分组树+排序（延迟/名称）+测速期间可换节点。PHP 环境无 yaml 扩展，多订阅合并用正则解析行内格式。
- **依据**：proxy/gen-config.php、proxy/gen-config-merge.php、common/proxy-mihomo.php、static/js/admin-proxy-nodes.js、static/js/admin-proxy.js

## 流式输出复读机防护
- **结论**：网关在 common/proxy-request.php 流式转发时用 common/proxy-repetition.php 实时检测模型输出重复（同一短句连续重复≥6次），判定复读即截断并补发 [DONE]/response.done，避免无限重复回答。全局默认开启，阈值常量 REPETITION_TRIGGER=6 可调。
- **依据**：common/proxy-repetition.php + common/proxy-request.php 流式 WRITEFUNCTION

## 代理请求中途结束修复
- **结论**：代理请求"中途自动结束"的两个根因及修复：①流式请求上游传输中途断开时 forward_request 未检查 curlErr 误判成功，客户端收到半截 SSE 无 [DONE] 白等超时；已修复为 curlErr 非空且 http>0 时返回 ok=false，v1/index.php 补发 SSE 错误+[DONE]。②自动切换节点 mihomo_switch_next 是全局操作会重置其他会话连接；已加并发锁+30秒频率限制（proxy/node_switch.lock）。
- **依据**：common/proxy-request.php、common/proxy-mihomo.php

## 429限流处理演进与最终策略
- **结论**：429001(tpm/rpm) 限流最终策略是**走挂起重试**（不再快速失败）：tpm/rpm 按分钟窗口计，等待窗口重置可恢复——**首轮只等 5s 快速重试（SOURCE_KEY_RETRY_FIRST_WAIT，新对话体验优先），之后每 10s 探测（SOURCE_KEY_RETRY_PROBE_WAIT）**，retryDeadline=240s 上限仍 429 才放弃；非流式 retryDeadline=0 仍快速失败不阻塞 PHP worker。历史演进：曾为应对 zcode 客户端巨型对话（225-318 条消息/25 万 token + 超大 max_tokens 15-30 万）打爆 tpm/rpm 导致的"死循环"，添加过 rate_limit_unrecoverable() 快速失败（2026-08），2026-09-08 已删除该函数恢复挂起重试——真正的病根（max_tokens 无上限）已由 v1/index.php 截断 max_tokens≤65536 根治；2026-09-09 再把首轮等待从 60s 降为 5s 快速重试、持续 429 的等待从 60s/30s 统一改为 10s 探测（整体收敛更快）。教训：遇到"死循环"先找上游参数病根，不要用快速失败掩盖症状。
- **依据**：common/proxy.php（SOURCE_KEY_RETRY_FIRST_WAIT=5/SOURCE_KEY_RETRY_PROBE_WAIT=10）、common/proxy-retry.php（2026-09-08 删除 rate_limit_unrecoverable）、v1/index.php（max_tokens 截断 65536）、request_logs 17442/17255/17271 对比

## Mimosa proc_open误报结论
- **结论**：Mimosa 对 proxy/control.php 的 proc_open 报"命令注入"（CWE-78）是**无条件模式匹配误报**：即使参数是固定字面量（[PHP_BINARY, $dir.'/gen-config.php'] 等，全来自 PHP 常量与 __DIR__ 固定路径，无用户输入）仍标记。proc_open 数组形式 = shell=False 语义（正是 Mimosa 建议的方案），且 run_cmd/start_daemon 已内联白名单校验（拒绝 ;&|`$(){}<>*[]~!#\ 等）。已尝试 3 种重构（订阅链接走 sub_url.txt 文件、校验内联、proc_open 内联字面量）都无法消除，确认误报只能接受。顺带修复：valid_sub_url 拒绝 ? 的 bug（订阅链接带 ?token= 被误拒），? 为安全普通字符已放行；gen-config.php 现无参数从 sub_url.txt 文件读取订阅链接。
- **依据**：proxy/control.php 重构后 Mimosa 扫描（scan-2026-09-08T07-37-57.760Z）仍标记 proc_open

## 代理external-controller端口错位
- **结论**：mihomo 配置 external-controller 必须固定 127.0.0.1:9091（与 common/proxy-mihomo.php 的 mihomo_api() 一致）：本机 9090 被系统 Cockpit 长期占用，若 gen-config.php 单订阅路径原样保留订阅商 YAML 的 9090，mihomo 启动即报 "External controller listen error: bind: address already in use"，代理转发(7890)仍正常但后台节点管理/测速/切节点全失效。已修：gen-config.php secure_yaml() 强制 external-controller=9091（2026-09-08 commit b0c2f7d）。
- **依据**：proxy/mihomo.log 首行 bind 错误 + config.yaml(9090) vs proxy-mihomo.php(9091) 端口不一致 + gen-config.php 修复

## keepalive锁fd继承陷阱
- **结论**：keepalive.sh 用 nohup ./mihomo & 启动 mihomo 时，mihomo 会继承 cron flock 持有的锁 fd，导致 /tmp/mihomo_keepalive.lock 被 mihomo 永久持有，cron 每分钟的 flock -xn 永远拿不到锁，保活/update.flag 机制完全静默失效（keepalive.log 0 字节且 mtime 不更新是典型征兆）。修复：启动命令加 3>&- 关闭继承的锁 fd（commit b0c2f7d）。排查手法：fuser -v /tmp/mihomo_keepalive.lock 看持锁进程。
- **依据**：fuser 显示 mihomo pid 持有 keepalive.lock fd3 + keepalive.sh 修复 3>&-

## 代理开启后后台全卡加载中根因与修复
- **结论**：开启代理后后台所有页面"加载中"的根因不是代理本身，而是 mihomo 重启/假死期间：①节点测速 proxy_node_delay 串行 3 地址、每个 mihomo_api CURLOPT_TIMEOUT=10s，单请求最坏 30s+；②前端「全部测速」无并发限制一次性发出 N 个请求，把 PHP-FPM worker 打满，连 route=me 都排队超时（499）→ 所有页面卡加载。已修：mihomo_api 超时收紧为 CONNECT=1s/TIMEOUT=3s（假死 1s 快速失败）+ 前端全部测速限并发 5。另外代理页布局错乱的根因是 .row 无全局 CSS 定义（仅 form .row 生效），代理页 .row 不在 form 内全部纵向堆叠；已补全局 .row{display:flex;gap:14px}。v1/index.php msg_diag_summary 多模态 content 数组 (string) 强转触发 Array to string conversion 刷屏也已修。
- **依据**：nginx access log 23:42:37 proxy_node_delay×5 全 499 + 23:42:52 route=me 499 + php-fpm slow.log v1 卡 31-39s + iptables 阻断 9091 复现（修复后 1.02s 快速失败）；static/css/admin.css 原仅 form .row 有定义

## 知识库结构
- **结论**：知识库结构：4 模块（项目概述/核心模块/后端/前端，见 knowledge/zh/_index.yaml）+ 22 张知识卡片 + 8 个 Repo Wiki 页面（zh/content/）+ 长期记忆 PROJECT.md。图谱 405 节点/120 边（PHP require/include 边解析补丁后）。

## 知识图谱PHP支持补丁
- **结论**：知识图谱对过程式 PHP 项目原本 0 边（graph.js 只解析 use/extends/new/::）；已给 graph.js 打补丁支持 require/include 边解析，本项目图谱重建后 405 节点/120 边，枢纽节点（bootstrap.php 15、admin.php 14、proxy-request.php 11）与真实依赖一致。此补丁对所有 PHP 项目通用。
- **依据**：2026-09-09 修改 /opt/mcp-servers/wiki/graph.js：PHP 分支新增 require/include 解析（__DIR__ 与 dirname(__DIR__) 两种基准，转为相对路径 import 边），重启 wiki-mcp.service 后重建图谱 0→120 边

## 密钥管理哈希化收口
- **结论**：客户端密钥管理已全链路哈希化收口：admin 与 user 两端 key_create 均用 key_hash 落库（h: 前缀）、key_type 0-5（超级密钥=user_id 空+key_type NULL）、写操作后 cache_clear('keys')；网关 auth_bearer 哈希精确匹配。历史遗留的 AES key_encrypt 旧路径（旧列 type/status/daily_stats）已清除。
- **依据**：2026-09-09 修复：api/admin-routes/keys.php 重写对齐新 schema（key_hash 落库、key_type 0-5、enabled/ds_opt/daily_limit 新列、owner_name 列表、cache_clear），冒烟测试 8 用例全过（事务回滚无残留）；同时清理 responses.php 4 处 DEBUG error_log、functions.php body_has_multimodal 调试写入（拆分为两个辅助函数）、user-keys.js 4 处 console.log

## 代码拆分规范与工程结构
- **结论**：代码拆分约定：单文件 ≤200 行、单函数 ≤50 行为硬性规则；PHP 函数拆分优先提取同文件辅助函数或独立子文件（如 auth-cache.php / migrate-steps.php）；JS 全部为 IIFE 包裹，拆分需保持闭包语义并同步 HTML <script> 引用；CSS 按主题拆多文件并同步 <link>。

## 文件拆分完成情况
- **结论**：2025-09 大规模文件拆分已完成：v1/ 拆为 routes/models/request-prep/protocol-convert/response-handler/model-selector；common/ 拆出 20+ 主题文件（source-selector/source-perms/billing-core/proxy-forward/responses-convert 等）；router.php、migrate.php 按域拆分；CSS 拆 5 文件，JS 拆 14 文件；我收尾拆分 auth_bearer(normalize_tools→auth-cache.php)、cache_clear(redis/apcu)、normalize_tools(list/dict)。检查器违规从 29 → 0。

## 会话体系
- **结论**：管理员与用户端会话已隔离（2026-09-09）：原先共用同一 PHPSESSID/session 文件，任一方登录的 session_regenerate_id(true) 会销毁对方会话导致互踢，且 CSRF token 共享。现按入口启用独立会话 Cookie（admin=APIGWADMIN、user=APIGWUSER，PHP session name 仅允许字母数字等，勿用下划线），同一浏览器可同时登录两种身份，登出/登录互不影响；两端 CSRF token 独立。注意 session_name() 必须在 session_start 前设置；install/do.php 重装授权校验用的是管理员会话，必须切 ADMIN_SESSION_NAME。旧 PHPSESSID 会话一次性失效需重新登录。
- **依据**：本次修复：common/auth.php 新增 ADMIN_SESSION_NAME=APIGWADMIN / USER_SESSION_NAME=APIGWUSER，api/admin.php、api/user.php、admin/index.php、install/do.php 在 session_start 前显式 session_name；实测同一浏览器双会话共存/登出互不影响

## 身份安全审计
- **结论**：全链路身份安全审计结论（2026-09-09）：①用户端全部资源写操作均带 WHERE user_id 归属校验（keys/sources/wallet/profile 无 IDOR）；②所有写路由 CSRF 全覆盖（仅 logout 豁免，无害）；③v1 网关密钥哈希存储+负缓存(3-5s)防枚举+user 禁用即时失效；④修复三处：admin user_toggle 误用不存在的 status 列（已改 enabled，原功能必 500 等于无法禁用恶意账号）、公网 http 明文访问未强制 301 https（bootstrap 按公网 Host 强制跳转，内网 http 保留）、admin 建号/重置密码基线(仅非空)与注册(8位+字母数字)不一致（现统一复用 register_validate_password）。残留低危提示项：无会话空闲超时、mihomo_token 公开路由为死代码(token无消费端且9091仅绑定127.0.0.1)、source_save 异常回显 PDO 消息。
- **依据**：2026-09-09 全链路身份安全审计：逐文件审查会话/登录/API路由/v1网关/nginx，修复3项；审计结论见 wiki 知识卡片「认证与会话」

## 会话空闲超时与低危项收口
- **结论**：会话空闲超时已做成后台可配置（2026-09-09）：settings 表 session_idle_timeout（分钟，0=不限制默认），设置项在后台「系统设置」页（admin/settings.html，sidebar 入口，API session_settings 读/session_set 写，上限 10080，写路径 CSRF+管理员会话）。生效机制：session_idle_touch() 在 api_require_user/api_require_admin(非writable)/admin_require 校验点检查 $_SESSION['last_active']（登录时写入，每次通过续期），超时清会话并 401/跳登录；管理端与用户端会话独立，各自超时互不影响。同轮收口早前审计低危项：①mihomo_token 公开路由及其文件已删除（死代码）；②source_save 保存失败改为通用文案+error_log 记详情（不再回显 PDO 消息）。测试方式注意：idle 超时验证需真实等待 >超时时间（测试脚本超时上限要调大），会话文件在 tmpfs 无法直接改 last_active。
- **依据**：2026-09-09 会话空闲超时 + 低危项收口：common/auth.php 新增 session_idle_timeout()/session_idle_touch()，校验点 api_require_user/api_require_admin/admin_require，登录写 last_active；后台新增「系统设置」页 admin/settings.html+admin-settings.js+sidebar 入口；API session_settings/session_set（admin-routes/settings.php，上限10080）。删除 api/admin-routes/mihomo-token.php（公开死代码，token 无消费端）。source_save 异常改 error_log 记录不回显 PDO 消息

## 缓存体系盘点
- **结论**：全项目缓存盘点（2026-09-09）：①settings 表（注册开关/会话超时等）无缓存，每次直查 DB；②服务端 APCu/Redis 缓存全在网关热路径且写后主动 cache_clear：auth:*（APCu10s+Redis15s，负缓存3-5s防枚举）、sources_enabled（5s/60s）、source_keys:*（10s/30s）、proxy_config（10s/30s）、caps:&lt;sid&gt; 模型能力（Redis300s+/tmp文件300s）、daily:*用量计数（5s/5s，速率限制由DB rate_counters兜底不依赖缓存）；③页面层：nginx 已为 HTML（/ 与 *.html）加 Cache-Control: no-cache（每次回源校验ETag→304，改版立即生效），js/css 仍 expires 12h、图片 30d。用户选择保留全部服务端缓存，只解决页面缓存。
- **依据**：common/{settings,redis,auth-cache,source-cache,source-keys,proxy-config,limit,probe-models}.php + /www/server/panel/vhost/nginx/aiapi.yiqit.top.conf

## 缓存体系盘点
- **结论**：nginx 层改动回滚与统一（2026-09-09）：①HTML no-cache 配置已按用户要求还原，vhost 恢复宝塔标准模板（HTML 页面无显式缓存控制，静态 js/css 12h/图片 30d 不变）——改版看不到新页面的解决改由前端「登录页注册入口常显」承担；②/v1 网关 PHP 版本统一为 8.3（rewrite 文件 fastcgi_pass 从 php-cgi-82.sock 改为 83.sock，与站点主 PHP 一致），消除 8.2/8.3 双版本隐患。
- **依据**：/www/server/panel/vhost/nginx/aiapi.yiqit.top.conf 已还原（删 HTML no-cache 两段）；/www/server/panel/vhost/rewrite/aiapi.yiqit.top.conf 第22行 fastcgi_pass 82→83

## 部署权限与502根因
- **结论**：部署权限规范（2026-09-09）：项目属主已全量统一为 www:www（.user.ini 为宝塔 chattr +i 保护保持 root，勿动）。之前公网 502 的根因是部署时 root 身份 git checkout 重建 root 属主文件，窗口期内 www 读不到 → PHP Fatal Permission denied → 502，部署完成即自愈。规范：git pull/checkout 一律用 www 身份执行（su -s /bin/bash www -c "cd /www/wwwroot/aiapi.yiqit.top && git pull"），否则复发；root 若 commit 后需补 chown -R www:www .。已脱管文件：runtime/*.log、install/.migrated、install/install.lock（.gitignore 已加）。
- **依据**：2026-09-09 全量统一：chown -R www:www（.user.ini 宝塔 chattr +i 保护除外）；git 清理 3 个提交（070ed34/2cab7e6/4c6ca1a）；nginx error log 中 13:26 的 Permission denied 502 证据

## 上源测试max_tokens
- **结论**：上源「测试连接」请求不带 max_tokens（2026-09-09 修复）：原硬编码 max_tokens=1 会被推理类模型（DeepSeek-R1 等）及 o1 类上游拒绝/报 max token 相关错误并透传到前端「测试失败：HTTP 400：…」。去掉后 OpenAI 兼容上游用各自默认值，Anthropic 协议由 chat_request_to_anthropic 缺省补 4096；测试消息仅 'hi'，成本可忽略。admin/user 两端 source_test 与 balance 共用同一函数，一并修复。
- **依据**：common/probe-source.php source_probe_test()：body 去掉 max_tokens=1；Anthropic 协议由 chat_request_to_anthropic 缺省补 4096

## 费率定价
- **结论**：source 9(日日新)的 deepseek-v4-flash 费率已对标 DeepSeek 官方价(入库规则 id=11: 输入0.001/输出0.002/缓存0.0001 元每千token),全站默认费率缓存价由0.0005对齐到0.0001(id=10);免费模型(智谱/英伟达)保持参考价不变。计价逻辑在 common/billing-helpers.php 的 billing_price/billing_cost。
- **依据**：2026-09-09 费率核对:source9 无费率规则曾落全站默认致缓存价5倍虚高(示例请求扣费0.0533 vs 官方0.0125),已修;price_rules 备份表 price_rules_bak_20260909

## v1 路由与 404 排查
- **结论**：v1 入口容忍重复 /v1 前缀(路由解析时 while 剥离),客户端 baseURL 配成 https://域名/v1 也不会 404;PHP 返回 404 会被 nginx fastcgi_intercept_errors 转成 /404.html,排查 API 404 报错页面时需注意。
- **依据**：2026-09-09 修复:客户端 baseURL 带 /v1 时 Anthropic/OpenAI 客户端自动拼 /v1/messages 形成 /v1/v1/messages 双前缀;nginx fastcgi_intercept_errors on(nginx.conf:51)会把 PHP 的 JSON 404 替换成 /404.html HTML。已在 v1/routes.php 剥离重复 /v1 前缀(while strncmp),普通/双/三层前缀均验证 200。另有 v1/index.php 路由白名单只认 /messages 等形式。

## API源优先级
- **结论**：api_sources 优先级: 日日新>groq>b.ai>智谱>NVIDIA>Cloudflare>openrouter>Agents>DeepSeek>小米(priority 10~100);付费源(DeepSeek/小米)沉底,日日新为 deepseek-v4-flash 主力源。
- **依据**：2026-09-09 调整 api_sources.priority(间隔10): 日日新9=10, groq12=20, b.ai13=30, 智谱1=40, NVIDIA3=50, Cloudflare10=60, openrouter11=70, Agents4=80, DeepSeek2=90(禁用中), 小米5=100。多源同名模型时按 priority 升序取第一个支持+未限流的源,失败自动切下一个(source-selector.php pick_source/pick_source_after,sources_enabled 按 priority ASC,id ASC 排序)。

## API源优先级
- **结论**：api_sources 优先级(1~10): 日日新>groq>b.ai>智谱>NVIDIA>Cloudflare>openrouter>Agents>DeepSeek>小米;付费源(DeepSeek/小米)沉底,日日新为 deepseek-v4-flash 主力源。修改源优先级后需清 redis 键 sources_enabled 立即生效。
- **依据**：2026-09-09 调整 api_sources.priority 为连续 1~10: 日日新9=1, groq12=2, b.ai13=3, 智谱1=4, NVIDIA3=5, Cloudflare10=6(禁用), openrouter11=7, Agents4=8, DeepSeek2=9(禁用), 小米5=10。多源同名模型按 priority ASC,id ASC 取第一个(sources_enabled),失败/限流自动切下一个(pick_source/pick_source_after)。PHP 8.3 CLI 为 /www/server/php/83/bin/php(含 redis 扩展),redis 已启用。

## v1 路由与固定地址原则
- **结论**：网关地址固定精确匹配,不做容忍:余额接口唯一地址 /v1/user/balance,复制粘贴即用;任何拼接/变体路径一律 404。给客户端的地址 = 最终请求路径,不依赖客户端自动拼接。
- **依据**：2026-09-09 用户明确原则:网关地址必须固定、精确匹配,不做任何拼接/剥离容忍。已删除 v1/routes.php 的双前缀剥离(while strncmp),验证: /v1/user/balance=200, /v1/v1/user/balance、/user/balance、/v1/user/balance/user/balance 全部 404。文档已固定唯一地址 https://域名/v1/user/balance(docs/README.md「挂件显示余额」小节 + user/guide.html 接口表)。

## v1 路由与固定地址原则
- **结论**：固定地址原则已全链路实测收口（2026-09-10）：唯一地址 /v1/user/balance 及所有标准路由（/v1/chat/completions、/v1/models 等）精确匹配；/v1/v1/models 曾因 v1/index.php 残留 `|| $route === '/v1/models'` 双前缀容忍返回 200，已修复为 404；query 入口唯一正确形式是 /v1/index.php?route=...（routes.php 需剥 /index.php 脚本名），/v1/?route=... 是 rewrite 拼接变体保持 404。docs/README.md 入口形式表述已同步为精确全串。
- **依据**：本次修复：v1/index.php 删 /v1/models 容忍 + v1/routes.php 剥脚本名回退 ?route=；curl 实测 12 个地址形态：/v1/user/balance=200、/v1/index.php?route=user/balance=200、/v1/v1/models=404、/v1/?route=user/balance=404

## 客户端地址规则（OpenAI vs Anthropic 协议）
- **结论**：客户端地址说明按两种情况：① 工具自带「接口类型/协议」选项 → 选 OpenAI 兼容填 origin+/v1、选 Anthropic 填 origin（不带 /v1，工具内置前缀会拼 /v1/messages）；② 工具无协议选项、不会自动拼路径 → 必须填完整接口地址（含具体路径整串）：OpenAI 格式 origin/v1/chat/completions、Anthropic 格式 origin/v1/messages，只填 Base URL 调不通。
- **依据**：2026-09-10 用户纠正：无协议选项的工具不会自动拼路径，必须填带具体接口路径的完整 URL（OpenAI 格式 origin/v1/chat/completions，Anthropic 格式 origin/v1/messages）；已同步 user-overview.js 快速指引与 guide.html 三步接入，模拟渲染验证拼接正确

## 客户端地址规则（OpenAI vs Anthropic 协议）
- **结论**：客户端地址说明按两种情况写：① 工具自带「接口类型/协议」选项（Cherry Studio/OpenWebUI 等）→ 选 OpenAI 兼容填 origin+/v1、选 Anthropic 填 origin（不带 /v1）；② 工具无协议选项只有一个地址框 → 直接整串复制完整地址（OpenAI 类填 origin+/v1，Anthropic 类如 Claude Code 填 origin，内置 /v1 前缀会拼 /v1/messages，填带 /v1 地址会拼成 /v1/v1/messages 双前缀 404）。
- **依据**：2026-09-10 用户要求快速指引按「工具有无协议选项」分两种情况说明，已同步 user-overview.js 快速指引与 guide.html 三步接入

## 公网301自循环故障(CF Flexible回源)
- **结论**：aiapi.yiqit.top 公网 DNS(A+AAAA) 全走 Cloudflare 代理且 SSL 模式为 Flexible(回源80明文)：bootstrap.php 的「empty($_SERVER['HTTPS']) 强制 301→https」在 CF 回源请求上恒真 → https→CF→回源http→301→… 无限循环，全部动态端点(/api/*.php、/v1/*)对外 301 自循环、客户端报 Too many follow-up requests:21，而静态 html 正常。修复(bootstrap.php)：仅当请求带 CF 标记(CF-Connecting-IP/CF-Ray)时信任 X-Forwarded-Proto:https(客户端↔CF已是TLS)跳过跳转；无 CF 头的真实明文 http 仍 301。2026-09-10 线上生产故障。
- **依据**：common/bootstrap.php（e509eba 引入的传层加固）+ DoH 实测 A=104.21.27.217/172.67.169.197、AAAA=2606:4700:... 全 CF anycast + 本地模拟 CF 头验证 401/不变

## 用户端金额统计口径与展示
- **结论**：用户端金额统计口径：只见 balance_logs（type=consume 时 amount 为负，-amount=消费金额），me 接口加 today_spent（今日消费），tokens 接口 days/hours/day_models/hour_models 各加 cost 字段（cost_map() 聚合合并）；概览页加「今日消费」卡、Token 用量柱图加 Token/金额 双维度切换（金额模式单色柱+悬停模型消费明细）；前端金额统一 fmtMoney='¥'+toFixed(4)。
- **依据**：api/user-routes/profile.php（me.today_spent + tokens 四查询 cost_map 合并）+ static/js/user-{overview,tokens,tokens-draw,tokens-tip}.js + 知识卡 用户中心页面结构.md

## 钱包消费统计拆分金额口径
- **结论**：钱包消费统计已纯金额化（未命中/命中缓存/输出/总额均按元）：balance_logs 只存每笔总额，拆分金额由 billing_spend_parts() 按 (source_id,model) 分组 + price_rules 现价反算，再按流水总额等比校准（保证分项之和恒等于总额，费率变更历史不影响对账）；token 数明细引导至 Token 用量页。
- **依据**：common/billing-helpers.php billing_spend_parts() + api/user-routes/wallet.php spent *_cost 字段 + static/js/user-wallet.js 消费统计表 + 实测三窗口 diff=0.000000

## API源模型列表Array入库事故
- **结论**：管理端 source_save 曾用 (string) 强转前端 models 数组→字面量"Array"入库(listing 显示 Array、测试连接 model="Array" 全 400)；已去掉强转直接 models_to_json($b['models']??[])。教训：API 收数组字段严禁 (string) 强转；模型列表入库走 models_to_json(数组) is_array 分支。受影响源(Agents/DeepSeek)已从 request_logs/price_rules 恢复模型列表。
- **依据**：api/admin-routes/source-manage.php:14 原 (string)($b['models']) → "Array"；common/model_helpers.php models_to_json explode 兜底；common/probe-source.php source_probe_test 用 models 首模型发 'hi'；DB 已修 id=4/2

## 源测试成功提示空白修复
- **结论**：源测试/查余额成功响应必须带 message 字段（api_ok(['status'=>'ok']) 会让前端 App.flash(d.message) 显示空白）；已给 admin/user 两端 source_test/balance 成功返回补 message='连接正常'/'查询成功'，前端加 || '连接正常' 兜底。
- **依据**：api/{admin,user}-routes/source-test.php 成功 api_ok 补 message；static/js/{admin,user}-sources.js .then(d => App.flash(d.message || '连接正常'))

## vision_models JSON串误用为数组
- **结论**：后端 sources 接口的 models/vision_models 都是 JSON 字符串：前端必须 JSON.parse 后再 .length/.indexOf（曾直接 (s.vision_models||[]).length 得到字符数致 🖼N 虚高、字符串 indexOf 子串误判多模态勾选）。已加公共 App.arr(raw) 解析 JSON 数组串（失败返回 []），全站统一使用。
- **依据**：static/js/common.js 新增 App.arr(raw)；admin-sources.js:35 / user-sources.js / admin-users.js:132 / source-modal.js:32 / user-source-modal.js:26 五处误用替换；API 返回 vision_models 为 JSON 字符串

## 伪静态rewrite文件被清空致v1全404
- **结论**：2026-09-15 事故：/www/server/panel/vhost/rewrite/aiapi.yiqit.top.conf 曾为 0 字节空文件（Sep 15 13:16 被清空），导致 /v1/chat/completions、/v1/models 等无 .php 后缀路径按静态文件找 → 404（PHP 的 404 被 fastcgi_intercept_errors 转成 /404.html 页面）；已在宝塔伪静态粘贴 docs/README.md 的标准规则恢复，本地带 CF 头模拟回源验证 /v1/models 由 404→401。诊断手法：curl 本地 127.0.0.4 + Host 头；不带 CF 头会先吃 bootstrap 的 301 https 跳转，需加 X-Forwarded-Proto: https + CF-Ray 模拟公网回源。注意不要在宝塔选 ThinkPHP/Laravel 等预设伪静态模板覆盖该规则。
- **依据**：/www/server/panel/vhost/rewrite/aiapi.yiqit.top.conf 697 字节恢复后 /v1/models 401；docs/README.md「服务器配置要求」标准规则

## 伪静态配置文档位置
- **结论**：伪静态配置说明在 docs/README.md 第36-56行「服务器配置要求」（含完整规则与验证命令）；项目根目录没有 README.md，重装后直接看 docs/README.md 即可，无需翻根目录。2026-09-15 用户重装后因找不到该说明绕了一圈，最终已恢复 rewrite 文件。
- **依据**：docs/README.md 第36-56行「服务器配置要求」伪静态段；根目录无 README.md，用户重装时翻遍根目录没找到

## 前端JS缓存与版本号bump（API源列表看不见根因）
- **结论**：【纠正】「API源列表看不见 / App.arr is not a function」的真根因是代码缺陷：common.js 的 App.arr 函数定义了但 09-10 f0a76e9 引入时漏加进 return 导出对象 → App.arr === undefined，凡调用处（admin-sources/user-sources/admin-users/source-modal/user-source-modal）全部渲染中断。特征：无痕窗口/换浏览器/清缓存/改文件名全无效仍复现——这是区分「代码缺陷」与「浏览器缓存」的决定性判据（缓存问题无痕必好，缺陷必复现）。此前误判为缓存（bump 版本号/改文件名均无效）已浪费多轮；修复：common.js return 加 arr + 换新文件名 common-20260916.js 强制拉取。教训：JS 公共对象新增函数必须同步加进 return 导出，改 JS 后用无痕窗口先验。
- **依据**：2026-09-16 真根因定位：static/js/common.js 第 16 行 function arr 定义存在，但第 122 行 return { esc, genKey, copyText, flash, modal, confirmDialog, LEVELS, KEY_TYPES, TIERS } 漏导出 arr（f0a76e9 09-10 引入时漏加）→ App.arr === undefined；无痕窗口复现证明非缓存问题；已修复 return 加 arr 并换新文件名 common-20260916.js
- **更新**：2026-09-15

## 前端JS缓存根治：改文件名而非bump版本号
- **结论**：前端 JS 改版根治方案：直接改文件名（common.js→common-20260915.js）而非 bump 查询串 ?v=N。某些浏览器/代理的 HTTP 缓存键忽略查询串（?v=3/4/5 视为同一资源），bump 版本号 + Ctrl+Shift+R 强刷都可能仍命中旧内容（2026-09-15 实测 API源列表 App.arr is not a function 复发即此）；改文件名 = 全新缓存键，普通刷新即可强制拉新。经验：遇到「强刷无效的旧 JS」先试改文件名，别浪费时间反复 bump 查询串。
- **依据**：2026-09-15 实测：bump ?v=4→?v=5 后用户 Ctrl+Shift+R 强刷无效，admin-common.js?v=1 生效但 common.js 仍旧；nginx 确认 js/css 走 expires 12h + access_log /dev/null（无法从日志验证）；改文件名 common-20260915.js 后 19 个 HTML 引用同步、HTTP 200 7770 字节

## 总Token独立累计表(usage_totals)
- **结论**：管理后台 dashboard 总 Token 已改为独立累计表 usage_totals（BIGINT 单行 id=1）：网关 common/proxy-logger.php log_request 成功时原子累加 prompt+completion+cached，dashboard 直接读表，不再 SUM(request_logs)——清空日志不影响累计、无 INT(11) 21.47 亿封顶。migrate 版本 20 建表并从 balance_logs(type=consume) 回填历史累计（约 21.77 亿，已超 INT 上限，印证用户观察「总token两个多亿就上限」= INT 封顶）。历史根因：原 dashboard SUM(request_logs) 依赖日志表现存行 + INT 列天花板。
- **依据**：2026-09-16 实施：api/admin-routes/dashboard.php（读 usage_totals）、common/proxy-logger.php（成功累加 ON DUPLICATE）、common/migrate.php 版本 20（建表+回填）、install/schema.sql；回填值 2177346763 已超 INT 上限 2147483647，实测 dashboard 200、累计持续增长
- **更新**：2026-09-15

## 密钥批量作废删除功能
- **结论**：管理后台密钥页新增批量操作：key_batch 路由（POST+CSRF，action=delete/disable/enable，ids 数组参数化 IN 占位符，操作后 cache_clear('keys')）；前端表格加复选框列+全选+「批量作废（停用）/批量删除」+已选计数，删除与作废均 confirmDialog 确认。admin-keys.js?v=5→v6（改 JS 必须 bump HTML 引用版本号）。
- **依据**：2026-09-16 实施：api/admin-routes/keys.php 新增 key_batch（action=delete/disable/enable，ids 数组全参数化，CSRF+POST）；api/admin.php 路由白名单加 key_batch；static/js/admin-keys.js 表格加复选框列+全选+批量作废/删除按钮+选中计数，admin-keys.js?v=5→v6；实测边界400/幂等200/临时密钥闭环（创建→作废enabled=0→删除→无残留）全过
- **更新**：2026-09-15

## 代理保活cron缺失与启动无反应根因
- **结论**：2026-09-16 修复：后台「启动」按钮无反应的根因是 www 用户 crontab 不存在（宝塔 cron 只有 clamav/acme，keepalive.sh 从未被调度），启动按钮只删 stop.flag 等 cron 处理；已补 `crontab -u www` 每分钟执行 keepalive.sh。另有隐藏 500 根因：api/admin-routes/proxy.php 的 mihomo_control 用 dirname(__DIR__).'/proxy' 算出 /api/proxy（不存在）→ is_file 永远 false → 返回「mihomo 未安装」，已改为 dirname(__DIR__,2)。排查手法：crontab -u www -l 空 + journalctl -u cron 无 www 任务。
- **依据**：本次修复：proxy/keepalive.sh（PHP_BIN 绝对路径 83）、crontab -u www、api/admin-routes/proxy.php dirname(__DIR__,2)
- **更新**：2026-09-16

## gen-config.php CLI fatal与订阅更新静默失败
- **结论**：gen-config.php/gen-config-merge.php 调用 db_has_table()/db() 但从未 require bootstrap，CLI 直接跑必 Fatal error（config.yaml 曾停在 09-09 之后订阅更新全部静默失败）；已修：gen-config.php 顶部 require dirname(__DIR__).'/common/bootstrap.php'。另发现 gen-config.php secure_yaml() 的 url-test/fallback 替换正则原为多行 YAML 设计，订阅商改行内格式后替换结果 url 值粘连 interval 丢逗号（url: http://...generate_204interval: 86400）导致 mihomo Parse config error 起不来；已改兼容两种格式并保留中间分隔符。成功生成后写 proxy/sub_updated.txt 时间戳供后台展示。
- **依据**：本次修复：proxy/gen-config.php（require bootstrap + secure_yaml 正则重构 + sub_updated.txt）
- **更新**：2026-09-16

## 代理后台四小问题修复清单
- **结论**：2026-09-16 后台代理页四小问题修复：①订阅卡片「更新时间从未」= 后端 proxy_get 从不返回 sub_updated 字段（前端引用不存在的字段），已由 gen-config 写 proxy/sub_updated.txt + proxy_get 读文件按订阅数展开数组返回；②节点测速显示 0ms = mihomo history 失败测试 delay 记为 0，mihomo_nodes() 已过滤 delay<=0 为 null，前端 render/缓存同步处理 0 为无效；③前端测速 URL 写错 /proxy_mihomo_direct.php（实际文件 /proxy/mihomo-direct.php，根目录无此文件 → 404），已修正，且 mihomo-direct.php require 路径 __DIR__.'/common/bootstrap.php' 也错（应为 dirname(__DIR__).'/common'）；④节点排序下拉 #node-sort 从未绑定 change 事件（sortBy 永不更新），已补监听。死代码清理：删除 proxy_node_delay 路由（admin.php 白名单+路由块）及其唯一依赖 mihomo_delay/_mihomo_delay_single/_mihomo_delay_parallel/MIHOMO_TEST_URLS（内部调用无定义的 mihomo_base/mihomo_secret 属坏路径），删除 admin-proxy-nodes.js 的 window.selectNode（无调用）。前端 JS 改动已 bump admin/proxy.html 版本号 v2→v3。
- **依据**：本次修复：api/admin-routes/proxy.php、api/admin.php、common/proxy-mihomo-api.php、common/proxy-mihomo-ops.php、static/js/admin-proxy-{nodes,nodes-render,nodes-util,sub,proxy}.js、admin/proxy.html、proxy/mihomo-direct.php
- **更新**：2026-09-16

## 营销激励：注册赠额与每日签到
- **结论**：签到+注册赠额功能：配置存 settings 表（signup_bonus / checkin_enabled / checkin_min / checkin_max），管理端 admin/settings.html「营销激励」区块，用户端 user/wallet.html 签到卡片；签到防重靠 user_checkins 表 (user_id,check_date) 唯一约束（迁移 v21），入账均走 billing_credit type='grant' 全额计入赠送额度
- **依据**：common/checkin.php、common/register.php（register_create 末尾赠额）、api/user-routes/wallet.php（checkin_status/checkin 路由）、api/admin-routes/settings.php（marketing_settings/marketing_set）、common/migrate.php v21、install/schema.sql
- **更新**：2026-09-16

## 金额系统安全审计与修复
- **结论**：金额安全审计（2026-09-16）：修复两高危漏洞——① billing_apply 扣费 balance 与流水 balance_after 均 clamp ≥0，杜绝充值小额后透支白嫖；② billing_charge 扣费累加 quota_used 后立即失效该密钥 auth 缓存行，封顶实时生效（原 15s TTL 窗口可被打穿）；另修 auth_cache_negative Redis 键错位（'auth:auth:xxx'→'auth:xxx'）恢复暴力枚举防护
- **依据**：common/billing-core.php（GREATEST clamp + 扣费后 auth 缓存失效）、common/auth-cache.php（负缓存键修复）、实测脚本验证
- **更新**：2026-09-16

## 管理员凭据入库与密码哈希 Argon2id 升级
- **结论**：管理员认证唯一来源为 admins 表（安装/迁移写入，config.php 不再存 admin 段）；密码哈希全面 Argon2id（PASSWORD_ARGON2ID），登录成功时旧 bcrypt 懒迁移；billing_operator() 优先取会话 admin_name（登录路由写入），config.admin.user 仅兜底。
- **依据**：common/auth.php admin_login、common/users.php user_login、common/migrate-steps.php、install/do-config.php、api/admin-routes/auth.php、common/billing-helpers.php
- **更新**：2026-09-16

## config.php 彻底移除管理员凭据
- **结论**：common/config.php 已删除 admin 段（user/pass_hash 均不落文件），认证与操作者名全部以 admins 表为来源；billing_operator() 无会话时从 admins 表取首个启用管理员名，最终兜底 'admin'。安装升级流程仍读旧 config 的 admin 段仅作一次性迁移兼容。
- **依据**：common/config.php、common/billing-helpers.php billing_operator()、install/do.php、install/do-config.php、common/migrate-steps.php
- **更新**：2026-09-16

## groq 403 与 NVIDIA 410 故障排查
- **结论**：groq 403 根因是 Groq 对香港/亚洲数据中心 IP 风控（连伪造 key 都 403=IP 先于鉴权被拒），须走美国原生节点；groq 流量走 MATCH→「宝可梦」组而非「AI服务」组（config.yaml 规则无 groq.com 专属规则），切组要在后台节点管理把「宝可梦」固定美国节点（cache.db 持久化，重启保留）。顺带修复 groq base_url 缺 /chat/completions + 模型 llama-3.1-8b-instant 已下架（换 openai/gpt-oss-120b/20b/qwen3.8-27b）。NVIDIA 410 = 配置模型 z-ai/glm-5.2 已 EOL(2026-08-21)，且 NVIDIA key 按模型授权（未授权模型返 404 Function not found），实测可用: nvidia/nemotron-3.5-lightning-30b-a3b(8s)/z-ai/glm-5.3-flash(慢不稳定)/deepseek-ai/deepseek-v4-flash-0731(22s 超网关测试20s)/meta/llama-3.2-11b-vision-instruct(13.8s vision)；b.ai 400 credit insufficient = 上游账户余额 0 需充值（网关无法修复）。
- **依据**：2026-09-18 实测：groq 美国01节点 200 vs 香港/新加坡/日本全 403；NVIDIA 逐模型探测 404 Function not found for account；b.ai 全模型 balance=0
- **更新**：2026-09-17

## 测试连接显示模型与耗时
- **结论**：「测试连接」成功提示已恢复显示模型+耗时：source_probe_test 现在返回 model（测试用首模型）与 ms（curl TOTAL_TIME 毫秒），admin/user 两端 source_test 路由透传，前端 App.flash 显示「连接正常（模型 xxx · xxxms）」。balance 查询不受影响（仍只显示余额）。改 JS 记得 bump sources.html 版本号（v4）。
- **依据**：2026-09-18 实现：common/probe-source.php source_probe_test 返回 +model/+ms（curl total_time）；source_probe_http 返回 +ms；api/{admin,user}-routes/source-test.php source_test 成功透传 model/ms；static/js/{admin,user}-sources.js sourceProbe 拼接显示（模型 xx · xxxxms）；sources.html v3→v4
- **更新**：2026-09-17

## 谷歌Gemini源接入方式
- **结论**：谷歌 Gemini 源接入要点：base_url 必须用 OpenAI 兼容端点 https://generativelanguage.googleapis.com/v1beta/openai/chat/completions（注意是 v1beta 不是 v1，/v1/openai/* 返回 404），protocol=openai + Authorization Bearer 即可，无需改代码；之前 401 是 base_url 配成了 Gemini 原生端点 /v1beta/interactions（该端点要求 x-goog-api-key 头且请求体不同，且 x-goog-api-key 与 Bearer 混用会被拒）。模型 ID 带/不带 models/ 前缀均可调用。
- **依据**：2026-09-18 实测：谷歌源 key 为 OAuth 格式(AQ. 前缀)不能走 x-goog-api-key+原生端点混用；正确接入 = base_url 用 https://generativelanguage.googleapis.com/v1beta/openai/chat/completions + Authorization Bearer（v1beta 而非 v1！/v1/openai/* 404）；原生 /v1beta/models 需 x-goog-api-key 且不能与 Bearer 混用(401)；模型 ID 带不带 models/ 前缀均可。测试 200(4.9s)/模型列表 58 个
- **更新**：2026-09-17

## 模型列表模糊搜索过滤
- **结论**：来源弹窗「支持模型」输入框兼作模糊搜索：获取模型列表后，在输入框敲关键词即实时过滤下方模型列表（按模型名包含匹配、大小写不敏感，如搜"3"列出所有含3的模型、搜"31"只剩含31的），空输入恢复显示全部；回车/点添加仍走原手动添加逻辑。admin 与 user 端弹窗同步实现，勾选用 data-i 原始索引不受过滤影响。
- **依据**：2026-09-18 实现：static/js/{source-modal,user-source-modal}.js renderModels(keyword) 支持模型名包含过滤（大小写不敏感，data-i 保留原始索引保证勾选写回）；#models-input 加 input 事件实时过滤；placeholder 与 models-tip 文案更新；admin/user sources.html 弹窗 JS v2→v3。models-box 已有 max-height:220px 滚动
- **更新**：2026-09-17

## 停用源模型仍显示排查
- **结论**：排查经验：/v1/models 模型列表不会泄漏停用源（WHERE status=1 过滤 + 停用即 cache_clear）；用户报告"停用后模型还在"时，先查启用源是否有同名模型（模型 id 带 tier 前缀+源内全名，客户端短名显示会撞名），勿用裸模型名匹配判定泄漏。
- **依据**：2026-09-18 排查"停用源模型仍出现在 /v1/models"：代码正确（sources_for_user→sources_enabled 有 WHERE status=1 过滤），端到端实测停用(UPDATE+cache_clear)后立即生效。用户看到的"泄漏"是假阳性：同名模型跨源（deepseek-v4-flash 同时配置在停用的 DeepSeek 和启用的日日新；glm-5.3-flash 在停用的 b.ai 和启用的 NVIDIA(z-ai/glm-5.3-flash)），客户端显示短名导致误判。Redis sources_enabled 有 60s TTL，停用会调 cache_clear('sources') 立即清除。诊断时 Redis 缓存含旧数据是因为历史残留+裸名匹配误判。
- **更新**：2026-09-17

## 谷歌源模型取舍Lite优先
- **结论**：谷歌免费 tier 源的可用模型取舍：能写代码且额度宽裕的是 gemini-3.5-flash-lite 与 gemini-3.1-flash-lite（RPM15/RPD500），非 lite 的 flash 系只 RPD20；Live/audio 系列全部仅支持 WebSocket 不可走 HTTP。已把 lite 排谷歌源模型列表首位。
- **依据**：2026-09-18 谷歌源(41)模型列表调整：Lite 版优先。用户 Google AI Studio 免费 tier 限额：3.5-flash-lite / 3.1-flash-lite 为 RPM15/RPD500（宽裕），3.6/3.7/3.8-flash 仅 RPD20（一天20次）。Live 系列(3.8-live 等)虽显示无限制但只支持 WebSocket bidiGenerateContent，HTTP chat/completions 全部 400。实测 lite 写代码 200(2-3s)。新 models 顺序：[3.5-flash-lite, 3.1-flash-lite, 3.6-flash, 3.7-flash, 3.8-flash, 3.5-flash, 2.5-flash, 2.5-pro, 2.5-flash-lite, 3.5-transcribe]，vision 4 个。测试连接 200/2.1s，模型列表 58 个。
- **更新**：2026-09-17

## groq与NVIDIA免费模型配置
- **结论**：免费模型配置：groq 免费=groq/compound(+mini)，NVIDIA 免费可用=nemotron-3.5-lightning-30b-a3b/glm-5.3-flash/nemotron-3-super-120b/nemotron-3-ultra-550b/laguna-xs-2.1/muse-glimmer-30b；NVIDIA 的 deepseek-v4-flash-0731 已近下线须移除。build 平台显示名(glm-5-3)与 API ID(glm-5.3 带点)不同，需实测确认。
- **依据**：2026-09-18 groq 源(12)与 NVIDIA 源(3)模型配置更新：groq 免费模型为 groq/compound 与 groq/compound-mini（定价表价格列为 -），已排前两位；gpt-oss-120b/20b/qwen3.8-27b 收费（qwen 最贵 $4/1M out）。NVIDIA 实测免费可用：nemotron-3.5-lightning-30b-a3b(200/3.2s)、z-ai/glm-5.3-flash、nemotron-3-super-120b-a12b、nemotron-3-ultra-550b-a55b、poolside/laguna-xs-2.1、meta/muse-glimmer-30b；移除 deepseek-ai/deepseek-v4-flash-0731（build 平台标注 5 天后下线）；gemma-4-31b-it/kimi-k3 超时未授权。NVIDIA 模型列表共 82 个可拉取。
- **更新**：2026-09-17

## 模型标签系统 model_meta
- **结论**：模型级标签存 model_meta 表(source_id+model_id 唯一): speed_ms/is_free/vision/coding/chat; 后台与用户端弹窗每模型勾选,「一键测速」批量写延迟; /v1/models 输出 labels 并按「免费优先→速度快优先」排序; pick_source/pick_random_source 同模型多源时同样免费+快优先。
- **依据**：common/model-meta.php(读写辅助) + migrate.php v24 建表 + v1/models.php _models_dedup_and_attach_caps + common/source-selector.php 排序 + api/*-routes/source-test.php source_speed_test
- **更新**：2026-09-17

## API源列表页重构
- **结论**：API源列表页已对齐最新页面写法（2026-09）：管理端与用户端头部均加「启用 N / 停用 N」统计徽章；管理端补空状态引导行并接线 source_clone 克隆按钮（副本+停用+密钥复制，同平台多 Key 主备刚需）。JS 版本号 bump 到 v5。
- **依据**：static/js/admin-sources.js v5（统计徽章+空状态+克隆）、static/js/user-sources.js v5（统计徽章）；admin/user sources.html 引用 bump；后端 source_clone 早已就绪（api/admin-routes/source-manage.php）；wiki 卡片 前端/来源管理.md 已同步
- **更新**：2026-09-18

## 后台布局响应式与汉堡抽屉
- **结论**：后台布局响应式重构（2026-09）：内容区 .container 去掉 max-width:1400px 上限，桌面全屏铺满无右侧空白（flex:1 自适应减侧边栏）；窄屏 ≤900px 侧边栏转汉堡抽屉（三线按钮变✕、遮罩/✕/点导航项三入口关闭、body.nav-open 锁滚动、resize 回桌面自动清理）。旧 640px 顶部横排导航已删除。sidebar.js 为全站公共注入点，改布局只动这一处+CSS。
- **依据**：本次实现：static/css/admin-layout.css（.container 去 max-width + .hamburger/.nav-mask/.drawer-close 及 @media max-width:900px 抽屉）、static/js/sidebar.js（initDrawer 注入汉堡/遮罩/✕，resize 清理）、admin-components.css 删除旧 640px 横排逻辑；全站 16 个 HTML 引用 bump（admin-layout.css?v=7、admin-components.css?v=6、sidebar.js?v=2）；wiki 卡片 API调用层与公共组件.md 已同步
- **更新**：2026-09-18

## 获取模型列表图片勾选判定
- **结论**：「从API获取模型列表」图片能力判定只信上游权威字段 input_modalities（含 image 才勾选），字段缺失/非数组一律不勾——不做按模型名猜测（guess_vision_model 已从活跃路径移除，避免"勾了但上游不支持图片"误导）；前端手动添加模型默认也不预勾图片，由用户确认。残留死代码：probe-models.php 的 api_fetch_models()（无调用方）仍引用 guess_vision_model。
- **依据**：common/probe-source.php source_probe_models() + static/js/{source-modal,user-source-modal}.js（删 guessVision）；实测日日新 sensenova-6.8-flash-lite vision=YES 其余 no
- **更新**：2026-09-24

## 编程能力参考数据coding_ref
- **结论**：编程能力参考（coding_ref）已落地：数据源=OpenRouter 官方模型目录（458模型，唯一实测可达的公开源；Artificial Analysis/LMArena/HF API 全 404/不可达），每天解析 description 官方自述编程信号存 S/A/B 分档+来源日期；调度内置在 proxy/keepalive.sh（日期标记文件 runtime/coding-ref.last 自控每日一次，零新增 cron）；model_meta 保存时人工填值优先、留空保留自动值；/v1/models labels 输出 coding_ref/coding_ref_note/coding_ref_at。语言模型如日日新 deepseek 自述纯技术说明不吹编程因此不中标，符合"只信官方"原则。script 新建文件必须 chown www:www（write 工具默认 root:root 600 导致 www 读不到）。
- **依据**：common/migrate.php v25（model_meta 加 coding_ref/coding_ref_note/coding_ref_at）、scripts/fetch-coding-ref.php（OpenRouter 目录解析官方自述）、proxy/keepalive.sh（内置每日一次调度）、common/model-meta.php（人工值优先保留）、v1/models.php labels 输出、前端弹窗 mi-ref-input
- **更新**：2026-09-24

## 编程参考数值化与密钥用途排序
- **结论**：编程参考已从分档升级为 0-100 数值（v26）：coding_ref 改 SMALLINT，旧 S/A/B 迁移为 85/70/55；新增 coding_manual 标记人工覆盖（脚本不覆盖人工值）；client_keys.prefer 存密钥用途（chat/coding），/v1/models 对 coding 倾向密钥按参考分降序、chat 密钥维持免费优先→速度快排序；阈值存 settings.coding_ref_threshold 默认 65，≥65 自动勾「编程」。打分脚本改为「定位语义」驱动（强定位短语→85-90、能力组合→70、弱提及→45-55、无→0），避免营销文案关键词计数造成的虚假精度。新加模型无需操作：脚本全量扫描启用源每日自动标注。注意：PHP 双引号字符串里全角括号会被并入变量名（$threshold）→ 用 {$var} 花括号界定；sources_enabled 有 Redis 60s/APCu 5s 缓存，改 api_sources 后需清缓存才生效；测试密钥必须绑定真实存在的 user_id（auth_resolve_user 查不到用户即判无效）。
- **依据**：migrate v26（coding_ref 改 SMALLINT 数值、coding_manual 列、client_keys.prefer、settings.coding_ref_threshold=65）、scripts/fetch-coding-ref.php 语义打分、v1/models.php 按 prefer 排序、前端密钥表单用途下拉
- **更新**：2026-09-24

## 模型命名模式（前缀可切换）
- **结论**：【补充】tier_model_prefix() 仅用于人读文案（family 模式返回中文档位词）；对外模型 ID 生成必须统一走 model_id_for_tier()（family=族前缀 deepseek/xxx，其余=当前模式档位前缀），用户端 api/user-routes/source-list.php 与 /v1/models.php 都已用它——任何新增"生成模型 ID"的地方禁用 tier_model_prefix 直拼。
- **依据**：2026-09-30 修复：api/user-routes/source-list.php 原用 tier_model_prefix 生成模型 ID（family 模式下 tier_model_prefix 返回中文档位词用于文案，被误当生成用 → 用户端显示"高级/中等"）；已抽公共函数 model_id_for_tier(tier, mid)（family=族前缀，其余=当前模式档位前缀）统一 /v1/models 与用户端 models 接口，v1/models.php 的 $pid 与 source-list.php 均改用它；7 项单测+真实用户 uid=3 模拟输出族前缀全过
- **更新**：2026-09-30
- **已废弃**：~~模型 ID 档位前缀已成可切换命名模式（settings.naming_mode，后台系统设置切换、无缓存立即全局生效）：english=free/mid/high/paid（默认）、english2=free/standard/premium/paid、chinese=免费/中等/高级/付费、family=模型族（deepseek/xxx，档位由密钥类型含括+源推导）。核心在 common/model-tiers.php：model_tier_words() 全档位词解析（任何模式都兼容旧 free/mid/high/paid，旧客户端免改）+ model_tier_prefixes()/tier_model_prefix() 按模式生成 + family_prefix_for_model() 族名 + naming_mode()。family 模式放行裸名/族前缀，同名跨档报 400 model_tier_ambiguous、匹配不到报 400 model_not_found；档位模式裸名仍 400 model_prefix_required（文案按模式动态）。v1/models.php 的 $pid 按 family 用族名前缀。费率/价格规则存裸模型名不受影响。~~（2026-09-30 被新结论替换）

## 编程参考分 coding_ref
- **结论**：编程参考分已从「官方自述词义打分」升级为「真实公开基准」：优先 OpenRouter benchmarks 里的 Artificial Analysis 编程指数 coding_index（0-100，实测），缺失用 DesignArena 代码类 ELO 折算，再无数据才回退官方自述词义；打分函数拆在 scripts/coding-ref-score.php（ref_score_combined/elo_to_score），fetch-coding-ref.php 只负责拉取+落库。解决了"代码强但自述不吹编程（如 deepseek-v4-flash）被漏标"的问题——它现为 56 分。人工值(coding_manual=1)仍优先。
- **依据**：2026-09-30 升级：scripts/fetch-coding-ref.php 数据源从"OpenRouter description 词义"改为 benchmarks 实测基准（or_fetch_catalog 解析 artificial_analysis.coding_index + design_arena.codecategories ELO），打包分策略拆到 scripts/coding-ref-score.php（ref_score_combined：coding_index 优先→ELO 折算 elo_to_score((elo-850)/6,clamp 0-100)→description 词义兜底）；重打分后 deepseek-v4-flash=56(AA 编程指数)、gemini-3.7/3.8-flash=76、glm-5.3-flash=72、qwen3.8-27b=68；coding_manual=1 人工值仍不覆盖
- **更新**：2026-09-30

## 管理后台导航与设置页布局
- **结论**：管理后台侧边栏「更多」为分组下拉（非弹窗）：点按钮向上展开运营/运维两组，点外部或 Esc 收起；导航项增减只改 sidebar.js SETS（kind:'more' + groups）。全站 16 个业务页统一走 sidebar.js 公共渲染（admin/index.php、login.html、panel.html 为跳转页无导航）——"新旧导航不一致"是浏览器缓存旧 HTML 所致，bump 版本号 + 强刷一次即全站一致，无需改 nginx（HTML 无强缓存、js/css 12h + 版本号是既有机制）。
- **依据**：2026-09-30 修订（sidebar.js v1.4.0、16 页 bump?v=4、layout css v9）：用户反馈"更多"弹窗改下拉——已实现：render 中 more 项包 .more-wrap，内 .more-btn + .more-drop（分组下拉：运营/财务费率卡密 + 运维/日志代理设置，当前页 active 高亮），点击展开、点外部/Esc 收起（菜单类允许点外部关闭）、展开态按钮高亮、底部小箭头；移动端抽屉里同样可用（more-btn click 用 stopPropagation 防止触发抽屉自动收起）。旧 .more-mask/.more-panel 弹窗样式已从 admin-layout.css 删除
- **更新**：2026-09-30

## 新增上游协议渠道的加载与部署纪律
- **结论**：新增上游协议渠道的三条硬纪律：①协议模块必须在 protocol 分支内 require_once 按需加载，禁止在 proxy-upstream.php 顶层 require（它是所有渠道必由之路，顶层失败会把 openai/anthropic 一起拖成 500）；②新建 PHP 文件后必须确认权限为 644——PHP-FPM 以 www 用户运行，root 建的 600 文件会 Permission denied；③凭据若可能超过 500 字符，先确认 migrate 步骤 29 已把 source_keys.key_value 放宽为 TEXT，否则 SQLSTATE[22001] 1406。
- **依据**：2026-11-02 WorkBuddy 渠道接入时因新文件权限 600 导致全站 500，proxy-upstream.php 顶层 require 放大故障面；common/workbuddy-*.php、common/migrate.php:36、install/schema.sql
- **更新**：2026-11-02

## 入口文件加载顺序与错误信息泄漏
- **结论**：所有 PHP 入口必须把 common/bootstrap.php 作为第一条 require——它负责 ini_set('display_errors','0')。若业务库先于 bootstrap 加载，库加载失败时 php.ini 的 display_errors=On 会把绝对路径/行号直接写进响应体（PHP 8 的 require 失败是可被 catch(Throwable) 捕获的 Error，所以还会叠加一个 JSON 500，造成「路径泄漏 + 内部错误」双响应）。
- **依据**：2026-11-02 生产实测复现：v1/routes.php 旧顺序（业务库先、bootstrap 后）在库文件不可读时把 /www/wwwroot/... 绝对路径写进响应体；改为 bootstrap 优先后仅输出 JSON。见 v1/routes.php:7-18、common/bootstrap.php:24-25
- **更新**：2026-11-02

## 调试开关与错误收敛入口
- **结论**：项目已有统一调试开关：config.php 的 'debug' 为静态默认，runtime/debug.on 为运行时覆盖，任一为真即 DEBUG=true。排障开、完事关；错误在 common/debug.php 收敛，禁止在业务文件里 echo/var_dump 调试信息。API 路径（/v1/、/api/）绝不开输出缓冲，否则会卡住 SSE。
- **依据**：commit 5e87f76：common/debug.php + debug-hooks.php + debug-render.php + bootstrap.php 装载 + api/admin-routes/settings.php 三接口 + admin/settings.html 开关
- **更新**：2026-11-02

## 反代权限改造导致全站500（relay.php未加载）
- **结论**：新增「反代源权限收口」时必须同步加载依赖：source-perms.php 调用 relay_is_relay_source()/KEY_TYPE_RELAY（定义在 common/relay.php），但 relay.php 无任何文件 require 且权限 600（root建），导致 /v1/models、/v1/chat/completions、用户端源列表、聊天选源全线 500（2026-11-02 实测）。修复：source-perms.php 顶部自行 require_once relay.php（文件自包含，不依赖调用方）+ chmod 644/chown www:www。教训：①权限收口这类被多处引入的公共文件必须自加载依赖；②用户说「测试一下」前先跑真实网关请求，500 会被应用层 catch 吞成通用 JSON，需用 runtime/debug.on 调试开关才能拿到真实异常；③新建 PHP 文件一律 chown www:www + chmod 644，否则 www 读不到（同日 debug-hooks.php/relay.php 均中招）。</conclusion>
<parameter name="basis">common/source-perms.php:7-11（新增 require_once relay.php）、common/relay.php、runtime/debug.log「Call to undefined function relay_is_relay_source() in source-perms.php:22」；实测修复后 /v1/models=200(27模型)、chat=200、非流式/流式/Anthropic协议/计费扣款全通
- **更新**：2026-11-02

## 反代WorkBuddy全链路与SSRF防护
- **结论**：反代(WorkBuddy)全链路已打通并对齐 DSH 插件 dsh-workbuddy-trae-qoder-connect：①模型目录必须读 GET {chat_base}/v3/config（旧的 /console/enterprises/personal/models 在国际版 500；产品文档与桌面客户端阵容一致，国区/国际版同路径）；②国际版(domain 含 workbuddy.ai)网关要求首条消息为 system，否则 400/11128「first message is not system prompt」，按区域前置 "You are a helpful assistant."；③请求头需带 enterpriseId(企业版)/X-IDE-Version/国际版 X-Conversation-* 四件套；④凭据格式 {accessToken,refreshToken,uid,domain,enterpriseId,expiresAtMs}，AES 加密存 source_keys；⑤权限双向隔离：key_type=6(反代)且 users.relay_enabled=1 才能建反代密钥，反代密钥只路由反代源、普通密钥禁入反代源（实测4场景全过）。另：SSRF 防护 common/url-guard.php（协议+端口白名单、内网/169.254/IPv6回环、DNS解析层二次校验、timeout getent 防 DNS 黑洞阻塞）已接入 admin/user 两端 source_save。
- **依据**：common/url-guard.php（新增，24项单测）、common/workbuddy-catalog.php（/v3/config）、common/workbuddy-upstream.php（system 前置）、common/relay.php+source-perms.php、api/admin-routes/users.php（user_relay_toggle）、static/js/{admin-users,user-keys-dialogs,user-common-20261102}.js；实测：目录24模型、反代 chat 200/1.48s、双向隔离4场景全过；commit d31ec71
- **更新**：2026-11-02

## 反代渠道全量功能与FPM禁用函数陷阱
- **结论**：反代渠道已全量对齐 DSH 插件功能面：①扫码登录（POST /v2/plugin/auth/state?platform=CLI → authUrl → 轮询 /v2/plugin/auth/token → /v2/plugin/login/account 拿 uid）实现为无状态（state 前端持有，上游对不存在 state 也返回同样 11217，过期只能靠前端倒计时）；②积分 POST {billing_base}/v2/billing/meter/get-user-resource（信封 data.Response.Data.Accounts，需逐套餐 clamp 后相加；企业号走 get-enterprise-resource）；③签到 checkin-status / daily-checkin，code=10001 必须按文案区分「已签/国际版无活动/企业版不支持」，国际版实测无活动须报 unsupported 不可谎报已签；④档位实测用哨兵拒绝法（baseline 必通→随机哨兵被接受=不校验→被拒才逐档扫描），实测 deepseek-v4.1-flash-sg 全 5 档；⑤模型目录 /v3/config 的 credits 字段可解析倍率（"x0.34 credits"→0.34）。网关侧 WorkBuddy 源必须原样透传 reasoning_effort（通用归一化会把 max 改写为 xhigh、表外值删掉，档位实测就白测）。关键生产教训：PHP-FPM 的 disable_functions 禁了 exec/system/popen/proc_open（但未禁 shell_exec），能力检测必须精确判断「本函数要调用的那一个」，按集合判断会误判 → 线上保存 500 而 CLI 测试通过。
- **依据**：common/workbuddy-{login,billing,probe-effort,catalog}.php、api/admin-routes/workbuddy.php（7个wb_*路由）、static/js/source-modal{,-models,-relay,-relay-ops}.js、common/url-guard.php；实测：登录双区域返回授权链接、积分247、目录24模型带倍率、档位5档、反代对话200/1.45s、effort=max透传、双向隔离；commit 4d47379
- **更新**：2026-11-02

## 前端脚本作用域与缓存陷阱
- **结论**：【补充教训】①跨 <script> 的顶层 const 是全局词法绑定，不是 window 属性：判断另一个脚本里的模块是否存在必须用 `typeof Xxx !== 'undefined'`，写成 `window.Xxx` 恒为 undefined（本次导致反代 Tab 点击无反应，整块 mountTabs 被静默跳过）。②bump 查询串（?v=N）对 12h 静态缓存不可靠，本次仍踩坑：用户拿不到新 JS 导致修复不生效——改文件名（-20261102 后缀）才是根治，知识库此前已记录却仍先用 ?v=，以后改 JS 一律直接改文件名。③模块化 JS 缺依赖时不要静默失效：console.error + 用户可见提示，否则线上表现为「按钮点了没反应」且日志无痕迹。④脚本引用顺序应按依赖排列（被依赖的在前），并对可选模块做 typeof 降级兜底。
- **依据**：source-modal-20261102.js（typeof 判断替代 window.X）、admin/sources.html 脚本引用顺序；本次先 bump ?v=10→11 后用户仍加载旧文件、点 Tab 无反应；commit be6b90c
- **更新**：2026-11-02

## 模型目录 model_catalog（Step A 已落地）
- **结论**：模型已提升为全局一等对象：migrate 版本 32 建 model_catalog（model_name 唯一，status 控可见，capabilities 用 TEXT 存 JSON，MySQL 5.7 兼容）+ model_aliases（旧档位前缀 ID→裸名，516 条），从 api_sources.models+model_meta 幂等回填（47 行）。后台新增「模型」页（admin/models.html + admin-models-{render,actions}-20261109.js），API = route=models/model_save/model_toggle。三步定价视图：price(全站精确价)→source_price_count(源级价条数)→price_default(全站 '*')，避免把「吃默认价」误判成「未定价」。对外 /v1 路由与计费路径未改（别名表供 Step D 用）。实测 47 模型中 45 个近 30 天 0 请求、45 个无专属价。
- **依据**：common/model-catalog.php + common/model-catalog-stats.php + api/admin-routes/models.php + migrate.php 第31步(DB_MIGRATION_VERSION=32)；docs/model-layer-refactor.md
- **更新**：2026-11-09

## 模型分层改造 Step B/C/D 落地
- **结论**：模型分层改造 Step B/C/D 已全部落地（2026-11-09）：①计费 billing_price 改三级权重 源+精确3 > 全站+精确2 > 源+通配1 > 全站+通配0（此前源通配会遮蔽全站精确价）；②模型标签以 model_catalog 为准（is_free/vision/coding/coding_ref/coding_manual），model_meta 只剩按源的 speed_ms/speed_at，标签保存同时写目录；③路由改查 abilities 物化索引（migrate v33 建表，4700 组新旧选源等价性比对 0 不一致），settings.route_use_abilities=1 已开、代码默认 '0' 可回滚，索引空时自动回退扫描保住 '*' 透传；④对外模型 ID 去档位前缀，/v1/models 输出裸名一模型一行且只出 status=1，旧前缀 ID 走 model_aliases 全兼容（516 条全量验证），settings.expose_bare_model_ids 默认 1 可回滚。auto 选源已排除隐藏模型。sidebar.js 按项目约定改文件名 static/js/sidebar-20261109.js（旧地址留兼容垫片）。
- **依据**：common/billing-helpers.php、common/model-meta.php、common/abilities.php、common/source-selector.php、common/model-resolve.php、v1/models.php、v1/model-selector.php、migrate v33、settings.route_use_abilities/expose_bare_model_ids
- **更新**：2026-11-09

## 反代渠道扩展架构与服务器出境约束
- **结论**：反代渠道扩展架构与网络约束（2026-11-09）：协议登记统一在 common/relay.php 的 relay_protocols()，实现按渠道拆 common/<name>-{auth,token,device,profile,catalog,upstream,stream,eventstream,messages,tools,response}.php，分派在 common/proxy-upstream.php 按需 require（顶层禁止），权限走 source-perms.php 的 relay 分支（KEY_TYPE_RELAY=6）。已登记 6 家：workbuddy（已验证在用）、qoder（真机端到端验证通）、kiro（AWS SSO 设备码，代码完成待用户授权）、iflow（API Key，待用户 key）、qwen-code（被 chat.qwen.ai WAF 拦 + 免费额度停）、gemini-cli（代码完成但服务器连不上 Google）。关键约束：本机出口直连境外基本不通（oauth2.googleapis.com / cloudcode-pa / api.openai.com 全 000，api.anthropic.com 403 可达，国内域 200），mihomo 节点境外失效、proxy_config()=NULL，所以 Gemini CLI/Codex/Grok 这类境外渠道在修好代理前不可用；AWS(AWS OIDC) 与国内站点可达。后台「反代/普通源」分层走 source-list 接口的 is_relay/relay_name（数据源 relay_protocols），前端不再镜像协议表。
- **依据**：common/relay.php（6 个协议登记）、common/{qoder,iflow,qwencode,kiro,geminicli}-*.php、common/proxy-upstream.php、docs/relay-providers-research.md、实测网络矩阵
- **更新**：2026-11-09

## 出境网络修复与 mihomo 代理启用
- **结论**：出境网络已修复（2026-11-09）：旧机场订阅套餐 2026-10-12 到期且域名 jkun.waimaosass.icu 被 DNSPod 封禁（HTTP 302 → dnspod.qcloud.com/static/webblock），换新订阅 link123.52pokemon66.cc（套餐到期 2026-12-12）后重生成 config.yaml 并重启 mihomo；关键一步是把 settings.proxy 从 manual/空 host 改为 mihomo 模式端口 7890（此前 proxy_config() 返回 NULL，导致「走代理」的源实际仍直连）。节点组「宝可梦」原指向美国01（超时），切到日本01 Vless 后境外全部可达。实测：经代理 oauth2.googleapis.com 400、cloudcode-pa 404、api.openai.com 404；谷歌源 #41 用 forward_request 真实调用 gemini-3.5-flash-lite 返回 200「网络」；Gemini CLI 假凭据 refresh 得到 Google 真实 400 invalid_grant（证明请求格式正确）。反代可达性探测改为「直连优先、失败再走代理」并带 via 字段，境外渠道不再误报不可达。
- **依据**：proxy/sub_url.txt、settings.proxy（mihomo 模式 7890）、common/relay-probe.php、实测 curl 与 forward_request
- **更新**：2026-11-09

## 请求载荷记录开关与不截断分段
- **结论**：请求载荷记录改为一键开关（settings.payload_log，默认0=关）：关=网关既不压缩落盘也不写库正文、日志页无「查看请求」按钮并显示关闭提示；开=完整落盘绝不截断，落盘失败降级写库时单流超2MB用 mb_strcut 分段存 request_payload_parts 表（拼回逐字节一致），彻底废除旧的 65535 截断。迁移版本 36 建表。
- **依据**：2026-11-10：common/payload-store.php（payload_log_key/payload_log_enabled/payload_chunks/payload_db_fallback/payload_parts_write/payload_parts_read）、common/proxy-logger.php（开关判定+去 65535 截断+分段入库）、api/admin-routes/{logs,settings,dashboard}.php、common/migrate-payload.php 步骤31、install/schema.sql、static/js/admin-settings-20261110.js（开关卡片）、static/js/admin-logs-20261110.js（关闭提示）、static/js/admin-logs-render-20261110.js（20万字符预览防排版卡死）。实测 18 项自检全过 + 真实流量验证：关闭后新日志 payload_path/request_body 均 NULL。
- **更新**：2026-11-09

## 用户五级与密钥多档位（2026-11-10）
- **结论**：用户等级改为五级：0=初级（免费档）1=中级（免费+中等）2=高级（免费+中等+高级）3=赞助（公共档位同高级 + 可独占一条管理员绑定的上游源，免费/付费赞助看绑的源）4=特权（全档位含公共付费 + 不限速）。密钥类型由单选改成复选，`client_keys.key_tiers` 存掩码（免费1/中等2/高级4/付费8），旧 `key_type` 一次性换算（NULL/5→15、3→7、4→8、6→0）。公共付费档只对特权开放；赞助用户用自己的绑定源不受档位限制（`source_route_allowed` 的自有源分支）。等级/档位/限速配置集中在 `common/user-levels.php` 的 `user_level_defs()`。
- **依据**：common/user-levels.php、common/migrate-levels.php（迁移 37）、common/users.php（key_tier_mask/key_mask_allows_tier/key_type_from_mask）、common/source-perms.php、api/{user,admin}-routes/keys.php、api/admin-routes/users.php；规格见 docs/user-levels-spec.md
- **更新**：2026-11-10

## 等级限速（账号+IP+并发）
- **结论**：v1 网关在选源之后做等级限速：账号维度 `rl:w:acct:{keyId}:{分钟}`、IP 维度 `rl:w:ip:{IP}:{分钟}`（上限=账号×2）、并发维度 `rl:c:{keyId}`（ZSET 过期自愈），实现于 `common/rate-limit-redis.php`（Redis 不可用 fail-open）。超限返回 429 + Retry-After。**付费赞助豁免**仅当 等级=3 且 本次路由源 `user_id`=该用户 且 源 tier=3（付费）——按选源结果判定，客户端无法声明。用户等级读取带 APCu10s/Redis30s 缓存（`user_level_of`），改等级时 `user_level_forget` 失效。
- **依据**：common/user-levels.php（user_level_rpm/user_level_conc/user_level_of）、common/rate-limit-redis.php、v1/index.php（选源后限速块 + v1_rate_limit_reject）、api/admin-routes/users.php
- **更新**：2026-11-10

## CDN 真实 IP 解析
- **结论**：套 CDN 后 REMOTE_ADDR 是边缘节点，必须取真实客户端 IP 才能做 IP 限速。新增 `common/client-ip.php`，`client_ip()` 改为 CDN 感知：`cdn_mode=off|cloudflare|proxy`；仅当来源在受信网段（CF 官方段或 `cdn_trusted_cidrs`）才采信 `CF-Connecting-IP`/`X-Forwarded-For`，否则回退 REMOTE_ADDR 防伪造。后台「系统设置→CDN 真实 IP」可配（api/admin-routes/settings-cdn.php，路由 cdn_settings/cdn_set）。已接入登录失败限速、注册审计、卡密兑换、公共接口限频。
- **依据**：common/client-ip.php、common/request_helpers.php、api/admin-routes/settings-cdn.php、admin/settings.html + static/js/admin-settings-cdn-20261115.js；settings.cdn_mode 已设 cloudflare
- **更新**：2026-11-10

## 冷却期不再报 503 而是 429
- **结论**：源级冷却期间选源失败，旧行为报 503「没有可用的 API 源」，客户端误判服务不可用。新增 `common/source-cooldown-wait.php`：选源失败时扫冷却中的候选源，限流原因返回 429 + Retry-After（含剩余秒数），凭据失效/上游故障返回 503 + Retry-After，均带具体原因；无冷却才走原 503 文案。
- **依据**：common/source-cooldown-wait.php、v1/model-selector.php（cooldown_reject_if_waiting 三处）
- **更新**：2026-11-10

## 多档位密钥与限速联调修复（2026-11-10）
- **结论**：前端改造完成：公共组件 `static/js/key-tiers-20261110.js`（复选/描述/等级掩码）被用户端、管理端密钥弹窗与后台用户页共用。联调中发现并修复两个真 bug：①并发槽位原本在脚本 shutdown 才释放，客户端收到响应后立即发下一个请求会误判并发超限（背靠背 seq2=429）→ 改为上游调用结束即释放，shutdown 仅作兜底；②`key_type_update` 用 rowCount 判断存在性，新值与旧值相同（rowCount=0）会误报「密钥不存在」→ 改为前面已查出行即视为成功。
- **依据**：v1/index.php（proxy_with_failover 后 rl_conc_release）、api/admin-routes/keys.php（affected=1 + curMask 允许保留历史越权档位）
- **更新**：2026-11-10

## 历史越权档位的保留规则
- **结论**：管理员改密钥档位时，允许保留「历史上已授过、按新规则超出用户等级」的位（如旧全权限密钥含付费档），只禁止**新增**越权档位：判定条件 `(newMask & ~(allowed | curMask)) === 0`；前端改类型弹窗会提示「含历史付费档，保存时保留」并把超额位一并提交，避免一保存就悄悄降权。
- **依据**：api/admin-routes/keys.php（key_type_update 的 curMask 分支）、static/js/admin-keys-20261110.js（extraTiers）
- **更新**：2026-11-10

## 反代权限并入特权与用户改档位（2026-11-11）
- **结论**：移除 users.relay_enabled 逐用户开关（后台用户页「开/关反代」按钮删除，API user_relay_toggle 删除）；反代密钥(key_type=6)改由等级判定：仅 level>=4（特权）可创建，反代源只对反代密钥开放的隔离不变。数据库列保留但代码不再读写。用户端新增 `key_tiers_update` 允许改自己已有密钥档位：按本人等级二次校验（越界403/非本人404/反代密钥400），历史超额档位保留、只禁新增。
- **依据**：common/users.php（user_can_create_key_type(6) 改 level>=4）、api/admin-routes/users.php、api/user-routes/keys.php（key_tiers_update）、api/user-routes/profile.php（can_relay）、static/js/{user-keys-20261111,user-keys-dialogs-20261111,admin-users-20261111,admin-keys-20261111}.js
- **更新**：2026-11-11

## 特权可见付费档（2026-11-12）
- **结论**：KeyTiers 组件档位从 3 档扩展为 4 档，付费档仅在 allowedMask 含 bit3（特权 level=4）时渲染；非特权等级看不到也不可选。此前前端只渲染三档，导致特权用户无法通过界面创建付费档密钥（后端允许 15）。实测特权建 tiers[0,1,2,3] → 200，落库 key_type=5/key_tiers=15。
- **依据**：static/js/key-tiers-20261112.js（TIERS 四档 + 渲染条件）、user/keys.html、admin/{keys,users}.html 引用更新；common/user-levels.php 特权 tiers=15
- **更新**：2026-11-12

## 日日新429根因与密钥级冷却（2026-11-10）
- **结论**：日日新(SenseNova)的 429 实测响应体是 `{"error":{"message":"rpm exhausted","type":"quota_exceeded_error","code":"8"}}`，即**每个上游 Key 自己的每分钟 RPM 打满**，且不带 Retry-After。5 个 Key 同时 429 = 工具突发请求把每个 Key 的 RPM 都打满了，不是密钥失效、也不是网关误判。修复/改进：①新增 `common/key-cooldown.php`，某 Key 撞限流后在该分钟窗口内跳过它（Redis kcd:<id>），成功即解除；②本轮所有 Key 都在冷却时直接返回「源内密钥均在限流冷却，约 N 秒后恢复」且**不延长源级冷却**（否则源会被续命成永久冷却）；③载荷记录关闭时也保留 1KB 上游错误到 request_logs.upstream_error，429/400 排查不用再靠猜。
- **依据**：common/key-cooldown.php、common/proxy-retry.php（跳过/标记/清零 + tried===0 提前返回）、common/proxy-failover.php（key_cooldown 不写源冷却）、common/proxy-logger.php（关闭载荷时保留错误片段）；实测 try_source_keys：第1轮 calls=1 全 429，第2轮 calls=0 直接返回 retry_after=29
- **更新**：2026-11-10

## 反代与模型档位可并存（2026-11-13）
- **结论**：反代不再是互斥类型：key_type=6 只表示可走反代渠道，key_tiers 掩码决定可走哪些普通档位，两者可并存。纯反代(key_tiers=0)仍只能用反代源；反代+档位则反代源与对应普通源都可用；普通密钥禁止 0 档。改档位时若原 key_type=6 必须保持，否则会被降级成普通密钥（实测踩过：key_tiers_update 曾用 key_type_from_mask(0) 把反代键改成 3）。管理端改档位从 curRow 判定是否反代，避免前端未回传 key_type 时丢失反代属性。
- **依据**：common/source-perms.php（反代键按掩码放行普通源）、api/user-routes/keys.php（创建/改档位保持 6）、api/admin-routes/keys.php、static/js/{user-keys,user-keys-dialogs,admin-keys,admin-keys-render}-20261113.js
- **更新**：2026-11-13

## 流式429不结束对话（2026-11-13）
- **结论**：流式请求遇到上游 429/源冷却时不再返回 429 结束对话，改为 SSE 注释行保活 + 等待重试：选源失败抛 NoSourceException（common/wait-no-source.php），v1/index.php 循环捕获后每 3–15s 发 `: 上游限流...` 注释并 sleep；上游返回 429 时重试整次请求。非流式保持快速失败（避免占满 PHP-FPM worker）。实测冷却 18s 期间 2 条注释、18.8s 后 200 完整流。代价是等待期间占用一个 worker。
- **依据**：common/wait-no-source.php、v1/model-selector.php（wait_no_source_throw）、common/source-cooldown-wait.php、v1/index.php（等待循环 + v1_stream_wait_comment）
- **更新**：2026-11-13

## 反代勾选入口补齐与密钥页按钮收拢（2026-11-13）
- **结论**：改密钥类型/档位弹窗此前没有反代勾选框（只有新建弹窗有），已补：特权用户或已是反代的密钥显示，保存传 relay 0/1，后端切换 key_type 并校验特权（非特权 403）。用户端密钥页行内 7 个按钮收拢为「设置 + 删除」，设置弹窗聚合档位/反代、封顶、DS、熔断、用途、启停。档位复选框改胶囊样式 CSS（主题变量，深/浅色通用）。
- **依据**：api/user-routes/keys.php（relay 字段）、api/admin-routes/keys.php（relay 字段 + 特权校验）、static/js/{user-keys,user-keys-dialogs,admin-keys}-20261114.js、static/css/key-tiers-20261113.css
- **更新**：2026-11-13

## 模型ID与命名模式统一（2026-11-14）
- **结论**：/v1/models 与用户端模型列表不再由 expose_bare_model_ids 决定格式，而是**始终按 settings.naming_mode 输出**：english/english2/chinese=档位前缀（free/standard/免费…），family=族前缀（deepseek/xxx）。expose_bare_model_ids 语义改为「是否额外兼容裸名调用」（默认1，旧客户端过渡）。实测：family 模式列表 deepseek/deepseek-flash 且前缀/裸名均可调；english 模式列表 high/deepseek-flash，high 前缀可调、free 前缀报无源、裸名兼容可调。
- **依据**：v1/models.php（去掉裸名分支）、v1/model-selector.php（前缀为主 + 裸名兼容）、api/user-routes/source-list.php、api/admin-routes/settings.php、static/js/admin-settings-routing-20261114.js
- **更新**：2026-11-14

## 日志错误列完整显示（2026-11-14）
- **结论**：请求日志列表与合并模式的错误列原来是 `ellipsis + title` 单行截断，长错误看不到全文。改为 `white-space:pre-wrap; word-break:break-word; max-width:420px` 完整换行显示；上游原始错误体仍在「查看请求」弹窗里查看。JS 换新文件名避免缓存。
- **依据**：static/js/admin-logs-render-20261114.js、static/js/admin-logs-group-20261114.js、admin/logs.html
- **更新**：2026-11-14

## 日日新400 InvalidParameter与消息清洗重试（2026-11-14）
- **结论**：客户端（工具调用场景）会把 assistant 的 `reasoning_content`、`content:null` 原样回传，日日新(SenseNova) 对这类消息返回 400 `inference request is invalid / InvalidParameter`。网关新增兜底：仅当上游返回 400 且错误体像参数问题（invalid_parameter/invalid_request…）时，用清洗后的消息重试一次——去掉 reasoning_content、assistant 的 null content 改空串、丢弃既无 content 又无 tool_calls 的空 assistant。正常请求不动，避免影响依赖 reasoning_content 回传的 Kmi/思考模型。
- **依据**：common/upstream-sanitize.php（upstream_invalid_param/sanitize_chat_messages）、common/proxy-retry.php（400 时清洗重试）；request_logs 34925（MS-DIAG 显示 content=N/tool_calls=1/reasoning_content=Y）
- **更新**：2026-11-14

## 缩短429等待节奏（2026-11-14）
- **结论**：为减少体感卡顿：上游429重试首轮 5s→2s、探测 10s→4s、总挂起预算 240s→90s；流式保活等待前2分钟每3~6秒探测一次（超过2分钟放宽到6~12秒）。实测源冷却13s期间输出3条注释、16s完成200。
- **依据**：common/proxy.php（SOURCE_KEY_RETRY_FIRST_WAIT=2/PROBE_WAIT=4/RETRY_MAX=90）、v1/index.php（v1_stream_wait_comment 分级间隔）
- **更新**：2026-11-14

## 反代面板三处体验坑与Qoder PAT地址
- **结论**：①Qoder PAT 官方生成页 = https://qoder.com.cn/account/integrations（来源：DSH 插件 lib/providers/qoder/index.js 报错文案），界面须给可点跳转链接；②设备码面板的状态提示行必须放在隐藏 box 之外，否则生成失败/等待授权时界面无任何反馈（旧版误以为「点了没反应」）；③反代 Tab 隐藏普通面板后，隐藏区里 display:none 的 required 控件会让浏览器静默拦截 submit（An invalid form control is not focusable），且反代页不显示「名称」输入框导致 name 为空后端 400——修复：切 Tab 时 disable 隐藏面板的 input/select/textarea（disabled 不参与原生校验但仍可读 value/checked）+ 按协议展示名自动带出 name + 整个提交组装包进 try 给可见错误。
- **依据**：static/js/source-modal-relay-{qoder,device,tabs}-20261110.js、static/js/source-modal-20261110.js、admin/relay.html、admin/sources.html；MDN HTMLFormElement [LegacyOverrideBuiltIns] 与 Constraint validation（f.name 其实可用，已纠正误判）；数据库实测反代源仅 1 条 WorkBuddy、无 Kiro，印证用户「保存不了」未落库
- **更新**：2026-11-10

## Trae反代渠道实现与上传自动解析
- **结论**：Trae 反代渠道已落地（第 7 家）：核心是**后台上传桌面端 storage.json 自动解密**，用户不必手工跑导出脚本。①解密算法纯自包含（HDR 6 字节 + key32 + AES-128-CBC，KDF=SHA512(k)‖(WOE⊕VOE) 再覆盖前 64 字节），PHP openssl 可逐字节复现，与插件 scripts/trae-vault.mjs 的 seal/unseal 完全等价；②凭据最小集 {gateway,appId,appVersionCode,function,token,deviceId,userId,expiresAtMs}，存 source_keys.key_value（TEXT，AES 密文约 555B）；③推理端点 POST {gateway}/api/agent/v3/llm_utils_chat，头 Authorization: Cloud-IDE-JWT <token> + x-ide-token，响应恒 HTTP200+SSE（event: output/token_usage/error/done）；④关键协议坑：tool_calls 字段名是 function_call 且分片下发（id/name 只在首片，参数片不能按无名丢弃）、有工具调用时上游仍报 stop 须改写 tool_calls、没带 tools 会漏 <|FunctionCallBegin|> 标记需清洗、error 可能只发一半就断流须兜底补可见提示；⑤token 是 JWT 且**官方不自动续期**，过期只能回桌面端重新登录重新上传，代码只做诚实判定不假装能续；⑥网关地址走白名单（仅 trae-api-cn.mchost.guru 及其子域），防篡改凭据打内网；⑦模型目录无公开接口，用静态兜底 7 个 + 一次只读 batch_get_detail_param 探测验证凭据（假 token 实测 401，网关真实可达 0.12s）。
- **依据**：common/trae-{vault,vault-const,auth,upstream,stream,stream-util,aggregate,catalog}.php、api/admin-routes/trae.php、static/js/source-modal-relay-trae-20261110.js、admin/relay.html、api/admin.php；实测：Node seal→PHP unseal 往返 4/4+篡改拒绝、storage.json 解析出 deviceId、假 token 探测得 401（网关真实可达 0.12s）、真实会话 multipart 上传解析 200
- **更新**：2026-11-10

## Trae积分签到与倍率实现
- **结论**：Trae 渠道已补齐「积分/额度 + 签到 + 倍率」三件套（对齐 WorkBuddy）：①额度 POST {accountBase}/trae/api/v2/pay/ide_user_ent_usage，body {req_source:1(CN)/2(SOLO)}，上游只给 total_amount/consumed_amount/consumption_ratio，**剩余要自己相减并收敛两位**；②签到 status/claim 两条 POST，claim 必须带 x-device-id（缺则 9004「order parameters are incorrect」，文案指不到根因）；**status 可能 HTTP200 + 业务码（1001=鉴权失败），非 0 必须当失败**，否则会误显示成「签到未开放」；③倍率 POST {gateway}/api/ide/v1/batch_get_detail_param，三个头缺一不可（X-Ide-Token 缺→401；X-App-Id 缺→1.3KB 空壳；X-Ide-Version-Code 用小值→**静默降级**成 6.5KB 无 function_configs 的壳，必须取凭据 appVersionCode=buildId），取值路径 config_info_list[].display_contact_config（**字符串化 JSON**）→ consumption_rate.data.rate，缺则回退 discount.original_consumption_rate；functions 数组长度对延迟非线性，必须分批（≤6/批，12 个会整条超时）；④倍率注册表本身含全部模型名+倍率，**兼作真实模型目录**（比静态兜底好），失败才回退 7 个兜底；⑤网关白名单必须同时放行 trae-api-cn.mchost.guru（推理+倍率）与 api.trae.cn（账号），只放一个会把额度/签到全拦成「非官方域名」。
- **依据**：common/trae-{account,rate,vault-parse,catalog}.php、api/admin-routes/trae.php（trae_credits/trae_checkin/trae_rates）、static/js/source-modal-relay-trae{,-ops}-20261110.js；实测：额度假token得401、签到状态code=1001被正确识别为鉴权失败、倍率解析 3/3 正确（含字符串化 display_contact_config 与数字串 rate）、账号网关白名单修复后可达
- **更新**：2026-11-10

## Trae思考档位映射与模型命名
- **结论**：Trae 思考档位与模型命名修正（2026-11-10）：①Trae 只认 `light`/`high`/`extra_high` 三个线上值，客户端传 pi-ai 风格 low/medium/xhigh/max 原样透传会被上游**静默忽略**（不报错、只是没效果），必须经 trae_effort_level() 映射：minimal|low→light、medium|high→high、xhigh|max→extra_high；`none` 与未知值不发档位。②连带 bug：网关 v1/request-prep.php 的通用档位归一化把表外值直接 unset，而 Trae 原生值 light/extra_high 正是表外 → 档位永远传不出去；已把原样透传例外从仅 workbuddy 扩到 workbuddy+trae（上游线上值映射交给各渠道 build_request）。③模型名：旧 SOLO 兜底的 `DeepSeek-V4-Flash-Official`/`V4-Pro-Official` 是历史命名，Trae CN IDE 现显示 `DeepSeek-V4.1-Flash`；兜底改为 CN 实测名单（V4.1-Flash、V4-Pro、glm-5.3(-flash)、kimi-k3、kimi-k2.8-preview、qwen3.8-(max|flash)、minimax-m3、doubao-seed-2.1-pro），真实目录仍以倍率注册表 config_name 为准。④档位「支持哪些」由桌面端 model_list_map 的 reasoning_effort_config 声明（按 模型×function 配对），服务端拿不到；WorkBuddy 有「实测思考档位」（哨兵拒绝法，候选 low/medium/high/xhigh/max），Trae 侧仅做转发映射。
- **依据**：common/trae-upstream.php（trae_effort_level）、common/trae-catalog.php（兜底名）、v1/request-prep.php（原样透传分支）；实测：light/extra_high 在旧归一化下被删、新分支保留；low→light / medium→high / xhigh|max→extra_high 映射全对；兜底列表已输出 DeepSeek-V4.1-Flash
- **更新**：2026-11-10

## Trae模型目录正确来源与档位声明
- **结论**：【纠正】Trae 模型目录不能拿倍率注册表当来源：batch_get_detail_param 是「配置注册表」（实测 302 条 config），含 IDE 界面上根本不显示的配置项，拿它全量当模型列表会冒出用户没见过的模型名（用户实测反馈「为什么还有别的模型名」）。正确来源是桌面端 model_list_map（export 脚本产出的 models.json）：models[] 带 id/name/contextWindow/maxTokens/supportsImages/groups + reasoningByGroup{function:{support_thinking,options[],default_level}}——**档位声明确实来自上游，但经桌面端快照下发，服务端无接口**。实现：新增 trae_models_import 上传 models.json → 解析出真实目录 + 每模型每 function 的档位声明（前端模型列表显示「思考」标记与档位集合）；倍率仍由注册表按模型名匹配补充；trae_probe 只返回兜底名单+匹配到的倍率，不再列注册表全量。另：php://input 只能读一次，同一路由既要 raw 又要 credential 时必须共用一次 json_body() 结果（trae_request_json 缓存），否则第二次读到空串；multipart 时字段在 $_POST 不在 php://input。
- **依据**：common/trae-models.php、api/admin-routes/trae-{request,billing}.php、static/js/source-modal-relay-trae-20261110.js、static/js/source-modal-models-20261110.js；实测：models.json 解析 3/3（含按 function 的档位差异）、上传路由返回真实目录+档位、storage.json 误传给明确提示、7 个协议面板渲染全通
- **更新**：2026-11-10

## Trae文件位置与state.vscdb直接解析
- **结论**：Trae 模型目录可**不用装插件**：直接上传桌面端 state.vscdb（普通 SQLite，非 SQLCipher）即可。PHP 有 pdo_sqlite/sqlite3，PDO::SQLITE_OPEN_READONLY（PHP 8.1+ 常量）只读打开 $_FILES 临时副本，查 `ItemTable` 里 key LIKE '%AI.agent.model.model_list_map'，**优先下划线形式**（`<uid>_AI.agent...` 是 IDE 那份，冒号形式是已并入的旧 SOLO 残留，取错会静默换一批模型）；解析时只收 is_preset=true 且分组在 solo_agent/chat_v3/builder_v3 的项，档位按 (模型×分组) 分别记录。文件位置：storage.json 与 state.vscdb 同在 `Trae CN/User/globalStorage/`（Windows `%APPDATA%\Trae CN\User\globalStorage\`，macOS `~/Library/Application Support/Trae CN/User/globalStorage/`）；models.json 是导出脚本产物在 `~/.dsh/trae-cn/models.json`。**JS 模板字符串里的 Windows 反斜杠必须写成 `\\`**，写成 `\` 会被当转义吃掉（`\T`→`T`），路径静默变错。上传大小：vscdb 放宽到 64MB。
- **依据**：common/trae-vscdb.php、api/admin-routes/trae-request.php（trae_request_file）、static/js/source-modal-relay-trae-paths-20261110.js；实测：真实 SQLite state.vscdb 解析出 3 个模型（过滤 is_preset=false 与非目标分组、优先下划线键）、档位按 function 区分、上传路由 source=state.vscdb 正确
- **更新**：2026-11-10

## 反代账号积分默认显示与每日随机签到
- **结论**：反代渠道后台新增「积分默认显示 + 每日随机自动签到」：新建 relay_account_state 表，按（source_id, account_key=凭据里的 userId/uid）存签到计划与积分缓存，避开 source_keys 每次保存重建导致 key id 不稳定；积分由 scripts/relay-cron.php（crontab -u www 每分钟，flock 防重入）每 30 分钟刷新 2 个账号，列表页只读缓存打开即显示，详情行可「刷新积分」；签到默认开启、窗口默认全天 00:00–23:59，每天在窗口内 random_int 挑时刻，成功后排到次日、失败 30 分钟后重试（仍在窗口内）；同一账号多把密钥按账号去重，避免吃光单轮预算。另修两处：Trae 旧凭据缺 accountBase 时回落 https://api.trae.cn（否则积分查询被安全校验拒绝）；RelayTraeOps 拆分漏解构注入依赖（needCred/call/showBill 未定义）导致查询积分等按钮静默失效。
- **依据**：common/relay-{state,schedule,cron,account-ops}.php、common/migrate-relay.php（迁移38）、scripts/relay-cron.php、api/admin-routes/{relay-account,relay-sources}.php、static/js/admin-relay-{render,accounts,probe-render}-20261110*.js、static/js/source-modal-relay-trae-{view,credits}-20261110.js；实测 Trae 剩余 4598.97/4600、WorkBuddy 231，签到状态 already
- **更新**：2026-11-10

## 反代渠道页改版（去掉普通接口Tab）
- **结论**：反代渠道页改为「反代专用弹窗」，不再出现「普通接口/反代接口」Tab 切换：SourceModal.open 增加 relayOnly，视图只渲染 ①渠道信息（名称/优先级/模型分类/启用）②认证方式（协议面板+凭据）③账号凭据（默认折叠）④支持模型，普通源的 base_url/protocol 等改为隐藏字段由面板自动填充，提交逻辑不变；普通「API 源」页仍保留双 Tab。页面同时改版：顶部汇总 chips（渠道/账号/自动签到/合计剩余积分）、出境限制改为可折叠 details、标题行加一句说明。注意：admin-relay 与 source-modal 相关 JS 均换新文件名（-2 后缀）规避 12h 静态缓存。
- **依据**：static/js/source-modal-view-20261111-2.js（relayOnly 版式）、static/js/source-modal-relay-tabs-20261110-2.js（relayOnly 直接挂载）、static/js/source-modal-20261110-2.js、static/js/admin-relay-20261110-2.js、admin/relay.html
- **更新**：2026-11-10

## 模型身份大小写合并与显示名
- **结论**：模型身份按大小写不敏感合并（修「同模型没合并」）：model_catalog 唯一索引本就是 ci，但代码按精确串比较导致 Trae 的 DeepSeek-V4-Flash 与日日新的 deepseek-v4-flash 分家。现在源保存时把模型名归一到目录已有写法、原写法写进 model_map（source_map_model 转发时还原，Trae 仍收到 DeepSeek-V4-Flash），model_meta/vision 同步换名；迁移 40 归一存量并重建 abilities；model_resolve_request 增加大小写/别名兜底（含前缀剥离后），旧 ID 如 high/DeepSeek-V4-Flash、deepseek-v4.1-flash 仍可解析；弹窗 mergeFromApi 改为大小写不敏感合并；清理了 deepseek-v4.1-flash、*-Official 三个零引用空壳目录行并写入别名。
- **依据**：common/model-identity.php（保存时归一）、common/migrate-model-identity.php（迁移40：源/标签归一+空壳行清理+abilities 重建）、common/model-resolve.php（大小写/前缀剥离后别名兜底）、api/{admin,user}-routes/source-manage.php、static/js/source-modal-models-20261110-3.js；实测 Trae 源 models=["deepseek-v4-flash"] + model_map={"deepseek-v4-flash":"DeepSeek-V4-Flash"}，catalog 渠道数 2，/v1/models 仅一条 deepseek/deepseek-v4-flash
- **更新**：2026-11-10

## Trae 反代 502 无可用密钥与 content 数组修复
- **结论**：Trae 反代 502「无可用密钥」与 400 的真实原因：①source_save 提交 keys:[] 会清空该源全部密钥（一次诊断性保存把 Trae 密钥删了，导致整源 502）——已加「编辑时拒绝空密钥数组」防护并恢复密钥；②Trae 上游要求 messages[].content 必须是内容块数组（字符串会 400：cannot unmarshal string into LLMRawMessageContent），trae_messages 现已把字符串转成 [{type:"text",text:"..."}]、数组按块透传；③探针（测试连接）此前不发 model_map，已改为 source_map_model 后再发；④HTTP200+{error} 信封（iFlow/Trae SSE error）不再被探针误判为连接正常；⑤Trae 4011 = 上游限流，已给中文提示。教训：诊断脚本不要带 keys 字段保存生产源。
- **依据**：common/trae-upstream.php（trae_messages 的 content 转 [{type:text,text}]）、common/probe-source.php（探针走 model_map + 200 错误信封识别）、common/trae-{stream,aggregate,stream-util}.php（4011 文案）、api/admin-routes/source-manage.php（拒绝空密钥数组）；实测 /v1/chat/completions 200、source_test 连接正常 1884ms、request_logs 35207 source=66 status=1
- **更新**：2026-11-10

## Trae 工具调用 400 修复（parameters/function_call）
- **结论**：Trae 反代带工具请求 400 的根因：私有协议与 OpenAI 有三处格式差异——①messages[].content 必须是内容块数组（字符串会被拒）；②tools[].function.parameters 必须是 JSON 字符串（对象会被拒：cannot unmarshal object into FunctionDefinition.tools.function.parameters of type string）；③assistant.tool_calls 内的字段名必须是 function_call（OpenAI 的 function 会让上游报 ToolCall.FunctionCall required Name is not set）。三处均已在 trae_messages/trae_build_request 归一。另：proxy-request-once 对非 2xx 保留原始 body、非流式 200+{error} 信封改按失败上报；新增 upstream_fail_hint() 把上游原因拼进「源内 N 个密钥均失败」文案，不再只有 HTTP 400。实测带 tools 的 /v1 请求 200 且正常返回 tool_calls。
- **依据**：common/trae-upstream.php（tools[].function.parameters → JSON 字符串；assistant.tool_calls → function_call）、common/proxy-request-once.php（非2xx保留原始 body；非流式 200+error 信封按失败）、common/upstream-error-hint.php（新）、common/proxy-retry.php（错误文案带上游原因）；实测网关纯文本 200、带 tools 200 且返回 tool_calls（call_swmcgv88…），直连上游 agent 形态仅剩 4011 限流后恢复
- **更新**：2026-11-10

## Trae 4026 上下文超限与流式错误语义
- **结论**：Trae「4026 上下文超限」是上游窗口限制：实测失败请求 127401 字符（约 3.2 万 token、153 条消息），属 agent 客户端把完整历史+工具输出全量发送所致，网关无法塞进更小的窗口；纯文本小请求正常。同时修复了流式错误语义：上游 SSE error 事件在**尚未产出正文/tool_calls**时置 streamErr 并停止输出 finish 帧，proxy-request-once 即使 HTTP 200+exec 成功也按失败上报（此前会把「[Trae 错误] 4026」当正文写成一条成功回答，日志 status=1）。已产出正文后再报错仍保留正文+错误尾巴。后续如需可做「超限自动压缩历史」。
- **依据**：common/trae-stream.php（无正文时 error 事件置 streamErr + 停止输出 finish 帧）、common/proxy-request-once.php（exec 成功后仍按 streamErr 判失败）；request_logs 35211：prompt_chars=127401 ≈ 3.2 万 token/153 条消息，Trae 返回 4026 上下文超限；4026 文案由 trae_error_text 统一
- **更新**：2026-11-10

## Trae 上下文预算裁剪（4026 自动止血，可后台调）
- **结论**：Trae 4026 的落地方案——源头加「发上游前字符预算」：新增 `api_sources.context_budget_chars`（默认 18000，0=不裁剪），后台「API 源 → 高级选项」可调；`trae_build_request` 在构造 payload 前调用 `trae_trim_messages()` 裁剪：system 永远保留、单条超长先截断（上限=预算/3）、其余按「轮」分组（assistant(tool_calls)+其后的 tool 视为一轮）从最新往旧累加，超预算的早期轮整体丢弃，最后一轮无论如何保留，保证 tool_calls 与 tool 不悬空。实测同一失败请求（16 条/4.9 万字符）裁到 5 条/1.72 万字符，payload 17.6KB，落在 Trae 约 2.3 万字符可用区间内。
- **依据**：common/trae-trim.php（新，裁剪；摘要在 common/context-trim-note.php 登记）、common/trae-messages.php（新，消息形状转换，从 trae-upstream 拆出）、common/trae-effort.php（新，档位映射，同上）、common/trae-upstream.php（拆分后 129 行，trae_build_request 调 trae_trim_messages）、common/migrate-columns.php（迁移 41）、common/migrate.php（版本 41）、install/schema.sql、api/admin-routes/source-manage.php（保存/克隆带预算）、v1/response-handler.php（读 context_trim_note() 并入 MSG-DIAG，function_exists 守卫）、common/context-trim-note.php（新，跨协议裁剪摘要登记；全局去重 + 最多 5 条上限）、static/js/source-modal-view-20261111-2.js（高级选项输入 + relayOnly 隐藏域，值走 App.esc）、static/js/source-modal-20261110-2.js（提交 payload）；实测 16→5 条、17183 字符、无悬空 tool，拆分后 4 个函数与原文件一一对应
- **更新**：2026-11-10

## 思考档位：能拉则拉、拉不到回退（model_meta.effort_json）
- **结论**：档位链路打通。**上游服务端没有档位接口**（倍率注册表只给 config_name + 倍率；qoder 只有 is_reasoning 布尔；其余协议连布尔都没有），档位声明的唯一来源是 Trae 桌面端 state.vscdb / models.json 的 `reasoningByGroup`。因此实现为「能拉的拉、拉不到回退」：①新增 `model_meta.effort_json`（迁移 42），导入快照时把 `by_function/options/default` 原样落库（前端 merge 带 `effort_by_function`，保存时写 `effort_json`；为空传 null 保留既有值）；②新增 `trae_effort_resolve()`：按当前 `cred.function` 取该模型声明档位，把客户端 `low/medium/high/xhigh` 映射到原生 `light/high/extra_high`，声明缺失则回退 `trae_effort_level()` 静态映射（行为与改造前一致），无法识别的写法回落到声明默认档；③`trae_build_request` 通过 `trae_model_effort_json()` 查声明（同时按上游名与反查 model_map 的目录名查，解决名称口径不一致）；④`/v1/models` 对有声明的模型输出 `capabilities.reasoning=true` + `reasoning_effort_levels`（已归一到客户端档位）；⑤`none/off` 映射到最低档 `light`（Trae 没有真正的"关闭思考"档）。
- **依据**：common/trae-effort.php（trae_effort_resolve）、common/trae-upstream.php（trae_model_effort_json）、common/model-meta-effort.php（新，model_meta_effort_json 归一/保留/清空语义，从 model-meta 拆出）、common/model-meta.php、common/migrate-columns.php（迁移42）、v1/models-effort.php（新，_models_effort_canonical + _models_effort_union，从 models 拆出）、v1/models.php、static/js/source-modal-models-20261110-3.js（merge effort_by_function）、static/js/source-modal-20261110-2.js（读回 effort_json + 提交）；实测声明 light/high/extra_high 时 low→light、high→high、xhigh→extra_high、无参→high（声明默认）；仅声明 light/high 时 xhigh→high；/v1/models 输出 levels=["low","high","xhigh"]
- **更新**：2026-11-10

## 新建文件权限事故（600 root 导致 require 失败）
- **结论**：agent 以 root 新建的 PHP 文件默认 600，PHP-FPM（www）读不了，`require_once` 抛异常 → 整条 Trae 链路 500，表现为「测试都测试不了」。排查入口：`/www/wwwlogs/<站点>.error.log` 里的 `Failed to open stream: Permission denied`。修复：新建/改写后必须 `chown www:www` + `chmod 644`（项目文件普遍 www:www 644）。全站检查命令：`find common v1 api static/js install -user root`，root 拥有但 644 可读的属正常存量。
- **依据**：/www/wwwlogs/aiapi.yiqit.top.error.log 2026-11-10 22:53:38 记录；修复后 `runuser -u www -- php` 实测构建通过
- **更新**：2026-11-10

## 档位声明为空时的排除与手工填写
- **结论**：实测导入 Trae 快照后 `model_meta.effort_json` 全是 `{"options":[]}` —— 说明该快照的模型条目里没有可解析的思考档位声明（`reasoning_effort_config` / `reasoningByGroup` 缺失或全为不支持）。表现为后台看不到「思考」档位。补齐两条路：①模型列表每行新增「档位」输入框（逗号分隔原生档位，如 `light,high,extra_high`），填了即落库并视为支持思考，清空则取消；②导入返回文案在档位数为 0 时明确提示「这份快照里没有思考档位声明，可在模型列表手工填」。自动解析若仍要修，需要拿到实际的 state.vscdb 对齐键名（不同 Trae 版本字段可能不同）。
- **依据**：model_meta 实测 15 个模型均为 `{"options":[]}`（updated_at 23:38:05）；static/js/source-modal-models-20261110-3.js（mi-effort-input + input 事件）、api/admin-routes/trae.php（effortCount=0 提示）；手工填 `{options:[light,high,extra_high]}` 后实测 low→light/high→high/xhigh→extra_high
- **更新**：2026-11-10

## 档位声明解析修复（新版 reasoning_effort_options）与前后台显示
- **结论**：之前导入档位全空，根因是 state.vscdb 里**多份 model_list_map 并存**且**字段名分版本**：新版用 `reasoning_effort_options`（实测为 null），老版用 `reasoning_effort_config`（有真数据）；旧解析器只取第一份 underscore 记录，正好拿到新版空壳。修复：①`trae_vscdb_model_map` 改为逐份解析后按「分组+模型名」合并，同模型保留档位信息最全的那条（`trae_vscdb_effort_rank`：3=有档位列表/2=声明支持/1=明确不支持/0=无字段）；②新增 `trae_vscdb_effort_cfg()` 同时认 `reasoning_effort_config` 与 `reasoning_effort_options`（支持纯字符串数组）。实测同一份 vscdb：30 个模型 → 18 个有档位声明（DeepSeek-V4-Flash=high/extra_high、kimi-k3=light/high/extra_high、Doubao=light/high）。显示打通：`App.effortOpts()` 统一解析；管理端源列表模型单元格显示 `模型[档位]`、模型编辑行徽标显示「思考 light/high」；用户端源列表同样显示、密钥弹窗「可用模型」逐行显示「思考 x/y」、用户模型编辑行加徽标；用户 `route=models` 返回 `effort` 字段。
- **依据**：common/trae-vscdb.php（合并 + 双字段）、common/model-meta-effort.php（model_meta_effort_options）、api/user-routes/source-list.php（effort 字段）、static/js/common-20261110.js（effortOpts）、admin-sources.js / user-sources.js / user-keys-dialogs-20261114.js / user-source-modal-*.js / source-modal-models-20261110-3.js；实测 build_request 声明 high/extra_high 时 low→high、xhigh→extra_high
- **安全**：state.vscdb 含 ak/sk，**不能放网站根目录**（nginx 未拦 `.vscdb`，可直接下载）。已移到 `runtime/uploads/`（nginx 对 /runtime/ 返回 404）并写入 .gitignore（`*.vscdb`）
- **更新**：2026-11-10

## 「请求 7 分钟无响应」= 无限等待配额恢复（已加等待上限）
- **结论**：不是服务器卡死（load 2.4、内存 7.4/20G 正常）。真因是 `v1/index.php` 的流式等待循环 `while(true)`：选源失败抛 `NoSourceException` 时，会一直发 SSE 注释保活并重试，**只有客户端断开才退出**，没有总时长上限。而 `deepseek-flash` 当时**只有「日日新」一个源**（api_sources.models 里仅 id=9 含该模型），它撞 429 后按退避阶梯进 300 秒冷却 → 每个请求都挂到客户端自己超时（5~7 分钟），nginx access 里表现为每 ~5 分钟一次 200 小体积响应、request_logs 无记录（等待路径 exit 前不写日志）。修复：`common/wait-no-source.php` 增加 `V1_WAIT_MAX_TRY=45`（单次建议等待超过它就别等）与 `V1_WAIT_MAX_TOTAL=90`（累计上限），`v1/index.php` 命中即调 `v1_wait_give_up()`：未输出时返回标准 HTTP 429 + `Retry-After`，已开始 SSE 则发 error 帧 + `[DONE]` 收尾。
- **依据**：v1/index.php（while 循环 + v1_wait_give_up）、common/wait-no-source.php（常量）、common/source-cooldown.php（SOURCE_COOLDOWN_BACKOFF=[60,300,900]）；实测 source 9 cooldown_until=03:46:55/剩 266s，nginx 03:15~03:40 每 ~5 分钟一次 200、request_logs 自 03:10:34 后为空
- **后续建议**：deepseek-flash 只有单源是单点风险，可把 Trae 的 DeepSeek-V4-Flash 映射进来做冗余；429 无 Retry-After 时的 60/300/900 阶梯对「每分钟 RPM」类限流过重，可考虑限流类固定 60s
- **更新**：2026-11-11

## 限流处理口径：密钥级轮换 + 源级短冷却（≤60s）
- **结论**：按用户要求收敛限流处理：①**不再用 60/300/900 阶梯锁源**——429 的源级冷却固定为 `min(Retry-After 或 60, 60)` 秒（限流实测 1~2 分钟恢复，长冷却只会让整条源长时间不可用）；②密钥级冷却保持原设计（`key_cooldown_mark` 到下一分钟窗口，5~60s），命中 429 的 key 在窗口内跳过、随机换其它 key，使用途中 429 也继续切换（`try_source_keys` 每轮 shuffle）；③一轮内**所有** key 都返回限流码时，走请求内重试：首轮等 5s、其后每 10s 探测，上限 `SOURCE_KEY_RETRY_MAX=90` 秒，先恢复的 key 先接上；④外层「无可用源」等待上限 `V1_WAIT_MAX_TRY=70` / `V1_WAIT_MAX_TOTAL=180`，超过即返回 429 + Retry-After（不再无限挂起）。
- **依据**：common/source-cooldown.php（限流固定 ≤60s，不再走 SOURCE_COOLDOWN_BACKOFF）、common/key-cooldown.php、common/proxy-retry.php（$allRateLimited 重试轮）、common/wait-no-source.php（常量）、v1/index.php（v1_wait_give_up）；实测 source 9 撞 429 写入冷却 60s（retry_after=300 也被夹到 60），冷却到期后 source_cooldown_active(9)=false
- **更新**：2026-11-11

## 密钥限流按「最早恢复」精确等待（不轮询）
- **结论**：每个 key 撞 429 后由 `key_cooldown_mark()` 写 Redis `kcd:<id>`，TTL 本身就是「还要冷却多少秒」（到下一分钟窗口，5~60s）。新增 `key_cooldown_remaining()`（读 TTL，一条命令）与 `key_cooldown_min_remaining()`（一组 key 里最早恢复的剩余秒数，任一可用即返回 0）。`proxy-retry.php` 两条路径改用精确等待：①本轮所有 key 都在冷却（`tried===0 && skipCooling>0`）→ 算最早恢复秒数，**一次 sleep 到点再重试**，不轮询；②本轮全部尝试均 429 → 同样按最早恢复秒数等待（拿不到 TTL 才退回 2/4 秒探测）。符合场景：key1 第 1 秒限流、最后 key 第 40 秒限流、窗口 60 秒 → 只等 20 秒重试第一个 key。
- **依据**：common/key-cooldown.php（remaining / min_remaining）、common/proxy-retry.php（两处等待改造）；PHP 8.3 实测 min_remaining(293=60s,294=20s,295 可用)=0、三者都冷却时=20，模拟全冷却时按最短等待后命中并只发起必要调用
- **坑**：站点实际运行 **PHP 8.3（有 Redis）**，而服务器默认 `php` CLI 是 8.4（**没有 Redis 扩展**）。用 CLI 验证 Redis 相关逻辑必须走 `/www/server/php/83/bin/php`，否则 `redis()` 恒为 null、行为与生产不一致（曾据此误判冷却阶梯）。
- **更新**：2026-11-11

## 日日新额度实测：4/5 密钥在限流，deepseek-flash 单源是瓶颈
- **结论**：对 source 9 的 5 把密钥逐个直连实测（`token.sensenova.cn/v1/chat/completions`，model=deepseek-flash）：293 主1 → `RateLimitExceeded.EndpointRPMExceeded`、294/295/296 → `EndpointTPMExceeded`、297 ushkai → 200。同一份内容多次请求会在 429/200 之间跳动，说明**账号 RPM/TPM 额度极紧**，不是 relay 的问题。而 `deepseek-flash` 全站只有这一个源，额度一打满就整条模型不可用。
- **另一类错误**：04:05:24 出现 HTTP 400 `{"message":"inference request is invalid","code":"InvalidParameter"}`（16.6k 字符、6 条消息），用同样结构直连未复现（返回 200），判为上游偶发校验，先记录不深究。
- **配套改动**：`proxy_with_failover` 先探测「还有没有别的源能接」，有备源时源内等密钥恢复的上限从 90s 降到 `SOURCE_KEY_RETRY_MAX_WITH_BACKUP=12s`，优先快速切源，避免用户干等。
- **待决策**：给 deepseek-flash 加冗余源（Trae 的 DeepSeek-V4-Flash）会遇到档位墙——Trae 源 `tier=3`（付费），而桌面密钥 `key_tiers=7`（免费+中等+高级，不含付费），加了也不会被路由。需二选一：把 Trae 源档位改 2（高级），或给该密钥加付费档权限。
- **依据**：source_keys 直连实测输出、request_logs 35518、common/proxy-failover.php（altCount → retryMax）
- **更新**：2026-11-11

## 400 InvalidParameter 的头号嫌疑：json_encode 失败发出空 body（已修）
- **结论**：老代码把上游请求体写成 `(string)json_encode($payload, …)`。PHP 的 json_encode 遇到**非法 UTF-8**（工具读二进制、终端乱码、被切断的多字节字符）会**返回 false**，`(string)false` 就是空串 → 实际发出**空 body** → 上游回 `{"code":"InvalidParameter","message":"inference request is invalid"}`。表现就是「同样的聊天，有的过有的 400」。已新增 `json_encode_body()`（common/request_helpers.php）：优先 `JSON_INVALID_UTF8_SUBSTITUTE`，仍失败递归 `mb_scrub` 清洗，再失败抛异常（绝不静默发空 body）；并把 6 个上游编码点全部替换（proxy-upstream 通用 openai、trae、qwencode、iflow、geminicli、kiro）。
- **已排除**（实测直连 sensenova）：带 tools / 带 tool_choice / 5 条连续 user / thinking+reasoning_effort / max_tokens 8k~64k 都能 200，不是它们导致的 400。
- **取证**：`proxy-logger` 现在对 4xx 额外保留请求体开头 8KB 写入 `request_logs.request_body`（payload_log 关闭也存），下次再 400 可直接看是哪段消息有问题；body 为空串本身就证明是编码问题。
- **注意**：`json_decode` 遇到孤立 UTF-16 代理项（emoji 被截断）会直接失败返回 null → `json_body()` 判为非法 JSON，请求根本不会转发，所以那条路径不会产生上游 400。
- **依据**：common/request_helpers.php（json_encode_body/json_scrub_utf8）、common/proxy-upstream.php、common/proxy-logger.php；实测 `json_encode(["content"=>"\xB1\x31\xFF"])` = false（Malformed UTF-8），加 JSON_INVALID_UTF8_SUBSTITUTE 后得到合法 JSON
- **更新**：2026-11-11

## deepseek-flash 加 Trae 备源（反代源权限是坑）
- **结论**：`deepseek-flash` 原先只有「日日新」一个源，5 把密钥一被分钟窗口 429 打满就整条模型不可用，客户端表现为「等了十几秒没反应」。已给 Trae 源（id=66）加 `deepseek-flash → DeepSeek-V4-Flash` 映射并重建 abilities，现在两源互为备份（日日新 priority=1 主、Trae priority=100 备）。配合 `SOURCE_KEY_RETRY_MAX_WITH_BACKUP=12`，主源全密钥限流时最多等 12 秒就切 Trae。实测 Trae 直连 200（SSE 正常）、档位声明经别名反查也能取到（xhigh→extra_high）。
- **关键坑**：Trae 是**反代源**（protocol=trae ∈ relay_protocols），`source_allowed_for()` 里反代源**只对反代类密钥开放**（key_type=6 或 null/5）。普通高级密钥（type=3）永远选不到 Trae —— 之前我误判成「档位 tier 墙」，实际是权限类型墙。客户端实际用的是 key#76「dsh」（key_type=6、key_tiers=13），本来就能调 Trae；只是没配模型映射。另把 Trae 源 tier 3→2：tier 只影响「哪些密钥能调」与（非 family 命名模式下的）ID 前缀，**不参与计费**（计费按模型），且当前 naming_mode=family 无影响。
- **依据**：api_sources(66).models/model_map、abilities 表（deepseek-flash 两条：channel 9/66）、common/source-perms.php（relay_is_relay_source 分支）、common/users.php:61（key_type_allows_tier）；实测 source_candidates("deepseek-flash", keyType=6) 返回 2 个源；Trae 直连 curl 200
- **更新**：2026-11-11

## 【更正】撤掉 Trae 映射；日日新额度才是硬瓶颈
- **结论**：用户明确要求 `deepseek-flash` **只走日日新**，已撤销上一节的 Trae 备源改动：源66 恢复为 `models=["deepseek-v4-flash"]`、`model_map={"deepseek-v4-flash":"DeepSeek-V4-Flash"}`、`tier=3`，并重建 abilities —— 现在 `deepseek-flash` 只有渠道 9。注意这是语义问题：Trae 的 `DeepSeek-V4-Flash` 与日日新的 `deepseek-flash` 是不同上游的同名产品，跨源映射等于替换模型，用户不接受是对的。
- **实测证据（额度瓶颈，非代码）**：同一条最简请求（`hi`）对 key#297 无间隔连发 6 次 → **6/6 全 429**；改为每次间隔 0.5s 再发 6 次 → **仍 6/6 全 429**，且三种错误交替出现：`RateLimitExceeded.EndpointRPMExceeded` / `EndpointTPMExceeded` / code 8 `rps exhausted`。说明该账号当前 RPM/TPM/RPS 已被打满，不是中转站限流逻辑的问题。
- **IP 维度已排除**：直连 200 的同时经本地 mihomo 代理反而 429（code 8），故不是按出口 IP 封禁，代理无帮助。
- **无备源时的行为**：`altCount=0` → `retryMax=SOURCE_KEY_RETRY_MAX(90)`，即所有 key 冷却时按「最早恢复」精确等待（≤60s）再重试，这是唯一选择；用户若要「快速失败」需另行决定。
- **400 取证**：新增的 4xx 请求体快照（已从 8KB 提到 64KB）显示 35519 的 body **非空**（7984 字符），所以「空 body」不是那条 400 的原因，仍需在额度空窗期继续复现（该条是 system + 7 条连续 user）。
- **更新**：2026-11-11

## 「上游不返回就挂着」的真因：300 秒超时 + 逐 key 重试
- **结论**：`proxy-request-once.php` 原来 `CURLOPT_TIMEOUT=300`（5 分钟）。当上游「接了连接但不回数据」时，一条请求会白挂 5 分钟；而 `try_source_keys` 失败后会换下一个 key，5 个 key 就是 **5×300 秒**——体感就是「彻底卡死」。这与用户观察一致（没打限流也挂着）。修复：①`CURLOPT_TIMEOUT` 300→180；②新增停滞检测 `CURLOPT_LOW_SPEED_LIMIT=1` + `CURLOPT_LOW_SPEED_TIME=60`（连续 60 秒零字节即断开，正常长回答是持续有字节的，不受影响）；③`try_source_keys` 统计「连续无 HTTP 响应」次数，连续 2 个 key 都拿不到响应就 `break`，不再挨个耗完 5 个 key。
- **判断**：用户推测上游近期在削减额度/限速，与实测吻合（文档不写限流值、RPM/TPM/RPS 都极易触发、静默 60s 后恢复）。中转站能做的是「别把上游的挂起放大成 5 分钟」。
- **依据**：common/proxy-request-once.php（超时 + LOW_SPEED）、common/proxy-retry.php（$netFail 阈值 break）；PHP 8.3 lint 通过
- **更新**：2026-11-11

## AMD（Radeon）源 307：base_url 少了 /chat/completions
- **结论**：后台「测试连接/从 API 获取模型」提示 307 的是源 id=72「AMD」：`base_url` 填成了 `https://developer.amd.com.cn/radeon/api/v1`（只有根路径），服务器对该根路径返回 **307 → http://developer.amd.com.cn/radeon/api/v1/`**；而中转站 `CURLOPT_FOLLOWLOCATION=false`（SSRF 防护）不跟随重定向，于是把 307 原样抛给前端。改为 `https://developer.amd.com.cn/radeon/api/v1/chat/completions` 后实测 **200**（返回正常 `chat.completion`，上游 model 显示 `self-dploy/DeepSeek-V4.1-Flash`，注意上游自己的拼写）。
- **注意**：AMD 这个网关**没有 `/v1/models` 接口**（404），所以「从 API 获取模型」对它不可用，模型必须手工填（该源已手工填了 `DeepSeek-V4.1-Flash`、`mimo-v2.6-flash`）。
- **顺带修的两个隐患**：①`proxy-request-once` 原来只判 `>=400`，**3xx 会被当成功**（拿到重定向空壳记成一次成功回答）——已显式按失败处理；②3xx 报错不再只有「HTTP 307」，现在会带上 `Location` 并提示「请把上游完整 URL 改成最终地址」（`api_probe_redirect_error()`，probe 与转发两条链路都覆盖）。
- **依据**：common/probe-util.php（Location 捕获 + api_probe_redirect_error）、common/probe-models.php、common/proxy-request-once.php（3xx 分支）；实测旧地址 307 + Location、新地址 200
- **更新**：2026-11-11

## 反代「账号凭据」区显示账号身份（Trae / WorkBuddy）
- **结论**：反代源「一个账号 = source_keys 一行凭据」，但弹窗里只看到一大串 JSON，无法分辨哪行是哪个号（用户实测反馈「解析不到账号名称/ID，看不出是两个号」）。已给每条凭据补可读身份：①Trae → `账号名 · UID 前 8 位`（新解析的凭据会把 storage.json 里的 `account.username` 落进凭据 JSON；老凭据无该字段，只显示 UID）；②WorkBuddy → `uid 前 8 位 · domain`；③其它反代协议（qoder/kiro/iflow/gemini-cli）直接复用后端 `relay_account_label` 的标签。标签显示在「账号凭据」区每行凭据框下方，并在标题下汇总「当前 N 个账号：…」（`<details>` 未展开也能看见）。
- **实现**：`common/trae-vault-parse.php` 增持久化 `username`；`api/admin-routes/source-list.php` 对反代源的每条 key 补 `account`（调 `relay_account_label`，截断标识、不含 token）；新文件 `static/js/source-modal-account-label-20261111.js`（前端即时解析 Trae/WorkBuddy 凭据，新增/未保存行也能显示，规则与 PHP 对齐；非法 JSON 不显示标签，避免输入半截 JSON 时闪「凭据格式异常」）；`source-modal-20261110-2.js`（行内标签位 + mount + 删除/新增后刷新）、`source-modal-relay-tabs-20261110-2.js`（凭据赋值后派发 input、切协议后刷新）、`source-modal-view-20261111-2.js`（汇总行 + 分区文案）、`source-modal-20261111.css`（标签独占 grid 第二行，并给 note/val/启用/删除写死行列，避免自动排布被挤乱）、admin/relay.html 与 admin/sources.html 引入新 JS。
- **注意**：后端标签只在「凭据未被改动」时使用（前端记住打开时的原文，改了值就按新内容重新解析），避免旧账号标签挂在改过的行上；账号标识全部截断显示，不展示 token。实测数据：Trae 源 66 两把密钥分别是 `UID 19454700` 与 `用户2994758521 · UID 33660489`（确认为两个不同账号）；WorkBuddy 源 49 两把密钥 **uid 相同（8a57a213…）**，其实是同一个账号的两份登录态，不是两个号。
- **依据**：common/relay-account.php（relay_account_label 既有规则）、common/trae-vault-parse.php、api/admin-routes/source-list.php、static/js/source-modal-account-label-20261111.js、static/js/source-modal-20261110-2.js、static/js/source-modal-relay-tabs-20261110-2.js、static/js/source-modal-view-20261111-2.js、static/css/source-modal-20261111.css；实测 sources 路由输出 4 条反代 key 的 account 标签、PHP/JS 标签结果一致（trae 老凭据=UID 19454700、新凭据=名字·UID、workbuddy=uid…·domain）
- **更新**：2026-11-11

## 反代账号：每账号积分显示 + 渠道级签到 + 一台设备一账号 + 积分闸门
- **结论**：反代渠道四项改造（2026-11-11）：①列表页每个账号一行、各自显示积分与签到（后端 relay_sources 新增 accounts[]/credits_sum/accounts_exhausted，前端 admin-relay-accounts-render-20261111.js + admin-relay-render-20261111.js）；②「一键签到（全部账号）」移到「账号凭据」区块**上方**独立操作栏（source-modal-view-20261111-3.js 的 #relay-ck-bar，按协议整条显隐，source-modal-account-bulk-20261111-2.js），点击调用 relay_checkin_all 给该渠道所有账号各签一次并回写积分；③设备隔离「一台设备一个账号」：新增 common/relay-device.php，按 runtime/relay-device.json 的 64 位盐 + 账号 ID 派生设备标识——WorkBuddy 发 X-Machine-ID/X-Session-ID（36 hex，chat 与 billing 同一份，workbuddy_device_headers），Trae 覆盖 x-device-id（16 位数字，trae_device_id，影响账号/签到/倍率三处；实测派生设备号签到 status/claim 均 code 0，对话 200）；④积分闸门 common/relay-credit-gate.php：缓存 remain<=0 的账号在 try_source_keys 里直接跳过（不再随机抽到它打一次），上游返回「积分/额度用完」时立刻把该账号缓存为 0；未知或缓存超过 2 小时照常尝试，签到/刷新积分回到正数后自动恢复。
- **依据**：common/relay-device.php、common/relay-credit-gate.php、common/workbuddy-{upstream,billing}.php、common/trae-{auth,account,rate}.php、common/proxy-retry.php、common/proxy-failover.php、common/relay-cron.php、api/admin-routes/relay-sources.php、static/js/{admin-relay-accounts-render-20261111,admin-relay-render-20261111,admin-relay-accounts-20261111,source-modal-view-20261111-3,source-modal-account-bulk-20261111-2}.js；实测：两个 Trae 账号 deviceId 原本相同 3845421931986395→派生后 6280289679453690/4241176699021867，签到 status/claim 与对话均 200；闸门测试 remain=0 的账号被跳过只请求另一个、全零时 0 次请求且提示「积分已全部用完」；relay_checkin_all 返回 2 个账号 already + 各自积分 2947.47/100
- **更新**：2026-11-10

## thinking参数两级开关（上游/模型）
- **结论**：thinking 参数注入已做成两级开关（2026-11-11，修 AMD 400 unsupported_parameter）：①源级 api_sources.thinking_mode：0=自动（沿用旧规则，仅客户端密钥 ds_opt=1 且模型名以 deepseek 开头才注入）、1=总是注入、2=从不注入；②模型级 model_meta.thinking_mode：0=跟随源 / 1=注入 / 2=不注入，优先级高于源级。策略集中在 common/thinking-mode.php（thinking_mode_inject / thinking_mode_model / thinking_mode_norm）。选「从不」时会连客户端自己带的 thinking 一起 unset（否则上游照样 400），客户端自带的 reasoning_effort 原样保留；temperature=0.1 仍只跟随「自动」规则。后台入口：源弹窗「高级选项 → thinking 参数」三态下拉（反代专用版式为隐藏字段，保存不重置）；模型列表每行「thinking 跟随源/注入/不注入」下拉。AMD 源（id=72）已设为 2，实测请求由 400 变 200。
- **依据**：common/thinking-mode.php、v1/request-prep.php、common/model-meta.php、common/migrate-columns.php（迁移 43）、api/{admin,user}-routes/source-manage.php、static/js/source-modal-view-20261111-4.js、static/js/source-modal-20261110-3.js、static/js/source-modal-models-20261110-4.js；实测：6 组模式组合全 PASS、预处理层「从不」摘掉 thinking 且保留 reasoning_effort、AMD 源 thinking_mode=2 后请求 200（此前 400 unsupported_parameter）、模型级覆盖（源自动+模型不注入）生效、source_save 与 model_meta 保存/读回一致
- **更新**：2026-11-10

## 工具schema空对象被JSON解码成数组（AMD 400 parameters []）
- **结论**：PHP json_decode 的「空对象变空数组」会让工具 schema 被改坏（2026-11-11 修 AMD 400「Tool NN function has invalid 'parameters' schema: [] is not of type 'object'」）：客户端发 `"parameters": {}` 或 `"properties": {}` 时，assoc 解码得到 []，再 json_encode 又变回 `[]`，严格校验 JSON Schema 的上游（AMD）直接 400。修法：common/proxy.php 的 fix_schema_types() 顶层空数组返回 (object)[]；新增 tool_parameters_fix() 统一处理 缺失/空对象/JSON 字符串 三种形态并递归修 properties 等空对象，normalize_tools_list/dict 全部改走它；同时 common/trae-upstream.php 新增 trae_tool_parameters()，把 数组/对象/字符串 三种形态都转成 Trae 要求的 JSON 字符串（否则对象形态会 400 cannot unmarshal）。教训：任何「把解码后的 JSON 原样回编码」的链路都要按字段语义声明空对象，不能靠数组形态。
- **依据**：common/proxy.php（fix_schema_types 顶层空数组 + 新增 tool_parameters_fix）、common/trae-upstream.php（trae_tool_parameters）；实测：parameters {} / 缺失 / 字符串 / 空 properties 四种形态归一正确，78 工具 + 空 parameters 请求 AMD 200（此前 400 invalid 'parameters' schema []），Trae 带工具请求仍 200
- **更新**：2026-11-11
