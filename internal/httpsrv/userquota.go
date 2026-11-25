// 客户端额度查询接口：GET /v1/user/quota
//
// 为什么单独一个接口而不是塞进 /v1/models 或 /v1/user/balance：
//
//	/v1/models         OpenAI 严格形状，data 里每项必须是模型对象，
//	                   塞额度字段会让严格客户端解析失败
//	/v1/user/balance   DeepSeek 严格形状，字段名与字符串金额写法都不能改，
//	                   第三方挂件按它解析，加字段有兼容风险
//
// 本接口是**新增**的独立路径，不动任何现有响应形状，零兼容风险。
// 客户端想看就调，不看也不影响任何东西。
//
// 鉴权与其它 /v1 接口一致（Bearer / x-api-key），额度归属该密钥绑定的用户。
// 超级密钥（未绑定用户）返回 enabled=false 的空壳而不是 404：
// 轮询方拿到明确的「你这里没有额度概念」比拿到错误更好处理。
package httpsrv

import (
	"net/http"
	"aiapigo/internal/app"
)

// handleUserQuota /v1/user/quota
//
// 只读接口：不写库、不触发结算。过期判定是读时计算，因此反复调用无副作用。
func (s *Server) handleUserQuota(w http.ResponseWriter, r *http.Request, c *app.Client) {
	payload := s.App.UserQuotaPayload(c)
	writeJSON(w, 200, payload)
}
