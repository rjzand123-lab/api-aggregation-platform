// 内容安全检测的「处置」侧：落盘违规请求、封禁账号、查违规记录（2026-12-08）。
//
// 与 moderation.go / moderation_rules.go 的分工：
//
//	moderation.go        读配置、判定作用域（这次要不要查）
//	moderation_rules.go  规则表与匹配（查出来是什么）
//	本文件               命中之后干什么（拦下、落盘、封禁、留证）
//
// ## 落盘为什么不复用 PayloadWrite
//
// PayloadWrite 写的是「上游请求/响应」，受 payload_log 开关控制，且按天
// 滚动清理。违规证据要的正好相反：**必须无条件保存**、必须长期可查、
// 且要带上「谁、什么时候、命中哪条规则、发了什么」。所以单独一个目录
// runtime/logs/moderation/：一行一条 JSONL，同目录下再存一份完整请求体。
//
// 注意：这里落的是**用户自己提交的内容**，其中可能含个人隐私。它只在
// 「已被判定为违规、待管理员核实」时产生，且目录 0700、文件 0600，
// 与载荷日志同一套权限口径。
package app

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// ModerationRecord 一条违规留证记录（落盘 JSONL 的一行）
type ModerationRecord struct {
	Time       string `json:"time"`
	UserID     int    `json:"user_id"`
	Username   string `json:"username"`
	ClientKey  int    `json:"client_key_id"`
	SourceID   int    `json:"source_id"`
	SourceName string `json:"source_name"`
	Model      string `json:"model"`
	Tier       int    `json:"tier"`
	// Score/Labels/Categories 命中的规则（见 moderation_rules.go）
	Score      int      `json:"score"`
	Labels     []string `json:"labels"`
	Categories []string `json:"categories"`
	// Matched 命中的具体特征词（2026-12-09 新增）：只记「破甲·忽略规则」
	// 无法判断是误伤还是真命中，带上具体词才能一眼定位。
	Matched []string `json:"matched,omitempty"`
	// Blocked 本次是否被拦下（false = 只达到可疑线，已放行并留证）
	Blocked bool `json:"blocked"`
	// Reason 给用户看的拦截文案编号（不含规则细节，避免教对方怎么绕）
	Reason string `json:"reason"`
	// PayloadFile 完整请求体的相对路径（相对 moderation 根）
	PayloadFile string `json:"payload_file"`
	// IP 客户端 IP（排查同一个人换号）
	IP string `json:"ip"`
}

// ModerationRoot 违规留证目录
func (a *App) ModerationRoot() string {
	return filepath.Join(a.Cfg.RuntimeDir, "logs", "moderation")
}

// ModerationSave 落盘一条违规记录 + 完整请求体
//
// 返回记录文件的相对路径（后台「违规记录」用它定位）。失败只记日志、
// 不返回错误：**拦截动作绝不能因为落盘失败而放行**——调用方在拿到
// 返回值之前就已经决定了拦还是不拦。
func (a *App) ModerationSave(rec ModerationRecord, requestBody string) string {
	if a.Cfg.RuntimeDir == "" {
		return ""
	}
	now := a.Now()
	rec.Time = now.Format("2006-01-02 15:04:05")
	day := now.Format("2006-01-02")
	dir := filepath.Join(a.ModerationRoot(), day)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Printf("[moderation] 创建留证目录失败: %v", err)
		return ""
	}
	// 请求体单独一个文件：它可能很大，而记录本身要能一行一条被 grep/读取
	base := now.Format("20060102-150405") + "-" + randomHex(6)
	if requestBody != "" {
		bodyName := base + ".req.json"
		if err := os.WriteFile(filepath.Join(dir, bodyName), []byte(requestBody), 0o600); err != nil {
			log.Printf("[moderation] 写请求体失败: %v", err)
		} else {
			rec.PayloadFile = day + "/" + bodyName
		}
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return ""
	}
	f, err := os.OpenFile(filepath.Join(dir, day+".jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		log.Printf("[moderation] 打开留证文件失败: %v", err)
		return ""
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		log.Printf("[moderation] 写留证记录失败: %v", err)
		return ""
	}
	return day + "/" + day + ".jsonl"
}

