// aiapigo —— PHP 网关的 Go 复刻版。
//
// 用法：
//
//	./aiapigo -root /www/wwwroot/aiapi.yiqit.top -addr 0.0.0.0:23188
//
// 设计约定：
//   - 数据库 / Redis / 加密密钥全部复用现有 PHP 站点的配置与数据，
//     切换目录时不需要迁移数据、不需要改配置。
//   - 默认全地址（0.0.0.0）监听：回环、局域网 IP、外网域名、公网 IPv4
//     都要能直连同一个端口，绑定回环会把后三者全部挡在外面。
//   - 安全边界交给 nginx/防火墙，绝不动 nginx 配置本身。
package main

import (
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"aiapigo/internal/app"
	"aiapigo/internal/config"
	"aiapigo/internal/httpsrv"
)

func main() {
	var (
		root = flag.String("root", "/www/wwwroot/AIAPIGO", "站点根目录（含 common/config.php 与 .keys/）")
		addr = flag.String("addr", "0.0.0.0:23188", "监听地址（0.0.0.0 = 全地址，回环/局域网/公网同端口可直连）")
	)
	flag.Parse()

	a, err := app.New(*root)
	if err != nil {
		log.Fatalf("初始化失败: %v", err)
	}
	log.Printf("配置加载完成: db=%s@%s/%s redis=%s:%d prefix=%q tz=%s",
		a.Cfg.DB.User, a.Cfg.DB.Host, a.Cfg.DB.Name,
		a.Cfg.Redis.Host, a.Cfg.Redis.Port, a.Cfg.Redis.Prefix, a.Cfg.Timezone)
	// 配置指纹与配置文件路径一起打印：排查时可直接比对「进程用的是哪一版配置」。
	// 运行期改 config.php 不会生效（只读一次），/healthz 的 config_stale 会给出提示。
	log.Printf("配置文件: %s（指纹 %s，运行期修改需重启才生效）",
		config.ConfigFilePath(*root), a.Cfg.Fingerprint)

	if !a.EncAvailable() {
		log.Printf("警告: 加密密钥不可用（%s/.keys/enc.key），上游密钥将无法解密", *root)
	}

	// 启动自检：确认数据库结构与 Go 实现匹配（不做自动迁移，见 schemacheck.go）
	if err := a.CheckSchema().Error(); err != nil {
		log.Printf("%v", err)
		os.Exit(1)
	}
	log.Printf("数据库结构自检通过（%d 表 / %d 关键列）", 13, 22)

	// 修复历史遗留的限流僵死键（TTL=-1 会让源永久不可用）
	if n := a.RepairStaleRateLimitKeys(); n > 0 {
		log.Printf("已修复 %d 个无 TTL 的限流计数键（这些键会让源永久不可用）", n)
	}

	// 定时任务（coding-ref 每日一次；mihomo 保活仍由 keepalive.sh 负责）
	sched := app.NewScheduler(a)
	sched.Start()

	// 调试开关初始状态：config.php 的 debug 段 或 后台落库的运行时开关
	// （两者任一为真即视为调试开启，与 PHP debug_enabled() 语义一致）
	httpsrv.SetDebug(a.Cfg.Debug || a.RuntimeDebugOn())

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
	httpSrv.Close()
	a.DB.Close()
	a.Redis.Close()
}
