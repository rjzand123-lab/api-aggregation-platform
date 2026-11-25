// 本文件由 env.go 按职责拆分而来（原文件超 200 行硬上限）。
package install

import (
	"net"
	"strconv"
	"time"
)

// checkRedis Redis 连通性（可选：不可用时网关降级为纯 DB 缓存）
func checkRedis(db DBParams) CheckItem {
	it := CheckItem{Name: "Redis 连接（可选，不可用则降级）", Required: false}
	if db.RedisHost == "" {
		it.Detail = "未配置，将不启用 Redis 缓存"
		return it
	}
	addr := net.JoinHostPort(db.RedisHost, strconv.Itoa(db.RedisPort))
	c, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		it.Detail = "连接失败：" + err.Error()
		return it
	}
	_ = c.Close()
	it.OK = true
	return it
}
