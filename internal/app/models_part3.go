// 本文件由 models.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

func boolOf2(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case int64:
		return x != 0
	}
	return false
}
