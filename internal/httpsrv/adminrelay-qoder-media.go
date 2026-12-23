// Qoder 付费能力路由：联网搜索、图片搜索、生图、生视频（提交/轮询）。
// 每条路由经 relayCredentialForBody 做源归属校验。
package httpsrv

import (
	"net/http"
)

// adminRelayQoderWebSearch qoder_web_search。
func (s *Server) adminRelayQoderWebSearch(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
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
	items, errMsg := s.App.QoderWebSearch(plain, strOf(body, "query"))
	if errMsg != "" {
		apiErr(w, relayProbeUserMsg(ownerUID, errMsg), 400)
		return
	}
	apiOK(w, map[string]any{"results": items})
}

// adminRelayQoderImageSearch qoder_image_search。
func (s *Server) adminRelayQoderImageSearch(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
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
	items, errMsg := s.App.QoderSearchImages(plain, strOf(body, "query"))
	if errMsg != "" {
		apiErr(w, relayProbeUserMsg(ownerUID, errMsg), 400)
		return
	}
	apiOK(w, map[string]any{"results": items})
}

// adminRelayQoderDrawImage qoder_draw_image。
func (s *Server) adminRelayQoderDrawImage(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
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
	url, errMsg := s.App.QoderGenerateImage(plain, strOf(body, "prompt"), strOf(body, "size"))
	if errMsg != "" {
		apiErr(w, relayProbeUserMsg(ownerUID, errMsg), 400)
		return
	}
	apiOK(w, map[string]any{"url": url})
}

// adminRelayQoderVideoSubmit qoder_video_submit。
func (s *Server) adminRelayQoderVideoSubmit(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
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
	res, errMsg := s.App.QoderSubmitVideo(plain, strOf(body, "prompt"), strOf(body, "size"), floatOfAny(body["seconds"]))
	if errMsg != "" {
		apiErr(w, relayProbeUserMsg(ownerUID, errMsg), 400)
		return
	}
	apiOK(w, res)
}

// adminRelayQoderVideoPoll qoder_video_poll。
func (s *Server) adminRelayQoderVideoPoll(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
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
	res, errMsg := s.App.QoderPollVideo(plain, strOf(body, "task_id"))
	if errMsg != "" {
		apiErr(w, relayProbeUserMsg(ownerUID, errMsg), 400)
		return
	}
	apiOK(w, res)
}
