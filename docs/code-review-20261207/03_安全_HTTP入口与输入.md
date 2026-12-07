# 审查报告 - 安全 A（HTTP 入口 / 输入校验 / 鉴权覆盖）

## 结论

**判定：不通过，需立即修。** 存在一处 **P0 未授权管理后台全权限**（任何人无需账号即可调用 150+ 条管理端接口），以及一处**未鉴权可下载服务端文件**（源码 / 二进制 / 内部部署文档）；SQL 注入面基本干净（全仓未发现字符串拼接进 SQL 的可利用点），越权（IDOR）在用户侧做得相当扎实。

---

## 🔴 严重

### 1. 【P0】route=csrf 建立的「预登录会话」被当成已登录管理员 —— 未授权可调用全部管理端接口
**位置** internal/httpsrv/adminapi_handlers.go:44 ｜ internal/httpsrv/adminapi_handlerfns.go:13-21 ｜ internal/httpsrv/adminapi_part2.go:54-58 ｜ internal/httpsrv/session.go:121-136

**问题**：管理端唯一鉴权判据是「cookie 里的 id 能否在 sessionStore 里查到」；而**公开路由 csrf 会主动创建一个 UID=0 的会话并下发 cookie**。该会话没有任何身份/角色检查，于是任何匿名访问者拿到的就是一张「管理员通行证」。

**证据**

1) csrf 被登记为免登录（adminapi_handlers.go:44）：

    "csrf": {h: adminCSRFHandler, ro: true, pub: true},
    ...
    if entry.pub {                      // adminapi_part2.go:49-52
        entry.h(s, w, r, route, nil)    // 不过鉴权、不过 CSRF，直接分发
        return
    }

2) 该 handler 建会话时 UID 硬编码 0 并写 cookie（adminapi_handlerfns.go:13-21）：

    func adminCSRFHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session) {
        if sess, _, ok := s.currentSession(r, "admin"); ok { ... }
        sess, id := s.sess.create(0, "", "admin")   // UID=0，无任何管理员身份
        setSessionCookie(w, r, "admin", id)         // 直接把 cookie 发给匿名请求者
        apiOK(w, map[string]any{"token": sess.CSRF})
    }

3) 后续所有非 pub 路由只判「会话存在」，不判 UID / Kind（adminapi_part2.go:54-58）：

    sess, _, ok := s.currentSession(r, "admin")
    if !ok { apiErr(w, "未登录或没有后台权限", 401); return }
    ...
    if !checkCSRF(r, sess) { ... }   // token 就是第 2 步响应里给的那个
    entry.h(s, w, r, route, sess)

4) 全仓**没有任何一处**校验会话 UID>0 或 Kind：

    $ grep -rn 'UID' internal/httpsrv/*.go | grep -v _test
    → 只有 userapi.go:80 / userlogs.go:34 / userlogpayload.go:34 / adminapi_handlerfns.go:33 四处**使用**；
      无一处做「UID<=0 则拒绝」的判断。session.go:70 写入 Kind 字段，但全包无任何读取方。

5) 下游 handler 全部忽略会话（例：adminusers.go:12-31 的 adminUsers(..., sess *session) 里 sess 一次都没用），不会在任何一层兜住。

**最小复现（2 步，无需任何账号）**

    ① GET  /api/admin.php?route=csrf
       → 响应头 Set-Cookie: APIGWADMIN_GO=<sid>；响应体 {"ok":true,"data":{"token":"<csrf>"}}
    ② POST /api/admin.php?route=user_create
       Cookie: APIGWADMIN_GO=<sid>
       X-CSRF-Token: <csrf>
       → 200，管理员功能照常执行（改档、加余额、删密钥、看全站日志、改支付配置…）

外网可达性已确认：nginx vhost（/www/server/panel/vhost/nginx/go_api聚合站备案.conf:57-58）的 location / 无 auth_basic、无 IP 白名单，直接 proxy_pass http://127.0.0.1:23188。

> **同一根因的第二种利用路径（需注册账号）**：会话存储不校验 Kind，管理员/用户端只靠 cookie 名区分（session.go:121-136），把**自己的用户会话 id 复制进** APIGWADMIN_GO 即具备管理员权限。
> 这与 session.go:4-8 注释「管理员与用户端使用不同 Cookie 名…同一浏览器可同时登录两种身份且互不影响」**直接矛盾**：存储是同一张 map，读取时不比对 Kind，注释承诺的隔离在代码里不存在。

**建议（改一处封死，但要改对地方）**
- session 增加阶段标记（Authed bool，或 Kind 用 admin_pending）：

      if sess.Kind != kind { return nil, "", false }                 // 封第二种路径
      if kind == "admin" && !sess.Authed { return nil, "", false }   // 封第一种路径

- adminCSRFHandler 创建 Kind="admin_pending"、Authed=false；adminLogin 成功后才置 Authed=true 并删除旧 pending 会话。
- 更稳：csrf token 改为无状态 HMAC(secret, ts|random)，公开路由根本不需要建会话。

### 2. 【P1】静态托管未拦 /deploy /cmd /bin —— 未鉴权可下载服务端源码、二进制与内部部署文档
**位置** internal/httpsrv/static.go:20-46（blockedPrefixes / blockedFiles）｜ internal/httpsrv/static.go:195（fs.ServeHTTP 兜底）

**问题**：黑名单只拦 /.keys /.git /common /wiki /install /proxy /internal /runtime /scripts /docs /static/selfuse 与根目录 5 个文件，**/deploy、/cmd、/bin 三条完全放开**，而它们都在站点根下，由 http.FileServer 直接输出。

