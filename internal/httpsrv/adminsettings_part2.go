// 本文件由 adminsettings.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// adminSettingsExtCdnSet cdn_set 路由分支（从 adminSettingsExt 拆出）
func (s *Server) adminSettingsExtCdnSet(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	// 模式白名单
	mode := app.OrDefault(strOf(body, "mode"), "off")
	allowedModes := map[string]bool{"off": true, "cloudflare": true, "proxy": true}
	if !allowedModes[mode] {
		apiErr(w, "cdn_mode 取值非法（off/cloudflare/proxy）", 400)
		return
	}
	// 透传头白名单
	header := app.OrDefault(strOf(body, "ip_header"), "x-forwarded-for")
	allowedHeaders := map[string]bool{
		"x-forwarded-for": true, "x-real-ip": true, "cf-connecting-ip": true,
	}
	if !allowedHeaders[header] {
		apiErr(w, "cdn_ip_header 取值非法", 400)
		return
	}
	// 受信网段逐个校验
	cidrs := strings.TrimSpace(strOf(body, "trusted_cidrs"))
	if cidrs != "" {
		for _, item := range strings.Split(cidrs, ",") {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			if !validIPOrCIDR(item) {
				apiErr(w, "受信网段格式错误: "+item, 400)
				return
			}
		}
	}
	trustAll := app.BoolToIntVal(body["trust_all"])
	if err := s.App.SettingPut("cdn_mode", mode); err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	s.App.SettingPut("cdn_trusted_cidrs", cidrs)
	s.App.SettingPut("cdn_ip_header", header)
	s.App.SettingPut("cdn_trust_all", app.Itoa(trustAll))
	apiOK(w, map[string]any{
		"saved": map[string]any{
			"mode": mode, "trusted_cidrs": cidrs,
			"ip_header": header, "trust_all": trustAll,
		},
		"message": "已保存",
	})
}

// adminSettingsExtDebugLog debug_log 路由分支（从 adminSettingsExt 拆出）
func (s *Server) adminSettingsExtDebugLog(w http.ResponseWriter, r *http.Request) {
	// 调试日志查看：分页拉取 + 按界面筛选 + 概览统计
	// 前端「调试浮层」与后台「日志」按钮都走这里，不用再连服务器翻文件。
	// 整个处理包一层 defer/recover：日志解析异常不能把接口变成空响应（排查工具自己挂掉最要命）。
	limit := app.AtoiSafe(r.URL.Query().Get("limit"))
	screen := strings.TrimSpace(r.URL.Query().Get("screen"))
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("[debug_log] panic: %v", rec)
				apiErr(w, "读取日志失败: "+fmt.Sprint(rec), 500)
			}
		}()
		apiOK(w, map[string]any{
			"entries": s.ReadDebugLog(limit, screen),
			"screens": s.DebugLogScreens(),
			"stats":   s.DebugLogStats(),
		})
	}()
}

// adminSettingsExtDebugClearLog debug_clear_log 路由分支（从 adminSettingsExt 拆出）
func (s *Server) adminSettingsExtDebugClearLog(w http.ResponseWriter, r *http.Request) {
	// 删除调试日志文件
	path := filepath.Join(s.App.Cfg.RuntimeDir, "debug.log")
	_ = os.Remove(path)
	apiOK(w, map[string]any{"log_bytes": 0})
}

// validIPOrCIDR 校验「IP 或 CIDR」
//
// 严格要求：不带端口/空格；CIDR 只允许一个 "/"，前缀为纯十进制且在 32/128 位上限内，
// 拒绝 01 这类前导零写法（PHP 侧同样校验）。
func validIPOrCIDR(item string) bool {
	item = strings.TrimSpace(item)
	if item == "" {
		return false
	}
	slash := strings.Index(item, "/")
	if slash < 0 {
		return net.ParseIP(item) != nil
	}
	if strings.Count(item, "/") != 1 {
		return false
	}
	netPart := strings.TrimSpace(item[:slash])
	bitsPart := strings.TrimSpace(item[slash+1:])
	if net.ParseIP(netPart) == nil {
		return false
	}
	if bitsPart == "" || len(bitsPart) > 3 {
		return false
	}
	for i := 0; i < len(bitsPart); i++ {
		if bitsPart[i] < '0' || bitsPart[i] > '9' {
			return false
		}
	}
	if len(bitsPart) > 1 && bitsPart[0] == '0' {
		return false // 拒绝前导零
	}
	bits := app.AtoiSafe(bitsPart)
	maxBits := 32
	if strings.Contains(netPart, ":") {
		maxBits = 128
	}
	return bits <= maxBits
}

// toNumber 任意输入 → 整数（要求是数字形态）
func toNumber(v any) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int64:
		return int(x), true
	case float64:
		return int(x), true
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, false
		}
		neg := false
		if s[0] == '-' {
			neg = true
			s = s[1:]
		}
		for i := 0; i < len(s); i++ {
			if s[i] < '0' || s[i] > '9' {
				return 0, false
			}
		}
		n := app.AtoiSafe(s)
		if neg {
			n = -n
		}
		return n, true
	}
	return 0, false
}
