// 维护子命令 probe-input：实测某源的输入上限。
//
// 从 maintenance.go 拆出（那边已 165 行，再塞实现会挤到 240 死线）。
// 只被 runMaintenance 的 "probe-input" 分支调用。
package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"aiapigo/internal/app"
)

// defaultProbeLadder 默认的填充字节阶梯
//
// 按中文 3 字节/字、约 1 token/字折算，这一串对应约 4.5 万 → 120 万 token。
// 阶梯在字节维度给，因为填充文本就是按字节堆的；真实 token 以每步上游
// 回报的 prompt_tokens 为准（打印出来）。
var defaultProbeLadder = []int{
	150000, 300000, 450000, 600000, 750000, 900000,
	1200000, 1500000, 1800000, 2400000, 3000000, 3600000,
}

// runProbeInput 执行输入上限实测
//
// 参数：源ID[,模型名][,起始字节]
func runProbeInput(root, value string) {
	parts := strings.Split(value, ",")
	if len(parts) == 0 || strings.TrimSpace(parts[0]) == "" {
		fmt.Fprintln(os.Stderr, "probe-input: 用法 probe-input -value <源ID[,模型名][,起始字节]>")
		os.Exit(2)
	}
	sid, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil || sid <= 0 {
		fmt.Fprintln(os.Stderr, "probe-input: 源ID 必须是正整数")
		os.Exit(2)
	}
	model := ""
	if len(parts) > 1 {
		model = strings.TrimSpace(parts[1])
	}
	ladder := defaultProbeLadder
	if len(parts) > 2 {
		if start, err := strconv.Atoi(strings.TrimSpace(parts[2])); err == nil && start > 0 {
			ladder = ladderFrom(start)
		}
	}

	a, err := app.New(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "probe-input: 初始化失败:", err)
		os.Exit(1)
	}
	if a.DB == nil {
		fmt.Fprintln(os.Stderr, "probe-input: 数据库不可用")
		os.Exit(1)
	}
	steps := a.MeasureInputCeiling(sid, model, ladder)
	if len(steps) == 0 {
		fmt.Println("没有执行任何步骤")
		return
	}
	fmt.Println("字节数        实测token   HTTP  结果")
	maxOK := 0
	for _, s := range steps {
		verdict := "接住"
		if !s.OK {
			verdict = "失败：" + s.Note
		} else if s.PromptTokens > maxOK {
			maxOK = s.PromptTokens
		}
		fmt.Printf("%-13d %-11d %-6d %s\n", s.Bytes, s.PromptTokens, s.HTTP, verdict)
	}
	fmt.Printf("\n最大成功输入：%d token\n", maxOK)
}

// ladderFrom 从起始字节开始按 1.5 倍递增，最多 12 级
func ladderFrom(start int) []int {
	out := make([]int, 0, 12)
	cur := start
	for i := 0; i < 12; i++ {
		out = append(out, cur)
		cur = cur * 3 / 2
	}
	return out
}