**证据**（实际存在的文件）

    $ ls deploy cmd bin
    deploy/gemini-cli-secret.md          ← 运维文档，写明 client_secret 该放哪、配没配、怎么取出
    cmd/aiapigo/main.go, main_part2.go, maintenance.go   ← 启动装配源码（中间件/路由/端口顺序）
    bin/aiapigo (16MB), bin/api, bin/aiapigo.bak-2026*   ← 线上二进制，可下载后反编译

deploy/gemini-cli-secret.md 直接给出凭据落点与结构：

    'gemini_cli' => [
        'client_secret' => 'GOCSPX-...',   // 从现有 PHP 配置复制，勿提交到 git
    ],
    当前服务器**已配置**（长度 35），无需操作。

> **这条注释在说谎**：static.go:5 写着「敏感目录（.keys / common / wiki / install / proxy / **源码目录**）一律 404」，但 /cmd 正是源码目录、/bin 是产物、/deploy 是运维文档，三者均可 GET 到 200。

**建议**：静态托管改**白名单**（只放行 /static/、/user/、/yqapi/ 与根目录若干显式文件）；最低限度在 blockedPrefixes 立即补 /deploy /cmd /bin，并确认 /MySSH-1.0-debug.apk 是否该外发。

---

## 🟡 改进

1. **数据库原始错误回给普通用户** ｜ internal/httpsrv/userapi_part5_part2.go:94
   apiErr(w, "保存失败："+err.Error(), 500)；mydb.Pool.Exec（internal/mydb/mydb.go:150-163）原样返回驱动错误，用户会看到 Error 1054 (42S22): Unknown column … 。同类：adminpayorders_purge.go:68、admin-relay-device.go:98/137、adminuserplan.go:110（管理端，风险低）。**建议**：只回固定文案，原文走 logErr。

2. **请求体上限缺失（依赖 nginx 的 50m）** ｜ internal/httpsrv/httpjson.go:64-74
   io.ReadAll(io.LimitReader(r.Body, 64<<20))：匿名接口（admin.php?route=login、install、public.php）同样吃 64MB；nginx.conf:35 client_max_body_size 50m 只是外部兜底。**建议**：拆出 decodeJSONBodyMax(r,n)，登录/安装/公开接口用 8KB~64KB，并用 http.MaxBytesReader 让超限在读取阶段失败。

3. **管理端会话不做账号有效性复核** ｜ internal/httpsrv/adminapi_part2.go:54
   用户端每请求都 UserByID（userapi.go:80，SQL 带 enabled=1），管理端没有对应动作：管理员被停用/删除后会话最长可再用 24h（session.go:52-65 只按 24h 空闲删）。**建议**：命中后对 admin 查一次 admins WHERE id=? AND enabled=1（带 10s 缓存）。

4. **改密/重置密码不失效旧会话** ｜ internal/httpsrv/session.go:32-43 ｜ adminusers.go 的 user_reset_pass 分支
   会话按随机 id 存在内存 map，没有 uid→session 索引，user_reset_pass 踢不掉受害者已登录会话（账号被盗后改密码赶不走攻击者）。**建议**：sessionStore 增 byUID 索引，重置密码/封禁时按 uid 批量 del。

5. **空闲超时默认 0 = 永不过期** ｜ internal/httpsrv/session.go:130-131
   timeout := s.App.SettingInt("session_idle_timeout", 0)，touch 里 if timeoutMin > 0 才判过期；配 0 时只靠 24h GC。配合 🔴1，预登录会话能活 24h。**建议**：默认 120，<=0 视为不合法回退默认值而非「永久」。

6. **登录/注册路由无 CSRF（login CSRF）** ｜ internal/httpsrv/adminapi_handlers.go:45、internal/httpsrv/userapi_part2.go:11-47
   login 是 pub 路由，checkCSRF 根本不执行，第三方页面可诱导受害者以攻击者账号登录。**建议**：登录也校验一次性 token，或校验 Origin/Referer 白名单。

7. **限速在 DB 故障时 fail-open** ｜ internal/httpsrv/userapi_part8.go:89-96
   throttleLocked 查询出错就 return false（放行），DB 抖动时登录爆破完全无拦。**建议**：查询失败按「已锁定」处理，或本地内存计数兜底。

8. **公开源清单暴露上游供应链** ｜ internal/httpsrv/adminextra_part2.go:137-156（/api/public.php?route=sources）、adminextra_part3.go:12-61（models）
   未登录即可拿到全部启用渠道的 name（上游厂商/中转名）、模型清单、tier。**建议**：只下发脱敏展示名，或只下发模型集合不按渠道分组。

