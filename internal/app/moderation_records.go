// 违规记录的合并视图（2026-12-09）。
//
// ## 这个文件解决什么
//
// 2026-12-09 一天落了 499 条记录，其中「仅可疑」481 条，全部来自同一个账号。
// 去重后只剩 16 种不同的命中组合——同一个组合重复记了 116 次、144 次。
// 管理员翻后台看到的是一屏长得一模一样的字，找不到「哪类问题最常出现」。
//
// 本文件把「一次请求一条」改成「一类问题一条」：
//
//	合并键  用户 + 是否拦截 + 命中的规则组合
//	合并值  出现次数、首次时间、最近时间、最近一次的请求体与命中词
//
// ## 为什么合并键里带「是否拦截」
//
// 同样命中「破甲·越狱相关词」，一次被拦、一次只留证，处置不同，
// 合在一起会让「拦了几次」这个数字消失。分开记，两个数都在。
//
// ## 为什么合并键里不带「时间」
//
// 带时间就退化成「每次请求一条」。要看时间分布用首末两个时间戳，
// 那已经足够回答「这问题是今天才有的还是长期存在」。
//
// ## 局限
//
// 只合并**完全相同**的命中组合。命中组合差一条规则就是另一组，
// 所以同一类问题可能分裂成几组（例如多命中一个「越狱相关词」）。
// 这是刻意的：合并得太狠会让「到底命中了什么」变得看不出来。
package app

import (
	"encoding/json"
	"sort"
	"strings"
)

// ModerationRecordGroup 一类问题的合并记录
type ModerationRecordGroup struct {
	// UserID/Username 谁
	UserID   int    `json:"user_id"`
	Username string `json:"username"`
	// Blocked 这类命中是否被拦截（合并键的一部分）
	Blocked bool `json:"blocked"`
	// Labels 命中的规则组合（合并键的一部分，已排序）
	Labels []string `json:"labels"`
	// Count 出现次数
	Count int `json:"count"`
	// FirstTime/LastTime 首次与最近一次
	FirstTime string `json:"first_time"`
	LastTime  string `json:"last_time"`
	// Time 最近一次的时间（等于 LastTime）
	//
	// 为什么单独留一个字段：弹窗组件读的是 rec.time（它原本接的是逐条记录）。
	// 合并组里叫 last_time，直接喂给弹窗会显示空时间。多一个字段比改弹窗
	// 便宜，而且弹窗的语义本来就是「看这一类问题最近一次是什么样」。
	Time string `json:"time"`
	// Score 最近一次的累计分
	Score int `json:"score"`
	// Matched 最近一次命中的具体特征词（去重）
	Matched []string `json:"matched,omitempty"`
	// Skeleton 最近一次命中的骨架族（2026-12-09 新增）
	Skeleton []string `json:"skeleton,omitempty"`
	// Model/SourceName 最近一次的模型与源
	Model      string `json:"model,omitempty"`
	SourceName string `json:"source_name,omitempty"`
	// PayloadFile 最近一次的请求体（点「查看」打开它）
	PayloadFile string `json:"payload_file,omitempty"`
	// PayloadFiles 本组内所有不同的请求体（最近的在前，上限 moderationGroupPayloadMax）
	//
	// 需求原话：「落盘了大量文件，却只能查看一个」。合并组只给「最近一次」
	// 确实不足以判断：同一类问题在不同轮次命中的内容可能完全不同（前面是
	// 一句话，后面是整段破甲规程）。这里把组内**去重后的**文件都列出来，
	// 弹窗里可切换，但默认仍打开最近的那份。
	//
	// 去重是必要的：同一会话合并后多个记录指向同一个文件（只留最长的那份），
	// 不去重会让「可查看」列表里出现一排一模一样的东西。
	PayloadFiles []string `json:"payload_files,omitempty"`
	// Reason 最近一次的判定说明
	Reason string `json:"reason,omitempty"`
}

// moderationGroupPayloadMax 每组最多列出的请求体个数
//
// 上限 20：一个合并组最多也就几十次命中，列太多反而让弹窗变成文件浏览器。
// 默认打开的是最近一份，其余按时间倒序补足。
const moderationGroupPayloadMax = 20

