// 管理端：源评级（route=source_rating_*）。
//
// 从 admincontrib.go 拆出（该文件原 205 行）。拆分依据：原文件把「贡献申请的审核
// （含密钥解密/建源）」与「源评级（S/A/B/C/D 打分）」放在一起——两者是不同的业务对象
// （申请单 vs 源），只是恰好都由同一批管理员在同一个页面操作。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"strings"
)

// adminSourceRatingList 列出源评级（含源名，便于管理员对照）
func (s *Server) adminSourceRatingList(w http.ResponseWriter, r *http.Request) {
	rows := s.App.ListSourceRatings()
	apiOK(w, map[string]any{"items": rows, "levels": []string{"S", "A", "B", "C", "D"}})
}

// adminSourceRatingSet 设置源评级
func (s *Server) adminSourceRatingSet(w http.ResponseWriter, r *http.Request, operator string) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	sourceID := appInt(body, "source_id")
	if sourceID <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	rating := strOf(body, "rating")
	// 白名单校验：非法评级直接拒绝，不静默回落——
	// 静默回落会让管理员以为设置成功了（实际存的是 C）
	if !isValidRating(rating) {
		apiErr(w, "评级只能是 S/A/B/C/D", 400)
		return
	}
	if err := s.App.SetSourceRating(sourceID, rating, strOf(body, "note"), operator); err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	apiOK(w, map[string]any{"source_id": sourceID, "rating": app.NormalizeRating(rating)})
}

// isValidRating 评级白名单（严格判定，不依赖 NormalizeRating 的回落）
//
// 为什么不能直接看 NormalizeRating 的结果：它对非法值**回落 C**，
// 于是 "XYZ" 会被规范化成 "C" 而误判为合法——保存动作必须严格，
// 非法输入要明确拒绝而不是悄悄存成 C。
func isValidRating(v string) bool {
	switch strings.ToUpper(strings.TrimSpace(v)) {
	case "S", "A", "B", "C", "D":
		return true
	}
	return false
}
