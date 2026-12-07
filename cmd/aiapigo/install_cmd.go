// 全新安装（-install）与监听地址解析。
//
// 从 main.go 拆出（main.go 原 211 行：main 装配流程 + 安装分支 + 地址工具混在一起）。
// 拆分依据：main 是「进程装配与生命周期」，本文件是「一次性安装动作 + 地址字符串处理」，
// 两者触发时机不同（安装只跑一次即退出，装配每个进程启动都跑）。
package main

import (
	"aiapigo/internal/config"
	"aiapigo/internal/install"
	"log"
	"strings"
)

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

	// 结果摘要与初始密码交付（见 main_part2.go 的 logInstallResult）。
	logInstallResult(root, res)
}

// portOf 从 "host:port" 里取端口，用于日志提示
func portOf(addr string) string {
	if i := strings.LastIndex(addr, ":"); i >= 0 && i+1 < len(addr) {
		return addr[i+1:]
	}
	return addr
}
