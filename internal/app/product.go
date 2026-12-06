// 商品的业务层：读写、库存扣减与归还。
//
// ## 一句话概括这个文件的约束
//
// 库存的每一次变化都必须是一条**带条件的 UPDATE**，影响行数是唯一判据。
// 绝不允许「先 SELECT stock 判断够不够，再 UPDATE 减一」——两个并发请求
// 会同时读到 stock=1 并都判定「够」，于是卖出去两份。
// 这是电商最经典的超卖 bug，而它只在并发下出现，测试环境几乎复现不了。
//
// ## 为什么扣减与归还要放在 app 包而不是 httpsrv
//
// 下单流程（payorder.go）与超时归还（productexpire.go）都要动库存，
// 它们不在同一个 HTTP 请求里。把 SQL 放在处理器里，等于让定时任务去
// 复制一份库存逻辑——两份 SQL 迟早会分叉。
package app

import "errors"

// 商品类型（kind）。三个值决定付款后怎么发货，见 docs/商品系统设计.md。
const (
	// ProductKindTier 档位包：发额度包 + 提升用户等级
	ProductKindTier = "tier"
	// ProductKindQuota 额度包：只发额度包，不改等级
	ProductKindQuota = "quota"
	// ProductKindTopup 充值：余额加 price_fen/100 元
	ProductKindTopup = "topup"
)

// 商品相关的业务错误
//
// 与支付域同样的处理方式（见 payorder_model.go 的 PayUserError）：
// 这些文案是写给用户看的固定句子，处理器可以原样回显；
// 其余错误（SQL 失败等）一律折叠成通用提示。
var (
	// ErrProductSoldOut 库存不足（扣减影响 0 行）
	ErrProductSoldOut = errors.New("该商品已售罄")
	// ErrProductGone 商品不存在或已下架
	ErrProductGone = errors.New("商品不存在或已下架")
	// ErrProductBad 入参不合法
	ErrProductBad = errors.New("商品参数不合法")
)

// Product 一个商品
//
// 金额一律用**分**（int），与支付平台口径一致；前端展示时自行除 100。
// 混用浮点元会让「0.1 元 × 3」这类计算出现 0.30000000000000004。
//
// ## 为什么直接打 json tag（而不是在处理器里逐字段转 map）
//
// 商品有 12 个字段，管理端列表是「原样下发」——没有脱敏、没有重命名、
// 没有派生值。逐字段转 map 会写 12 行纯搬运代码，且每加一个字段都要改
// 两处（结构体 + 转 map），漏改的表现是「后端有、前端永远看不到」。
//
// 唯一需要加工的派生字段是 sold_out，它只在**用户端**下发，
// 所以在 userproducts.go 里单独拼 map，而不是污染这里的结构体。
//
// 注意：json tag 一旦上线就是对外契约，改名等于破坏前端。
type Product struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	PriceFen int    `json:"price_fen"`
	TierMask int    `json:"tier_mask"`
	// TokenLimit 用 int64：额度包可以给到百亿 token，int 在 32 位平台会溢出
	//
	// 分项商品（TokensHit/Miss/Out 非全 0）下它是三项之和的**镜像**，
	// 由 ProductSave 落库前统一算出，见 product_parts.go 的 mirrorTokenLimit。
	// 保留这一列是因为展示与旧口径（按量对比、封顶、约合原始 token）
	// 都要一个标量，而三项在那些场景里没有意义。
	TokenLimit int64 `json:"token_limit"`
	// —— 分项额度（2026-12-06）——
	//
	// 三项全 0 = 历史商品：发货仍只写单列 token_limit，扣减走旧口径，
	// 与改造前逐字一致（见 migrate_products_parts.go 为什么不能回填）。
	//
	// 三项非全 0 = 分项商品：发货把三项原样写进额度包批次，
	// 由 usergrant.HasParts 判为分项包后按三项独立扣减。
	TokensHit  int64  `json:"tokens_hit"`
	TokensMiss int64  `json:"tokens_miss"`
	TokensOut  int64  `json:"tokens_out"`
	ExpireDays int    `json:"expire_days"`
	Stock      int    `json:"stock"`
	Sold       int    `json:"sold"`
	Enabled    int    `json:"enabled"`
	Sort       int    `json:"sort"`
	Remark     string `json:"remark"`
}

