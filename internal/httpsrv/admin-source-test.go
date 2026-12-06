// 管理端源测试路由：连通性测试、单密钥测试、查余额、获取模型列表、思考能力探测、单模型测速。
//
// 从 adminsources.go 拆出（原文件 701 行，超 200 行硬上限）。
//
// 2026-11-26 重做 source_test / source_key_test：两者都改为走 app.TestSourceKey
// （线上同一条 attempt 出口），差别只在「用哪把密钥」：
//
//	source_test      渠道级：取该源第一把启用密钥（与 probeKey 同口径），
//	                 用于列表页的「测试」按钮
//	source_key_test  行级：用请求体里那一把（未保存的新行也能测），
//	                 用于编辑弹窗每行密钥旁的「测试」按钮
//
// 两者都会写 request_logs（is_admin_test=1）并按费率记录 token 用量，
// 但**不从任何用户钱包扣款**——测试是管理员行为。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// adminSourceTest 源连通性测试 / 单密钥测试 / 获取模型列表 / 查余额 / 测速
func (s *Server) adminSourceTest(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	body, _ := decodeJSONBody(r)
	// 兼容两种入参：前端历史上传过 source_id（行级测试）与 id（渠道级测试），
	// 两个键都认，否则「参数错误」会让按钮看起来完全没反应。
	sid := appInt(body, "id")
	if sid <= 0 {
		sid = appInt(body, "source_id")
	}

	// 单密钥测试：允许「尚未保存的新源」——此时没有 api_sources 行可查，
	// 由前端把弹窗里的当前配置（base_url / protocol / models 等）一并传上来，
	// 服务端拼一条内存态源记录。缺这一步时新填的 base_url 改错根本测不出来。
	if route == "source_key_test" {
		s.adminSourceKeyTest(w, body, sid)
		return
	}

	if sid <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	src, err := s.App.DB.QueryRow("SELECT * FROM api_sources WHERE id = ?", sid)
	if err != nil || src == nil {
		apiErr(w, "源不存在", 400)
		return
	}

	switch route {
	case "source_test":
		// 渠道级：用第一把启用密钥测一次真实对话（与行级测试同一出口）
		keyPlain, sk := s.firstEnabledKey(sid)
		res := s.App.TestSourceKey(src, sk, keyPlain, strings.TrimSpace(strOf(body, "model")))
		s.logSourceTest(src, sk, res)
		apiOK(w, map[string]any{
			"status":  statusText(res.OK),
			"message": testMessage(res),
			"ok":      res.OK,
			"model":   res.Model,
			"ms":      res.MS,
			"reply":   res.Reply,
			"reason":  res.Reason,
			"http":    res.HTTPCode,
		})

	case "balance":
		res := s.App.ProbeBalance(src)
		if !res.OK {
			apiErr(w, "查询失败："+res.Message, 400)
			return
		}
		apiOK(w, map[string]any{
			"status":  "ok",
			"message": res.Message,
			"balance": res.Balance,
		})

	case "source_fetch_models":
		// 反代源在这里按协议分派到各自的目录接口（见 app/probe_relay.go），
		// 普通源仍走标准 /models
		res := s.App.ProbeModels(src)
		if !res.OK {
			apiErr(w, "获取失败："+res.Message, 400)
			return
		}
		// items 是结构化目录（含倍率/显示名/能力），前端优先用它渲染；
		// models 保留纯 ID 数组以兼容只认字符串的旧调用方。
		apiOK(w, map[string]any{
			"models": res.Models,
			"items":  res.Items,
			"caps":   res.Caps,
			"url":    res.URL,
		})

	case "source_probe_thinking":
		// 探测该源/模型的思考能力（认哪种字段形态、能否关闭、支持哪些档位）
		//
		// 为什么要这个接口：语义翻译必须知道上游认什么（见 app/thinking_intent.go）。
		// 探测有成本（若干条最小请求），所以只在管理员显式点击时跑，
		// 结果缓存 24h，请求路径上只读缓存。
		model := strings.TrimSpace(strOf(body, "model"))
		if model == "" {
			apiErr(w, "请指定模型", 400)
			return
		}
		cap, note := s.App.ProbeThinkCapability(src, model)
		apiOK(w, map[string]any{
			"form":        string(cap.Form),
			"can_disable": cap.CanDisable,
			"efforts":     cap.Efforts,
			"default_on":  cap.DefaultOn,
			"known":       cap.Known(),
			"note":        note,
		})
	case "source_probe_input_budget":
		s.adminSourceProbeInputBudget(w, r, src, body)

	case "source_speed_test":
		// 单模型测速：写 model_meta.speed_ms
		model := strings.TrimSpace(strOf(body, "model"))
		if model == "" {
			apiErr(w, "请指定模型", 400)
			return
		}
		res := s.App.ProbeSpeed(src, model)
		if !res.OK {
			apiErr(w, "测速失败："+res.Message, 400)
			return
		}
		if _, _, err := s.App.DB.Exec(
			`INSERT INTO model_meta (source_id, model_id, speed_ms, speed_at)
			 VALUES (?,?,?,NOW())
			 ON DUPLICATE KEY UPDATE speed_ms = VALUES(speed_ms), speed_at = VALUES(speed_at)`,
			sid, model, res.MS); err == nil {
			// 写库成功后才失效：ModelMetaAll 的 Redis 层永久，不删读不到新速度
			s.App.ModelMetaInvalidate()
		}
		s.App.CacheClear("sources")
		apiOK(w, map[string]any{"model": model, "ms": res.MS})
	}
}

// statusText 测试结论的简短文案（兼容列表页旧渲染，它读的是 status/message）
func statusText(ok bool) string {
	if ok {
		return "ok"
	}
	return "fail"
}

// testMessage 列表页展示的一行结论
func testMessage(res app.SourceTestResult) string {
	if res.OK {
		return "可用 · 模型 " + res.Model
	}
	return res.Reason
}