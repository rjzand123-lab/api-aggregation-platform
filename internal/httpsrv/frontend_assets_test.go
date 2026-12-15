// 商品系统前端装配的回归测试（2026-12-03）。
//
// 为什么需要它：这批改动里最容易静默坏掉的是**脚本加载顺序**——
// 所有分片都在顶层立即解构 window.Xxx，晚一步就整块抛 TypeError，
// 而页面上表现成「卡片永远停在加载中…」，从现象完全看不出根因
// （同类故障见 user-wallet-ctx.js 文件头）。用测试把顺序钉死，
// 比靠人读 HTML 可靠。
//
// 注意：断言必须只扫 <script src="…"> 序列，不能直接对整份 HTML 做
// 子串查找——HTML 里的注释同样会出现文件名（例如「最后由
// admin-products.js 主控调度」），子串查找会把注释当成加载顺序。
package httpsrv

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// scriptSrcRe 抓 <script src="/static/js/xxx.js…">
var scriptSrcRe = regexp.MustCompile(`<script\s+src="([^"]+)"`)

// repoRoot 从包目录回溯到仓库根（internal/httpsrv → ../..）
func repoRoot(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs("../..")
	if err != nil {
		t.Fatalf("解析仓库根失败: %v", err)
	}
	return abs
}

// readAsset 读仓库内的前端文件（缺失即失败，避免测了个空壳）
func readAsset(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot(t), rel))
	if err != nil {
		t.Fatalf("读不到 %s: %v", rel, err)
	}
	return string(b)
}

// scriptOrder 返回页面里按出现顺序排列的脚本文件名（去查询串）
func scriptOrder(html string) []string {
	ms := scriptSrcRe.FindAllStringSubmatch(html, -1)
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		p := m[1]
		if i := strings.Index(p, "?"); i >= 0 {
			p = p[:i]
		}
		out = append(out, filepath.Base(p))
	}
	return out
}

// assertOrder 断言 subs 在 order 里按给定顺序出现（不必相邻）
func assertOrder(t *testing.T, html, page string, subs ...string) {
	t.Helper()
	order := scriptOrder(html)
	pos := -1
	for _, want := range subs {
		i := -1
		for j := pos + 1; j < len(order); j++ {
			if order[j] == want {
				i = j
				break
			}
		}
		if i < 0 {
			t.Fatalf("%s 的脚本顺序错误：找不到 %q（实际顺序：%s）",
				page, want, strings.Join(order, " → "))
		}
		pos = i
	}
}

// TestProductsPageScriptOrder 管理端商品页：util → form/list → 主控
func TestProductsPageScriptOrder(t *testing.T) {
	html := readAsset(t, "yqapi/products.html")
	assertOrder(t, html, "products.html",
		"admin-common.js",
		"admin-products-util.js",
		"admin-products-form.js",
		"admin-products-list.js",
		"admin-products.js",
	)
	// 四个分片必须真的存在，否则页面会 404 后整块功能静默消失
	for _, f := range []string{
		"static/js/admin-products-util.js",
		"static/js/admin-products-form.js",
		"static/js/admin-products-list.js",
		"static/js/admin-products.js",
	} {
		if _, err := os.Stat(filepath.Join(repoRoot(t), f)); err != nil {
			t.Fatalf("products.html 引用了不存在的脚本 %s", f)
		}
	}
}

