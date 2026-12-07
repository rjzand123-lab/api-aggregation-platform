// 本文件由 failover.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"strings"
)

// isClientFaultCode 该状态码是否属于「客户端请求本身有问题」
//
// 400 已在调用点短路；这里再列出同族的 422（语义校验失败）与 413（请求体过大）：
// 它们都是「改请求才有用」，换密钥/等待都不会变好。
// 401/403 刻意**不**算客户端错：换一把 key 常常就好了。
func isClientFaultCode(code int) bool {
	switch code {
	case 400, 413, 422:
		return true
	}
	return false
}

// isUpstreamNonClientError 是否属于「上游侧临时问题」，应当换密钥重试
//
// 覆盖：鉴权失败（换 key 可能有效）、上游 5xx、网络无响应（http=0）、
// 以及 404（该密钥所属账号未开通此模型——同一源的其它 key 可能开通了）。
// 明确排除客户端参数错误（见 isClientFaultCode）。
func isUpstreamNonClientError(code int) bool {
	if code == 0 {
		return true // 网络错误/无响应
	}
	if isClientFaultCode(code) {
		return false
	}
	if code == 401 || code == 403 || code == 404 {
		return true
	}
	return code >= 500
}

// modelTxtFor 对外文案的模型前缀（空则不加）
//
// 统一用**客户端请求的模型名**（别名），绝不用已映射的上游真名。
func modelTxtFor(clientModel string) string {
	if m := strings.TrimSpace(clientModel); m != "" {
		return "模型 " + m + " "
	}
	return ""
}

// publicFailMessage 生成可以安全返回给 API 调用方的错误文案
//
// 原则：说清「谁能修、怎么修」，但不泄露后端结构。
//
// 绝不能出现在对外文案里的东西：
//   - 源名称 / 源 id（暴露渠道商）
//   - 密钥 id / 密钥备注（暴露账号信息）
//   - 上游真实模型名（用户请求的是别名，真名属于内部实现）
//
// 可以说的：HTTP 状态码、客户端自己请求的模型别名、可操作的提示。
func (a *App) publicFailMessage(fail *AttemptResult, clientModel string, stream bool) string {
	if fail == nil {
		return "上游请求失败，请稍后重试"
	}
	modelTxt := ""
	if m := strings.TrimSpace(clientModel); m != "" {
		modelTxt = "模型 " + m + " "
	}

	switch {
	case fail.NoContent:
		// 上游 2xx 但什么都没给（空响应体 / 空流）：这不是「参数错」也不是
		// 「限流」，说「HTTP 200 请求失败」只会让用户困惑。明确说清事实，
		// 并给出他能做的事（重试 / 换模型 / 找管理员）。
		return modelTxt + "未返回任何内容（上游空响应），请稍后重试；" +
			"若持续出现请联系管理员检查该模型所在渠道"
	case fail.HTTP == 400:
		// 参数错是客户端能自己修的问题，明确说出来，但只提他请求的模型名。
		//
		// 关键：必须**告诉调用方怎么做**，不能只丢一句「参数不被接受」。
		// 网关已经尽力转换过（转换失败才会走到这里），所以指引的重点是
		// 「谁去改、改哪个开关」——否则客户端只能瞎试。
		//
		// 认出了具体原因就只给那一条指引，不要再缀一句泛泛的「检查字段结构」：
		// 两句并列会让用户不知道该照哪句做。
		if hint := a.paramHintFor(fail); hint != "" {
			return modelTxt + "请求参数不被上游接受（HTTP 400）。" + hint
		}
		return modelTxt + "请求参数不被上游接受（HTTP 400）。" +
			"请检查 messages/tools 等字段结构，或联系管理员"
	case fail.HTTP == 401 || fail.HTTP == 403:
		return modelTxt + "当前渠道拒绝访问（HTTP " + itoa(fail.HTTP) + "），请联系管理员检查渠道配置"
	case fail.HTTP == 404:
		return modelTxt + "在上游不存在（HTTP 404），请联系管理员"
	case fail.HTTP == 413:
		return modelTxt + "请求体过大（HTTP 413），请缩短对话历史或减少附带内容"
	case fail.HTTP == 429:
		sec := fail.RetryAfter
		if sec < 1 {
			sec = 60 // 上游没给 Retry-After：按一分钟窗口兜底
		}
		return modelTxt + "请求过于频繁，已触发限流，请约 " + itoa(sec) + " 秒后重试"
	case fail.HTTP >= 500:
		return modelTxt + "服务暂时不可用（HTTP " + itoa(fail.HTTP) + "），请稍后重试"
	case fail.HTTP == 0:
		return modelTxt + "网络异常或上游无响应，请稍后重试"
	}
	if fail.HTTP > 0 {
		return modelTxt + "请求失败（HTTP " + itoa(fail.HTTP) + "），请稍后重试"
	}
	return modelTxt + "请求失败，请稍后重试"
}

