// Trae 文生图（付费操作）：/api/ide/v1/tool_text_to_image → get_resource_url → 下载字节。
// 取图两步零额外计费，见 dsh-connect-trae README「文生图」章节的实测结论。
package app

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// traeImageSizePresets Ark 接受的尺寸预设名（另有 WxH 字面量）。
var traeImageSizePresets = map[string]bool{
	"2k": true, "3k": true, "4k": true,
	"square": true, "square_hd": true, "landscape": true, "portrait": true,
}

// traeImageSizeOK 尺寸校验：预设名，或 宽x高 且总像素在 [3686400, 16777216]。
func traeImageSizeOK(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" || traeImageSizePresets[s] {
		return true
	}
	parts := strings.Split(s, "x")
	if len(parts) != 2 {
		return false
	}
	w, e1 := strconv.Atoi(parts[0])
	h, e2 := strconv.Atoi(parts[1])
	if e1 != nil || e2 != nil || w <= 0 || h <= 0 {
		return false
	}
	pixels := w * h
	return pixels >= 3686400 && pixels <= 16777216
}

// TraeImageResult 文生图结果（base64 便于前端直接显示，不落盘）。
type TraeImageResult struct {
	OK     bool
	URI    string
	Data   string // data:image/...;base64,...
	Prompt string
	Size   string
	Error  string
}

// traeImageHeaders 构造生图/取资源地址请求头（model-detail 形态：Accept JSON）。
func (a *App) traeImageHeaders(cred map[string]any, gateway string) []HeaderKV {
	token := strOf(cred, "token")
	versionCode := Itoa(traeVersionCodeOf(cred))
	traceID := randomHex(32)
	uid := strings.TrimSpace(strOf(cred, "userId"))
	headers := []HeaderKV{
		{"Content-Type", "application/json"},
		{"Accept", "application/json"},
		{"Authorization", "Cloud-IDE-JWT " + token},
		{"x-ide-token", token},
		{"X-Cloudide-Token", token},
		{"x-uid", uid},
		{"User-Agent", "Trae/" + versionCode},
		{"x-app-id", traeAppIDFor(a, cred)},
		{"x-app-version-code", versionCode},
		{"x-ide-version-code", versionCode},
		{"x-plugin-channel", "icube-ai"},
		{"request-traffic-type", "prod"},
		{"x-custom-trace-id", traceID},
		{"x-flow-traceparent", "04-" + traceID + "-" + traceID[:16] + "-01"},
	}
	return append(headers, a.traeIdentityHeaders(cred)...)
}

// TraeDrawImage 文生图：生成后经 get_resource_url 拿签名地址并下载字节。
// 生成成功即扣费；下载失败如实报错，不重试（重试等于再买一张）。
func (a *App) TraeDrawImage(cred map[string]any, prompt, size string) TraeImageResult {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return TraeImageResult{Error: "请填写生图描述"}
	}
	if !traeImageSizeOK(size) {
		return TraeImageResult{Error: "图片尺寸不合法：需为 2k/3k/4k 等预设，或 WxH 且总像素在 3686400–16777216"}
	}
	gateway := strings.TrimRight(strings.TrimSpace(strOf(cred, "gateway")), "/")
	if !traeGatewayAllowed(gateway) {
		return TraeImageResult{Error: "Trae 凭据里的 gateway 不是官方域名，已拒绝"}
	}
	body := map[string]any{"prompt": prompt}
	if strings.TrimSpace(size) != "" {
		body["image_size"] = strings.ToLower(strings.TrimSpace(size))
	}
	raw, _ := encodeJSON(body)
	res := a.probeHTTP(http.MethodPost, gateway+"/api/ide/v1/tool_text_to_image", a.traeImageHeaders(cred, gateway), raw, 120*time.Second)
	if res.Err != nil {
		return TraeImageResult{Error: "生图请求失败：" + res.Err.Error()}
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return TraeImageResult{Error: "生图上游 HTTP " + Itoa(res.HTTP)}
	}
	var gen map[string]any
	if json.Unmarshal(res.Body, &gen) != nil {
		return TraeImageResult{Error: "生图响应不是 JSON"}
	}
	uri := strings.TrimSpace(strOf(gen, "uri"))
	if uri == "" {
		return TraeImageResult{Error: "生图失败：" + strings.TrimSpace(strOf(gen, "message"))}
	}
	// 第二步：用 tos key 换签名地址（不重新生成、不额外计费）
	raw2, _ := encodeJSON(map[string]any{"uri_list": []string{uri}})
	res2 := a.probeHTTP(http.MethodPost, gateway+"/api/ide/v1/get_resource_url", a.traeImageHeaders(cred, gateway), raw2, 30*time.Second)
	if res2.Err != nil || res2.HTTP < 200 || res2.HTTP >= 300 {
		return TraeImageResult{OK: true, URI: uri, Error: "图片已生成并扣费，但解析下载地址失败"}
	}
	var mapResp map[string]any
	if json.Unmarshal(res2.Body, &mapResp) != nil {
		return TraeImageResult{OK: true, URI: uri, Error: "图片已生成并扣费，但下载地址响应不是 JSON"}
	}
	signed := ""
	if m, ok := mapResp["url_map"].(map[string]any); ok {
		signed = strings.TrimSpace(strOf(m, uri))
	}
	if signed == "" {
		return TraeImageResult{OK: true, URI: uri, Error: "图片已生成并扣费，但未拿到下载地址"}
	}
	dataURL, err := fetchTraeImageDataURL(signed)
	if err != nil {
		return TraeImageResult{OK: true, URI: uri, Error: "图片已生成并扣费，但下载失败：" + err.Error()}
	}
	return TraeImageResult{OK: true, URI: uri, Data: dataURL, Prompt: prompt, Size: size}
}

// fetchTraeImageDataURL 下载签名地址（签名在 query，不带 Trae 头）；
// 强制公网地址 + 限制大小 + 校验图片魔数，防 SSRF。
func fetchTraeImageDataURL(signed string) (string, error) {
	if !ValidAvatarURL(signed) {
		return "", errors.New("图片地址不合法")
	}
	u, err := url.Parse(signed)
	if err != nil || u == nil {
		return "", errors.New("图片地址不合法")
	}
	if msg := urlHostIsPrivate(u.Hostname()); msg != "" {
		return "", errors.New(msg)
	}
	resp, err := avatarGuardedClient.Get(signed)
	if err != nil {
		return "", errors.New("无法访问图片地址")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", errors.New("图片地址返回异常")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxExternalAvatarBytes+1))
	if err != nil || len(data) == 0 {
		return "", errors.New("读取图片失败")
	}
	if len(data) > maxExternalAvatarBytes {
		return "", errors.New("图片过大")
	}
	ext := avatarExt(data)
	if ext == "" {
		return "", errors.New("下载内容不是支持的图片")
	}
	return "data:" + avatarMime(ext) + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}
