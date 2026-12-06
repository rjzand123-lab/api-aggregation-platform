// 把现有 HTML 文件一次性导入内容库（2026-12-06）。
//
// ## 为什么需要「一次性导入」
//
// 改造前所有文案都在文件里。切换后读路径是「库优先、文件兜底」，
// 若不导入，管理员在后台看到的是一片空白，无从改起；
// 而手工逐页复制 39 个文件不现实，也必然漏页。
//
// ## 为什么导入是幂等的、且不覆盖已有内容
//
// 导入跑在启动时（或管理员点「同步文件」时）。若每次都覆盖，
// 管理员改过的文案会在下次重启时被文件里的旧版冲掉——
// 这是最伤人的一种数据丢失，用户会认为「后台改了没用」。
// 因此规则是：**只补库里没有的键，已存在的一律不动**。
package app

import (
	"log"
	"os"
	"path/filepath"
	"strings"
)

// ContentImportFromFiles 把站点根下的 HTML 文件导入内容库
//
// 返回新增条数。已存在的键跳过（见文件头注释）。
func (a *App) ContentImportFromFiles(root string) int {
	if a.DB == nil || root == "" {
		return 0
	}
	added := 0
	// 只扫这些目录：其余目录要么是工程源码（internal/common 等），
	// 要么是内部文档（docs/wiki），都不是对外页面。
	dirs := []string{".", "user", "yqapi"}
	for _, d := range dirs {
		dir := filepath.Join(root, d)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".html") {
				continue
			}
			// 后台目录名是可变配置（改目录名即换路径），这里按实际目录名处理
			rel := e.Name()
			if d != "." {
				rel = d + "/" + e.Name()
			}
			body, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				continue
			}
			if a.contentImportOne(rel, string(body)) {
				added++
			}
		}
	}
	if added > 0 {
		log.Printf("内容库：从文件导入 %d 个页面", added)
	}
	return added
}

// contentImportOne 导入单个页面；已存在返回 false
//
// 用 INSERT IGNORE 而不是先查后插：先查后插在并发（多个实例同时启动）
// 下会重复插入，虽然 uk_ckey 唯一索引能兜住，但会白跑一次写。
// INSERT IGNORE 把「已存在」交给数据库判断，语义就是我们要的「只补缺」。
func (a *App) contentImportOne(relPath, body string) bool {
	key := "page:" + relPath
	if !contentKeyValid(key) {
		return false
	}
	title := contentTitleFromPath(relPath)
	affected, _, err := a.DB.Exec(
		"INSERT IGNORE INTO content_blocks (ckey, title, body, format, enabled, version, updated_by) "+
			"VALUES (?, ?, ?, ?, 1, 1, 'import')",
		key, title, body, ContentFormatHTML)
	if err != nil {
		return false
	}
	if affected > 0 {
		a.ContentInvalidate(key)
		return true
	}
	return false
}

// contentTitleFromPath 由路径推导标题（后台列表显示用）
//
// 只是给人看的标签，不是页面标题——真实标题在 HTML 的 <title> 里，
// 由管理员在后台改正文时自行维护。这里给个可辨识的名字即可。
func contentTitleFromPath(relPath string) string {
	name := strings.TrimSuffix(relPath, ".html")
	if name == "index" {
		return "首页"
	}
	return name
}
