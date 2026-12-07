// aiapigo —— 纯 Go 的 AI API 聚合网关。
//
// 用法：
//
//	./aiapigo -root /www/wwwroot/api.yiqion.cn -addr 0.0.0.0:23188
//	./aiapigo -install -root /www/wwwroot/api.yiqion.cn   # 全新安装：建库建表 + 初始化管理员
//
// 设计约定：
//   - 单一 Go 运行时：nginx 只做 proxy_pass 转发，不再有 PHP 解析。
//   - 默认全地址（0.0.0.0）监听：回环、局域网 IP、外网域名、公网 IPv4
//     都要能直连同一个端口，绑定回环会把后三者全部挡在外面。
//   - 安全边界交给 nginx/防火墙，绝不动 nginx 配置本身。
package main

import (
	"aiapigo/internal/app"
	"aiapigo/internal/config"
	"aiapigo/internal/httpsrv"
	"aiapigo/internal/install"
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

func main() {
	var (
		root = flag.String("root", "/www/wwwroot/api.yiqion.cn", "站点根目录（含 common/config.json 或 config.php、.keys/）")
		addr = flag.String("addr", "0.0.0.0:23188", "监听地址（0.0.0.0 = 全地址，回环/局域网/公网同端口可直连）")

		// 全新安装：建库建表 + 初始化管理员，装完即退出（不启动 HTTP 服务）
		installMode = flag.Bool("install", false, "全新安装：建库建表并初始化管理员，完成后退出")
		installDB   = flag.Bool("install-db", false, "安装时若数据库不存在则自动创建")
		adminUser   = flag.String("admin-user", "", "安装时的管理员用户名（默认 admin）")
		adminPass   = flag.String("admin-pass", "", "安装时的管理员密码（默认随机生成并打印）")

		// 维护子命令：供 scripts/ 下的运维脚本使用（替代已删除的 PHP 辅助能力）
		maintenance = flag.String("maintenance", "", "维护动作：hash-password / hash-key / sql / import-content")
		maintValue  = flag.String("value", "", "维护动作的输入值（密码明文 / 密钥明文 / SQL 语句）")
	)
	flag.Parse()

	// -maintenance 走独立分支：只做单次原语操作，不启动 HTTP 服务
	if *maintenance != "" {
		runMaintenance(*root, *maintenance, *maintValue)
		return
	}

	// -install 走独立分支：此时数据库可能还不存在，不能先 app.New（它要求配置与库都可用）
	if *installMode {
		runInstall(*root, *installDB, *adminUser, *adminPass)
		return
	}

	// 未安装时（无安装锁）只启动安装向导，不初始化 App：
	// 首次安装时配置文件还不存在，app.New 必然失败，
	// 若在这里 Fatal 就永远进不去安装页面了。
	if st := install.Detect(*root); !st.Installed {
		log.Printf("检测到未安装（缺少 %s），启动安装向导模式", st.LockPath)
		log.Printf("请在浏览器打开 http://<本机IP>:%s/install 完成安装",
			portOf(*addr))
		runInstallServer(*root, *addr)
		return
	}

	a, err := app.New(*root)
	if err != nil {
		log.Fatalf("初始化失败: %v", err)
	}
	log.Printf("配置加载完成: db=%s@%s/%s redis=%s:%d prefix=%q tz=%s",
		a.Cfg.DB.User, a.Cfg.DB.Host, a.Cfg.DB.Name,
		a.Cfg.Redis.Host, a.Cfg.Redis.Port, a.Cfg.Redis.Prefix, a.Cfg.Timezone)
	// 配置指纹与配置文件路径一起打印：排查时可直接比对「进程用的是哪一版配置」。
	// 运行期改配置文件不会生效（只读一次），/healthz 的 config_stale 会给出提示。
	log.Printf("配置文件: %s（指纹 %s，运行期修改需重启才生效）",
		config.ConfigFilePath(*root), a.Cfg.Fingerprint)

	if !a.EncAvailable() {
		log.Printf("警告: 加密密钥不可用（%s/.keys/enc.key），上游密钥将无法解密", *root)
	}

	// 幂等增量迁移（只新增表/列/索引，见 migrate.go）。
	// 必须在自检**之前**：自检要求「Go 会用到的列必须存在」，
	// 而新功能新增的列正是由迁移补齐的。迁移失败只告警，由自检给出明确报错。
	a.RunMigrations()

	// 页面内容一次性导入：把现有 HTML 正文补进 content_blocks。
	//
	// 幂等且**只补缺**（见 contentimport.go）：库里已有的键一律不动，
	// 否则管理员在后台改过的文案会在下次重启时被文件里的旧版冲掉。
	// 放在迁移之后：content_blocks 表由迁移建出来，先导会报「表不存在」。
	a.ContentImportFromFiles(*root)

	// 启动自检：确认数据库结构与 Go 实现匹配（见 schemacheck.go）
	if err := a.CheckSchema().Error(); err != nil {
		log.Printf("%v", err)
		os.Exit(1)
	}
	log.Printf("数据库结构自检通过（%d 表 / %d 关键列）", 13, 22)

	// 修复历史遗留的限流僵死键（TTL=-1 会让源永久不可用）
	if n := a.RepairStaleRateLimitKeys(); n > 0 {
		log.Printf("已修复 %d 个无 TTL 的限流计数键（这些键会让源永久不可用）", n)
	}

	// abilities 索引自愈：开着 route_use_abilities 时，索引缺条目 = 该源
	// 一次都不会被选中，且没有任何报错（见 abilities_selfheal.go）。
	// 必须在定时任务之前：选源从第一个请求就要用到它。
	if n := a.AbilitiesSelfHeal(); n > 0 {
		log.Printf("abilities 索引自愈：补建 %d 个源（此前它们永远不会被路由选中）", n)
	}

	// 历史探测结果自动入库（只填空值，绝不覆盖人工配置）
	//
	// docs/ 下的阶梯探测记录是「该模型实际能吃多少输入」的唯一实测来源。
	// 启动时异步跑一次：新部署或新接源，重启即自动补齐，不必管理员手点。
	// 异步是为了不拖慢启动——扫描几十个文件的耗时与 DB 往返都不该阻塞监听。
	go func() {
		if r := a.ImportMeasuredBudgets(a.Cfg.Root, false); r.Updated > 0 {
			log.Printf("实测输入预算自动导入：写入 %d 条，跳过 %d 条（扫描 %d 个文件）", r.Updated, r.Skipped, r.Files)
		}
	}()

	// 定时任务（mihomo 保活 / coding-ref 每日一次 / 反代积分与签到，全部内置）
	sched := app.NewScheduler(a)
	sched.Start()

	// 调试开关初始状态：配置文件的 debug 段 或 后台落库的运行时开关
	// （两者任一为真即视为调试开启，与 PHP debug_enabled() 语义一致）
	httpsrv.SetDebug(a.Cfg.Debug || a.RuntimeDebugOn())
	// app 包内的诊断日志（如会话粘性）也走同一个开关（缺陷 #9）。
	app.SetDebug(a.Cfg.Debug || a.RuntimeDebugOn())
	// 调试详情只给管理员：普通用户触发 5xx 不应看到内部函数名与行号。
	// 同时登记站点根，让堆栈里的绝对路径裁成相对路径（不泄露部署目录）。
	httpsrv.SetDebugAdminOnly(true)
	httpsrv.SetDebugRoot(a.Cfg.Root)

	srv := httpsrv.New(a, *root)
	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
		// 不设 WriteTimeout：流式（SSE）响应可能持续很久，超时会截断长回答
		IdleTimeout: 120 * time.Second,
	}

	go func() {
		log.Printf("HTTP 服务监听 %s（站点根 %s）", *addr, *root)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("监听失败: %v", err)
		}
	}()

	// 优雅退出
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	log.Printf("收到退出信号，正在关闭…")
	sched.Stop()
	// 顺序很关键（缺陷 #1）：先停监听并等在途 handler 跑完——它们才会把
	// 「日志 + 扣费」任务入队；再 drain 队列等全部落库；最后才关库。
	// 早期直接 httpSrv.Close()+a.DB.Close()（都不等待）会丢掉在途扣费。
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	if err := httpSrv.Shutdown(ctx); err != nil {
		// 超时仍有长连接（长 SSE）未结束：强制关闭，避免进程卡在退出上。
		httpSrv.Close()
	}
	cancel()
	a.CloseBillingQueue()
	a.DB.Close()
	a.Redis.Close()
}

