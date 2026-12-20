// 头像复审：外部图片拉取、AI 判定与审核结果落库（对齐认证平台严格复审）。
package app

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const maxExternalAvatarBytes = 2 << 20

const defaultAvatarAIPrompt = "判断图片是否为违规头像（色情、暴力、血腥、违法内容等），只返回 pass、review 或 block。"
const defaultAvatarAIHashNote = "图片先转 64x64 灰度并做 DCT，取 256 位 PDQ 感知哈希；本地用汉明距离与特征库比对，距离越小越相似。"

// AvatarReview 头像审核结论
type AvatarReview struct {
	Status string
	Reason string
}

var avatarPlainClient = &http.Client{
	Timeout: 10 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

var avatarGuardedClient = &http.Client{
	Timeout: 10 * time.Second,
	Transport: &http.Transport{
		DialContext:         guardedDialContext,
		TLSHandshakeTimeout: 10 * time.Second,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// ValidAvatarURL 头像地址仅接受 http/https 绝对地址，无账号信息，长度≤500
func ValidAvatarURL(raw string) bool {
	if raw == "" || len(raw) > 500 || strings.ContainsAny(raw, "\r\n\t ") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u == nil || u.Host == "" || u.User != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return scheme == "http" || scheme == "https"
}

// avatarExt 按文件头识别支持的图片类型
func avatarExt(data []byte) string {
	switch {
	case len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n":
		return "png"
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return "jpg"
	case len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a"):
		return "gif"
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "webp"
	}
	return ""
}

// avatarMime 按扩展名返回图片 MIME
func avatarMime(ext string) string {
	switch ext {
	case "png":
		return "image/png"
	case "jpg":
		return "image/jpeg"
	case "gif":
		return "image/gif"
	case "webp":
		return "image/webp"
	}
	return "application/octet-stream"
}

// FetchAvatarImage 取回外部头像图片并校验大小与类型；allowPrivate 时允许内网地址
func FetchAvatarImage(rawURL string, allowPrivate bool) ([]byte, string, error) {
	if !ValidAvatarURL(rawURL) {
		return nil, "", errors.New("头像地址不正确")
	}
	u, _ := url.Parse(rawURL)
	client := avatarPlainClient
	if !allowPrivate {
		if msg := urlHostIsPrivate(u.Hostname()); msg != "" {
			return nil, "", errors.New(msg)
		}
		client = avatarGuardedClient
	}
	resp, err := client.Get(rawURL)
	if err != nil {
		return nil, "", errors.New("无法获取外部头像图片")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", errors.New("外部头像地址返回异常")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxExternalAvatarBytes+1))
	if err != nil || len(data) == 0 {
		return nil, "", errors.New("读取外部头像失败")
	}
	if len(data) > maxExternalAvatarBytes {
		return nil, "", errors.New("外部头像图片不能超过 2MB")
	}
	ext := avatarExt(data)
	if ext == "" {
		return nil, "", errors.New("外部地址不是支持的图片")
	}
	return data, ext, nil
}

// ModerateAvatarAI 调用后台配置的外部图形 AI 接口，返回 pass/review/block 与原因
func (a *App) ModerateAvatarAI(data []byte, mime string) (string, string) {
	rawURL := strings.TrimSpace(a.SettingGet("avatar_ai_url", ""))
	if rawURL == "" {
		return "review", "外部 AI 接口地址未配置"
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "review", "外部 AI 接口地址不正确"
	}
	allowPrivate := strings.TrimSpace(a.SettingGet("avatar_ai_allow_private", "")) == "1"
	client := avatarPlainClient
	if !allowPrivate {
		if msg := urlHostIsPrivate(u.Hostname()); msg != "" {
			return "review", "外部 AI 接口地址不允许访问内网"
		}
		client = avatarGuardedClient
	}
	prompt := strings.TrimSpace(a.SettingGet("avatar_ai_prompt", ""))
	if prompt == "" {
		prompt = defaultAvatarAIPrompt
	}
	hashNote := strings.TrimSpace(a.SettingGet("avatar_ai_hash_note", ""))
	if hashNote == "" {
		hashNote = defaultAvatarAIHashNote
	}
	payload, _ := json.Marshal(map[string]any{
		"image_base64": base64.StdEncoding.EncodeToString(data),
		"mime":         mime,
		"prompt":       prompt,
		"hash_note":    hashNote,
		"hash":         "",
		"quality":      0,
	})
	req, err := http.NewRequest(http.MethodPost, rawURL, bytes.NewReader(payload))
	if err != nil {
		return "review", "外部 AI 请求构造失败"
	}
	req.Header.Set("Content-Type", "application/json")
	if key := strings.TrimSpace(a.SettingGet("avatar_ai_key", "")); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "review", "外部 AI 接口请求失败"
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "review", fmt.Sprintf("外部 AI 接口返回 HTTP %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		return "review", "外部 AI 响应解析失败"
	}
	result := ""
	for _, k := range []string{"result", "suggestion", "verdict", "label"} {
		if v, ok := out[k].(string); ok && v != "" {
			result = strings.ToLower(v)
			break
		}
	}
	switch result {
	case "pass", "ok", "safe", "normal", "approve", "approved":
		return "pass", ""
	case "block", "reject", "rejected", "unsafe", "violation":
		return "block", "外部 AI 判定违规"
	default:
		return "review", "外部 AI 建议复核"
	}
}

// EvaluateAvatar 外部 AI 审核头像：block 拒绝、pass 通过、其余待审
func (a *App) EvaluateAvatar(data []byte, mime string) AvatarReview {
	switch v, reason := a.ModerateAvatarAI(data, mime); v {
	case "block":
		if reason == "" {
			reason = "AI 复审判定违规"
		}
		return AvatarReview{Status: "rejected", Reason: reason}
	case "pass":
		return AvatarReview{Status: "approved"}
	default:
		if reason == "" {
			reason = "AI 复审未能确定，等待人工审核"
		}
		return AvatarReview{Status: "pending", Reason: reason}
	}
}

// StrictRecheckAvatar 对用户当前头像做严格复审并落库
func (a *App) StrictRecheckAvatar(uid int) (AvatarReview, error) {
	row, err := a.DB.QueryRow("SELECT avatar_url FROM users WHERE id = ? LIMIT 1", uid)
	if err != nil || row == nil {
		return AvatarReview{}, errors.New("账号不存在")
	}
	rawURL := strings.TrimSpace(strOf(row, "avatar_url"))
	if rawURL == "" {
		return AvatarReview{}, errors.New("没有可复审的头像")
	}
	allowPrivate := strings.TrimSpace(a.SettingGet("avatar_ai_allow_private", "")) == "1"
	data, ext, err := FetchAvatarImage(rawURL, allowPrivate)
	if err != nil {
		return AvatarReview{}, err
	}
	review := a.EvaluateAvatar(data, avatarMime(ext))
	pendingURL := ""
	if review.Status == "pending" || review.Status == "rejected" {
		pendingURL = rawURL
	}
	if _, _, err := a.DB.Exec(
		"UPDATE users SET avatar_status = ?, avatar_reason = ?, avatar_pending_url = ? WHERE id = ?",
		review.Status, review.Reason, pendingURL, uid); err != nil {
		return AvatarReview{}, err
	}
	return review, nil
}

// ProcessAvatarURL 设置外部头像：取图审核后写入对应状态
func (a *App) ProcessAvatarURL(uid int, rawURL string) (AvatarReview, error) {
	allowPrivate := strings.TrimSpace(a.SettingGet("avatar_ai_allow_private", "")) == "1"
	data, ext, err := FetchAvatarImage(rawURL, allowPrivate)
	if err != nil {
		review := AvatarReview{Status: "rejected", Reason: err.Error()}
		_, _, _ = a.DB.Exec(
			"UPDATE users SET avatar_status = 'rejected', avatar_reason = ?, avatar_pending_url = '' WHERE id = ?",
			review.Reason, uid)
		return review, nil
	}
	review := a.EvaluateAvatar(data, avatarMime(ext))
	var uerr error
	switch review.Status {
	case "approved":
		_, _, uerr = a.DB.Exec(
			"UPDATE users SET avatar_url = ?, avatar_status = 'approved', avatar_reason = '', avatar_pending_url = '' WHERE id = ?",
			rawURL, uid)
	case "pending":
		_, _, uerr = a.DB.Exec(
			"UPDATE users SET avatar_status = 'pending', avatar_reason = ?, avatar_pending_url = ? WHERE id = ?",
			review.Reason, rawURL, uid)
	default:
		_, _, uerr = a.DB.Exec(
			"UPDATE users SET avatar_status = 'rejected', avatar_reason = ?, avatar_pending_url = '' WHERE id = ?",
			review.Reason, uid)
	}
	if uerr != nil {
		return AvatarReview{}, uerr
	}
	return review, nil
}