// TestWalletPageScriptOrder 用户端钱包页：WalletCtx 必须最先
//
// 2026-12-04：购买商品已提成独立页面（user/shop.html），
// 钱包页不再加载商品模块，只保留跳转入口。所以这里只钉 WalletCtx 的
// 优先顺序——那是钱包页唯一真正会「晚一步就整块崩」的依赖
// （-checkin/-redeem/-dialogs 会在顶层立即解构它）。
func TestWalletPageScriptOrder(t *testing.T) {
	html := readAsset(t, "user/wallet.html")
	assertOrder(t, html, "wallet.html",
		"user-wallet-ctx.js", // WalletCtx 必须最先
		"user-wallet.js",     // 主控
	)
	// 商品模块不该再出现在钱包页：留在那儿等于同一份逻辑有两个入口，
	// 改一处忘一处就会出现「钱包页能买、商城页买不了」这类不一致。
	if strings.Contains(html, "user-wallet-shop.js") {
		t.Fatal("钱包页不应再加载商品模块（已迁到 user/shop.html）")
	}
	for _, f := range []string{
		"static/js/user-wallet-ctx.js",
		"static/js/user-wallet.js",
	} {
		if _, err := os.Stat(filepath.Join(repoRoot(t), f)); err != nil {
			t.Fatalf("wallet.html 引用了不存在的脚本 %s", f)
		}
	}
}

// TestShopPageScriptOrder 用户端购买页：纯格式化模块先于页面主控
//
// user-shop.js 无副作用、只导出纯函数；user-shop-page.js 在顶层就要读它，
// 顺序反了会整页空白（拿不到 window.UserShop）。
func TestShopPageScriptOrder(t *testing.T) {
	html := readAsset(t, "user/shop.html")
	assertOrder(t, html, "shop.html",
		// WalletCtx 必须最先：user-wallet-shop-pay.js 在**顶层立即解构**它
		// （const { T, money } = window.WalletCtx）。漏了这一步整块 IIFE 当场抛
		// "Cannot destructure property 'T' of 'window.WalletCtx' as it is undefined"
		// → window.WalletShopPay 从未注册 → 点购买完全没反应，且控制台之外无提示。
		// 这是 2026-12-04 真实踩到的坑（购买页初版漏了 wallet-ctx）。
		"user-wallet-ctx.js",
		"user-wallet-shop-pay.js", // 支付弹窗（复用钱包页那一份）
		"user-shop.js",            // 纯格式化模块
		"user-shop-custom.js",     // 自定义金额充值（顶层解构 WalletCtx）
		// 自定义额度包（2026-12-08）：-calc 是纯换算（依赖 plan-pricing.js），
		// 主文件顶层解构 WalletCtx 与 ShopQuota，两者都必须先于 page——
		// page 在渲染额度包 TAB 时会调 UserShopCustomQuota.configure/section。
		// 顺序反了的表现与上面几条一样：整块静默不注册，页面照常显示，
		// 只是「自定义额度包」那一块永远不出现，没人会注意到少了什么。
		"user-shop-custom-quota-calc.js",
		"user-shop-custom-quota.js",
		"user-shop-page.js",       // 页面主控（渲染余额 TAB 时读 UserShopCustom）
	)
	// 自定义额度包的换算依赖 plan-pricing.js 下发的基准与倍率：
	// 早于它加载时 configure() 会拿到未就绪的基准并整块隐藏——
	// 那是**静默降级**，不报错、不提示，表现为「这个功能没做」。
	assertOrder(t, html, "shop.html",
		"plan-pricing-quota.js",
		"plan-pricing.js",
		"user-shop-custom-quota-calc.js",
	)
	// 退款条款链路：规则正文 → 确认弹窗 → 购买处理。
	//
	// 顺序不能反：user-shop-notice.js 在顶层就解构 window.RefundRules.VERSION
	// （拿不到就是 TypeError，整块 ShopNotice 不注册 → 购买直接跳过确认）；
	// user-shop-buy.js 点击时才调 ShopNotice.requireConsent，缺了它同样静默跳过。
	// 两者坏掉都不报错、不弹窗，表现是「买了但没有任何条款提示」——
	// 法律上等于未尽显著提示义务（见 user-shop-notice.js 文件头），
	// 所以必须用断言钉住，不能靠人读 HTML。
	assertOrder(t, html, "shop.html",
		"user-refund-rules.js",
		"user-shop-notice.js",
		"user-shop-buy.js",
	)
	// 顶层解构 WalletCtx 的模块，必须真的排在 wallet-ctx 之后。
	// 用「出现位置」判断而不是 assertOrder 的宽松匹配：assertOrder 只看
	// 相对顺序，漏加载时它仍会通过（文件根本没出现）。
	ctxAt := strings.Index(html, "user-wallet-ctx.js")
	if ctxAt < 0 {
		t.Fatal("shop.html 未加载 user-wallet-ctx.js —— 支付模块会在顶层抛 TypeError")
	}
	payAt := strings.Index(html, "user-wallet-shop-pay.js")
	if payAt >= 0 && payAt < ctxAt {
		t.Fatal("user-wallet-shop-pay.js 排在 user-wallet-ctx.js 之前，会在顶层抛 TypeError")
	}
	for _, f := range []string{
		"static/js/user-shop.js",
		"static/js/user-shop-page.js",
		"static/js/user-shop-custom.js",
		"static/js/user-shop-custom-quota.js",
		"static/js/user-shop-custom-quota-calc.js",
		"static/js/user-wallet-shop-pay.js",
		"static/css/user-shop.css",
		"static/css/user-shop-custom.css",
		"static/css/user-shop-custom-quota.css",
		"static/js/user-refund-rules.js",
		"static/js/user-shop-notice.js",
		"static/css/user-shop-notice.css",
	} {
		if _, err := os.Stat(filepath.Join(repoRoot(t), f)); err != nil {
			t.Fatalf("shop.html 引用了不存在的资源 %s", f)
		}
	}
}