// productColumns 商品查询的列清单（读与写必须共用，避免两处漂移）
//
// 三列分项额度必须在这里：列表、用户端、发货回查都走同一个常量，
// 漏一列的表现是「后台填了分项额度，发货仍是历史包」，且不报任何错。
const productColumns = "id, name, kind, price_fen, tier_mask, token_limit, " +
	"tokens_hit, tokens_miss, tokens_out, " +
	"expire_days, stock, sold, enabled, sort, remark"

// productFromRow 一行 map → Product
func productFromRow(row map[string]any) Product {
	return Product{
		ID:       intOf(row, "id"),
		Name:     strOf(row, "name"),
		Kind:     strOf(row, "kind"),
		PriceFen: intOf(row, "price_fen"),
		TierMask: intOf(row, "tier_mask"),
		// token_limit 是 bigint：走 int64 通道，避免大额度包被 int 截断
		TokenLimit: int64Of(row, "token_limit"),
		// 分项三列同样是 bigint；列缺失（迁移未跑）时 int64Of 返回 0，
		// 商品自动落进「历史商品」分支——出错方向是沿用旧口径，
		// 而不是发出一份三项全无额度的包。
		TokensHit:  int64Of(row, "tokens_hit"),
		TokensMiss: int64Of(row, "tokens_miss"),
		TokensOut:  int64Of(row, "tokens_out"),
		ExpireDays: intOf(row, "expire_days"),
		Stock:      intOf(row, "stock"),
		Sold:       intOf(row, "sold"),
		Enabled:    intOf(row, "enabled"),
		Sort:       intOf(row, "sort"),
		Remark:     strOf(row, "remark"),
	}
}

// int64Of 从行里取 int64（bigint 列专用）
//
// 不复用 intOf：token_limit 可以达到百亿级，用 int 中转在 32 位平台会溢出。
func int64Of(m map[string]any, key string) int64 {
	if v, ok := toInt64Any(m[key]); ok {
		return v
	}
	return 0
}

// ProductsList 管理端列表：全部商品，按 sort 倒序
//
// 不返回分页：商品是「货架」，量级是个位数到几十个，分页只会让管理员
// 多点一次。真到几百个再谈分页。
func (a *App) ProductsList() ([]Product, error) {
	if a == nil || a.DB == nil {
		return nil, nil
	}
	rows, err := a.DB.Query(
		"SELECT " + productColumns + " FROM products ORDER BY sort DESC, id DESC")
	if err != nil {
		return nil, err
	}
	out := make([]Product, 0, len(rows))
	for _, row := range rows {
		out = append(out, productFromRow(row))
	}
	return out, nil
}

// ProductsPublic 用户端列表：只取上架商品，**包含 stock=0 的**
//
// 为什么必须包含库存为 0 的：用户端要显示「已售罄」并置灰按钮。
// 过滤掉它们，页面上就是「这个商品消失了」，用户以为是自己看错了，
// 而不是「卖完了」——这两种反馈对购买决策的影响完全不同。
func (a *App) ProductsPublic() ([]Product, error) {
	if a == nil || a.DB == nil {
		return nil, nil
	}
	rows, err := a.DB.Query(
		"SELECT " + productColumns + " FROM products WHERE enabled = 1 ORDER BY sort DESC, id DESC")
	if err != nil {
		return nil, err
	}
	out := make([]Product, 0, len(rows))
	for _, row := range rows {
		out = append(out, productFromRow(row))
	}
	return out, nil
}

// ProductByID 按 id 取商品（不存在返回 nil, nil）
func (a *App) ProductByID(id int) (*Product, error) {
	if a == nil || a.DB == nil || id <= 0 {
		return nil, nil
	}
	row, err := a.DB.QueryRow(
		"SELECT "+productColumns+" FROM products WHERE id = ? LIMIT 1", id)
	if err != nil || row == nil {
		return nil, nil
	}
	p := productFromRow(row)
	return &p, nil
}
