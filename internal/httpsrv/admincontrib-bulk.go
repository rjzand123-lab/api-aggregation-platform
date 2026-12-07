// 管理端：源评级批量保存（route=source_rating_set_bulk）。
//
// 需求原话（2026-11-27）：「原评级那里我居然没有办法去直接一键保存，
// 所有的设置之后，居然没办法一键保存，只能一个一个改」。
//
// 旧实现每行一个「保存」按钮，管理员改 20 个源的评级就要点 20 次，
// 每次都是一轮请求 + 整表重渲染（列表重新拉取），改到第 10 个时前面的
// 滚动位置和输入焦点全丢。批量接口把「一次改完」变成一次请求。
//
// 校验策略与单条接口一致：**任一项非法即整批拒绝，且一项都不写库**。
// 为什么不做「跳过非法项、其余照写」：管理员点的是「一键保存全部」，
// 部分成功最难排查——他以为全存了，实际某个源因评级拼错静默停在旧值，
// 表现为「明明评了级，礼包档位却没变」。整批拒绝会把错误位置明确报出来。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// ratingItem 批量保存的单项
type ratingItem struct {
	SourceID int
	Rating   string
	Note     string
}

// adminSourceRatingSetBulk source_rating_set_bulk 路由分支：批量设置源评级
//
// body: { items: [ { source_id, rating, note }, ... ] }
//
// 空 items 视为「没有改动」，返回成功（前端在无改动时会自己拦掉，
// 这里只是不让空请求变成 400 噪声）。
func (s *Server) adminSourceRatingSetBulk(w http.ResponseWriter, r *http.Request, operator string) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	raw, _ := body["items"].([]any)
	if len(raw) == 0 {
		apiOK(w, map[string]any{"saved": 0})
		return
	}
	// 上限：评级页最多列全部启用源，一次性提交几百项没有意义，
	// 且过大的 body 只会放大误用成本。
	if len(raw) > 500 {
		apiErr(w, "一次最多保存 500 项", 400)
		return
	}

	// ① 先整批校验，全部通过才动库（见文件头「整批拒绝」）
	items := make([]ratingItem, 0, len(raw))
	for _, x := range raw {
		m, ok := x.(map[string]any)
		if !ok {
			apiErr(w, "items 每一项必须是对象", 400)
			return
		}
		sid := appInt(m, "source_id")
		if sid <= 0 {
			apiErr(w, "source_id 非法（必须是正整数）", 400)
			return
		}
		rating := strOf(m, "rating")
		if !isValidRating(rating) {
			apiErr(w, "源 #"+app.Itoa(sid)+" 的评级只能是 S/A/B/C/D", 400)
			return
		}
		items = append(items, ratingItem{
			SourceID: sid,
			Rating:   app.NormalizeRating(rating),
			Note:     strOf(m, "note"),
		})
	}

	// ② 逐项写库。任一项失败即中止并报出源 ID——
	// 已经写进去的项不回滚（每条都是独立的 upsert，回滚反而会
	// 把「先保存成功的那几条」也撤掉，比部分成功更难解释）。
	for _, it := range items {
		if err := s.App.SetSourceRating(it.SourceID, it.Rating, it.Note, operator); err != nil {
			apiErr(w, "源 #"+app.Itoa(it.SourceID)+" 保存失败", 500)
			return
		}
	}
	apiOK(w, map[string]any{"saved": len(items)})
}
