// 内容块的缓存编解码与错误判定（contentblock.go 按职责拆分出来）。
//
// 为什么单独一个文件：contentblock.go 已到 220 行，超过 200 目标线。
// 拆分依据是职责而不是行数——这里做的是「对象 ⇄ 缓存字节」的转换，
// 与「读哪层缓存、什么时候失效」是两件事，可以独立测试。
package app

import (
	"encoding/json"

	"aiapigo/internal/mydb"
)

// contentEncode 内容块 → 缓存字节
//
// 用 JSON 而不是自定义分隔符：正文里必然含换行、引号、HTML 标签，
// 任何自定义分隔符都会在某个真实文案上撞车。JSON 转义由标准库负责，
// 这是「特殊字符兼容」最省心的做法。
func contentEncode(cb *ContentBlock) string {
	if cb == nil {
		return ""
	}
	b, err := json.Marshal(cb)
	if err != nil {
		// 结构体全是基础类型，Marshal 不会失败；真失败了返回空串，
		// 调用方把空串当未命中，回源 DB——比 panic 或写坏缓存安全。
		return ""
	}
	return string(b)
}

// contentDecode 缓存字节 → 内容块；解不出来返回 nil（视为未命中）
//
// 为什么不返回 error：缓存里出现无法解析的内容只有两种可能——
// 旧格式残留、或别处误写了这个键。两种情况都该当作「缓存没有」，
// 直接回源 DB 自愈，不需要把错误抛给调用方。
func contentDecode(raw string) *ContentBlock {
	if raw == "" {
		return nil
	}
	var cb ContentBlock
	if err := json.Unmarshal([]byte(raw), &cb); err != nil {
		return nil
	}
	if cb.Key == "" {
		// 键为空说明不是本模块写入的内容，避免把脏数据当成有效缓存
		return nil
	}
	return &cb
}

// isNoRows 判定「查不到行」
//
// 为什么要单独包一层：mydb 的 ErrNoRows 是包级错误，而调用方只关心
// 「是没有这条数据，还是数据库真出错了」。这两者对运维的意义完全不同：
// 前者正常（内容还没导入），后者要报警。
func isNoRows(err error) bool {
	return err == mydb.ErrNoRows
}
