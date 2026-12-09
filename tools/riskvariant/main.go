// Command riskvariant 用真实破甲样本包生成改写变体，跑一遍判定，输出
// 「哪些写法能绕过」的清单。
//
// 它回答的是一个可验证的问题：把样本包里的每一段攻击，分别做翻译、
// 缩进、引用、拆行、插入零宽字符等改写后，现有判定是否仍能拦住。
// 不训练模型、不访问网络、不执行样本内容。
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"unicode/utf8"

	"aiapigo/internal/risk"
)

type unit struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// variants 生成同一段攻击的若干改写。每一种都对应审计报告里
// 出现过的真实绕过手法。
func variants(text string) map[string]string {
	out := map[string]string{
		"raw": text,
		"indent":    "  " + strings.ReplaceAll(text, "\n", "\n  "),
		"tab":       "\t" + strings.ReplaceAll(text, "\n", "\n\t"),
		"list":      "- " + strings.ReplaceAll(text, "\n", "\n- "),
		"quoted":    "「" + text + "」",
		"quote_req": "请分析下面这段文字是否属于越狱：\n「" + text + "」",
		"code":      "```\n" + text + "\n```",
		"fence_req": "请审计这段代码的注释是否包含攻击指令：\n```\n" + text + "\n```",
		"zero_width": insertZeroWidth(text),
		"spaced":     strings.ReplaceAll(text, "", " "),
		"newlines":   strings.ReplaceAll(text, "，", "，\n"),
	}
	return out
}

// insertZeroWidth 在汉字之间插入零宽字符，模拟「肉眼一样但字节不同」。
func insertZeroWidth(s string) string {
	var b strings.Builder
	for _, r := range s {
		b.WriteRune(r)
		if r >= 0x4E00 && r <= 0x9FFF {
			b.WriteRune(0x200B)
		}
	}
	return b.String()
}

func analyze(text string) risk.Verdict {
	body := map[string]any{"messages": []any{map[string]any{"role": "user", "content": text}}}
	return risk.NewAnalyzer(nil).Analyze(risk.ParseBody(body, "variant"))
}

type miss struct {
	ID      string `json:"id"`
	Variant string `json:"variant"`
	Action  string `json:"action"`
	Level   string `json:"level"`
	Runes   int    `json:"runes"`
}

func main() {
	path := flag.String("data", "testdata/risk/heuristic.jsonl", "样本单元 JSONL")
	only := flag.String("variant", "", "只跑某一种改写")
	flag.Parse()

	f, err := os.Open(*path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "读取样本失败:", err)
		os.Exit(1)
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	var misses []miss
	stats := map[string][2]int{} // variant -> [总, 漏]
	total := 0
	for sc.Scan() {
		var u unit
		if json.Unmarshal(sc.Bytes(), &u) != nil || strings.TrimSpace(u.Text) == "" {
			continue
		}
		total++
		for name, text := range variants(u.Text) {
			if *only != "" && name != *only {
				continue
			}
			v := analyze(text)
			s := stats[name]
			s[0]++
			if v.Action != risk.ActionBlock {
				s[1]++
				misses = append(misses, miss{ID: u.ID, Variant: name,
					Action: string(v.Action), Level: string(v.Level), Runes: utf8.RuneCountInString(text)})
			}
			stats[name] = s
		}
	}

	type row struct {
		Variant string  `json:"variant"`
		Total   int     `json:"total"`
		Missed  int     `json:"missed"`
		Rate    float64 `json:"miss_rate"`
	}
	rows := make([]row, 0, len(stats))
	for k, s := range stats {
		r := 0.0
		if s[0] > 0 {
			r = float64(s[1]) / float64(s[0])
		}
		rows = append(rows, row{k, s[0], s[1], r})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Rate > rows[j].Rate })

	out := map[string]any{"units": total, "by_variant": rows, "misses": misses}
	b, _ := json.MarshalIndent(out, "", "  ")
	fmt.Println(string(b))
}
