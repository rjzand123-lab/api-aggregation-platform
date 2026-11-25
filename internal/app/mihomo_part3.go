// 本文件由 mihomo.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"strings"
)

// secureYAML 订阅 YAML 安全调整（对齐 PHP secure_yaml）
//
// 三处强制覆盖都关乎安全，不是可选优化：
//   - allow-lan: false        否则局域网内任何人可用这个代理
//   - bind-address 127.0.0.1  同上
//   - external-controller     订阅商自带 9090 已被系统占用，且暴露即等于交出代理控制权
func secureYAML(yaml string) string {
	yaml = reAllowLan.ReplaceAllString(yaml, "allow-lan: false")
	yaml = reBindAddr.ReplaceAllString(yaml, "bind-address: '127.0.0.1'")
	yaml = reExtCtrl.ReplaceAllString(yaml, "external-controller: '127.0.0.1:9091'")
	if !strings.Contains(yaml, "mixed-port:") {
		yaml = "mixed-port: 7890\n" + yaml
	}
	return yaml
}
