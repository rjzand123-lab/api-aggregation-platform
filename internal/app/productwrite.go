// 商品的写入：新建 / 编辑 / 删除。
//
// 与库存操作（productstock.go）分开的理由：写商品是「管理员改货架」，
// 动库存是「订单在占用或归还」，两者的并发风险与失败后果完全不同——
// 前者错了顶多填错价格，后者错了直接超卖。混在一个文件里会让
// 「改个备注」的改动与「扣库存」的 SQL 出现在同一段 diff 里，审查时看不清。
package app

import "strings"

// productNameMax 商品名上限（数据库 varchar(100)，按字符而非字节收窄）
const productNameMax = 100

// productRemarkMax 备注上限（varchar(200)）
const productRemarkMax = 200

// productTokenMax 单个额度包的 token 上限
//
// 1000 亿：比任何真实套餐都大一个量级，同时挡住「手滑多打几个零」
// 变成天文数字。token_limit 是 bigint，不设上限不会报错，只会默默生效。
const productTokenMax int64 = 100_000_000_000

// productStockMax 新建商品的初始库存上限
//
// 与补货路径（httpsrv/adminproducts.go 的 product_restock，单次 ≤100000）
// 同一口径：同一个字段两个入口标准不一致，等于从「新建」绕过补货的上限。
const productStockMax = 100000

// ProductSave 新建或更新商品，返回商品 id
//
// p.ID == 0 为新建，否则更新。**更新时不改 stock**：
// 库存只有三个入口（下单扣减 / 超时归还 / 补货按钮），让编辑表单也能
// 直接覆盖 stock，等于给库存开了第四个写入口——管理员改一次备注就可能
// 把正在占用中的库存抹平，而账面上看不出是谁动的。
func (a *App) ProductSave(p Product) (int, error) {
	if a == nil || a.DB == nil {
		return 0, ErrProductBad
	}
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" || len([]rune(p.Name)) > productNameMax {
		return 0, ErrProductBad
	}
	if !productKindValid(p.Kind) {
		return 0, ErrProductBad
	}
	// 价格用商品专用的校验：下限 0.01 元（允许建测试包），上限与充值共用。
	//
	// 曾经这里复用 ValidatePayAmount（下限 1 元），后果是「想建一个 0.01 元
	// 的测试包验证支付链路」做不到，只能真金白银付 1 元去测。
	// 平台侧实测 1 分能下单，所以下限由我方运营口径决定——商品价与
	// 自助充值分开，因为前者只有管理员能设，后者任何用户都能触发。
	if err := ValidateProductPrice(p.PriceFen); err != nil {
		return 0, err
	}
	if p.TokenLimit < 0 || p.TokenLimit > productTokenMax {
		return 0, ErrProductBad
	}
	// 分项额度（2026-12-06）：先校验三项，再把三项之和镜像进 token_limit。
	// 顺序不能反——镜像后的 token_limit 已经过不了「单项越界」的判据，
	// 先镜像会让一条错误输入被改写成看起来合规的数字。
	if err := validateProductParts(p); err != nil {
		return 0, err
	}
	p.mirrorTokenLimit()
	// 有效期上限 10 年：与卡密兑换的 redeemExpireDaysToUnitDays 同一口径，
	// 同一件事（赠送有效期）在两种入口有不同上限，用户会觉得规则在乱变
	if p.ExpireDays < 0 || p.ExpireDays > 3650 {
		return 0, ErrProductBad
	}
	// 档位掩码按 8 位收窄：tinyint 无符号，但档位体系只有 4 档（0..3）
	if p.TierMask < 0 || p.TierMask > 255 {
		return 0, ErrProductBad
	}
	if p.Sort < -1000000 || p.Sort > 1000000 {
		return 0, ErrProductBad
	}
	p.Remark = TruncRunes(strings.TrimSpace(p.Remark), productRemarkMax)
	// Enabled 的三态语义（-1 = 本次不指定）：
	//
	//	-1  不指定 → 新建按「上架」，更新则保留库里的原值
	//	 0  下架
	//	 1  上架
	//
	// 为什么需要 -1 而不是「缺省 1」：编辑弹窗只提交它管的字段（名字、价格、
	// 档位…），**不含 enabled**——上下架是列表页的独立按钮。若缺省按 1 处理，
	// 管理员编辑一个已下架商品的备注，商品就会被悄悄重新上架，
	// 而界面上什么都没提示。这类「保存顺手改了别的字段」是最难排查的一类 bug。
	if p.Enabled < 0 {
		p.Enabled = -1
	} else if p.Enabled != 0 {
		p.Enabled = 1
	}

	if p.ID <= 0 {
		if p.Enabled < 0 {
			p.Enabled = 1 // 新建：不指定就是上架，否则「保存了却看不见」
		}
		return a.insertProduct(p)
	}
	return a.updateProduct(p)
}