// ModerationBanUser 封禁账号
//
// ## 为什么封禁要动两样东西
//
//	users.enabled = 0    → 登录被拒、API 鉴权失败（AuthBearer 走 enabled=1）
//	CacheClear("keys")   → 清掉 client_keys / user: 缓存，立即生效
//	                    （否则最多还有 5s 的旧缓存能继续调）
//
// 已在内存里的浏览器会话由调用方（httpsrv 层）用 sess.delByUID 一并作废，
// 因为会话表在 httpsrv 包里，app 包不该反向依赖它。
//
// 返回 true 表示本次真的把它从「启用」改成了「禁用」（用于避免重复封禁
// 时刷一堆日志）。
func (a *App) ModerationBanUser(userID int, reason string) bool {
	if userID <= 0 || a.DB == nil {
		return false
	}
	affected, _, err := a.DB.Exec(
		"UPDATE users SET enabled = 0 WHERE id = ? AND enabled = 1", userID)
	if err != nil {
		log.Printf("[moderation] 封禁用户 %d 失败: %v", userID, err)
		return false
	}
	if affected == 0 {
		return false // 本来就已经被禁用了
	}
	// 立即失效所有缓存（密钥 / 用户行 / 源）
	a.CacheClear("keys")
	a.CacheClear("sources")
	log.Printf("[moderation] 已封禁用户 %d：%s", userID, reason)
	return true
}

// ModerationBlockMessage 给用户的拦截文案
//
// 刻意**不**说命中了哪条规则、也不说具体是哪句话：说清楚了等于教对方
// 怎么改一个词绕过去。只给「已记录、请联系管理员核实」——与需求方要求
// 「让他们自己找管理员核实」一致。
const ModerationBlockMessage = "本次请求被内容安全检测拦下，未发送给上游。" +
	"账号已被临时封禁，请联系管理员核实；核实后由管理员决定是否恢复。"

// ModerationLogTail 读最近 N 条违规记录（后台展示用）
//
// 从最近几天的文件倒着读，凑够 limit 条就停。不整目录扫全量：
// 违规记录本应极少，但真出问题时可能一天上千条，全读会把内存吃满。
func (a *App) ModerationLogTail(limit int) []ModerationRecord {
	out := []ModerationRecord{}
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	root := a.ModerationRoot()
	dirs, err := os.ReadDir(root)
	if err != nil {
		return out
	}
	// 目录名是日期，字典序即时间序；倒序取最近的
	names := make([]string, 0, len(dirs))
	for _, d := range dirs {
		if d.IsDir() && len(d.Name()) == 10 {
			names = append(names, d.Name())
		}
	}
	for i := len(names) - 1; i >= 0 && len(out) < limit; i-- {
		path := filepath.Join(root, names[i], names[i]+".jsonl")
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
		for j := len(lines) - 1; j >= 0 && len(out) < limit; j-- {
			if strings.TrimSpace(lines[j]) == "" {
				continue
			}
			var rec ModerationRecord
			if json.Unmarshal([]byte(lines[j]), &rec) != nil {
				continue
			}
			out = append(out, rec)
		}
	}
	return out
}

// ModerationStats 违规记录概览（后台卡片）
func (a *App) ModerationStats() map[string]any {
	recent := a.ModerationLogTail(1000)
	blocked, suspect := 0, 0
	for _, r := range recent {
		if r.Blocked {
			blocked++
		} else {
			suspect++
		}
	}
	return map[string]any{
		"count":   len(recent),
		"blocked": blocked,
		"suspect": suspect,
		"dir":     a.ModerationRoot(),
	}
}
