// 页面内容块：把「可编辑的文案」从 HTML 文件搬进数据库（2026-12-06）。
//
// ## 为什么
//
// 改造前，首页 FAQ、价格说明、文档正文、条款、隐私政策等全部硬编码在
// 39 个 .html 文件的正文里。改一句话要：改文件 → 重新部署 → 手动递增
// 引用处的 ?v= 才能让浏览器拿到新版。管理员在后台改不了任何文案。
//
// ## 分层（这条不能含糊）
//
// 只有「内容层」进库，「骨架层」留在文件：
//   - 骨架层：HTML 结构、CSS、JS、SVG 图标、导航 —— 是可执行代码，
//     进库既没法 code review 也没法 git 回滚，一律留文件
//   - 内容层：正文、FAQ、条款、价格口径、错误码解释 —— 本文件管的范围
//   - 实时层：价格、余额、可用模型 —— 后端实时计算，不进本表
//
// ## 缓存的定位（用户明确要求）
//
// **MySQL 是唯一真源，Redis 只做减负层。** Redis 随时可能被 FLUSHALL、
// 换实例、内存淘汰；丢了必须能回源重建，绝不能出现「清一次缓存 = 文案丢失」。
//
// 读路径：进程内 L1 → Redis → DB（命中后逐层回填）
// 写路径：写 DB → 删 Redis → 删 L1（本实例立即生效，其它实例下一次读即生效）
//
// ## 空结果绝不缓存
//
// 与 knowledge 卡「能力缓存读写」记录的是同一类坑：缓存未命中时若把
// 「没有内容」也写进缓存，一次「恰好此时内容还没导入」的读会把空值
// 钉死一整个 TTL，管理员在后台改完也看不到效果。因此 miss 直接回源，
// 不写任何负缓存。
package app

import (
	"log"
	"strings"
)

// ContentBlock 一个页面内容块
type ContentBlock struct {
	Key     string `json:"key"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	Format  string `json:"format"` // html / text / markdown
	Enabled int    `json:"enabled"`
	Version int    `json:"version"` // 每次保存自增，前端可据此判脏
	Updated string `json:"updated_at"`
}

// contentColumns 查询列清单（读写共用，避免两处漂移）
const contentColumns = "ckey, title, body, format, enabled, version, updated_at"

// 内容格式白名单
const (
	ContentFormatHTML = "html"
	ContentFormatText = "text"
)

// ContentGet 读一个内容块；不存在返回 (nil, nil)
//
// 三态明确：命中返回内容、不存在返回 nil、出错返回 error。
// 调用方必须区分「没有这条内容」（回退到文件）与「读取出错」（也回退，
// 但应记日志）——两者对用户的呈现可以相同，对运维的意义完全不同。
func (a *App) ContentGet(key string) (*ContentBlock, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, nil
	}
	cacheKey := "content:" + key

	// L1
	if a.l1 != nil {
		if v, ok := a.l1.get(cacheKey); ok {
			if cb, ok := v.(*ContentBlock); ok && cb != nil {
				return cb, nil
			}
		}
	}

	// Redis（DB 为空时 Redis 也没有意义，直接跳过避免无谓连接）
	if a.Redis != nil && a.DB != nil {
		// 先确认缓存属于当前这个 Redis 实例（见 contentblock_epoch.go）。
		// 实例被换掉或从旧 RDB 恢复时，里面的内容可能是陈旧的，
		// 这一步会让整批缓存作废、自动回源重建。
		a.contentEpochCheck()
		if raw, err := a.Redis.Get(cacheKey); err == nil && raw != "" {
			if cb := contentDecode(raw); cb != nil {
				a.contentCacheL1(cacheKey, cb)
				return cb, nil
			}
		}
	}

	if a.DB == nil {
		return nil, nil
	}
	row, err := a.DB.QueryRow(
		"SELECT "+contentColumns+" FROM content_blocks WHERE ckey = ? AND enabled = 1 LIMIT 1", key)
	if err != nil {
		// ErrNoRows 是「没有这条内容」，不是错误
		if isNoRows(err) {
			return nil, nil
		}
		return nil, err
	}
	cb := contentFromRow(row)
	// 命中后逐层回填。永久缓存用 SET（不带 EX），不能给 SetEX 传 -1——
	// Redis 会把负数 TTL 当成非法参数直接报错，缓存永远写不进去。
	if a.Redis != nil {
		a.contentRedisSet(cacheKey, contentEncode(cb))
	}
	a.contentCacheL1(cacheKey, cb)
	return cb, nil
}

// contentCacheL1 写进程内缓存
func (a *App) contentCacheL1(cacheKey string, cb *ContentBlock) {
	if a.l1 == nil {
		return
	}
	a.l1.set(cacheKey, cb, contentL1TTL)
}

// ContentInvalidate 失效一个内容块的两层缓存
//
// 写操作与「导入/重建」都走这里，保证只有一处失效逻辑，
// 不会出现「改了 DB 忘了删 Redis」这种最难排查的不一致。
//
// ## 语义澄清（2026-12-06，用户提问后补）
//
// 内容缓存**不是**「永不更新」，而是「不设过期时间 + 每次修改立即失效」：
//
//	首次访问 → 查库 → 写缓存
//	管理员改 → 立刻删缓存 → 下次访问查库拿最新的 → 再写缓存
//	此后一直用这份缓存，直到下一次修改
//
// 所以正确性完全押在「这次 DEL 必须成功」上。过期时间以前还能兜住
// 「删失败」的情况（最多 1 小时后自愈），现在没有这个兜底了。
//
// ## 为什么删失败必须留痕并重试
//
// 原实现是 `_, _ = a.Redis.Del(...)`，把错误吞掉。后果是：
// Redis 短暂不可用（连接池耗尽、网络抖动、或连续失败 2 次触发 30 秒熔断）时，
// 删除静默失败，而数据库已经写入新内容——于是旧内容被**永久**读下去，
// 且日志里一条记录都没有，管理员只会看到「后台改了没反应」。
//
// 现在：失败就记日志，并登记一条待补偿的失效键，由调度器在
// Redis 恢复后补删（见 contentinvalidate_retry.go）。
func (a *App) ContentInvalidate(key string) {
	defer a.NotifyCacheChange()
	if key == "" {
		return
	}
	cacheKey := "content:" + key
	// L1 在本进程内，删除不会失败
	if a.l1 != nil {
		a.l1.del(cacheKey)
	}
	if a.Redis == nil {
		return
	}
	if _, err := a.Redis.Del(cacheKey); err != nil {
		// 删不掉就留痕：既记日志，也登记待补删
		log.Printf("内容缓存失效失败（已登记重试）%s：%v", cacheKey, err)
		a.contentInvalidatePending(cacheKey)
	}
}

// contentFromRow 一行 map → ContentBlock
func contentFromRow(row map[string]any) *ContentBlock {
	return &ContentBlock{
		Key:     strOf(row, "ckey"),
		Title:   strOf(row, "title"),
		Body:    strOf(row, "body"),
		Format:  normalizeContentFormat(strOf(row, "format")),
		Enabled: intOf(row, "enabled"),
		Version: intOf(row, "version"),
		Updated: strOf(row, "updated_at"),
	}
}

// normalizeContentFormat 脏值一律按 text
//
// 不返回错误：格式只影响渲染方式，一个拼错的值不该让整块内容消失。
// 兜底选 text 而不是 html，因为 text 会走转义渲染，出错时更安全。
func normalizeContentFormat(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case ContentFormatHTML:
		return ContentFormatHTML
	}
	return ContentFormatText
}
