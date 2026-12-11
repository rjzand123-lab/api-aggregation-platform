// 本文件由 admincoresettings.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"os"
	"path/filepath"
)

// adminSettingsSelfUseSet self_use_set 路由分支（从 adminSettings 拆出）
func (s *Server) adminSettingsSelfUseSet(w http.ResponseWriter, r *http.Request) {
	// 自用模式开关（独立路由，不塞进 routing_set）
	//
	// 为什么不并进 routing_set：那是「路由策略」的语义，自用模式影响的是
	// 整个站点形态（页面/接口/后台菜单），语义完全不同；独立路由也让
	// 前端那个开关的保存动作与其它开关互不牵连。
	body, _ := decodeJSONBody(r)
	if v, ok := body["self_use_mode"]; ok {
		on := app.BoolToIntVal(v)
		if err := s.App.SettingPut(app.SettingSelfUseMode, app.Itoa(on)); err != nil {
			apiErr(w, "保存失败", 500)
			return
		}
		// 顺带收口注册开关：自用模式下不应还能开放注册。
		// 只「关」不「开」——关闭自用模式时不擅自帮管理员打开注册，
		// 那是另一个独立的决定（他可能本来就想要关闭注册的公开站）。
		if on == 1 {
			s.App.SettingPut("register_enabled", "0")
		}
		apiOK(w, map[string]any{"self_use_mode": on})
		return
	}
	apiErr(w, "缺少 self_use_mode 参数", 400)
}

// adminSettingsRoutingSet routing_set 路由分支（从 adminSettings 拆出）
func (s *Server) adminSettingsRoutingSet(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	// abilities 索引开关：前端 admin-settings-routing.js 提交的是 use_abilities，
	// 运行时读的是 route_use_abilities。早期这里只认 route_use_abilities，
	// 前端那个开关 POST 回来 ok:true 但库值不变——典型的「键名不一致静默失效」。
	// 两个入参名都收，写库统一写运行时真正使用的 route_use_abilities。
	if v, ok := body["use_abilities"]; ok {
		s.App.SettingPut("route_use_abilities", app.Itoa(app.BoolToIntVal(v)))
	} else if v, ok := body["route_use_abilities"]; ok {
		s.App.SettingPut("route_use_abilities", app.Itoa(app.BoolToIntVal(v)))
	}
	// 裸模型名开关：前端提交 expose_bare，运行时读 expose_bare_model_ids
	// （internal/app/selector_part3.go 的 ExposeBareModelIDs）。早期 routing_set
	// 完全没有这个分支，所以「关掉开关」也是 ok:true 但库值不变。
	// 两个入参名都收，写库统一写 expose_bare_model_ids（naming_set 也写这个键）。
	if v, ok := body["expose_bare"]; ok {
		s.App.SettingPut("expose_bare_model_ids", app.Itoa(app.BoolToIntVal(v)))
	} else if v, ok := body["expose_bare_model_ids"]; ok {
		s.App.SettingPut("expose_bare_model_ids", app.Itoa(app.BoolToIntVal(v)))
	}
	if v, ok := body["failover_max_sources"]; ok {
		n := intOfAny(map[string]any{"v": v}, "v")
		if n < 1 {
			n = 1
		}
		if n > 8 {
			n = 8
		}
		s.App.SettingPut("failover_max_sources", app.Itoa(n))
	}
	// 第14条全局默认开关（0/1）
	for _, k := range []string{app.SettingSessionAffinity, app.SettingKeyExclusive, app.SettingTraePreferLightEffort, app.SettingDSHSessionEnforce} {
		if v, ok := body[k]; ok {
			s.App.SettingPut(k, app.Itoa(app.BoolToIntVal(v)))
		}
	}
	// 上下文付费闸门：付费档输入上限（token）
	//
	// 只接受 [500K, 1M] 区间内的值，越界或非数字一律忽略（保持原值不动）。
	// 为什么不夹紧到边界：管理员填 5M 说明他想要更长，夹成 1M 会让他以为
	// 设置成功了；忽略则界面上仍显示旧值，他能立刻看出没生效。
	// 为什么不在这里写 256K：免费档刻意不可调（防白嫖），见 contextgate.go。
	if _, ok := body[app.SettingCtxGatePaidTokens]; ok {
		n := appInt(body, app.SettingCtxGatePaidTokens)
		if n >= app.CtxGatePaidTokens && n <= app.CtxGatePaidMaxTokens {
			s.App.SettingPut(app.SettingCtxGatePaidTokens, app.Itoa(n))
		}
	}
	// 三档冷却时长的全局默认值（秒）
	//
	// 用 appInt 而不是 app.BoolToIntVal：这里要的是秒数，不是开关。
	// 夹到 [1, 7天]——0 会让「默认值」变成 0 秒即冷却失效，
	// 而配置项本身没有「跟随」语义（源级才有 0=跟随）。
	for _, k := range []string{
		app.SettingKeyCooldownSec, app.SettingQuotaCooldownSec, app.SettingCreditCooldownSec,
	} {
		if v, ok := body[k]; ok {
			n := appInt(map[string]any{"v": v}, "v")
			if n < 1 {
				n = 1
			}
			if n > 7*86400 {
				n = 7 * 86400
			}
			s.App.SettingPut(k, app.Itoa(n))
		}
	}
	if v, ok := body["quota_cooldown_follow_reset"]; ok {
		s.App.SettingPut("quota_cooldown_follow_reset", app.Itoa(app.BoolToIntVal(v)))
	}
	// 冷却总开关（2026-11-27 补露）：关掉后所有源都不再进冷却，
	// 每次都直接打上游。这是「上游全都不可用时的应急开关」，
	// 默认开；后台可关掉用来排除「是不是冷却逻辑本身在误伤」。
	if v, ok := body["route_cooldown_enabled"]; ok {
		s.App.SettingPut("route_cooldown_enabled", app.Itoa(app.BoolToIntVal(v)))
	}
	// 编程参考分阈值（2026-11-27 补露）：0~100，超出范围夹紧。
	// 后端 CodingRefThreshold 自己也会兜底（<10 或 >100 时回落 50），
	// 这里再夹一次是为了让「保存后回读」的值与界面上看到的一致。
	if v, ok := body["coding_ref_threshold"]; ok {
		n := appInt(map[string]any{"v": v}, "v")
		if n < 10 {
			n = 10
		}
		if n > 100 {
			n = 100
		}
		s.App.SettingPut("coding_ref_threshold", app.Itoa(n))
	}
	// 站点形态开关：并进 routing_set，**不单独暴露一个路由名**（2026-11-24）
	//
	// 为什么不单开路由：前端 JS 里出现 /route=self_use_set 这样的字符串，
	// 本身就在提示「有个叫自用模式的东西」。并进已有的 routing_set 后，
	// 前端只需多发一个普通字段，源码里没有任何额外提示。
	//
	// 同时保留原先的 self_use_set 路由（运维脚本/旧书签仍可用），两条路径
	// 写同一个键，互不冲突。
	if v, ok := body["self_use_mode"]; ok {
		on := app.BoolToIntVal(v)
		if err := s.App.SettingPut(app.SettingSelfUseMode, app.Itoa(on)); err != nil {
			apiErr(w, "保存失败", 500)
			return
		}
		if on == 1 {
			s.App.SettingPut("register_enabled", "0")
		}
	}
	apiOK(w, map[string]any{})
}

