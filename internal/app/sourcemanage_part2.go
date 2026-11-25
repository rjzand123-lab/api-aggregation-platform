// 本文件由 sourcemanage.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

// SaveUserSource 保存用户自有源（新增或更新）
//
// 实现分三段，各自独立成文件（原函数 209 行，超 50 行硬上限）：
//  1. normalizeSaveSource —— 协议白名单 / SSRF 防护 / 限流码 / JSON 序列化 / 别名校验
//  2. saveSourceUpdate    —— 更新已有源（含归属校验，防 IDOR）
//  3. saveSourceInsert    —— 新增源（user_id 写 NULL 而非 0）
func (a *App) SaveUserSource(in SaveSourceInput) SaveSourceResult {
	n, errMsg := normalizeSaveSource(in)
	if errMsg != "" {
		return SaveSourceResult{Err: errMsg}
	}
	if in.ID > 0 {
		return a.saveSourceUpdate(in, n)
	}
	return a.saveSourceInsert(in, n)
}
