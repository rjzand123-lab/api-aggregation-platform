// 幂等自动迁移：只做「新增表 / 新增列 / 新增索引」。
//
// 为什么现在才有（2026-11-23）：原先 Go 侧只有 schemacheck 启动自检，
// 理由是「PHP 侧 common/migrate.php 是权威，Go 复制 DDL 风险大于收益」。
// 但 PHP 已全部删除（见知识库「PHP 已全部删除」），新功能（源刷新时刻、
// 赠送额度分批记账等）确实需要新列，再让管理员手工执行 SQL 既容易漏也不可复现。
//
// 严格边界（绝不越界）：
//   - 只做**新增**：CREATE TABLE IF NOT EXISTS / ADD COLUMN（先查 information_schema 判断）
//   - 从不 DROP / MODIFY / RENAME / 改类型，因此不可能破坏既有数据
//   - 列名、表名全部来自本文件的常量表（无任何外部输入），可安全内联进 DDL
//   - 单条失败仅告警（log）不阻断启动：缺列时由 schemacheck / 运行时降级兜底，
//     比「因为一个列加不上整个服务起不来」安全得多
//   - 成功后写一条 settings 标记，之后启动只做一次版本比对（不重复查 information_schema）
package app

import (
	"hash/fnv"
	"strconv"
)

// migrateMarkKey settings 键：已完成迁移的标记值（版本号 + 清单指纹）
const migrateMarkKey = "schema_migration_version"

// currentSchemaVersion 本代码期望的迁移版本
//
// 每新增一条迁移就把这里 +1，并在 schemaMigrations 末尾追加同版本项。
// 版本号单调递增，只前进不回退。
// 2026-11-24：新增 user_extra_grants（用户额外额度表）+ usage_daily / usage_daily_model
// （日用量汇总，清理明细后图表与排行仍完整）
// 2026-11-24 追加：usage_daily_model 补 prompt/completion/cached 三列
// （趋势图悬停要按「用户×模型」展示 token 量）
// 2026-11-25 追加：新增 user_extra_grant_batches（额外额度**按批次**记账，
// 取代 user_id 唯一键的 user_extra_grants；老数据由 GrantBatchMigrateExtra 搬迁，
// 该搬迁函数与老表建表语句已于 2026-11-27 一并移除，详见 migrate_part2.go）
// 2026-11-26 追加：request_logs.is_admin_test（管理端单行测试标记）
// 2026-11-26 追加：client_keys.tier_locked（密钥档位锁定开关，默认不锁=跟随用户权限）
// 2026-11-26 追加：users.relay_protocols（用户可创建的反代渠道白名单）
// 2026-11-26 追加：api_sources.credits_pkg_show / credits_pkg_hide_used
// （反代账号行额度包显示开关）
// 2026-11-27 追加：新增 balance_audit_logs（资金审计账本，只记资金事件、
// 永不自动清理；见 auditschema.go）
// 2026-11-27 追加：users.is_contributor（贡献者标记，等级压缩为四级后
// 「特权」不再占等级位）；等级数据迁移见 migrate_levels.go
// 2026-11-27 追加：relay_account_state.checkin_failures（签到连续失败次数，
// 决定指数退避步长——固定 30 分钟会错过上游早放开的窗口）
// 2026-11-29 追加：client_keys.trim_accept（密钥级超长处置）与
// client_keys.rpm_limit（密钥级每分钟上限），见 migrate_keyprefs.go
// 2026-12-03 追加：user_extra_grant_batches.kind（额度包区分赠送/付费，
// 付费包才提升限速），见 migrate_grantkind.go
// 2026-12-03 追加：新增 products（可购买的商品，库存靠行锁扣减、
// 超时未付自动归还），见 migrate_products.go
// 2026-12-03 追加：pay_orders.pay_amount（平台实付=订单+附加费），见 migrate_payamount.go
// 2026-12-04 追加：pay_orders.pay_url 500→2048（支付宝完整收银台 URL 实测 1100+ 字符），
// 见 migrate_payurl.go
// 2026-12-05 追加：新增 user_tier_plans（档位月卡：只授予档位、不带 token 量，
// 与额度包是两条独立通道；过期当场回落，无需降级任务），见 migrate_tierplans.go
// 2026-12-05 追加：client_keys.grant_exhaust_action（额度包用尽后停或扣余额，
// 方案 A），见 migrate_keyprefs.go。
// 2026-12-07 追加：source_key_owners 补 idx_status（SweepRevokedContribKeys 每分钟
// 按 status=1 扫描，缺索引全表扫，见 migrate_contrib_index.go）。
// 2026-12-07 追加：user_extra_grant_batches 输出防护六列（pause_state /
// pause_at / pause_reason / pause_base_out / suspicious / suspicious_at），
// 见 migrate_grant_pause.go —— 输出占本份额度 0.6% 标可疑、1% 自动暂停。
// 2026-12-11 追加：source_keys.shared（共享号标记：接码平台的临时号优先
// 烧掉，再消耗固定账号），见 migrate_sourcekey_shared.go。
// 2026-12-11 追加：登录 IP 与请求 IP（users.last_login_ip / prev_login_ip /
// last_login_at、request_logs.client_ip / client_ip_direct /
// client_ip_forwarded），见 migrate_loginip.go。
// 2026-12-07 追加：新增 pay_refunds（退款申请单，人工审核 + 全程留痕；
// 报表「已退款金额」由它统计，不再恒 0）与 user_extra_grant_batches.order_no
// （退款按订单号反查额度批次，见 migrate_refunds.go / refund_batch.go）。
//
// 这一条最初**漏了 bump 版本号**（提交 aaa0431 只加了迁移项），后果是
// 2026120501 已于 17:57 写进 settings → 新二进制启动时 RunMigrations
// 首行比对相等便 return → 列永远建不出来，用户端密钥列表
// （/api/user?route=keys）整页 500「查询失败」，而 migrate 日志里
// 一条报错都没有（因为根本没执行）。现在标记值改成「版本号 + 清单指纹」
// （见下方 migrationMark），指纹随迁移项自动变化，
// 人忘记 bump 也不会再漏；版本号仍要维护，它是人可读的迁移进度。
// 2026-12-13 追加：邀请机制（users.inviter_id / invite_code、invite_rebates、
// invite_grants），见 migrate_invite.go。
const currentSchemaVersion = 2026121301

