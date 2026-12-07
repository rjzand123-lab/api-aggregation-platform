// 通用字符串工具（跨包共享的唯一实现）。
//
// 为什么单独成文件：这些函数原先在 app 与 httpsrv 里各有一份同语义实现
// （app 的 truncateString/truncateRunes/truncRunes/sourceTestClip/traeTestClip、
// httpsrv 的 truncRunes/truncateStr），共 8 份。同一逻辑写两遍以上时改一处
// 漏一处——例如「截断是否补省略号」这条差异就曾让两个调用点输出不同文案。
//
// 与 numberutil.go 分开：那边是数值处理（解析/取大取小/定点格式化），
// 这边是文本处理，职责不同，混在一起会让「改数字格式」和「改截断规则」
// 的人互相干扰。
package app

// TruncRunes 按字符（rune）截断到 max 个字符，不加省略号
//
// 必须按 rune 而不是字节：中文备注按字节截断会把最后一个汉字切成半个，
// 落库时被 MySQL 拒或变成一串问号。varchar(n) 在 utf8mb4 下按字符计，
// 所以这里也按字符截。
func TruncRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

// TruncRunesEllipsis 同 TruncRunes，但截断时补一个省略号
//
// 与 TruncRunes 分开而不是加布尔参数：调用点要么明确要省略号
// （给人看的错误摘要），要么明确不要（落库字段），加开关反而让调用点更难读。
func TruncRunesEllipsis(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// OrDefault 空字符串回退到默认值
//
// 原先 app（orDefault，1 处）与 httpsrv（defaultStr，14 处）各一份，逻辑逐字相同。
func OrDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
