// Trae 反代协议（protocol=trae）。
// 思考档位解析已拆到 trae_effort.go。
package app

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

func randRead(b []byte) (int, error) { return io.ReadFull(rand.Reader, b) }

func hexEncode(b []byte) string { return hex.EncodeToString(b) }

// Trae 必需字段；缺任一即视为不可用凭据
var traeRequiredFields = []string{"token", "gateway", "appId"}

// TraeParseCredential 解析凭据 JSON
func TraeParseCredential(plain string) map[string]any {
	var j map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(plain)), &j); err != nil {
		return nil
	}
	for _, f := range traeRequiredFields {
		if strings.TrimSpace(strOf(j, f)) == "" {
			return nil
		}
	}
	// 存量凭据补 userId（2026-12-01）：扫码登录时代一直没写这个字段，
	// 已经落库的账号不该因为我们的 bug 全部重新扫码。JWT 里本来就有，
	// 解析时补一次即可；已有值不动。
	if strings.TrimSpace(strOf(j, "userId")) == "" {
		if uid := TraeUserIDFromToken(strOf(j, "token")); uid != "" {
			j["userId"] = uid
		}
	}
	// 存量凭据升级构建号（2026-12-01）：20250819 是我们自己写进默认凭据表的
	// 假版本号，上游会因此把客户端判成过旧、降级到 gemini-2.5-flash 兜底
	// （详见 trae_identity.go 的 traeDefaultVersionCode）。用户上传的凭据若带
	// 真实构建号则不动——只把我们自己写进去的那个假值换掉。
	if intOf(j, "appVersionCode") == traeLegacyVersionCode {
		j["appVersionCode"] = traeDefaultVersionCode
	}
	return j
}

// traeCredentialExpired 凭据是否已过期（无过期信息视为未过期，交由上游判定）
//
// 2026-12-11 修正：原先只看 expiresAtMs，而历史凭据里根本没有这个字段
// （旧代码读的 ExpiredAt 上游不返回）——于是「已经过期」的账号在本地永远
// 判定为「未过期」，只能等上游回 401 才发现。现在退一步读 JWT 里的 exp。
func traeCredentialExpired(cred map[string]any) bool {
	ms := traeCredExpiryMs(cred)
	return ms > 0 && ms < nowMs()
}

// TraeCredentialError 校验凭据可用性，返回可展示的中文错误（空串=可用）
// 详细决策记录已移入知识库与提交说明。
func TraeCredentialError(cred map[string]any) string {
	if traeCredentialExpired(cred) {
		if strings.TrimSpace(strOf(cred, "refreshToken")) == "" {
			return "Trae token 已过期，且凭据里没有 refreshToken 可供续期：" +
				"请在桌面端 Trae 重新登录，重新导出/上传 storage.json"
		}
		return "Trae token 已过期（自动续期失败）：请检查账号是否被风控，或重新扫码登录"
	}
	return ""
}

// traeDeviceID 该账号发往上游的 x-device-id（一台设备一个账号）
// 详细决策记录已移入知识库与提交说明。
func (a *App) traeDeviceID(cred map[string]any, accountKey ...string) string {
	key := strings.TrimSpace(strOf(cred, "userId"))
	if len(accountKey) > 0 && strings.TrimSpace(accountKey[0]) != "" {
		key = strings.TrimSpace(accountKey[0])
	}
	// ① 后台单独设置的覆盖档优先（聊天/签到/目录等所有链路统一生效）
	if key != "" {
		if ov := a.relayDeviceOverride(key); ov != nil {
			if d := traeNormalizeDeviceID(ov[0]); d != "" {
				return d
			}
		}
	}
	// ② 默认用该账号登录时生成的设备号（与登录/续期同一套）
	// 必须同时低于上游数值上限：越界会触发 4011「rate limit」（见 relaydevice_trae.go）
	if d := strings.TrimSpace(strOf(cred, "deviceId")); traeDeviceIDInRange(d) {
		return d
	}
	// ③ 老凭据没有合法设备号时按账号派生
	if key != "" {
		if d := a.relayDeviceTrae(key); d != "" {
			return d
		}
	}
	// 兜底：凭据里的 deviceId 越界或形状非法时，绝不再原样发出
	if raw := strings.TrimSpace(strOf(cred, "deviceId")); raw != "" {
		return traeDigitsFromHex(raw)
	}
	return ""
}

// TraeUserIDFromToken 从 JWT 的 data.id 取用户标识
// 详细决策记录已移入知识库与提交说明。
func TraeUserIDFromToken(token string) string {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) < 2 {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims map[string]any
	if json.Unmarshal(raw, &claims) != nil {
		return ""
	}
	data, ok := claims["data"].(map[string]any)
	if !ok {
		return ""
	}
	return strings.TrimSpace(strOf(data, "id"))
}

// ---- 合并自 trae_part2.go ----

// 本文件由 trae.go 按职责拆分而来（原文件超 200 行硬上限）。

// Trae 请求构造：凭据校验 → agent-v3 create_agent_task。
//
// 旧通道 llm_utils_chat 已移除：CN 个人版走旧通道会被上游 4011 限流，
// 国际版/企业版/当前轮带图不再有旧通道兜底，直接返回明确错误。
func (a *App) TraeBuildRequest(src map[string]any, cred map[string]any, body map[string]any, stream bool) (*UpstreamRequest, error) {
	if msg := TraeCredentialError(cred); msg != "" {
		return nil, fmt.Errorf("%s", msg)
	}
	if strings.TrimSpace(strOf(body, "model")) == "" {
		return nil, fmt.Errorf("缺少模型名")
	}
	return a.traeA3BuildRequest(src, cred, body)
}

