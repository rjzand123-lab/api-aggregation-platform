// 本文件由 main.go 按职责拆分而来（原文件超 200 行硬上限）。
package main

import (
	"aiapigo/internal/httpsrv"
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
