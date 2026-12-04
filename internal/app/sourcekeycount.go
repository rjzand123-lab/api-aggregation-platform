// 上游密钥计数（从 logging_part3.go 拆出）。
//
// 拆分理由：logging_part3.go 装的是「计费」职责，而本文件是「上游账号
// 健康度统计」——它不碰钱、不碰用户，只更新 source_keys 的计数器。
// 两者混在一个文件里，既让文件逼近 200 行目标线，也让「改计费」和
// 「改账号统计」互相干扰。
package app

// sourceKeyCount 更新上游密钥计数
//
// 各分支的计数口径不同，这是刻意的（见下面每条注释）：这个计数器
// 同时驱动「密钥降级判定」（consecutive_fail 攒够就跳过该密钥），
// 所以哪些失败该累计、哪些不该，直接决定好密钥会不会被误杀。
func (a *App) sourceKeyCount(keyID int, success bool, http int) {
	switch {
	case success:
		a.DB.Exec(`UPDATE source_keys SET success_count = success_count + 1,
			request_count = request_count + 1, consecutive_fail = 0, last_used = NOW() WHERE id = ?`, keyID)
	case http == 429:
		// 限流：只计请求数，不累计失败/降级
		a.DB.Exec("UPDATE source_keys SET request_count = request_count + 1, last_used = NOW() WHERE id = ?", keyID)
	case http == 502:
		// 2026-11-30：502 绝大多数是「客户端断开 / 流末尾取消」这类网络类失败，
		// 不代表密钥本身失效。若照常累加 consecutive_fail，攒满 3 次就会把
		// 一把好好的密钥标成「已降级」跳过——表现就是账号被自动换掉。
		// 这里只计 fail_count，不参与降级判定；密钥真失效会由 401/403 分支处理。
		a.DB.Exec("UPDATE source_keys SET fail_count = fail_count + 1, request_count = request_count + 1, last_used = NOW() WHERE id = ?", keyID)
	case http == 400 || http == 404 || http == 413 || http == 422 || (http >= 200 && http < 300):
		// 客户端/内容类错误：只计数不累计连续失败
		a.DB.Exec(`UPDATE source_keys SET fail_count = fail_count + 1,
			request_count = request_count + 1, last_used = NOW() WHERE id = ?`, keyID)
	default:
		a.DB.Exec(`UPDATE source_keys SET fail_count = fail_count + 1,
			request_count = request_count + 1, consecutive_fail = consecutive_fail + 1,
			last_used = NOW() WHERE id = ?`, keyID)
	}
}
