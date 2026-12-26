// aiapigo —— 纯 Go 的 AI API 聚合网关。
// 详细决策记录已移入知识库与提交说明。
package main

import (
	"aiapigo"
	"aiapigo/internal/app"
	"aiapigo/internal/config"
	"aiapigo/internal/httpsrv"
	"aiapigo/internal/install"
	"aiapigo/internal/worker"
	"context"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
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
		adminPass   = flag.String("admin-pass", "", "安装时的管理员密码（默认随机生成并写入 install/.admin_initial_password，0600）")

		// 维护子命令：供 scripts/ 下的运维脚本使用（替代已删除的 PHP 辅助能力）
		maintenance = flag.String("maintenance", "", "维护动作：hash-password / hash-key / sql / import-content")
		maintValue  = flag.String("value", "", "维护动作的输入值（密码明文 / 密钥明文 / SQL 语句）")
	)
	mode := flag.String("mode", "all", "all, api, worker")
	node := flag.String("node-id", "", "实例标识")
	shared := flag.Bool("shared-sessions", false, "单体模式也使用共享会话")
	flag.Parse()
	if *mode != "api" && *mode != "worker" && *mode != "all" {
		log.Fatal("invalid mode")
	}
	if _, p, e := net.SplitHostPort(*addr); e != nil {
		log.Fatal("invalid listen address")
	} else if n, e := strconv.Atoi(p); e != nil || n <= 0 || n > 65535 {
		log.Fatal("invalid listen port")
	}
	if *node == "" {
		host, _ := os.Hostname()
		*node = host + "-" + strconv.Itoa(os.Getpid())
	}
	log.Printf("mode=%s node=%q", *mode, *node)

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
		if *mode != "all" {
			log.Fatal("install site before starting split roles")
		}
		if _, statErr := os.Stat(filepath.Join(*root, "static", "install.html")); os.IsNotExist(statErr) {
			if err := assets.Bootstrap(*root); err != nil {
				log.Fatalf("初始化站点资源失败: %v", err)
			}
		}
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
	a.Cluster = *mode != "all" || *shared
	if err := a.MigrateLocked(); err != nil {
		log.Fatal(err)
	}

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
	// 计数直接取清单长度：写死数字时每加一列都会与实际不符，
	// 而这条日志正是「自检到底查了多少」的唯一线索。
	log.Printf("数据库结构自检通过（%d 表 / %d 关键列）", len(app.RequiredTables()), len(app.RequiredColumns()))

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
	a.StartAuditRecovery()
	var runner *worker.Runner
	var beat func() bool
	if *mode != "api" {
		runner, err = a.StartWorker()
		if err != nil {
			log.Fatalf("Worker 初始化失败: %v", err)
		}

		beat = runner.Alive
	}
	life, endLife := context.WithCancel(context.Background())
	watchDone := make(chan struct{})
	go func() { defer close(watchDone); a.WatchCluster(life, beat) }()
	// 调试开关初始状态：配置文件的 debug 段 或 后台落库的运行时开关
	// （两者任一为真即视为调试开启，与 PHP debug_enabled() 语义一致）
	httpsrv.SetDebug(a.Cfg.Debug || a.RuntimeDebugOn())
	// app 包内的诊断日志（如会话粘性）也走同一个开关（缺陷 #9）。
	app.SetDebug(a.Cfg.Debug || a.RuntimeDebugOn())
	// 调试详情只给管理员：普通用户触发 5xx 不应看到内部函数名与行号。
	// 同时登记站点根，让堆栈里的绝对路径裁成相对路径（不泄露部署目录）。
	httpsrv.SetDebugAdminOnly(true)
	httpsrv.SetDebugRoot(a.Cfg.Root)

	var srv *httpsrv.Server
	var httpSrv *http.Server
	if *mode != "worker" {
		srv = httpsrv.New(a, *root)
		if a.Cluster {
			srv.UseRedisSessions()
		}
		httpSrv = &http.Server{
			Addr:              *addr,
			Handler:           srv.Handler(),
			ReadHeaderTimeout: 15 * time.Second,
			// 不设 WriteTimeout：流式（SSE）响应可能持续很久，超时会截断长回答
			IdleTimeout: 120 * time.Second,
		}

		go func() {
			log.Printf("HTTP 服务监听 %s（站点根 %s）", *addr, *root)
			// 构建身份打进启动日志（2026-12-08）。
			// 详细决策记录已移入知识库与提交说明。
			bi := app.CurrentBuild()
			log.Printf("构建身份: 编译于 %s（%s，来源 %s），进程启动于 %s",
				bi.Time, bi.Commit, bi.Source, bi.StartTime)
			if bi.Stale {
				log.Printf("警告: 进程启动早于本次编译——当前跑的是旧程序，" +
					"代码里新增的接口在这个进程里不存在。重启后生效。")
			}
			if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				log.Fatalf("监听失败: %v", err)
			}
		}()

	}
	// 优雅退出
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	log.Printf("收到退出信号，正在关闭…")
	if srv != nil {
		srv.SetDraining()
		time.Sleep(time.Second)

		// 顺序很关键（缺陷 #1）：先停监听并等在途 handler 跑完——它们才会把
		// 「日志 + 扣费」任务入队；再 drain 队列等全部落库；最后才关库。
		// 早期直接 httpSrv.Close()+a.DB.Close()（都不等待）会丢掉在途扣费。
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		if err := httpSrv.Shutdown(ctx); err != nil {
			// 超时仍有长连接（长 SSE）未结束：强制关闭，避免进程卡在退出上。
			httpSrv.Close()
		}
		cancel()
	}
	if runner != nil {
		drain, stopWorker := context.WithTimeout(context.Background(), a.WorkerDrainTimeout())
		if err := runner.Stop(drain); err != nil {
			log.Printf("Worker 等待超时，未完成任务由租约回收: %v", err)
		}
		stopWorker()
	}
	endLife()
	<-watchDone
	a.CloseBillingQueue()
	app.StopAdminAuditQueue()
	a.DB.Close()
	a.Redis.Close()
}

