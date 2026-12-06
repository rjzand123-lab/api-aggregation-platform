// 把内容库里的页面正文同步成磁盘文件的当前版本（2026-12-06）。
//
// ## 为什么需要它
//
// 内容块按整页存 HTML，导入却是 INSERT IGNORE（只补缺不覆盖）——这是对的，
// 否则重启会把管理员改过的文案冲掉。但它也意味着：**文件改了，库里那份
// 永远不会自动更新**。
//
// 实测后果（2026-12-06）：38 条里 28 条与文件不一致，其中 3 条缺 script，
// 线上页面能打开但对应区块静默不工作。改完页面只跑 bump-asset-version.sh
// 是不够的，还必须把库同步一遍。
//
// ## 与 import 的分工
//
//   import-content  只补缺，永不覆盖（首次灌数据用）
//   sync-content    以文件为准覆盖正文（改完页面后用）
//
// 两者是互补的，不能合并成一个：合并后要么丢了「不覆盖管理员文案」的
// 保证，要么丢了「能追上文件改动」的能力。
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
		"UPDATE content_blocks SET body = ?, version = version + 1, " +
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
