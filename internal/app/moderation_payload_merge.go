// 违规留证请求体的落盘策略：同一会话只留最长的一份（2026-12-09）。
//
// ## 为什么
//
// 需求原话：「落盘的话它不要批量占用」「最好是落盘最长的那一次，因为按照
// 会话 ID 的特性，我们其实是可以去判定它是不是一个会话里面的，如果是一个
// 会话里面，就自动留取最长的那一份，这样它此前的那些记录也会都有」。
//
// 依据是真的：agent 类客户端每一轮都把**全部历史**重新发一遍。实测
// 2026-12-09 一天 97 个请求体共 65MB，去重后只有 42 份内容，最大的
// 1.9MB 一份含 580 条消息的完整历史——留它一份就等于留下了那之前的全部。
//
// ## 会话标记放在文件名里，不依赖 JSONL
//
// 第一版靠「读 JSONL 找出同会话的旧文件」，但那让合并依赖另一份文件的
// 写入顺序：JSONL 写失败、或记录被清掉，旧文件就永远删不掉了（磁盘只增不减，
// 正是需求要解决的问题）。
//
// 现在把会话指纹的前 12 位十六进制拼进文件名：
//
//	<时间戳>-<随机>-<会话标记>.req.json
//
// 合并时只扫当天目录、按标记配对，不读任何别的文件。旧格式（没有第三段）
// 的文件不参与合并——它们没有标记，猜错会删掉另一段对话的唯一证据。
//
// ## 为什么按「字节数」而不是「消息条数」判最长
//
// 同一次会话里条数可能相同而内容长度差很多（某轮工具返回了几百 KB）。
// 判断「谁包含谁」的依据是体量，不是条数。
package app

import (
	"log"
	"os"
	"path/filepath"
	"strings"
)

// moderationNoSession 无法识别会话时用的标记
//
// 用固定串而不是空：文件名必须三段可解析。带这个标记的文件不参与合并
// （同标记但不同会话会互相误删），所以它等价于「每次独立一份」的旧行为。
const moderationNoSession = "nosess"

// moderationSessionTag 会话指纹 → 文件名里的标记（前 12 位十六进制）
//
// 12 位 = 48 bit：一天内几百个会话，碰撞概率可以忽略；同时文件名保持可读。
func moderationSessionTag(session string) string {
	s := strings.TrimSpace(session)
	if s == "" {
		return moderationNoSession
	}
	// 指纹是十六进制；取前 12 位。非十六进制字符（未来若换算法）一律换成 _，
	// 保证文件名只含白名单字符（validModerationReqName 会拒绝其它字符）。
	out := make([]byte, 0, 12)
	for i := 0; i < len(s) && len(out) < 12; i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return moderationNoSession
	}
	return string(out)
}

// moderationSavePayload 落盘请求体，并把同会话里更小的旧文件删掉
//
// session 为空时标记为 nosess（每份都留）：无法识别会话就不该猜，
// 猜错会删掉另一段对话的唯一证据。
func (a *App) moderationSavePayload(day, session, base, requestBody string) string {
	dir := filepath.Join(a.ModerationRoot(), day)
	// 自己确保目录存在，不依赖调用方先建：漏建时表现为「请求体静默没落盘」，
	// 而那正是最不该静默失败的一步。
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Printf("[moderation] 创建留证目录失败: %v", err)
		return ""
	}
	tag := moderationSessionTag(session)
	bodyName := base + "-" + tag + ".req.json"
	full := filepath.Join(dir, bodyName)
	if err := os.WriteFile(full, []byte(requestBody), 0o600); err != nil {
		log.Printf("[moderation] 写请求体失败: %v", err)
		return ""
	}
	rel := day + "/" + bodyName
	if tag == moderationNoSession {
		return rel
	}
	// 新文件已是本会话最新的一份：把同标记里更小的旧文件删掉。
	//
	// 只比字节数，不比对内容：后一轮必然包含前一轮（客户端重发全部历史），
	// 所以「更大」等价于「更完整」。相等时保留新的那份——旧的没有增量。
	newSize := int64(len(requestBody))
	for _, oldRel := range a.moderationPayloadsWithTag(day, tag) {
		if oldRel == rel {
			continue
		}
		if a.moderationPayloadSize(oldRel) <= newSize {
			p := filepath.Join(a.ModerationRoot(), filepath.FromSlash(oldRel))
			if os.Remove(p) == nil {
				log.Printf("[moderation] 同会话旧请求体已合并删除: %s（被 %s 取代）", oldRel, rel)
			}
		}
	}
	return rel
}

// moderationPayloadsWithTag 当天目录里带该会话标记的请求体（相对路径）
func (a *App) moderationPayloadsWithTag(day, tag string) []string {
	entries, err := os.ReadDir(filepath.Join(a.ModerationRoot(), day))
	if err != nil {
		return nil
	}
	suffix := "-" + tag + ".req.json"
	out := make([]string, 0, 8)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), suffix) {
			continue
		}
		out = append(out, day+"/"+e.Name())
	}
	return out
}

// ModerationPayloadTagOf 从相对路径里取会话标记（取不到返回空串）
func ModerationPayloadTagOf(rel string) string {
	rel = strings.TrimSpace(rel)
	if !strings.HasSuffix(rel, ".req.json") {
		return ""
	}
	base := rel[strings.LastIndexByte(rel, '/')+1:]
	core := strings.TrimSuffix(base, ".req.json")
	// 旧格式只有两段（时间戳-随机），第三段才是会话标记
	parts := strings.Split(core, "-")
	if len(parts) < 3 {
		return ""
	}
	tag := parts[len(parts)-1]
	// 只排除「无法识别会话」的标记与空串。不硬卡长度：真实指纹是 32 位十六进制，
	// 但换算法后长度可能变，卡长度会让「合并后的旧路径」永久 404——
	// 那是比「多扫几个文件」严重得多的失败。
	if tag == "" || tag == moderationNoSession {
		return ""
	}
	return tag
}

// ModerationPayloadAlias 把「已被合并删除」的旧路径解析到同会话现存的那份
//
// 合并视图与工单里存的是落盘当时的路径，旧文件删掉后再点「查看」会 404。
// 但那些记录本身仍然有效，证据也仍然在——只是换了文件名。这里按文件名里的
// 会话标记找回同一会话现存最大的那份，让「查看」继续可用。
//
// 返回空串表示确实找不到（例如整天被清理了，或旧格式文件没有标记）。
func (a *App) ModerationPayloadAlias(rel string) string {
	day := moderationDayOf(rel)
	tag := ModerationPayloadTagOf(rel)
	if day == "" || tag == "" {
		return ""
	}
	best := ""
	bestSize := int64(-1)
	for _, cand := range a.moderationPayloadsWithTag(day, tag) {
		if size := a.moderationPayloadSize(cand); size > bestSize {
			best, bestSize = cand, size
		}
	}
	return best
}
