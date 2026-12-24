// 管理端设置扩展：质量保障开关、载荷记录、CDN 真实 IP、调试日志清理。
//
// 对齐 PHP api/admin-routes/settings-quality.php + settings-cdn.php + settings.php 对应段。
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

// qualitySpec 质量开关规格：[最小值, 最大值, 说明]
var qualitySpec = []struct {
	Key   string
	Min   int
	Max   int
	Label string
}{
	{"context_guard_mode", 0, 2, "上下文模式：0 透明 / 1 平衡 / 2 保护"},
	// context_trim_accept「接受降智」（2026-11-28）：超限的**唯一**处置依据。
	// 0 = 直接 400 拒绝并告知怎么设置（默认）；1 = 允许按完整轮次裁剪历史后放行。
	// 与 context_guard_mode 无关（后者只管预算怎么算）。
	{"context_trim_accept", 0, 1,
		"接受降智：0 超限直接拒绝（默认）/ 1 允许自动裁剪历史后放行（回答会变浅）"},
	{"context_guard_warn_tokens", 1, 100000000, "超此估算 token 数记录告警"},
	{"model_identity_guard", 0, 1, "模型身份保护：0 记录 only / 1 记录+阻断"},
	{"protocol_validate", 0, 1, "协议校验：0 只记录 / 1 记录+拦截非法 tool 配对"},
	{"param_guard", 0, 1, "参数分级：0 现状 / 1 分级（P3 拒绝）"},
	{"response_integrity", 0, 1, "响应完整性：0 不落状态 / 1 五类状态落库"},
	{"quality_log_fields", 0, 1, "诊断字段：0 不写 / 1 写（纯增列）"},
	{"auto_probe_enabled", 0, 1, "自动探测：0 关闭（默认）/ 1 允许后台自动探测模型能力（会消耗上游额度）"},
}

func (s *Server) adminSettingsExt(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "rpm_settings":
		s.adminSettingsRPMSettings(w, r)
	case "rpm_set":
		s.adminSettingsRPMSet(w, r)
	case "quality_settings":
		s.adminSettingsExtQualitySettings(w, r)
	case "quality_set":
		s.adminSettingsExtQualitySet(w, r)
	case "probe_logs":
		s.adminSettingsExtProbeLogs(w, r)
	case "payload_settings":
		s.adminSettingsExtPayloadSettings(w, r)
	case "payload_set":
		s.adminSettingsExtPayloadSet(w, r)
	case "prompt_unflag_settings":
		s.adminSettingsPromptUnflagSettings(w, r)
	case "prompt_unflag_set":
		s.adminSettingsPromptUnflagSet(w, r)
	case "user_source_settings":
		s.adminSettingsUserSourceSettings(w, r)
	case "user_source_set":
		s.adminSettingsUserSourceSet(w, r)
	case "cdn_settings":
		s.adminSettingsExtCdnSettings(w, r)
	case "cdn_set":
		s.adminSettingsExtCdnSet(w, r)
	case "debug_log":
		s.adminSettingsExtDebugLog(w, r)
	case "debug_clear_log":
		s.adminSettingsExtDebugClearLog(w, r)
	case "log_retention_settings":
		s.adminSettingsExtLogRetentionSettings(w, r)
	case "log_retention_set":
		s.adminSettingsExtLogRetentionSet(w, r)
	case "log_purge_now":
		s.adminSettingsExtLogPurgeNow(w, r)
	case "holiday_settings":
		s.adminSettingsHolidaySettings(w, r)
	case "holiday_set":
		s.adminSettingsHolidaySet(w, r)
	case "pay_settings":
		s.adminSettingsPaySettings(w, r)
	case "pay_set":
		s.adminSettingsPaySet(w, r)
	case "part_exhaust_settings":
		s.adminSettingsExtPartExhaustSettings(w, r)
	case "part_exhaust_set":
		s.adminSettingsExtPartExhaustSet(w, r)
	// 额度包计算参数（2026-12-11）：定价口径，与上面的「技术开关」分组不同。
	case "plan_params_settings":
		s.adminSettingsExtPlanParamsSettings(w, r)
	case "plan_params_set":
		s.adminSettingsExtPlanParamsSet(w, r)
	case "plan_recalc":
		s.adminSettingsExtPlanRecalc(w, r)
	}
}

// adminSettingsExtQualitySettings quality_settings 路由分支（从 adminSettingsExt 拆出）
func (s *Server) adminSettingsExtQualitySettings(w http.ResponseWriter, r *http.Request) {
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
}

// adminSettingsExtQualitySet quality_set 路由分支（从 adminSettingsExt 拆出）
func (s *Server) adminSettingsExtQualitySet(w http.ResponseWriter, r *http.Request) {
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
			apiErr(w, spec.Label+"：取值需在 "+app.Itoa(spec.Min)+"~"+app.Itoa(spec.Max)+" 之间", 400)
			return
		}
		if err := s.App.SettingPut(spec.Key, app.Itoa(n)); err != nil {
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
}

// adminSettingsExtPayloadSettings payload_settings 路由分支（从 adminSettingsExt 拆出）
func (s *Server) adminSettingsExtPayloadSettings(w http.ResponseWriter, r *http.Request) {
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
}

// adminSettingsExtPayloadSet payload_set 路由分支（从 adminSettingsExt 拆出）
func (s *Server) adminSettingsExtPayloadSet(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	on := app.BoolToIntVal(body["enabled"])
	if err := s.App.SettingPut("payload_log", app.Itoa(on)); err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	apiOK(w, map[string]any{"enabled": on})
}

// adminSettingsExtCdnSettings cdn_settings 路由分支（从 adminSettingsExt 拆出）
func (s *Server) adminSettingsExtCdnSettings(w http.ResponseWriter, r *http.Request) {
	apiOK(w, map[string]any{
		"cdn_mode":          s.App.SettingGet("cdn_mode", "off"),
		"cdn_trusted_cidrs": s.App.SettingGet("cdn_trusted_cidrs", ""),
		"cdn_ip_header":     s.App.SettingGet("cdn_ip_header", "x-forwarded-for"),
		"cdn_trust_all":     s.App.SettingGet("cdn_trust_all", "0"),
		// header 必须传 r.Header：原先传 nil，等于让 CDN 模式永远无法穿透，
		// 后台「检测到的 IP」恒为反代的 127.0.0.1，管理员据此排查 CDN 配置会被误导。
		// fallback 用 r.RemoteAddr（原始来源地址），不能用 clientIP(r)——
		// 后者已是解析结果，再当 fallback 会丢掉透传头。
		"detected_ip": app.ResolveClientIP(r.Header, r.RemoteAddr, s.App, nil),
	})
}

// ---- 合并自 adminsettings_part2.go ----

// 本文件由 adminsettings.go 按职责拆分而来（原文件超 200 行硬上限）。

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
