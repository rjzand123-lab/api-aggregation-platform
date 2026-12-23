// 上游 API 地址（base_url）归一化：按协议自动补全后缀并去重；未知协议原样返回。
package app

import "strings"

// baseURLSuffix 某协议期望的完整请求路径后缀；反代协议返回空串（base_url 即完整端点）。
func baseURLSuffix(protocol string) string {
	switch strings.ToLower(strings.TrimSpace(protocol)) {
	case "openai", "":
		return "/chat/completions"
	case "anthropic":
		return "/v1/messages"
	case "alipay":
		return "/chat/completions"
	}
	return ""
}

// NormalizeBaseURL 归一化上游地址：去尾斜杠、消除重复后缀、缺后缀时补全；未知协议原样返回。
func NormalizeBaseURL(raw, protocol string) string {
	u := strings.TrimSpace(raw)
	if u == "" {
		return ""
	}
	// 末尾斜杠统一去掉：后面拼接判断都以「无尾斜杠」为前提
	u = strings.TrimRight(u, "/")

	suffix := baseURLSuffix(protocol)
	if suffix == "" {
		return u
	}

	// ① 消除重复后缀：`.../chat/completions/chat/completions` → `.../chat/completions`
	//
	// 循环剥掉「末尾再次出现完整后缀」的情况。用 HasSuffix(suffix+suffix)
	// 而不是统计次数，是因为只需要处理「连续重复」，中间夹别的内容
	// 不是用户输入错误而是真实路径，不该动。
	for strings.HasSuffix(u, suffix+suffix) {
		u = strings.TrimSuffix(u, suffix)
	}

	// ② 已有正确后缀则不动
	if strings.HasSuffix(u, suffix) {
		return u
	}

	// ③ 补全
	//
	// 特殊情况：anthropic 的 suffix 自带 /v1，若用户已经写了 /v1 结尾，
	// 直接拼会得到 /v1/v1/messages。此时只补 /messages 部分。
	if protocol == "anthropic" {
		if strings.HasSuffix(u, "/v1") {
			return u + "/messages"
		}
	}
	return u + suffix
}