// ---- 合并自 trae_part5.go ----

// 本文件由 trae.go 按职责拆分而来（原文件超 200 行硬上限）。

// TraeTrimMessages 上下文裁剪（超出上游窗口会打成 4026）
//
// 与 PHP common/trae-trim.php 语义一致：budget<=0 不裁剪；超预算时保留
// 首条 system 与最近的消息，从最旧的非 system 消息开始丢。
func TraeTrimMessages(messages []any, budgetChars int) []any {
	if budgetChars <= 0 || len(messages) == 0 {
		return messages
	}
	total := 0
	for _, m := range messages {
		total += messageChars(m)
	}
	if total <= budgetChars {
		return messages
	}
	// 保护所有 system 消息（不论位置），与 contexttrim_calc.go 的 scanMsgStats
	// 口径统一。旧实现只认 messages[0]，导致 agent 请求里的非首条 system（session-reminder、
	// AGENTS.md 注入、工具约束等行为规则）一旦触发裁剪就全部丢失，模型立刻失去规则约束。
	system := make([]any, 0, 4)
	rest := make([]any, 0, len(messages))
	for _, m := range messages {
		if mm, ok := m.(map[string]any); ok {
			if role, _ := mm["role"].(string); role == "system" {
				system = append(system, m)
				continue
			}
		}
		rest = append(rest, m)
	}
	keptRev := make([]any, 0, len(rest))
	used := 0
	for _, m := range system {
		used += messageChars(m)
	}
	// 始终保留最新一条（即使它自己就超预算）——否则用户当前的问题会被裁掉，
	// 表现为「模型答非所问」，比 4026 更难排查。
	for i := len(rest) - 1; i >= 0; i-- {
		c := messageChars(rest[i])
		if i < len(rest)-1 && used+c > budgetChars {
			break
		}
		used += c
		keptRev = append(keptRev, rest[i])
	}
	out := make([]any, 0, len(system)+len(keptRev))
	out = append(out, system...)
	for i := len(keptRev) - 1; i >= 0; i-- {
		out = append(out, keptRev[i])
	}
	return dropOrphanToolMessages(out)
}

// dropOrphanToolMessages 裁掉中间历史后，tool 消息可能失去对应的 assistant.tool_calls。
// 上游会 400（tool_call_id not found）或模型无法把工具结果对应到调用。这里扫描输出，
// 丢弃没有匹配 tool_calls 的孤儿 tool 消息。
func dropOrphanToolMessages(msgs []any) []any {
	if len(msgs) == 0 {
		return msgs
	}
	known := map[string]bool{}
	for _, m := range msgs {
		mm, ok := m.(map[string]any)
		if !ok {
			continue
		}
		if role, _ := mm["role"].(string); role != "assistant" {
			continue
		}
		if tcs, ok := mm["tool_calls"].([]any); ok {
			for _, tc := range tcs {
				if tcm, ok := tc.(map[string]any); ok {
					if id := strOf(tcm, "id"); id != "" {
						known[id] = true
					}
				}
			}
		}
	}
	out := msgs[:0]
	changed := false
	for _, m := range msgs {
		mm, ok := m.(map[string]any)
		if ok {
			if role, _ := mm["role"].(string); role == "tool" {
				if id := strOf(mm, "tool_call_id"); id != "" && !known[id] {
					changed = true
					continue
				}
			}
		}
		out = append(out, m)
	}
	if !changed {
		return msgs
	}
	return out
}

// messageChars 单条消息的字符数估算
func messageChars(m any) int {
	mm, ok := m.(map[string]any)
	if !ok {
		return 0
	}
	n := 0
	if s, ok := mm["content"].(string); ok {
		n += len(s)
	} else if arr, ok := mm["content"].([]any); ok {
		for _, b := range arr {
			if bm, ok := b.(map[string]any); ok {
				if t, ok := bm["text"].(string); ok {
					n += len(t)
				}
			}
		}
	}
	if tcs, ok := mm["tool_calls"].([]any); ok {
		for _, tc := range tcs {
			if tcm, ok := tc.(map[string]any); ok {
				n += len(strOf(tcm, "id")) + 64
			}
		}
	}
	return n + 16
}

func toStringJP(vals []any) []string {
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		if s, ok := v.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// NowMs 当前毫秒时间戳（跨包使用）
func NowMs() int64 { return nowMs() }

func nowMs() int64 {
	return time.Now().UnixMilli()
}

var _ = strconv.Itoa

// randomHex 生成 n 个十六进制字符的随机串。
//
// 熵源失败时 panic，不返回全 0 或任何可预测串。旧实现失败时返回 n 个 "0"：

// 上游返回的 chatcmpl / toolu / session id 会全部撞成同一个值，且看起来合法。
// 与 install_part2.go、httpsrv/session.go 同一口径：fail-closed，由请求层
// 的 panic 兜底转 500，而不是把可预测值当成功返回。
func randomHex(n int) string {
	b := make([]byte, (n+1)/2)
	if _, err := randRead(b); err != nil {
		panic("crypto/rand 不可用（生成随机串失败）：" + err.Error())
	}
	s := hexEncode(b)
	if len(s) > n {
		return s[:n]
	}
	return s
}
