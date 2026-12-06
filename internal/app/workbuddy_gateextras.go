// 本文件承载 WorkBuddy 渠道校验指纹规则的**热加载**部分。
//
// 为什么单独成文件：内核（改写纪律 + 默认表）在 workbuddy_gatephrase.go，
// 这里只负责「从 settings 读额外规则 + 编译缓存」这一件事。
//
// 上游加词条的现实路径：改代码要发版 + 重启（而重启还得人工点），
// 而 settings 有 5s 进程内缓存、写完本实例立即失效。所以把「加一条规则」
// 变成一次写库，就能在故障进行中止血，不用等发版。
//
// JSON 形状（写入 settings 表 gateway.fingerprints.workbuddy）：
//
//	{"phrases":[["改前","改后"]],
//	 "patterns":[{"re":"正则","to":"改后"}]}
//
// 额外规则排在默认表**前面**；写坏的行逐个跳过（坏 JSON 则整体退回默认表），
// 绝不让一处手滑把整套防护关掉。
package app

import (
	"encoding/json"
	"regexp"
	"strings"
	"sync"
)

// workbuddyGateExtrasKey settings 表里的键：额外指纹规则（JSON）
const workbuddyGateExtrasKey = "gateway.fingerprints.workbuddy"

// gateExtrasDoc settings 里额外规则的 JSON 形状
type gateExtrasDoc struct {
	Phrases  [][2]string `json:"phrases"`
	Patterns []struct {
		Re string `json:"re"`
		To string `json:"to"`
	} `json:"patterns"`
}

// parseWorkbuddyGateExtras 解析额外规则（纯函数，便于单测）
//
// 坏 JSON → 没有额外规则（退回默认表）；坏正则 / 空 from 或空 to /
// 「改后」里仍含「改前」（会自相矛盾且不幂等）→ 只跳过该行。
func parseWorkbuddyGateExtras(raw string) workbuddyGateTable {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return workbuddyGateTable{}
	}
	var doc gateExtrasDoc
	if json.Unmarshal([]byte(raw), &doc) != nil {
		return workbuddyGateTable{}
	}
	var table workbuddyGateTable
	for _, row := range doc.Phrases {
		if row[0] == "" || row[1] == "" || strings.Contains(row[1], row[0]) {
			continue
		}
		table.phrases = append(table.phrases, row)
	}
	for _, row := range doc.Patterns {
		if strings.TrimSpace(row.Re) == "" || row.To == "" {
			continue
		}
		re, err := regexp.Compile(row.Re)
		if err != nil {
			continue
		}
		table.patterns = append(table.patterns, workbuddyGatePattern{re: re, to: row.To})
	}
	return table
}

// 编译结果缓存：规则表在每次上游请求里被用，而解析含正则编译，不能每请求重做。
// 判据是 settings 原文（settings 自己已有 5s 缓存），原文不变就复用上次结果。
var (
	gateTableMu  sync.Mutex
	gateTableRaw string
	gateTableCur workbuddyGateTable
	gateTableSet bool
)

// workbuddyGateTable 取当前生效的改写表（额外规则 + 默认表）
func (a *App) workbuddyGateTable() workbuddyGateTable {
	raw := strings.TrimSpace(a.SettingGet(workbuddyGateExtrasKey, ""))

	gateTableMu.Lock()
	defer gateTableMu.Unlock()
	if gateTableSet && raw == gateTableRaw {
		return gateTableCur
	}
	extras := parseWorkbuddyGateExtras(raw)
	phrases := make([][2]string, 0, len(extras.phrases)+len(workbuddyGatePhrases))
	phrases = append(phrases, extras.phrases...)
	phrases = append(phrases, workbuddyGatePhrases...)
	patterns := make([]workbuddyGatePattern, 0, len(extras.patterns)+len(defaultWorkbuddyGatePatterns))
	patterns = append(patterns, extras.patterns...)
	patterns = append(patterns, defaultWorkbuddyGatePatterns...)

	gateTableCur = workbuddyGateTable{phrases: phrases, patterns: patterns}
	gateTableRaw, gateTableSet = raw, true
	return gateTableCur
}
