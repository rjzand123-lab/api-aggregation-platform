// 内容安全检测的处置侧：落盘违规请求、封禁账号、查违规记录。
//
// 独立目录 runtime/logs/moderation/，不受 payload_log 开关与滚动清理影响；
// 落的是用户提交内容，目录 0700、文件 0600。
package app

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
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
	// MatchedSnippets 命中词及其上下文片段，供后台直接看出拦截原因。
	MatchedSnippets []string `json:"matched_snippets,omitempty"`
	// Skeleton 命中的破甲骨架族（2026-12-09 新增，见 moderation_skeleton.go）
	//
	// 与 Labels 分开记：Labels 是关键词规则，Skeleton 是结构判定。
	// 两者证据强度不同，混在一个字段里管理员没法判断是「说了违禁词」
	// 还是「写了破甲规程」。
	Skeleton []string `json:"skeleton,omitempty"`
	// Blocked 本次是否被拦下（false = 只达到可疑线，已放行并留证）
	Blocked bool `json:"blocked"`
	// Reason 给用户看的拦截文案编号（不含规则细节，避免教对方怎么绕）
	Reason string `json:"reason"`
	// PayloadFile 完整请求体的相对路径（相对 moderation 根）
	PayloadFile string `json:"payload_file"`
	// Session 会话指纹：同一对话的多次请求共用一个值，用于只留最长的那份请求体。
	// 空值 = 无法识别会话，按每次独立落盘处理。
	Session string `json:"session,omitempty"`
	// IP 客户端 IP（排查同一个人换号）
	IP string `json:"ip"`

	// 新判定器元数据：只存版本/原因码/解析计数，不存模型概率为校准值。
	RiskModel        string   `json:"risk_model,omitempty"`
	RiskLevel        string   `json:"risk_level,omitempty"`
	RiskReasons      []string `json:"risk_reasons,omitempty"`
	ParseIssues      int      `json:"parse_issues,omitempty"`
	UnsupportedParts int      `json:"unsupported_parts,omitempty"`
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
func (a *App) ModerationSave(rec ModerationRecord, requestBody string) (string, string) {
	if a.Cfg.RuntimeDir == "" {
		return "", ""
	}
	now := a.Now()
	rec.Time = now.Format("2006-01-02 15:04:05")
	day := now.Format("2006-01-02")
	dir := filepath.Join(a.ModerationRoot(), day)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Printf("[moderation] 创建留证目录失败: %v", err)
		return "", ""
	}
	// 请求体单独成文件；同一会话只留最长的一份，判据是字节数而非消息条数——
	// agent 客户端每轮重发全部历史，后一份必然包含前一份。
	if requestBody != "" {
		base := now.Format("20060102-150405") + "-" + randomHex(6)
		rec.PayloadFile = a.moderationSavePayload(day, rec.Session, base, requestBody)
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return "", ""
	}
	f, err := os.OpenFile(filepath.Join(dir, day+".jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		log.Printf("[moderation] 打开留证文件失败: %v", err)
		return "", ""
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		log.Printf("[moderation] 写留证记录失败: %v", err)
		return "", ""
	}
	// 返回 (记录文件, 请求体文件)：后者用于工单/后台直接打开原始请求。
	return day + "/" + day + ".jsonl", rec.PayloadFile
}

// ModerationBlockMessage 给用户的拦截文案
//
// 刻意**不**说命中了哪条规则、也不说具体是哪句话：说清楚了等于教对方
// 怎么改一个词绕过去。只给「已记录、请联系管理员核实」——与需求方要求
// 「让他们自己找管理员核实」一致。
const ModerationBlockMessage = "本次请求含平台禁止的内容，已被拦下，未发送给上游。" +
	"该账号的 API 权限已暂停（登录与工单不受影响）。" +
	"如认为判定有误，请登录用户中心，在「工单」提交申诉，管理员核实后恢复。"

// ModerationBlockMessageNoBan 未开启「命中自动暂停」时的拦截文案（2026-12-09）
//
// 旧实现不管配没配自动暂停，都对用户说「账号已暂停」。后台把自动暂停关掉
// 之后那句话就是假的：没有任何人被暂停，用户却去提交申诉、管理员去查一圈
// 没找到处罚记录。文案必须与实际处置对应。
const ModerationBlockMessageNoBan = "本次请求含平台禁止的内容，已被拦下，未发送给上游。" +
	"本次未暂停账号的 API 权限；如认为判定有误，请登录用户中心在「工单」提交说明。"

// ModerationSuspectReason 只到可疑线（已放行）时记在证据里的说明
//
// 2026-12-09 起可疑档不再记录，本常量只留给读历史记录的代码用。
// 新记录不会再出现这个文案。
const ModerationSuspectReason = "可疑内容：已留证后放行（未达拦截线），请求正常发送"

// ModerationBlockMessageFor 按实际处置取拦截文案
func ModerationBlockMessageFor(autoBan bool) string {
	if autoBan {
		return ModerationBlockMessage
	}
	return ModerationBlockMessageNoBan
}

// ModerationReasonFor 证据记录里的说明文案
//
// why 是判定层给出的具体理由（命中哪条判据），拼在末尾：管理员看记录时
// 一眼能分清「明确执行形态」与「只是话题词命中」，不用去翻请求体。
func ModerationReasonFor(blocked, autoBan bool, why string) string {
	var base string
	switch {
	case blocked && autoBan:
		base = ModerationBlockMessage
	case blocked:
		base = ModerationBlockMessageNoBan
	default:
		base = ModerationSuspectReason
	}
	if why == "" {
		return base
	}
	return base + "｜判定依据：" + why
}