// TestGrantPageScriptOrder 额度包弹窗：util → batches → form → inputs → actions → 主控
func TestGrantPageScriptOrder(t *testing.T) {
	html := readAsset(t, "yqapi/users.html")
	assertOrder(t, html, "users.html",
		"admin-user-grant-util.js",
		"admin-user-grant-batches.js",
		"admin-user-grant-form.js",
		"admin-user-grant-inputs.js",
		"admin-user-grant-actions.js",
		"admin-user-grant.js",
	)
	for _, f := range []string{
		"static/js/admin-user-grant-batches.js",
		"static/js/admin-user-grant-inputs.js",
	} {
		if _, err := os.Stat(filepath.Join(repoRoot(t), f)); err != nil {
			t.Fatalf("users.html 引用了不存在的脚本 %s", f)
		}
	}
}

// TestGrantFormHasKindSelect 额度包类型下拉：默认赠送，值为 gift/paid
//
// 这个下拉是「付费包能不能发出去」的唯一开关，缺了它后端永远吃默认 gift，
// 用户买了额度也拿不到应有的限速。
func TestGrantFormHasKindSelect(t *testing.T) {
	form := readAsset(t, "static/js/admin-user-grant-form.js")
	util := readAsset(t, "static/js/admin-user-grant-util.js")
	// 下拉由 util 的 kindOptions 产出，form 只负责调用
	if !strings.Contains(util, "function kindOptions") {
		t.Fatal("admin-user-grant-util.js 缺少 kindOptions（赠送/付费下拉）")
	}
	if !strings.Contains(util, "'gift'") || !strings.Contains(util, "'paid'") {
		t.Fatal("kindOptions 必须同时提供 gift 与 paid 两个值")
	}
	if !strings.Contains(form, "kindOptions('gift')") {
		t.Fatal("新增表单的默认值必须是 gift（赠送），不是 paid")
	}
	if !strings.Contains(form, "ugrant-add-kind") {
		t.Fatal("新增表单缺少 kind 下拉（id=ugrant-add-kind）")
	}
	// 编辑表单也要能改类型，否则发错了只能收回重发（已用量一起丢）
	if !strings.Contains(form, "ugrant-edit-kind-") {
		t.Fatal("编辑表单缺少 kind 下拉")
	}
	// 动作层必须真的把 kind 提交上去，否则下拉只是个摆设
	actions := readAsset(t, "static/js/admin-user-grant-actions.js")
	if !strings.Contains(actions, "'ugrant-add-kind'") {
		t.Fatal("actions 未读取新增表单的 kind 下拉，提交时不会带 kind")
	}
	if !strings.Contains(actions, "ugrant-edit-kind-") {
		t.Fatal("actions 未读取编辑表单的 kind 下拉")
	}
}

