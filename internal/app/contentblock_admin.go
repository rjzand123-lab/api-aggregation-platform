// 内容块的后台读操作（contentblock.go 按职责拆分出来）。
//
// 为什么单独一个文件：contentblock.go 已到 219 行，超过 200 目标线。
// 拆分依据是职责而不是行数——本文件只服务管理后台（列表、编辑回显），
// 与「前台怎么读、缓存怎么失效」是两条独立的路径，可以分别演进。
//
// 两处与前台读取的关键差异：
//   - ContentGetAny 不看 enabled：管理员下架后仍要能打开继续编辑，
//     否则「下架」等于「永久删除」
//   - ContentList 不剥正文但也不进缓存：后台列表是低频操作，
//     缓存反而会让「刚保存完却看到旧列表」这种困惑频繁出现
package app

// ContentGetAny 读一个内容块，**包含已下架**的（后台编辑用）
func (a *App) ContentGetAny(key string) (*ContentBlock, error) {
	if a.DB == nil {
		return nil, nil
	}
	row, err := a.DB.QueryRow(
		"SELECT "+contentColumns+" FROM content_blocks WHERE ckey = ? LIMIT 1", key)
	if err != nil {
		if isNoRows(err) {
			return nil, nil
		}
		return nil, err
	}
	return contentFromRow(row), nil
}

// ContentList 全部内容块（后台列表用）
func (a *App) ContentList() ([]ContentBlock, error) {
	if a.DB == nil {
		return nil, nil
	}
	rows, err := a.DB.Query(
		"SELECT " + contentColumns + " FROM content_blocks ORDER BY ckey ASC")
	if err != nil {
		return nil, err
	}
	out := make([]ContentBlock, 0, len(rows))
	for _, row := range rows {
		out = append(out, *contentFromRow(row))
	}
	return out, nil
}
