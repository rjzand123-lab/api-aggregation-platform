// 内容块的写路径（后台保存）。读路径在 contentblock.go。
//
// 写操作的顺序是硬性的：先写 DB，成功后才失效缓存。
// 反过来（先删缓存再写 DB）会在写库失败时留下「缓存已空 + 库里还是旧值」，
// 表现为管理员点了保存、页面却回到旧内容，且没有任何报错。
package app

import (
	"errors"
	"strings"
)

// ContentSave 新建或更新一个内容块
//
// 返回保存后的内容块（含新的 version）。调用方据此回显。
func (a *App) ContentSave(key, title, body, format, updatedBy string) (*ContentBlock, error) {
	// 先按原样校验，再归一化。
	//
	// 顺序不能反（2026-12-06 被测试抓到）：若先 TrimSpace 再校验，
	// "page:x " 会被静默修成 "page:x" 并保存成功——管理员以为存的是带空格
	// 的键，实际存的是另一个键，读的时候按原字符串去查就永远查不到。
	// 校验的语义是「这个输入合不合法」，不是「能不能改成合法的」。
	if key != strings.TrimSpace(key) {
		return nil, errors.New("内容键首尾不能有空白字符")
	}
	if key == "" {
		return nil, errors.New("内容键不能为空")
	}
	if len(key) > 64 {
		return nil, errors.New("内容键不能超过 64 字符")
	}
	// 键名白名单式校验：只允许小写字母、数字、下划线、冒号、斜杠、点、连字符。
	// 内容键会拼进 Redis key（content:<key>），任意字符会让键结构不可控，
	// 也让「按前缀批量失效」失效。
	if !contentKeyValid(key) {
		return nil, errors.New("内容键只能包含字母、数字与 _ : / . -")
	}
	if !ContentFormatAllowed(format) {
		return nil, errors.New("内容格式只能是 html 或 text")
	}
	// 形态校验：挡住「明显不是一个页面」的正文。
	// 2026-12-06 的事故就是一条 body="b" 的测试写入把首页钉死的，
	// 光靠「管理员不会乱填」不成立——测试接口、脚本、手滑都能写进来。
	if err := validateContentBody(key, body, format); err != nil {
		return nil, err
	}
	if a.DB == nil {
		return nil, errors.New("数据库未就绪")
	}
	// 按字符而不是字节截断。
	//
	// title 列是 varchar(200)，MySQL 5.7 的 utf8mb4 按**字符**计长，
	// 而 Go 的 len() 是字节。中文一个字 3 字节，用 title[:200] 截断
	// 会把某个汉字劈成半个，产生乱码（"特殊字符兼容"的典型翻车点）。
	if r := []rune(title); len(r) > 200 {
		title = string(r[:200])
	}
	if updatedBy == "" {
		updatedBy = "admin"
	}

	_, _, err := a.DB.Exec(
		"INSERT INTO content_blocks (ckey, title, body, format, enabled, version, updated_by) "+
			"VALUES (?, ?, ?, ?, 1, 1, ?) "+
			"ON DUPLICATE KEY UPDATE title = VALUES(title), body = VALUES(body), "+
			"format = VALUES(format), updated_by = VALUES(updated_by), "+
			"version = version + 1",
		key, title, body, format, updatedBy)
	if err != nil {
		return nil, err
	}
	// DB 成功后才失效缓存
	a.ContentInvalidate(key)
	return a.ContentGetAny(key)
}

// ContentSetEnabled 上架/下架一个内容块
//
// 下架的含义是「回退到文件里的版本」，不是删除：
// 文件始终是兜底，这样即使内容被下架或数据库丢了这一条，
// 页面也不会变成空白。
func (a *App) ContentSetEnabled(key string, enabled bool) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return errors.New("内容键不能为空")
	}
	if a.DB == nil {
		return errors.New("数据库未就绪")
	}
	v := 0
	if enabled {
		v = 1
	}
	_, _, err := a.DB.Exec(
		"UPDATE content_blocks SET enabled = ? WHERE ckey = ?", v, key)
	if err != nil {
		return err
	}
	a.ContentInvalidate(key)
	return nil
}

// ContentDelete 删除一个内容块（同样回退到文件版本）
func (a *App) ContentDelete(key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return errors.New("内容键不能为空")
	}
	if a.DB == nil {
		return errors.New("数据库未就绪")
	}
	if _, _, err := a.DB.Exec("DELETE FROM content_blocks WHERE ckey = ?", key); err != nil {
		return err
	}
	a.ContentInvalidate(key)
	return nil
}

// contentKeyValid 内容键字符合法性
//
// 白名单而不是黑名单：键名会拼进 Redis key 并出现在 URL 参数里，
// 允许任意字符意味着要同时考虑 Redis 键注入、URL 编码、日志伪造
// 三种问题，白名单一次解决。
func contentKeyValid(key string) bool {
	if key == "" {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		switch {
		case c >= 'a' && c <= 'z':
		case c >= '0' && c <= '9':
		case c == '_' || c == ':' || c == '/' || c == '.' || c == '-':
		default:
			return false
		}
	}
	return true
}