// TestGrantFormHasVersionSelect 额度包版本下拉：高峰/均衡/谷价三选
//
// 这个下拉是「后台能不能发出谷价包」的唯一开关。版本不是数据库列，它是
// 写进批次备注的标记（峰时约束靠备注判定），所以缺了它后台只能发高峰版，
// 谷价包只能靠用户在商店买——而运营最常见的诉求正是「手动补一份谷价额度」。
func TestGrantFormHasVersionSelect(t *testing.T) {
	form := readAsset(t, "static/js/admin-user-grant-form.js")
	util := readAsset(t, "static/js/admin-user-grant-util.js")
	if !strings.Contains(util, "function versionOptions") {
		t.Fatal("admin-user-grant-util.js 缺少 versionOptions（版本下拉）")
	}
	// 三个版本值必须齐全，缺一个就等于该版本发不出去
	for _, v := range []string{"'100'", "'50'", "'0'"} {
		if !strings.Contains(util, v) {
			t.Fatalf("versionOptions 缺少版本值 %s", v)
		}
	}
	if !strings.Contains(util, "高峰版") || !strings.Contains(util, "均衡版") || !strings.Contains(util, "谷价版") {
		t.Fatal("versionOptions 必须给出三个版本的中文名")
	}
	if !strings.Contains(form, "ugrant-add-version") {
		t.Fatal("新增表单缺少版本下拉（id=ugrant-add-version）")
	}
	if !strings.Contains(form, "ugrant-edit-version-") {
		t.Fatal("编辑表单缺少版本下拉（发错版本必须能就地纠正）")
	}
	// 动作层必须真的把版本提交上去，否则下拉只是摆设
	actions := readAsset(t, "static/js/admin-user-grant-actions.js")
	if !strings.Contains(actions, "'ugrant-add-version'") {
		t.Fatal("actions 未读取新增表单的版本下拉，提交时不会带 version")
	}
	if !strings.Contains(actions, "ugrant-edit-version-") {
		t.Fatal("actions 未读取编辑表单的版本下拉")
	}
}

// TestGrantFormAllowsOwnedTiers 档位复选框不得禁用「本来就有」的档位
//
// 额度包是 token 池，勾选表示这份包的额度抵扣哪一档，不是只开放权限。
// 此前把 base_mask 里的档位 disabled，所有用户都勾不了初级，管理员永远
// 发不出初级额度包。
func TestGrantFormAllowsOwnedTiers(t *testing.T) {
	util := readAsset(t, "static/js/admin-user-grant-util.js")
	start := strings.Index(util, "function tierBoxes")
	if start < 0 {
		t.Fatal("admin-user-grant-util.js 缺少 tierBoxes")
	}
	end := strings.Index(util[start:], "\n  }")
	if end < 0 {
		t.Fatal("无法定位 tierBoxes 函数体")
	}
	body := util[start : start+end]
	if strings.Contains(body, "disabled") {
		t.Fatal("tierBoxes 不得禁用本来就有权限的档位（否则无法发放初级额度包）")
	}
	if !strings.Contains(body, "const checked = (curMask & t.bit) !== 0;") {
		t.Fatal("tierBoxes 的勾选态必须只来自 curMask，不能把 baseMask 强制勾上")
	}
}

