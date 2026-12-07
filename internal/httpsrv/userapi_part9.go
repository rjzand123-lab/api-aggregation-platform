// 本文件由 userapi.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

// 用户侧源测速的频控与规模上限（见 userSourceProbe 的 source_speed_test）
const (
	speedTestPerIPLimit = 10 // 每 IP 15 分钟内的测速次数上限
	speedTestMaxModels  = 20 // 单次测速最多覆盖的模型数（每个 2 次上游请求）
)

// userSourceProbe 用户自有源的探活（测试连接 / 查余额 / 获取模型 / 测速）
//
// 与 PHP api/user-routes/source-test.php 一致：必须校验源归属，
// 只能探测 user_id = 自己 的源（防 IDOR）。
func (s *Server) userSourceProbe(w http.ResponseWriter, r *http.Request, route string, sess *session, user map[string]any) {
	uid := appInt(user, "id")
	body, _ := decodeJSONBody(r)
	sid := appInt(body, "id")
	if sid <= 0 {
		apiErr(w, "ID 无效", 400)
		return
	}
	// 归属校验
	src, err := s.App.DB.QueryRow(
		"SELECT * FROM api_sources WHERE id = ? AND user_id = ?", sid, uid)
	if err != nil || src == nil {
		apiErr(w, "API源不存在或无权操作", 400)
		return
	}
	// 必须有启用中的密钥才能探测
	if keys := s.App.SourceKeysEnabled(sid); len(keys) == 0 {
		apiErr(w, "该源没有启用的密钥", 400)
		return
	}

	switch route {
	case "source_test":
		res := s.App.ProbeSource(src)
		if !res.OK {
			apiErr(w, res.Message, 400)
			return
		}
		apiOK(w, map[string]any{
			"status": "ok", "message": res.Message, "model": res.Model, "ms": res.MS,
		})

	case "balance":
		res := s.App.ProbeBalance(src)
		if !res.OK {
			apiErr(w, res.Message, 400)
			return
		}
		apiOK(w, map[string]any{"status": "ok", "message": res.Message, "balance": res.Balance})

	case "source_fetch_models":
		// 与后台同一条分派：反代源走各自目录接口，普通源走标准 /models
		res := s.App.ProbeModels(src)
		if !res.OK {
			apiErr(w, res.Message, 400)
			return
		}
		apiOK(w, map[string]any{"models": res.Models, "caps": res.Caps, "url": res.URL})

	case "source_speed_test":
		models := toStringList(src["models"])
		if len(models) == 0 {
			apiErr(w, "该源未配置模型，无法测速", 400)
			return
		}
		// 频控（2026-12-07 审查修复）：一次调用对每个模型打 2 次上游，而 models
		// 由用户自填——改前没有任何频控，一次请求就能触发数百次出站调用，
		// 既能把本站当免费探测入口，也能把上游账号打到限流。
		//   - 每用户：15 分钟 1 次（throttleLockedN 的「已计数即拒绝」）
		//   - 每 IP：15 分钟 10 次（防同一人多开账号轮番刷）
		// fail-closed：库查不到计数时按已锁定处理（见 throttleLockedN 注释）。
		uidKey := strconv.Itoa(uid)
		if s.throttleLockedN("speed_test", uidKey, 1) {
			apiErr(w, "测速过于频繁，请 15 分钟后再试", 429)
			return
		}
		if s.throttleLockedN("speed_test_ip", clientIP(r), speedTestPerIPLimit) {
			apiErr(w, "测速过于频繁，请 15 分钟后再试", 429)
			return
		}
		// 计数在真正开始探测前记：探测本身可能失败，「试过」也要计入窗口，
		// 否则失败路径会被无限重试。
		s.throttleFail("speed_test", uidKey)
		s.throttleFail("speed_test_ip", clientIP(r))
		// 单次最多测 speedTestMaxModels 个模型：再多的部分不发请求、也不回结果，
		// 前端据 total 提示「只测了前 N 个」。
		total := len(models)
		if len(models) > speedTestMaxModels {
			models = models[:speedTestMaxModels]
		}
		results := make([]map[string]any, 0, len(models))
		for _, m := range models {
			if m == "*" {
				continue
			}
			// 每个模型测 2 次取最快（与 PHP 一致）
			best := 0
			errMsg := ""
			for i := 0; i < 2; i++ {
				res := s.App.ProbeSpeed(src, m)
				if res.OK {
					if best == 0 || res.MS < best {
						best = res.MS
					}
				} else if errMsg == "" {
					errMsg = res.Message
				}
			}
			item := map[string]any{"model": m}
			if best > 0 {
				item["ms"] = best
				// 写入 model_meta.speed_ms（供选源排序用）
				if _, _, err := s.App.DB.Exec(
					`INSERT INTO model_meta (source_id, model_id, speed_ms, speed_at)
					 VALUES (?,?,?,NOW())
					 ON DUPLICATE KEY UPDATE speed_ms=VALUES(speed_ms), speed_at=VALUES(speed_at)`,
					sid, m, best); err == nil {
					// 写库成功后才失效：ModelMetaAll 的 Redis 层永久，不删读不到新速度
					s.App.ModelMetaInvalidate()
				}
			} else {
				item["error"] = errMsg
			}
			results = append(results, item)
		}
		s.App.CacheClear("sources")
		apiOK(w, map[string]any{"results": results, "total": total})
	}
}

// validCompatMode 字段兼容策略的合法取值
//
// 三档语义见 internal/app/field_compat.go。旧三态（strict/convert/drop）
// 仍接受，写入时会由 app.normalizeCompatPolicy 就近映射到新三档，
// 避免老配置在升级后变成非法值。
func validCompatMode(m string) bool {
	switch m {
	case "passthrough", "convert_only", "ensure":
		return true
	case "strict", "convert", "drop":
		return true // 旧别名，兼容历史配置
	}
	return false
}

// compatOfRow 把 client_keys.compat_json 解析成前端可用的结构
//
// 空值返回 convert_only：与后端默认行为一致（仅做转换，转不了原样发送），
// 前端不需要为「未配置」特判。
func compatOfRow(row map[string]any) map[string]any {
	out := map[string]any{"mode": "convert_only", "fields": map[string]string{}}
	raw := strings.TrimSpace(strOf(row, "compat_json"))
	if raw == "" {
		return out
	}
	var doc map[string]any
	if json.Unmarshal([]byte(raw), &doc) != nil || doc == nil {
		return out
	}
	if m, ok := doc["mode"].(string); ok && validCompatMode(strings.ToLower(m)) {
		out["mode"] = strings.ToLower(m)
	}
	fields := map[string]string{}
	if fm, ok := doc["fields"].(map[string]any); ok {
		for k, v := range fm {
			if sv, ok := v.(string); ok && validCompatMode(strings.ToLower(sv)) {
				fields[strings.ToLower(k)] = strings.ToLower(sv)
			}
		}
	}
	out["fields"] = fields
	return out
}