// migrationMark 迁移标记值 = 版本号 + 迁移清单指纹。
//
// 为什么不能只比版本号（2026-12-05 线上事故）：版本号靠「新增一条迁移就
// 手工 +1」维护，而这一步没有任何机制兜底。方案 A 那次提交加了
// client_keys.grant_exhaust_action 的迁移项却没动常量，于是 DB 里的
// 2026120501 与常量相等 → 首行比对命中 → 整轮迁移被静默跳过 → 列不存在 →
// 用户端密钥列表 500，且日志里没有任何 migrate 报错可供排查（因为根本
// 没执行）。指纹覆盖清单内容，新增/删除条目都会自动改变标记，忘记 bump
// 版本号也能自愈；版本号仍然维护，它是人可读的迁移进度。
//
// 只取「表.列」「表.索引」「表名」而不取 DDL 全文：DDL 变化只在列不存在时
// 才有意义，而列已存在时迁移本就跳过，纳入指纹只会制造无谓的重复扫库。
func migrationMark(cols []schemaColumn, indexes []schemaIndex, tables []string) string {
	h := fnv.New64a()
	for _, sql := range tables {
		h.Write([]byte(tableNameOfCreate(sql) + "|"))
	}
	for _, c := range cols {
		h.Write([]byte(c.Table + "." + c.Column + "|"))
	}
	for _, i := range indexes {
		h.Write([]byte(i.Table + "." + i.Name + "|"))
	}
	return Itoa(currentSchemaVersion) + ":" + strconv.FormatUint(h.Sum64(), 16)
}

// schemaColumn 一条「确保某列存在」的迁移
type schemaColumn struct {
	Table string
	// Column 列名
	Column string
	// DDL 该列的完整定义（ADD COLUMN 之后的部分）
	DDL string
	// Why 缺该列会影响什么（告警日志里说明用）
	Why string
}

// schemaIndex 一条「确保某索引存在」的迁移
type schemaIndex struct {
	Table  string
	Name   string
	SQL    string // CREATE INDEX ...（不含 IF NOT EXISTS，MySQL 不支持，由代码先查）
	Why    string
	Unique bool
}

// schemaMigrationsCore 核心列清单见 migrate_corecols.go：清单是数据，
// 版本标记 / 指纹 / 执行逻辑留在本文件与 migrate_part3.go，两者分开维护。
// 新增一条迁移后不需要改本文件的结构，但要记得把 currentSchemaVersion +1
// （指纹会兜住忘记 bump 的情况，版本号仍要人读得到进度）。
