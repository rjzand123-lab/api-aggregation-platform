// 把内容库里的页面正文同步成磁盘文件的当前版本（sync-content 以文件为准覆盖正文）。
package app

import (
	"fmt"
	"os"
	"path/filepath"
)

// ContentSyncResult 一次同步的结果
type ContentSyncResult struct {
	Updated int      // 正文被更新
	Same    int      // 与文件一致，未动
	Skipped []string // 跳过（文件不存在 / 写库失败）
}

// ContentSyncFromFiles 以文件为准，覆盖库里对应键的正文
//
// 只处理库里**已存在**的 page: 键：库里没有的页由 import-content 负责，
// 本命令不擅自新增（新增需要判断「这页该不该进库」）。
func (a *App) ContentSyncFromFiles(root string) (ContentSyncResult, error) {
	var res ContentSyncResult
	if a.DB == nil || root == "" {
		return res, fmt.Errorf("数据库或站点根目录不可用")
	}
	list, err := a.ContentList()
	if err != nil {
		return res, err
	}
	for _, cb := range list {
		rel, ok := contentPageRelPath(cb.Key)
		if !ok {
			continue // 非 page: 键（如 home_faq）由管理员维护，不参与文件同步
		}
		body, err := os.ReadFile(filepath.Join(root, filepath.Clean("/"+rel)))
		if err != nil {
			res.Skipped = append(res.Skipped, cb.Key+"（文件不存在）")
			continue
		}
		if string(body) == cb.Body {
			res.Same++
			continue
		}
		if err := a.contentOverwriteBody(cb.Key, string(body)); err != nil {
			res.Skipped = append(res.Skipped, cb.Key+"（"+err.Error()+"）")
			continue
		}
		res.Updated++
	}
	return res, nil
}

// contentOverwriteBody 覆盖正文并失效缓存
//
// 与 ContentSave 的区别：不做形态校验、不改 title/format。
// 文件是可信来源（它就在磁盘上、进过 git review），不需要再校验一遍。
func (a *App) contentOverwriteBody(key, body string) error {
	_, _, err := a.DB.Exec(
		"UPDATE content_blocks SET body = ?, version = version + 1, "+
			"updated_by = 'sync-file' WHERE ckey = ?", body, key)
	if err != nil {
		return err
	}
	a.ContentInvalidate(key)
	return nil
}

// contentPageRelPath 内容键 → 相对文件路径；非 page: 键返回 false
func contentPageRelPath(key string) (string, bool) {
	const prefix = "page:"
	if len(key) <= len(prefix) || key[:len(prefix)] != prefix {
		return "", false
	}
	return key[len(prefix):], true
}
