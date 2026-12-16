// 包额度标定相关的三条迁移（v2 → v3 → v4）。
//
// 从 migrate_part3.go 抽出（那边加 v4 后到 247 行，超 240 死线）。
// 拆分依据是职责：本文件只回答「商品的 token_limit 该按哪版基准重算」，
// 其它迁移（等级、量纲、结构）留在原文件。
//
// ## 三条迁移的先后顺序不能乱
//
//	v2  0.1518 → 0.1644（成色 93/6/1 → 92/7/1）
//	v3  0.1644 → 0.20561（峰价修正为官方八折；包倍率改为 R=0.8×C/1.8）
//	v4  四档倍率定稿为 0.400 / 0.410 / 0.466 / 0.477（利润优先 + 保本）
//
// 每一条都**覆盖**上一条的结果，所以顺序反了会让旧迁移把新结果改回去。
// 三条都是幂等 + settings 标记，重跑无害。
//
// ## 为什么 v3/v4 必须读 remark
//
// 货架上有全峰版与均衡版两版包，基准不同（0.20561 vs 0.15416/0.17879）。
// 只按档位取基准会把均衡版算少 25%，而且是静默的——商品卡上的数字变了，
// 没有任何日志说明原因。
package app

import "log"

// migratePlanBaseUnits 依次执行包额度标定的三条迁移
//
// 调用点在 RunMigrations 里，紧跟额度量纲换算之后：那个迁移改
// 「额度是什么量纲」，这三条改「同一售价给多少量」，顺序反了会让重算
// 基于旧量纲。
func (a *App) migratePlanBaseUnits() {
	// v2：成色 93/6/1 → 92/7/1，基准 0.1518 → 0.1644。
	if ran, n, err := a.MigratePlanBaseUnitV2(); err != nil {
		log.Printf("migrate: 包额度重算失败（下次启动重试）: %v", err)
	} else if ran {
		log.Printf("migrate: 包额度已按新基准价重算（92/7/1 成色），共调整 %d 个商品", n)
	}
	// v3：峰价修正为官方八折，基准 0.1644 → 0.20561，包倍率同时改定。
	// 按 remark 区分全峰/均衡两版基准（v2 不区分，均衡版只能由 v3 算对）。
	if ran, n, err := a.MigratePlanBaseUnitV3(); err != nil {
		log.Printf("migrate: 包额度按官方八折重算失败（下次启动重试）: %v", err)
	} else if ran {
		log.Printf("migrate: 包额度已按官方八折基准重算，共调整 %d 个商品", n)
	}
	// v4：四档倍率按「利润优先」定稿，全量重算但跳过已相等的行。
	if ran, n, err := a.MigratePlanBaseUnitV4(); err != nil {
		log.Printf("migrate: 四档包额度定稿重算失败（下次启动重试）: %v", err)
	} else if ran {
		log.Printf("migrate: 四档包额度已按最终倍率重算，共调整 %d 个商品", n)
	}
	// v5：2026-12-16 新口径（95% 命中 / 0.6% 输出，按官方原价加权 0.17400，
	// 四档倍率 0.6900/0.8050/0.8625/0.9200，包=同价按量×1.15）。
	// 必须在 v4 之后：它覆盖 v4 的结果，且要用 v4 已定稿的档位倍率之外的新值。
	if ran, n, err := a.MigratePlanBaseUnitV5(); err != nil {
		log.Printf("migrate: 新口径包额度重算失败（下次启动重试）: %v", err)
	} else if ran {
		log.Printf("migrate: 包额度已按新口径（95%%命中/0.6%%输出）重算，共调整 %d 个商品", n)
	}
	// 谷价版预设商品补全（幂等）：先跑完 v2/v3/v4/v5，货架 token 与当前参数
	// 对齐后，谷价版按同一套参数从全峰版克隆额度。
	if ran, n, err := a.MigrateValleyProducts(); err != nil {
		log.Printf("migrate: 谷价版预设商品补全失败（下次启动重试）: %v", err)
	} else if ran {
		log.Printf("migrate: 已补全谷价版预设商品，新增 %d 个", n)
	}
}