// adminSettingsDebugStatus debug_status 路由分支（从 adminSettings 拆出）
func (s *Server) adminSettingsDebugStatus(w http.ResponseWriter, r *http.Request) {
	// 字段名必须与 PHP api/admin-routes/settings.php 完全一致：
	// 前端 admin-settings-basics.js 读的是 enabled / config_default / log_bytes，
	// 早期这里回的是 config_debug / runtime_on，导致开关永远渲染成「已关闭」，
	// 管理员会误以为开关没保存（切页面后看起来又自动关了）。
	flagOn := s.App.RuntimeDebugOn()
	logBytes := 0
	if fi, err := os.Stat(filepath.Join(s.App.Cfg.RuntimeDir, "debug.log")); err == nil {
		logBytes = int(fi.Size())
	}
	apiOK(w, map[string]any{
		"enabled":        app.BoolInt(s.App.Cfg.Debug || flagOn),
		"config_default": app.BoolInt(s.App.Cfg.Debug),
		"flag_file":      app.BoolInt(flagOn),
		"log_bytes":      logBytes,
		// 会话头观测的独立开关（2026-12-08）：默认关。
		// 它是每次调用写一条的噪声源，与真错误分开控制。
		"session_observe": app.BoolInt(s.App.DebugSessionObserveOn()),
	})
}

// adminSettingsDebugSet debug_set 路由分支（从 adminSettings 拆出）
func (s *Server) adminSettingsDebugSet(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	on := app.BoolToIntVal(body["enabled"]) == 1
	if err := s.App.SetRuntimeDebug(on); err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	// 立即同步到请求处理层：否则「点了开关但仍看不到原始错误」，
	// 管理员会以为开关没生效（必须重启才生效在后台是不可接受的）
	SetDebug(on || s.App.Cfg.Debug)
	// 同步到 app 包内的诊断日志开关（缺陷 #9），两处状态保持一致。
	app.SetDebug(on || s.App.Cfg.Debug)
	// 会话头观测开关（独立字段，缺省不动）：只在显式传了才改，
	// 否则「只切总开关」会把这个子开关一起重置掉。
	if v, ok := body["session_observe"]; ok {
		want := app.BoolToIntVal(v) == 1
		if err := s.App.SettingPut(app.SettingDebugSessionObserve, app.Itoa(app.BoolInt(want))); err != nil {
			apiErr(w, "保存会话头观测开关失败", 500)
			return
		}
	}
	apiOK(w, map[string]any{"runtime_on": on,
		"session_observe": app.BoolInt(s.App.DebugSessionObserveOn())})
}
