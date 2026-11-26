// 管理端源测试路由：连通性测试、查余额、获取模型列表、思考能力探测、单模型测速。
//
// 从 adminsources.go 拆出（原文件 701 行，超 200 行硬上限）。
package httpsrv

import (
	"net/http"
	"strings"
)

// adminSourceTest 源连通性测试 / 获取模型列表 / 查余额 / 测速
func (s *Server) adminSourceTest(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	body, _ := decodeJSONBody(r)
	sid := appInt(body, "id")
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
		res := s.App.ProbeSource(src)
		if !res.OK {
			apiErr(w, "测试失败："+res.Message, 400)
			return
		}
		apiOK(w, map[string]any{
			"status":  "ok",
			"message": res.Message,
			"model":   res.Model,
			"ms":      res.MS,
		})

	case "source_key_test":
		// 单密钥测试（编辑弹窗里每行密钥旁的「测试」按钮）。
		//
		// 与 source_test 的区别：source_test 用 probeKey(src) 取**第一个可用**
		// 密钥，多密钥的源里第 2 把 Key 是否可用它测不出来。这里用请求体里
		// 传来的那把密钥（未保存的新行也能测），并允许指定模型。
		//
		// key 来自前端输入框明文；不落库、不记日志。
		key := strings.TrimSpace(strOf(body, "key"))
		model := strings.TrimSpace(strOf(body, "model"))
		res := s.App.TestSourceKey(src, key, model)
		out := map[string]any{
			"ok":       res.OK,
			"model":    res.Model,
			"ms":       res.MS,
			"reply":    res.Reply,
			"reason":   res.Reason,
			"http":     res.HTTPCode,
		}
		// 测试执行成功即 200，可用性由 ok 字段表达（同 trae_test_account）
		apiOK(w, out)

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
		s.App.DB.Exec(
			`INSERT INTO model_meta (source_id, model_id, speed_ms, speed_at)
			 VALUES (?,?,?,NOW())
			 ON DUPLICATE KEY UPDATE speed_ms = VALUES(speed_ms), speed_at = VALUES(speed_at)`,
			sid, model, res.MS)
		s.App.CacheClear("sources")
		apiOK(w, map[string]any{"model": model, "ms": res.MS})
	}
}
