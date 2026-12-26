// 数据面请求的上游预处理：协议校验 → 参数分级拒绝 → 思考语义翻译 → 上下文预算。
//
// 从 chat.go 的 handleChat 抽出（原函数 397 行，超 50 行硬上限）。
// 这一阶段的共同点：**宁可明确 400 也不要静默改语义**——
// 客户端以为自己关掉了思考、实际拿到思考结果，比直接报错更难排查。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// chatPrepare 预处理请求体，返回 (上游请求体, 质量元信息, 是否继续)；诊断袋由流水线传入并复用
//
// 返回 false 表示已写出错误响应，调用方应立即 return。
func (s *Server) chatPrepare(w http.ResponseWriter, r *http.Request, body map[string]any, src map[string]any, model string, c *app.Client, isResponses bool, bag *app.QualityBag) (map[string]any, qualityMeta, bool) {
	prepared, rej := s.v1Prepare(body, src, model, c)
	if rej != nil {
		clientAPIError(w, rej.Message, rej.Code, rej.Type)
		return nil, qualityMeta{}, false
	}
	prepared.Meta.Protocol = "openai"
	if isResponses {
		prepared.Meta.Protocol = "responses"
	}
	protoIn := "chat"
	if isResponses {
		protoIn = "responses"
	}
	s.chatFillDiagnostics(bag, body, prepared.UpBody, src, model, c, protoIn)
	return prepared.UpBody, prepared.Meta, true
}

// chatFillDiagnostics 写入诊断袋：参数档案、换源漂移、协议出入；protoIn 为客户端入站协议名
func (s *Server) chatFillDiagnostics(bag *app.QualityBag, body, upBody map[string]any, src map[string]any, model string, c *app.Client, protoIn string) {
	if bag == nil {
		return
	}
	// 模块 D：参数档案（只记录被改了哪些参数，便于事后回答「这次请求到底动了什么」）
	bag.Set(map[string]any{
		"parameter_profile": app.ParamProfile(upBody, s.App.EffectiveThinkingMode(src, model)),
	})

	// 模块 B：换源漂移检测（此刻不写 upstream_model，最终上游名按实际成功的源回填）。
	s.App.ModelIdentityDriftCheck(bag, strOf(body, "model"), c.KeyID, intOfAny(src, "id"))

	// 协议入/出（写日志用：客户端协议 vs 实际发往上游的协议）
	in := protoIn
	if in == "" {
		in = "chat"
	}
	bag.Set(map[string]any{
		"protocol_in":  in,
		"protocol_out": strings.ToLower(strOf(src, "protocol")),
	})
}

// buildQualityMeta 组装质量诊断元信息（裁剪前后都要记，后台日志页据此判断请求规模）
func buildQualityMeta(upBody map[string]any, promptChars int, trimApplied bool, trimmedCount int) qualityMeta {
	q := qualityMeta{
		MessagesCount:   countMessages(upBody["messages"]),
		PromptChars:     promptChars,
		PromptCharsSent: sentChars(upBody),
		TrimApplied:     0,
		TrimmedMsgCount: 0,
		ToolsCount:      countTools(upBody["tools"]),
	}
	if trimApplied {
		q.TrimApplied = 1
		q.TrimmedMsgCount = trimmedCount
	}
	return q
}
