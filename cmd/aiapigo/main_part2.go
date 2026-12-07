// 本文件由 main.go 按职责拆分而来（原文件超 200 行硬上限）。
package main

import (
	"aiapigo/internal/httpsrv"
	"aiapigo/internal/install"
	"log"
	"net/http"
	"time"
)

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
