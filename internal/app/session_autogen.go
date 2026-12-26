// 平台生成会话 ID：客户端未发送会话 ID 且密钥开启 auto_gen_session_id 时使用。
//
// 生成规则：gen_ + sha256(首条消息 + "\x00" + 毫秒时间戳 + "\x00" + 8 字节随机数) 前 32 位十六进制。
// 同一消息内容在相差 1ms 的时间戳下必然不同；同毫秒同内容也因随机数不同而不同。
// 生成值只在本请求内使用（选源/转发/绑定/日志/上游透传共用同一个 sess），不在下游重算。
package app

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// GenerateSessionID 按首条消息内容与当前时间生成平台会话 ID（gen_ + 32 位小写十六进制）
func GenerateSessionID(firstMessage string, now time.Time) string {
	rnd := make([]byte, 8)
	if _, err := rand.Read(rnd); err != nil {
		// 随机源不可用时用纳秒时间兜底，仍保证与同毫秒其它请求不同
		binary.BigEndian.PutUint64(rnd, uint64(time.Now().UnixNano()))
	}
	seed := firstMessage + "\x00" + strconv.FormatInt(now.UnixMilli(), 10) + "\x00" + string(rnd)
	sum := sha256.Sum256([]byte(seed))
	return sanitizeSessionID("gen_" + hex.EncodeToString(sum[:16]))
}

// AutoGenSessionIDEnabled 该密钥是否开启「平台生成会话 ID」（auto_gen_session_id=1）
func AutoGenSessionIDEnabled(key map[string]any) bool {
	return key != nil && intOf(key, "auto_gen_session_id") == 1
}

// firstMessageText 从原始请求 messages[0] 提取首条消息文本（字符串或 content 数组稳定拼接）
func firstMessageText(body map[string]any) string {
	if body == nil {
		return ""
	}
	msgs, ok := body["messages"].([]any)
	if !ok || len(msgs) == 0 {
		return ""
	}
	m, ok := msgs[0].(map[string]any)
	if !ok {
		return ""
	}
	switch c := m["content"].(type) {
	case string:
		return c
	case []any:
		parts := make([]string, 0, len(c))
		for _, it := range c {
			switch x := it.(type) {
			case string:
				parts = append(parts, x)
			case map[string]any:
				if t, ok := x["text"].(string); ok {
					parts = append(parts, t)
					continue
				}
				if b, err := json.Marshal(x); err == nil {
					parts = append(parts, string(b))
				}
			default:
				if b, err := json.Marshal(x); err == nil {
					parts = append(parts, string(b))
				}
			}
		}
		return strings.Join(parts, "\n")
	case nil:
		return ""
	default:
		if b, err := json.Marshal(c); err == nil {
			return string(b)
		}
	}
	return ""
}