// TestShopSellsOutUI 售罄商品必须「按钮置灰但不消失」
//
// 需求原话：库存为 0 → 显示「已售罄」，按钮置灰但不消失。
// 用测试钉住，避免以后有人「顺手」把售罄商品过滤掉。
//
// 2026-12-04：渲染从 user-wallet-shop.js 迁到 user-shop.js（独立购买页）。
//
// 2026-12-09：卡片渲染在 2026-12-08 已拆到 user-shop-card.js（user-shop.js
// 只剩页面骨架与分组，见其文件头注释），断言却还在查 user-shop.js——它一直
// 红着没人管，与「已售罄」这个需求本身是否满足无关。这里改为查真正渲染卡片
// 的那个文件，断言语义不变。
func TestShopSellsOutUI(t *testing.T) {
	card := readAsset(t, "static/js/user-shop-card.js")
	if !strings.Contains(card, "已售罄") {
		t.Fatal("购买卡片缺少「已售罄」文案")
	}
	if !strings.Contains(card, "disabled") {
		t.Fatal("售罄按钮必须是 disabled（置灰），不能消失")
	}
	shop := readAsset(t, "static/js/user-shop.js")
	// 页面主控必须调用 products_public，且不因 stock=0 过滤（后端会返回它们）
	page := readAsset(t, "static/js/user-shop-page.js")
	if !strings.Contains(page, "products_public") {
		t.Fatal("购买页未调用 products_public")
	}
	if strings.Contains(page, "filter(p => +p.stock > 0)") ||
		strings.Contains(page, "filter(function (p) { return (+p.stock || 0) > 0; })") {
		t.Fatal("不得在前端过滤掉 stock=0 的商品——那样用户看不到售罄态")
	}
	// 下单必须传 product_id（后端按商品价格建单）。
	// 2026-12-04：下单动作在页面主控（user-shop-page.js）；
	// 2026-12-07：建单请求体已拆到 user-shop-pay-create.js —— 三个文件都查，
	// 避免断言落错文件（这条断言此前一直在查已经搬走的两个文件，红着没人管）。
	payCreate := readAsset(t, "static/js/user-shop-pay-create.js")
	if !strings.Contains(page, "product_id") && !strings.Contains(shop, "product_id") &&
		!strings.Contains(payCreate, "product_id") {
		t.Fatal("下单请求缺少 product_id")
	}
	// 不引第三方库、不用外部 CDN：文件里不得出现 http(s):// 外链脚本
	if strings.Contains(shop, "cdn.") {
		t.Fatal("购买模块不得引用外部 CDN")
	}
}

// TestAdminProductsRestock 补货必须是「增量」语义，不能复用 product_save
//
// 后端 product_save 里的 stock 只在新建生效；对已有商品改库存必须走
// product_restock，否则编辑表单手滑会把真实库存覆盖掉。
func TestAdminProductsRestock(t *testing.T) {
	list := readAsset(t, "static/js/admin-products-list.js")
	if !strings.Contains(list, "product_restock") {
		t.Fatal("补货弹窗未调用 product_restock")
	}
	if !strings.Contains(list, "add") {
		t.Fatal("product_restock 的增量参数名是 add")
	}
	// 上架/下架走 product_save（后端没有 product_toggle 路由）
	main := readAsset(t, "static/js/admin-products.js")
	if !strings.Contains(main, "product_save") {
		t.Fatal("上下架未走 product_save")
	}
	// 只看真实的接口调用串，注释里提到 product_toggle 不算（那条注释正是在
	// 解释「后端没有这条路由」）
	if strings.Contains(main, "route=product_toggle") {
		t.Fatal("后端没有 product_toggle 路由，前端不得调用它")
	}
}