9. **Trae 登录回调用 X-Forwarded-Host 推导对外地址** ｜ internal/httpsrv/admin-trae-login-util.go:43-46
   未配 site_url 时取请求头拼 OAuth 回调地址；若 nginx 未覆盖该头，管理员被诱导点一次 trae_login_start 就可能把授权码送到攻击者域名（需管理员会话+CSRF，非匿名可利用）。**建议**：无 site_url 时直接报错（该函数对「内网地址」已这么做，口径应统一）。

10. **用户侧源测速无频控** ｜ internal/httpsrv/userapi_part9.go:63-105
    一次调用对每个模型打 2 次上游，models 由用户自填，可一次触发数百次出站请求。**建议**：限制模型数（如 ≤20）+ 按 uid 15 分钟 1 次。

11. **安装向导 DB 参数错误原样回显** ｜ internal/httpsrv/install_part2.go:39/50/58（err.Error()）
    未安装态下回显 Access denied for user … 等驱动细节；installCheck（install.go:96-129）还允许匿名用任意 host:port 试连，可当内网探活。**建议**：错误收敛为固定文案 + IP 频控；并统一安装开关条件——install.go:30 判 Installed && ConfigExists，install_part2.go:18 只判 Installed。

12. **会话 id 生成有降级分支** ｜ internal/httpsrv/session.go:109-116
    crypto/rand 失败时退化为「纳秒时间戳十六进制」，session id 与 CSRF token 都会变得可预测。**建议**：rand 失败直接失败（panic 或 500），不静默降级。

13. **apiErr 全局把 404 改写为 400** ｜ internal/httpsrv/userapi_part8.go:35-38
    兼容老前端的代价是「资源不存在」在 HTTP 语义上成了「参数错误」，缓存/监控/网关无法区分。**建议**：新路由用真 404（adminapi_part2.go:42/65 自行 writeJSON(404) 已是正确示范）。

---

## 🟢 吹毛求疵

1. **注释引用不存在的函数** ｜ internal/httpsrv/debug.go:128「调用方必须先用 debugAllowedAdmin 判断」——全仓 grep 只有这一行注释，实际函数叫 DebugAdminOnly。
2. **注释与实现不符（会话隔离）** ｜ internal/httpsrv/session.go:4-8 声称「管理员与用户端…互不影响」，实际 Kind 从不校验（见 🔴1）。
3. **注释与实现不符（源码目录）** ｜ internal/httpsrv/static.go:5 声称拦截「源码目录」，实际 /cmd /deploy /bin 全放开（见 🔴2）。
4. **同一逻辑两处实现** ｜ isLoopbackIP（internal/httpsrv/server.go:167-176）与 app.isLoopbackAddr（internal/app/clientip.go:101-110）逐字重复，代码自己写着「同口径…各自保留一份」——按项目纪律应下沉到 app 一处。
5. **200–240 行文件无豁免声明** ｜ adminusers.go(231)、adminkeys.go(223)、userapi_part5_part2.go(217)、user-model-prices.go(206)、adminusergrant.go(206)、admincontrib.go(205)；对比 adminapi_part2.go:3 的规范声明（写明「当前 212 行」），这 6 个只有一句「从 xx 拆出」。
6. **decodeJSONBody 静默吞掉类型错误** ｜ internal/httpsrv/httpjson.go:98-107（strOf）：非字符串字段一律变空串，前端拿不到「哪个字段类型不对」。

---

## 证据不足

1. **是否已在线上被利用**：本轮为纯静态审查（禁止触碰运行中的服务），无法确认 APIGWADMIN_GO 是否已被批量探测。建议运维查 access log：先出现 route=csrf、随后紧接 route=users|user_create|pay_set|source_save 且无登录成功记录的同 IP 序列。
2. **nginx 侧是否另有拦截**：只读到 go_api聚合站备案.conf（listen 80/92/93，无 ssl、无 auth_basic）。若 api.yiqion.cn 实际走别的 vhost/CDN（未在 /www/server/panel/vhost/nginx/ 下匹配到），拦截条件可能不同，需运维确认。
3. **前端 XSS 只做启发式扫描**：static/js/*.js 有 200 处 innerHTML，本轮用「含插值且不含 esc()/T()」筛出 8 处并逐条看（均为数字、图表 series、install 页），未逐文件通读；App.esc（static/js/common.js:14-18）实现正确。要彻底结论需逐文件过。
4. **SQL 注入结论基于模式扫描**：跑了 grep -E '(Query|QueryRow|Exec)\([^)]*fmt\.Sprintf'（空）、'"SELECT …" *+' 与 ORDER BY … +，命中项逐个看过（列名白名单 / 占位符拼接 / 常量表），未做动态 fuzz；payorder_purge.go、pricegroup.go 的 where 拼接依赖调用方传参，只追了一层。
5. **运行态配置值未知**：cdn_mode / session_idle_timeout / register_enabled 需读 DB（本轮禁止），因此「空闲超时为 0」是代码默认值推断，线上实际值未确认。
