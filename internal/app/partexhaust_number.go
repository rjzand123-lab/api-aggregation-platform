// 口径统计用到的两个数值工具（2026-12-06 从 partexhaust_count.go 拆出）。
//
// ## 为什么单独成文件
//
// 把「落库」改成「Go 侧读改写」后（原因见 partexhaust_count.go 的
// flushPartExhaustDivergence），计数链路多了一个可单测的纯函数内核。
// 这两个函数是**纯算术、零依赖**，与「计数怎么攒、怎么落库」是两件事：
//
//	partexhaust_count.go   计数怎么累加、怎么落库、怎么对外展示
//	本文件                 settings 里那个字符串怎么变成安全的 int64
//
// 拆开之后脏值场景（'' / 'abc' / '-5'）可以在不碰数据库的情况下逐条钉住 ——
// 而这条链路的失败形态恰恰是「SQL 报错 → 计数卡在内存 → 每轮重试」，
// 靠实库才能发现就太晚了。
package app

// addClampNonNeg 累加并钳到 >= 0（累加逻辑的纯函数内核，便于单测脏值）
//
// ## 为什么需要钳负
//
// parseLooseInt64 对 "-5" 这类脏值会解析出负数。若不钳，累加结果可能变成
// 负数，而「分歧次数」是计数语义，负数没有任何意义，只会让后台显示 -3。
// 钳到 0 的方向是「少报」而不是「多报」—— 少报会让需求方保守，多报会让
// 他们基于虚高数据做切换决策，后者更危险。
//
// ## 溢出
//
// 用 int64 累加，每分钟一次、每次是一个分钟内的调用次数，现实中不可能
// 接近 9.2e18。不做溢出保护：加了反而要解释「溢出时怎么办」这个
// 永远不会发生的问题，且 Go 的 int64 加法本身就是定义良好的回绕。
func addClampNonNeg(cur, add int64) int64 {
	if add < 0 {
		add = 0
	}
	sum := cur + add
	if sum < 0 {
		return 0
	}
	return sum
}

// parseLooseInt64 宽松解析整数（settings 里是字符串，脏值按 0）
//
// 不复用 SettingInt：那个函数在遇到非数字时返回**调用方给的默认值**，
// 而这里默认值 0 与「真的解析出 0」无法区分。统计场景只需要一个不会
// panic 的数字，非数字一律当 0 最符合预期。
func parseLooseInt64(s string) int64 {
	var n int64
	neg := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if i == 0 && c == '-' {
			neg = true
			continue
		}
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int64(c-'0')
	}
	if neg {
		n = -n
	}
	return n
}