// TestProductToggleSendsFullBody 上下架必须全量提交，不能只发 { id, enabled }
//
// 后端 product_save 是「全量覆盖」语义（app/productwrite.go 的 updateProduct
// 按传入值重建整行），name 为空直接判参数非法。只发 { id, enabled } 会被
// 当成「名字清空」而整单失败——这是实现时真踩到的坑，用测试钉住。
func TestProductToggleSendsFullBody(t *testing.T) {
	main := readAsset(t, "static/js/admin-products.js")
	if !strings.Contains(main, "saveBody") {
		t.Fatal("上下架必须经 saveBody() 生成全量请求体，不能手写 { id, enabled }")
	}
	// 全量请求体必须带上后端会校验的 name / kind / price_fen
	for _, f := range []string{"name:", "kind:", "price_fen:", "tier_mask:"} {
		if !strings.Contains(main, f) {
			t.Fatalf("saveBody 缺少字段 %q，后端会按空值覆盖并拒绝保存", f)
		}
	}
	// 库存不能经 save 提交（后端 updateProduct 不更新 stock，误以为能改会误导）
	if strings.Contains(main, "stock:") {
		t.Fatal("saveBody 不得包含 stock：库存只能走 product_restock 增量修改")
	}
}

// TestNoExternalCDN 新增前端文件不得引入外部 CDN（项目硬约束：资源全本地化）
func TestNoExternalCDN(t *testing.T) {
	files := []string{
		"static/js/admin-products.js",
		"static/js/admin-products-util.js",
		"static/js/admin-products-form.js",
		"static/js/admin-products-list.js",
		"static/js/user-shop.js",
		"static/js/user-shop-page.js",
		"static/js/user-wallet-shop-pay.js",
		"yqapi/products.html",
		"user/shop.html",
	}
	for _, f := range files {
		src := readAsset(t, f)
		for _, bad := range []string{"cdn.", "unpkg.com", "jsdelivr", "googleapis.com"} {
			if strings.Contains(src, bad) {
				t.Fatalf("%s 引用了外部资源 %q（必须本地化）", f, bad)
			}
		}
	}
}

// TestNewFilesLineLimit 新文件不得超过 240 行死线
func TestNewFilesLineLimit(t *testing.T) {
	files := []string{
		"static/js/admin-products.js",
		"static/js/admin-products-util.js",
		"static/js/admin-products-form.js",
		"static/js/admin-products-list.js",
		"static/js/user-shop.js",
		"static/js/user-shop-page.js",
		"static/js/user-shop-custom.js",
		"static/js/user-wallet-shop-pay.js",
		"static/js/admin-user-grant-batches.js",
		"static/js/admin-user-grant-inputs.js",
		"static/js/admin-user-grant-form.js",
		"static/js/admin-user-grant-actions.js",
		"static/js/admin-user-grant-util.js",
	}
	for _, f := range files {
		src := readAsset(t, f)
		n := strings.Count(src, "\n")
		if n > 240 {
			t.Fatalf("%s 有 %d 行，超过 240 行死线", f, n)
		}
	}
}