// insertProduct 新建（库存只在此时写入）
//
// 初始库存范围 0~100000：上限与补货路径（httpsrv 的 product_restock，
// 单次 ≤100000）同口径——同一字段两个入口标准不一致，等于从新建绕过上限。
// 负值仍夹 0（历史行为），超上限拒绝而不是静默夹紧：管理员填了 100 万
// 却存成 10 万，账面对不上。
func (a *App) insertProduct(p Product) (int, error) {
	if p.Stock < 0 {
		p.Stock = 0
	}
	if p.Stock > productStockMax {
		return 0, ErrProductBad
	}
	// 显式列名 + 位置参数：这里**不能**改用 productColumns（那是查询列清单，
	// 含 id/sold 等不可写列），所以三列分项额度必须在这里再写一遍。
	// 漏写的表现是「后台填了分项额度，发货仍是历史包」，且没有任何报错。
	_, lastID, err := a.DB.Exec(
		`INSERT INTO products (name, kind, price_fen, tier_mask, token_limit,
		 tokens_hit, tokens_miss, tokens_out,
		 expire_days, stock, sold, enabled, sort, remark)
		 VALUES (?,?,?,?,?,?,?,?,?,?,0,?,?,?)`,
		p.Name, p.Kind, p.PriceFen, p.TierMask, p.TokenLimit,
		p.TokensHit, p.TokensMiss, p.TokensOut,
		p.ExpireDays, p.Stock, p.Enabled, p.Sort, p.Remark)
	if err != nil {
		return 0, err
	}
	return int(lastID), nil
}

// updateProduct 更新（不含 stock / sold）
//
// enabled 为 -1 时先把库里的原值读出来填上：多一次 SELECT 换来
// 「编辑不会顺手改上下架状态」这条保证，管理端保存的频率下这点开销无所谓。
func (a *App) updateProduct(p Product) (int, error) {
	if p.Enabled < 0 {
		old, err := a.ProductByID(p.ID)
		if err != nil {
			return 0, err
		}
		if old == nil {
			return 0, ErrProductGone
		}
		p.Enabled = old.Enabled
	}
	affected, _, err := a.DB.Exec(
		`UPDATE products SET name=?, kind=?, price_fen=?, tier_mask=?, token_limit=?,
		 tokens_hit=?, tokens_miss=?, tokens_out=?,
		 expire_days=?, enabled=?, sort=?, remark=? WHERE id=?`,
		p.Name, p.Kind, p.PriceFen, p.TierMask, p.TokenLimit,
		p.TokensHit, p.TokensMiss, p.TokensOut,
		p.ExpireDays, p.Enabled, p.Sort, p.Remark, p.ID)
	if err != nil {
		return 0, err
	}
	if affected == 0 {
		// 影响 0 行有两种可能：商品不存在，或字段值一个都没变。
		// 后者是合法的「无改动保存」，不能报错——管理员点两次保存不该失败。
		if exists, _ := a.ProductByID(p.ID); exists == nil {
			return 0, ErrProductGone
		}
	}
	return p.ID, nil
}

// ProductDelete 删除商品（硬删除）
//
// 为什么允许删掉仍有未支付订单引用的商品：订单表里存的是**下单时的价格
// 快照**（pay_orders.amount），付款入账只认那个数字，不回头读商品。
// 唯一的副作用是「超时归还」找不到行（影响 0 行，静默跳过）——
// 库存本来也随商品一起消失了，不需要归还。
func (a *App) ProductDelete(productID int) error {
	if a == nil || a.DB == nil || productID <= 0 {
		return ErrProductGone
	}
	affected, _, err := a.DB.Exec("DELETE FROM products WHERE id = ?", productID)
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrProductGone
	}
	return nil
}
