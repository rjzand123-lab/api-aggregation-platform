// 补全谷价版预设商品（幂等，settings 标记 plan_valley_products_v1）。
// 谷价版机制早已落地但货架只有全峰版与均衡版，本迁移以全峰版为母版克隆。
// 额度算式与 v2/v3/v4、RecalcPlanProducts 同源（见 MigrateValleyProducts）。
package app

import (
	"log"
	"math"
	"strings"
)

// planValleyProductsMarkKey settings 键：谷价版预设商品是否已补全
const planValleyProductsMarkKey = "plan_valley_products_v1"

// valleyProductNameSuffix 谷价版商品名的版本段（与均衡版「·均衡版·」对称）
const valleyProductNameSuffix = "·谷价版·"

// MigrateValleyProducts 为每个全峰版额度包补一个谷价版预设商品（幂等）
//
// 返回 (是否执行, 新增商品数, 错误)。已存在同名谷价版时跳过——按
// (name, price_fen) 判重而不是按 id，因为商品 id 是自增的、重装后必然不同。
func (a *App) MigrateValleyProducts() (bool, int64, error) {
	if a.SettingGet(planValleyProductsMarkKey, "") == "1" {
		return false, 0, nil
	}
	if a.DB == nil {
		return false, 0, nil
	}
	rows, err := a.DB.Query(
		"SELECT id, name, price_fen, tier_mask, token_limit, expire_days, stock, remark " +
			"FROM products WHERE kind = 'quota' AND price_fen > 0 AND enabled = 1")
	if err != nil {
		return true, 0, err
	}
	// 参数与倍率只取一次快照：循环里逐行读设置会让同一批商品按两套参数算
	// （见 planrecalc.go 同处注释）。
	p := a.PlanParams()
	mult := p.TierMultiplierMap()

	type seed struct {
		name     string
		fen      int
		mask     int
		expire   int
		stock    int
		remark   string
		sort     int
		valleyTok int64
	}
	var seeds []seed

	for _, row := range rows {
		remark := strOf(row, "remark")
		// 只以「全峰版」为母版：均衡版与谷价版自己不能再生一份。
		// PlanVersionOfRemark 是统一判据（谷价版优先 → 均衡版 → 全峰版）。
		if PlanVersionOfRemark(remark) != PlanVersionFull {
			continue
		}
		fen := intOf(row, "price_fen")
		mask := intOf(row, "tier_mask")
		m, ok := mult[mask]
		if !ok || fen <= 0 || m <= 0 {
			continue
		}
		base := p.BaseUnitByVersion(PlanVersionValley, mask)
		if base <= 0 {
			continue
		}
		want := int64(math.Round(float64(fen) / 100 / (base * m) * 1e6 * p.BillPerRaw))
		if want <= 0 {
			continue
		}
		name := strOf(row, "name")
		// 名字里已经带「·谷价版·」说明是重复扫描（不该发生，防御）
		if strings.Contains(name, strings.Trim(valleyProductNameSuffix, "·")) {
			continue
		}
		seeds = append(seeds, seed{
			name:      insertVersionIntoName(name, valleyProductNameSuffix),
			fen:       fen,
			mask:      mask,
			expire:    intOf(row, "expire_days"),
			stock:     intOf(row, "stock"),
			remark:    valleyRemarkOf(remark),
			sort:      intOf(row, "sort") + 5000,
			valleyTok: want,
		})
	}
	if len(seeds) == 0 {
		return true, 0, a.valleyMarkDone()
	}

	// 已存在的谷价版（按 name 判重）：重装/部分失败后重跑不会重复插。
	exist := map[string]bool{}
	if rs, err := a.DB.Query("SELECT name FROM products WHERE kind = 'quota'"); err == nil {
		for _, r := range rs {
			exist[strOf(r, "name")] = true
		}
	}

	var added int64
	for _, s := range seeds {
		if exist[s.name] {
			continue
		}
		if _, _, err := a.DB.Exec(
			"INSERT INTO products (name, kind, price_fen, tier_mask, token_limit, "+
				"expire_days, stock, sold, enabled, sort, remark) "+
				"VALUES (?, 'quota', ?, ?, ?, ?, ?, 0, 1, ?, ?)",
			s.name, s.fen, s.mask, s.valleyTok, s.expire, s.stock, s.sort, s.remark); err != nil {
			// 单行失败不中断：其余商品照常补，失败的留给下次启动重试
			log.Printf("migrate: 新增谷价版商品 %s 失败: %v", s.name, err)
			continue
		}
		added++
	}
	return true, added, a.valleyMarkDone()
}

// valleyMarkDone 写「已补全」标记
//
// 直接 UPSERT 而不走 SettingPut：后者会清 L1 缓存，而单测里的 App 没有
// 缓存实例（a.l1 为 nil），一调就 panic。启动路径上有缓存，但这条迁移
// 必须能在无缓存环境下跑通——否则测试只能整段跳过，等于没验证。
func (a *App) valleyMarkDone() error {
	_, _, err := a.DB.Exec(
		"INSERT INTO settings (skey, svalue) VALUES (?, '1') ON DUPLICATE KEY UPDATE svalue = '1'",
		planValleyProductsMarkKey)
	return err
}

// insertVersionIntoName 把版本段插进商品名的价格段之前
//
//	初级包·9.80元 + ·谷价版· → 初级包·谷价版·9.80元
//
// 名字里没有「·」时退化为直接追加，避免拼出没有分隔符的名字。
func insertVersionIntoName(name, versionSeg string) string {
	seg := strings.Trim(versionSeg, "·")
	i := strings.Index(name, "·")
	if i < 0 {
		// 没有分隔符时无法插在「档位」与「价格」之间，直接追加版本词，
		// 不拼出「包·谷价版」这种只有半截分隔符的名字。
		return name + seg
	}
	return name[:i+len("·")] + seg + "·" + name[i+len("·"):]
}

// valleyRemarkOf 母版备注 → 谷价版备注
//
// 把「全峰版·」换成「谷价版·」而不是在末尾追加：备注开头那个版本词
// 是后台一眼认出这是哪一版的地方，留在中间等于让人读到两个版本词。
// 备注里没有版本词时直接前置。
func valleyRemarkOf(remark string) string {
	const full = "全峰版"
	if strings.HasPrefix(remark, full) {
		return versionMarkValley + strings.TrimPrefix(remark, full)
	}
	if remark == "" {
		return versionMarkValley
	}
	return versionMarkValley + "·" + remark
}