// ---- 合并自 main_part2.go ----

// 本文件由 main.go 按职责拆分而来（原文件超 200 行硬上限）。

// runInstallServer 未安装时的极简服务：只提供安装向导，不初始化 App。
//
// 装完后进程需要重启才能进入正式模式（因为 App 是单例、config 只读一次）。
func runInstallServer(root, addr string) {
	srv := &http.Server{
		Addr:              addr,
		Handler:           httpsrv.NewInstallServer(root).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	log.Printf("安装向导监听 %s", addr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("监听失败: %v", err)
	}
}

// logInstallResult 打印安装摘要并交付管理员初始密码。
//
// 初始密码**不进日志**：写入站点内 0600 一次性文件，日志只打印路径。
// 为什么选文件而不是「首次登录强制改密」：强制改密要给 admins 加列并做迁移、
// 还要改登录握手；一次性文件对现有结构零改动，同样避免明文长期留存。
func logInstallResult(root string, res *install.Result) {
	log.Printf("安装完成：新建表 %d 个，已存在 %d 个",
		len(res.TablesCreated), len(res.TablesExisted))
	if res.AdminCreated {
		log.Printf("管理员账号：%s", res.AdminUser)
		pwPath, werr := install.WriteInitialPasswordFile(root, res.AdminPassword)
		if werr != nil {
			// 写文件失败也绝不回退到打印明文；此时只能提示运维用 CLI 重置。
			log.Fatalf("管理员已创建，但初始密码写入文件失败：%v。请用 aiapigo -maintenance hash-password 生成哈希后直接更新 admins 表重置。", werr)
		}
		log.Printf("管理员初始密码已写入 %s（0600，仅含该密码）。登录后请立即在「系统设置 → 修改我的密码」改掉，并删除该文件。", pwPath)
	} else {
		// 与实现对齐：目前没有在线「重置管理员密码」功能，不要谎称有。
		log.Printf("管理员已存在，未改动（不会覆盖密码）。忘记密码暂无在线重置入口，需运维按部署文档直接改库重置。")
	}
	if res.MarkerWritten {
		log.Printf("安装标记已写入 %s/install/.migrated", root)
	}
}
