// WorkBuddy 付费能力路由：文生图 / 文生视频（提交/轮询）/ 联网搜索。
// 每条路由都经 relayCredentialForBody 做源归属校验（ownerUID 由用户端传入）。
package httpsrv

import (
	"net/http"
	"strings"
)

// adminRelayWbDrawImage wb_draw_image：文生图，返回图片 URL 与实扣积分。
func (s *Server) adminRelayWbDrawImage(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	plain, _, msg := s.relayCredentialForBody(body, uidOf(ownerUID))
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	size := strings.TrimSpace(strOf(body, "size"))
	model := strings.TrimSpace(strOf(body, "model"))
	res, errMsg := s.App.WorkBuddyGenerateImage(plain, strOf(body, "prompt"), size, model)
	if errMsg != "" {
		apiErr(w, relayProbeUserMsg(ownerUID, errMsg), 400)
		return
	}
	apiOK(w, res)
}

// adminRelayWbVideoSubmit wb_video_submit：提交视频生成任务，返回 task_id。
func (s *Server) adminRelayWbVideoSubmit(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	plain, _, msg := s.relayCredentialForBody(body, uidOf(ownerUID))
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	seconds := floatOfAny(body["seconds"])
	res, errMsg := s.App.WorkBuddySubmitVideo(plain, strOf(body, "prompt"), strOf(body, "model"),
		strOf(body, "resolution"), strOf(body, "aspect_ratio"), strOf(body, "negative_prompt"), seconds)
	if errMsg != "" {
		apiErr(w, relayProbeUserMsg(ownerUID, errMsg), 400)
		return
	}
	apiOK(w, res)
}

// adminRelayWbVideoPoll wb_video_poll：轮询视频任务状态。
func (s *Server) adminRelayWbVideoPoll(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	plain, _, msg := s.relayCredentialForBody(body, uidOf(ownerUID))
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	res, errMsg := s.App.WorkBuddyPollVideo(plain, strOf(body, "task_id"))
	if errMsg != "" {
		apiErr(w, relayProbeUserMsg(ownerUID, errMsg), 400)
		return
	}
	apiOK(w, res)
}

// adminRelayWbWebSearch wb_web_search：联网搜索（结构化结果）。
func (s *Server) adminRelayWbWebSearch(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	plain, _, msg := s.relayCredentialForBody(body, uidOf(ownerUID))
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	res, errMsg := s.App.WorkBuddyWebSearch(plain, strOf(body, "query"), appInt(body, "max_results"))
	if errMsg != "" {
		apiErr(w, relayProbeUserMsg(ownerUID, errMsg), 400)
		return
	}
	apiOK(w, res)
}