// TestRefundRulesMarkupInvariants 退款条款的「显著提示」不变量（2026-12-07）
//
// 为什么值得用测试钉：这套东西坏掉**不会报错**——
// 规则正文少一句「不退」，页面照常渲染、购买照常成功，只在争议时才发现
// 条款对用户不成立（《民法典》第 496 条：未尽提示义务的条款不成为合同内容）。
// 所以这里把三件事钉死：
//  1. 三档规则与「作废」「赠送不退」这些关键表述必须都在正文里；
//  2. 凡含限制性语义的正文块，必须落在 rn-box 内或带 rn-key 标注
//     （「特殊标注」是法律要求的形式，不是装饰）；
//  3. 强制确认的停留时长必须真的是 3 秒，且确认按钮初始 disabled
//     ——写成「点开即走」等于没提示。
func TestRefundRulesMarkupInvariants(t *testing.T) {
	rules := readAsset(t, "static/js/user-refund-rules.js")
	for _, want := range []string{
		"完全没用过", "用了一部分", "用完或过期",
		"立即作废", "不退款、不折现", "不会自动打款", "不影响账号",
		"赠送额度", "已过期的额度", "仅申请退款本身不会被封号",
	} {
		if !strings.Contains(rules, want) {
			t.Fatalf("退款规则缺少必要表述 %q", want)
		}
	}
	if !strings.Contains(rules, "rn-key") || !strings.Contains(rules, "rn-box") {
		t.Fatal("退款规则未使用特殊标注类名（rn-key / rn-box）")
	}
	// 违规处理整节必须是 warn 框：那一节全是「可导致暂停/封禁」的限制性内容
	if !strings.Contains(rules, "'warn')") {
		t.Fatal("违规处理一节未包进 rn-box 的 warn 档")
	}

	gate := readAsset(t, "static/js/user-shop-notice.js")
	if !strings.Contains(gate, "HOLD_MS = 3000") {
		t.Fatal("强制确认的停留时长必须是 3000 毫秒（需求：强制查看 3 秒）")
	}
	// 确认按钮必须初始禁用，并在倒计时结束后才放开
	if !strings.Contains(gate, "id=\"rn-agree\" disabled") {
		t.Fatal("确认按钮必须初始 disabled —— 否则点开即走，等于没强制阅读")
	}
	if !strings.Contains(gate, "agree.disabled = false") {
		t.Fatal("倒计时结束后必须放开确认按钮")
	}
	// 取消 = 退出，不得继续下单
	if !strings.Contains(gate, "暂不购买") {
		t.Fatal("确认弹窗缺少「暂不购买」退出入口")
	}
	// 只有额度包挂确认；余额充值不挂（退款不涉及折算，见 user-shop-buy.js 注释）
	buy := readAsset(t, "static/js/user-shop-buy.js")
	if !strings.Contains(buy, "dataset.kind !== 'topup'") {
		t.Fatal("购买处必须按商品 kind 区分：额度包要确认，余额充值不弹")
	}
	if !strings.Contains(buy, "ShopNotice.requireConsent") {
		t.Fatal("购买处未调用 ShopNotice.requireConsent —— 确认弹窗永远不会出现")
	}
}

// TestPayMethodSubjectIsBrief 支付方式弹窗顶部只显示一次价格（2026-12-07）
//
// 现象：商品名被后台填成「初级包·9.8元」时，弹窗顶部显示
// 「初级包·9.8元 · ¥9.80」——同一价格两遍、格式还不一致，看着像算错了。
//
// 为什么用断言钉：这类重复不会报错、不影响下单，只会让人怀疑金额算错；
// 而金额一旦让人怀疑，后面每一条计费说明都失去可信度。
func TestPayMethodSubjectIsBrief(t *testing.T) {
	pm := readAsset(t, "static/js/user-pay-method.js")

	if !strings.Contains(pm, "briefSubject") {
		t.Fatal("支付方式弹窗必须用 briefSubject 生成顶部商品名/金额")
	}
	// 旧写法是「subject + ' · ¥' + 金额」，正是价格重复的来源，必须不再出现
	if strings.Contains(pm, "' · ¥'") {
		t.Fatal("仍在使用旧的「名字 · ¥金额」拼接——名字自带价格时会重复显示")
	}
	if !strings.Contains(pm, "pm-subject") {
		t.Fatal("顶部必须用 .pm-subject 结构（名字与金额两个 span）")
	}
	// 价格必须取自 amountFen（价格真源），不能从名字里抠数字
	if !strings.Contains(pm, "amountFen") {
		t.Fatal("价格必须取自 amountFen，而不是从商品名里抠数字")
	}
	// 尾巴价格只认 ¥数字 / 数字元 两种，避免把「·10 次」「·V2」砍残
	if !strings.Contains(pm, "TRAILING_PRICE") {
		t.Fatal("缺少尾巴价格识别规则（TRAILING_PRICE）")
	}

	// 样式：金额要在同一行且不换行（换行会让它看着像另一条信息）
	css := readAsset(t, "static/css/user-pay-method.css")
	for _, want := range []string{".pm-subject", ".pm-subject-name", ".pm-subject-price", "white-space: nowrap"} {
		if !strings.Contains(css, want) {
			t.Fatalf("支付方式样式缺少 %q", want)
		}
	}
}
