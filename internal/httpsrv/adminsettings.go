// 管理端设置扩展：质量保障开关、载荷记录、CDN 真实 IP、调试日志清理。
//
// 对齐 PHP api/admin-routes/settings-quality.php + settings-cdn.php + settings.php 对应段。
package httpsrv

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"aiapigo/internal/app"
)

// qualitySpec 质量开关规格：[最小值, 最大值, 说明]
var qualitySpec = []struct {
	Key   string
	Min   int
	Max   int
	Label string
}{
	{"context_guard_mode", 0, 2, "上下文模式：0 透明 / 1 平衡 / 2 保护"},
	{"context_guard_warn_tokens", 1, 100000000, "超此估算 token 数记录告警"},
	{"model_identity_guard", 0, 1, "模型身份保护：0 记录 only / 1 记录+阻断"},
	{"protocol_validate", 0, 1, "协议校验：0 只记录 / 1 记录+拦截非法 tool 配对"},
	{"param_guard", 0, 1, "参数分级：0 现状 / 1 分级（P3 拒绝）"},
	{"response_integrity", 0, 1, "响应完整性：0 不落状态 / 1 五类状态落库"},
	{"quality_log_fields", 0, 1, "诊断字段：0 不写 / 1 写（纯增列）"},
}

// adminSettingsExt 处理设置扩展路由
func (s *Server) adminSettingsExt(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "quality_settings":
		out := map[string]any{}
		for _, spec := range qualitySpec {
			out[spec.Key] = s.App.SettingInt(spec.Key, 0)
		}
		// 附带「当前有多少模型已配置上下文窗口 / 能力」，让运营知道模块 A 是否真的可用
		meta := map[string]any{
			"models_total": 0, "with_window": 0, "with_tools": 0, "with_mode": 0,
		}
		if rows, err := s.App.DB.Query(
			"SELECT context_window, supports_tools, context_mode FROM model_meta"); err == nil {
			total, withWin, withTools, withMode := 0, 0, 0, 0
			for _, row := range rows {
				total++
				if v, ok := row["context_window"]; ok && v != nil {
					if intOfAny(row, "context_window") > 0 {
						withWin++
					}
				}
				if v, ok := row["supports_tools"]; ok && v != nil {
					withTools++
				}
				if v, ok := row["context_mode"]; ok && v != nil {
					withMode++
				}
			}
			meta["models_total"] = total
			meta["with_window"] = withWin
			meta["with_tools"] = withTools
			meta["with_mode"] = withMode
		}
		apiOK(w, map[string]any{"settings": out, "meta": meta})

	case "quality_set":
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		saved := map[string]any{}
		for _, spec := range qualitySpec {
			raw, ok := body[spec.Key]
			if !ok {
				continue // 只处理显式传入的键（前端是「切换即保存」）
			}
			n, isNum := toNumber(raw)
			if !isNum {
				apiErr(w, spec.Label+"：必须是数字", 400)
				return
			}
			if n < spec.Min || n > spec.Max {
				apiErr(w, spec.Label+"：取值需在 "+itoa(spec.Min)+"~"+itoa(spec.Max)+" 之间", 400)
				return
			}
			if err := s.App.SettingPut(spec.Key, itoa(n)); err != nil {
				apiErr(w, "保存失败", 500)
				return
			}
			saved[spec.Key] = n
		}
		if len(saved) == 0 {
			apiErr(w, "没有要保存的配置项", 400)
			return
		}
		apiOK(w, map[string]any{"saved": saved})

	case "payload_settings":
		// 载荷目录统计（files/bytes），供设置页显示占用
		root := filepath.Join(s.App.Cfg.RuntimeDir, "logs", "payload")
		files, bytes := 0, int64(0)
		_ = filepath.Walk(root, func(_ string, fi os.FileInfo, err error) error {
			if err != nil || fi == nil || fi.IsDir() {
				return nil
			}
			files++
			bytes += fi.Size()
			return nil
		})
		apiOK(w, map[string]any{
			"enabled": s.App.SettingGet("payload_log", "0") == "1",
			"files":   files,
			"bytes":   bytes,
		})

	case "payload_set":
		body, _ := decodeJSONBody(r)
		on := boolToIntVal(body["enabled"])
		if err := s.App.SettingPut("payload_log", itoa(on)); err != nil {
			apiErr(w, "保存失败", 500)
			return
		}
		apiOK(w, map[string]any{"enabled": on})

	case "cdn_settings":
		apiOK(w, map[string]any{
			"cdn_mode":          s.App.SettingGet("cdn_mode", "off"),
			"cdn_trusted_cidrs": s.App.SettingGet("cdn_trusted_cidrs", ""),
			"cdn_ip_header":     s.App.SettingGet("cdn_ip_header", "x-forwarded-for"),
			"cdn_trust_all":     s.App.SettingGet("cdn_trust_all", "0"),
			"detected_ip":       app.ResolveClientIP(nil, clientIP(r), s.App, nil),
		})

	case "cdn_set":
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		// 模式白名单
		mode := defaultStr(strOf(body, "mode"), "off")
		allowedModes := map[string]bool{"off": true, "cloudflare": true, "proxy": true}
		if !allowedModes[mode] {
			apiErr(w, "cdn_mode 取值非法（off/cloudflare/proxy）", 400)
			return
		}
		// 透传头白名单
		header := defaultStr(strOf(body, "ip_header"), "x-forwarded-for")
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
		trustAll := boolToIntVal(body["trust_all"])
		if err := s.App.SettingPut("cdn_mode", mode); err != nil {
			apiErr(w, "保存失败", 500)
			return
		}
		s.App.SettingPut("cdn_trusted_cidrs", cidrs)
		s.App.SettingPut("cdn_ip_header", header)
		s.App.SettingPut("cdn_trust_all", itoa(trustAll))
		apiOK(w, map[string]any{
			"saved": map[string]any{
				"mode": mode, "trusted_cidrs": cidrs,
				"ip_header": header, "trust_all": trustAll,
			},
			"message": "已保存",
		})

	case "debug_log":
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

	case "debug_clear_log":
		// 删除调试日志文件
		path := filepath.Join(s.App.Cfg.RuntimeDir, "debug.log")
		_ = os.Remove(path)
		apiOK(w, map[string]any{"log_bytes": 0})
	}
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