// isAccountVerification403 判断 403 是否属于「账号未完成验证」而非「凭据失效」
//
// 两者对冷却策略的要求完全不同：
//   - 凭据失效 → 必须长时间冷却，避免反复拿废 Key 打上游（也提醒管理员换 Key）
//   - 账号待验证 → 换 Key 无效，问题在账号面板侧；给短冷却，验证完成后立即恢复
//
// 命中的关键词都来自上游真实原文，例如：
//
//	「免费会员需要先验证 QQ 才能调用模型」
//	「账号未实名」「请完成实名认证」
//	「需要先激活」「额度已用尽，请充值」
//
// 判据刻意用「包含」而非精确匹配：各家上游文案不统一，且会改措辞；
// 宁可漏判（退化为旧的 30 分钟冷却）也不要误判（把真失效当作待验证）。
func isAccountVerification403(body []byte) bool {
	if len(body) == 0 {
		return false
	}
	// 只检查前 4KB：错误响应通常很短，避免为一条错误把大响应体全文转小写
	s := strings.ToLower(string(truncateBytes(body, 4096)))
	for _, kw := range []string{
		"验证 qq", "验证qq", "qq 未验证", "qq未验证",
		"未实名", "实名认证", "实名验证",
		"请先验证", "请先激活", "需要先验证", "需要先激活",
		"账号未激活", "账号待验证", "额度已用尽",
	} {
		if strings.Contains(s, kw) {
			return true
		}
	}
	return false
}

// truncateBytes 截断字节切片（不切断 UTF-8 多字节字符的中间位置）
func truncateBytes(b []byte, n int) []byte {
	if len(b) <= n {
		return b
	}
	// 从 n 往回找第一个 UTF-8 起始字节（最高两位不是 10xxxxxx）
	i := n
	for i > 0 && b[i]&0xC0 == 0x80 {
		i--
	}
	return b[:i]
}

// sourceOtherModels 源内除当前模型外的其它模型
func sourceOtherModels(src map[string]any, current string) []string {
	models := jsonStrings(strOf(src, "models"))
	out := make([]string, 0, len(models))
	for _, m := range models {
		if m != "*" && m != current {
			out = append(out, m)
		}
	}
	return out
}

// shuffleMaps 洗牌（Fisher-Yates）
func shuffleMaps(list []map[string]any) {
	n := len(list)
	for i := n - 1; i > 0; i-- {
		j := randIndex(i + 1)
		list[i], list[j] = list[j], list[i]
	}
}

// upstreamInvalidParam 上游错误体是否像「参数不合法」
func upstreamInvalidParam(body string) bool {
	low := strings.ToLower(body)
	for _, kw := range []string{
		"invalid_parameter", "invalid_request", "invalid params", "invalid_parameter_value",
		"unsupported_parameter", "inference request is invalid", "invalidargument",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}