// ModerationParseRecords 把一天 JSONL 的内容解析成记录切片
//
// 解析失败的行直接跳过：留证文件是追加写的，进程被 kill 时最后一行
// 可能只写了一半。半行不该让整天的记录读不出来。
func ModerationParseRecords(raw string) []ModerationRecord {
	out := []ModerationRecord{}
	for _, ln := range strings.Split(raw, "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" {
			continue
		}
		var rec ModerationRecord
		if json.Unmarshal([]byte(ln), &rec) != nil {
			continue
		}
		out = append(out, rec)
	}
	return out
}

// groupKey 合并键：用户 + 是否拦截 + 规则组合
//
// 规则组合先排序再拼：记录落盘时 Labels 的顺序取决于遍历 map 的顺序，
// 不排序会把同一个组合拆成好几组（map 遍历顺序在 Go 里是随机的）。
func groupKey(r ModerationRecord) string {
	labels := append([]string(nil), r.Labels...)
	sort.Strings(labels)
	b := "0"
	if r.Blocked {
		b = "1"
	}
	return Itoa(r.UserID) + "|" + b + "|" + strings.Join(labels, ",")
}

// ModerationGroupRecords 把记录按「一类问题」合并
//
// 入参是 ModerationLogTail 的结果（已按时间倒序）。返回按次数降序、
// 次数相同按最近时间降序的合并列表。
func ModerationGroupRecords(recs []ModerationRecord) []ModerationRecordGroup {
	idx := map[string]int{}
	out := make([]ModerationRecordGroup, 0, len(recs))
	// seenFiles 每组已收录的请求体，用来去重（同一会话合并后多条记录指向同一个文件）
	seenFiles := map[string]map[string]bool{}
	for _, r := range recs {
		k := groupKey(r)
		if i, ok := idx[k]; ok {
			g := &out[i]
			g.Count++
			// 记录是时间倒序遍历的：第一次遇到的是「最近一次」，
			// 后面遇到的是更早的，所以只更新 FirstTime。
			g.FirstTime = r.Time
			// 组内请求体去重收集：默认打开最近那份（g.PayloadFile），
			// 其余作为「还能看哪些」列出来，避免「落盘了很多却只能看一个」。
			if r.PayloadFile != "" && !seenFiles[k][r.PayloadFile] &&
				len(g.PayloadFiles) < moderationGroupPayloadMax {
				seenFiles[k][r.PayloadFile] = true
				g.PayloadFiles = append(g.PayloadFiles, r.PayloadFile)
			}
			continue
		}
		idx[k] = len(out)
		labels := append([]string(nil), r.Labels...)
		sort.Strings(labels)
		seenFiles[k] = map[string]bool{}
		files := []string{}
		if r.PayloadFile != "" {
			seenFiles[k][r.PayloadFile] = true
			files = append(files, r.PayloadFile)
		}
		out = append(out, ModerationRecordGroup{
			UserID:      r.UserID,
			Username:    r.Username,
			Blocked:     r.Blocked,
			Labels:      labels,
			Count:       1,
			FirstTime:   r.Time,
			LastTime:    r.Time,
			Time:        r.Time,
			Score:       r.Score,
			Matched:     r.Matched,
			Skeleton:    r.Skeleton,
			Model:       r.Model,
			SourceName:  r.SourceName,
			PayloadFile:  r.PayloadFile,
			PayloadFiles: files,
			Reason:       r.Reason,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].LastTime > out[j].LastTime
	})
	return out
}

// ModerationGroupStats 合并视图的概览
//
// 与 ModerationStats 的差别：那边数「记录条数」，这边数「问题种类」
// 与「总次数」。两个数一起看才知道「是一件事被记了一千次，
// 还是一千件不同的事」。
func ModerationGroupStats(groups []ModerationRecordGroup) map[string]any {
	total := 0
	for _, g := range groups {
		total += g.Count
	}
	return map[string]any{
		"groups":  len(groups),
		"records": total,
	}
}

// ModerationBlockedOnly 只保留「确凿拦截」的合并组（2026-12-09）
//
// 可疑档已经不再新记录（见 moderation_gate.go），但历史文件里还有
// 几百条可疑记录。后台只呈现拦截，翻旧账不该把废纸翻出来。
func ModerationBlockedOnly(groups []ModerationRecordGroup) []ModerationRecordGroup {
	out := make([]ModerationRecordGroup, 0, len(groups))
	for _, g := range groups {
		if g.Blocked {
			out = append(out, g)
		}
	}
	return out
}
