// 本文件由 workbuddy_login.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"strings"
)

// workbuddyStateOK 授权码形状校验（上游是十六进制串）
func workbuddyStateOK(state string) bool {
	s := strings.TrimSpace(state)
	if len(s) < 20 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F') && r != '-' {
			return false
		}
	}
	return true
}