// runInstall 执行全新安装并退出。
//
// 为什么单独一个分支：安装阶段数据库可能还不存在，而 app.New 需要配置与库都就绪
// （它会建连接池并做结构自检）。这里只加载配置，不初始化 App。
func runInstall(root string, createDB bool, adminUser, adminPass string) {
	cfg, err := config.Load(root)
	if err != nil {
		log.Fatalf("读取配置失败（%s）：%v", config.ConfigFilePath(root), err)
	}
	log.Printf("开始安装：库 %s@%s/%s", cfg.DB.User, cfg.DB.Host, cfg.DB.Name)

	res, err := install.Run(cfg, install.Options{
		Root:           root,
		CreateDatabase: createDB,
		AdminUser:      adminUser,
		AdminPassword:  adminPass,
		Out:            func(f string, a ...any) { log.Printf(f, a...) },
	})
	if err != nil {
		log.Fatalf("安装失败：%v", err)
	}

	// 结果摘要：必须把管理员密码打印出来，否则用户无法登录（库里只有哈希）
	log.Printf("安装完成：新建表 %d 个，已存在 %d 个",
		len(res.TablesCreated), len(res.TablesExisted))
	if res.AdminCreated {
		log.Printf("管理员账号：%s", res.AdminUser)
		log.Printf("管理员初始密码：%s", res.AdminPassword)
		log.Printf("⚠ 该密码只显示这一次，请立即保存；登录后可自行修改。")
	} else {
		log.Printf("管理员已存在，未改动。如需重置密码请用后台「重置密码」功能。")
	}
	if res.MarkerWritten {
		log.Printf("安装标记已写入 %s/install/.migrated", root)
	}
}

// portOf 从 "host:port" 里取端口，用于日志提示
func portOf(addr string) string {
	if i := strings.LastIndex(addr, ":"); i >= 0 && i+1 < len(addr) {
		return addr[i+1:]
	}
	return addr
}
