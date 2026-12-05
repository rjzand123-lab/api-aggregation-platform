// 支付订单的数据模型与业务常量（无逻辑，只有定义）。
//
// 为什么单独一个文件：状态常量与金额上下限会被 app 与 httpsrv 两侧同时
// 引用（前端展示状态、后端做判定），把它们和「建单流程」放在同一个文件里，
// 会让那个文件既承担「对外契约」又承担「流程编排」两种职责——
// 契约变更（加一个状态）与流程变更（多一次平台调用）的审查关注点完全不同。
package app

import (
	"errors"
	"time"
)

// 订单状态（与平台状态表一致；只有 PAID 代表钱到账）
const (
	PayStatusCreated  = "CREATED"
	PayStatusPaying   = "PAYING"
	PayStatusPaid     = "PAID"
	PayStatusClosed   = "CLOSED"
	PayStatusRefunded = "REFUNDED"
	PayStatusFailed   = "FAILED"
)

// errPayAmountMismatch 金额不一致（平台返回的实付金额与我方订单对不上）
//
// 单独一个错误值而不是每次 new：调用方（回调与轮询）需要把「金额不符」
// 与「平台调用失败」区分开——前者说明报文有问题，必须记日志并拒绝，
// 后者只是网络/平台抖动，重试即可。
var errPayAmountMismatch = errors.New("金额不一致")

// errPaySurchargeChanged 平台回报的附加费在两次交互间变了
//
// 下单时平台回报「订单金额 + 附加费 = 实付」，入账时查单/回调也回报一次。
// 两次不一致说明通道在中间被改过配置，此时既不能按旧附加费入账、也不能
// 静默按新的来——留给人看（记日志 + 拒绝本次），因为「用户到底该付多少」
// 已经没有可信答案了。
var errPaySurchargeChanged = errors.New("附加费与下单时不一致")

// 建单参数约束（单位：分）
const (
	// PayMinProductAmount 商品价格下限 1 分（0.01 元）（2026-12-05）
	//
	// ## 为什么商品价可以到 0.01 元
	//
	// 平台本身只要求正整数，实测 1 分下单成功（can_pay=true，收银台正常）。
	// 0.01 元的下限只用于**测试包**：想验证「付款→回调→入账→发货」整条链路
	// 时，不该被迫付真钱。日常商品的真实定价不会定到 1 分。
	//
	// ## 为什么与自助充值分开
	//
	// 商品价由管理员配置——填错一个数只影响那一个商品，且是他自己填的。
	// 而自助充值是**任何登录用户**都能触发的，放开到 1 分等于给全站开了
	// 「用 1 分钱占一个订单号段」的口子，且平台手续费远高于订单金额本身。
	// 两件事的风险面完全不同，所以不共用同一个下限。
	PayMinProductAmount = 1
	// PayMinTopupAmount 自助充值下限 1 元（100 分）
	//
	// 平台无此限制，这是运营口径：小额充值手续费占比过高，也容易被刷单。
	PayMinTopupAmount = 100
	// payMaxAmount 单笔上限 50000 元。上限防「手滑多打几个零」
	payMaxAmount = 5000000
	// paySubjectMax 标题最大字符数（数据库是 varchar(200)，这里按业务收窄）
	paySubjectMax = 60
)

// payExpireFallback 订单的本地兜底有效期（2026-12-05）
//
// ## 为什么不能只信平台
//
// 库存是「下单即扣」的，而释放库存的唯一触发是「订单过期被关闭」。
// 旧实现里 expire_at 完全由平台回填，平台不返回这个字段（或返回的格式
// 解析不了）时，扫描条件 expire_at IS NOT NULL 永远不成立——
// 那笔单永不关闭，那份库存永久锁死，且没有任何日志会提示这件事。
//
// 实据：订单 293（2026-12-04 13:07 建，449 元）expire_at=NULL，
// 卡了 21 小时仍在 CREATED，商品 664 的那份库存至今占着。
//
// 所以建单时就写本地兜底值，平台返回更晚的时间再覆盖它。
// 30 分钟与平台侧的默认有效期一致：取更短会让用户扫到一半就失效，
// 取更长则把库存锁得比平台允许的时间还久。
const payExpireFallback = 30 * time.Minute

// payExpireOrphanAfter 无过期时间的陈旧订单，等多久后强制关闭（2026-12-05）
//
// 这条兜底专门处理「历史遗留 + 平台异常」两类 expire_at 为 NULL 的单：
// 它们永远不会满足 expire_at < NOW()，只能按建单时间判。
//
// 为什么是 1 小时而不是 30 分钟：建单与平台回填之间存在时间差
// （网络往返 + 平台处理），这个窗口必须留足，否则会在回填之前就把
// 刚生成二维码的订单关掉，用户拿着还能付的码却付不进去。
// 1 小时足够覆盖任何正常回填延迟，又不会让卡死的库存拖过一天。
const payExpireOrphanAfter = time.Hour

// PayUserError 可以直接展示给用户的错误
//
// 为什么要把这类错误与其它错误区分开：下单流程里有两种失败——
//
//	① 业务拒绝（金额越界、标题为空、未配置）：文案是我们自己写的固定句子，
//	   告诉用户「哪里不对」是有价值的
//	② 平台调用/网络失败：错误串里含外部 URL、平台原始 message，甚至内部
//	   实现细节。原样回给前端等于把内部信息交出去，而且对用户毫无意义
//
// 因此处理器只对 PayUserError 回原文案，其余一律回「下单失败，请稍后重试」。
// 这条边界写在类型上而不是靠调用点自觉，才不会随着新加的 return 漂移。
type PayUserError struct{ Msg string }

func (e *PayUserError) Error() string { return e.Msg }

// payUserErr 构造一个可展示给用户的错误
func payUserErr(msg string) error { return &PayUserError{Msg: msg} }

// ValidatePayAmount 校验**自助充值**的下单金额（分）
//
// 导出给 httpsrv 用：处理器需要在**调用建单之前**先判一次，这样「用户手滑
// 输错金额」不会被计进下单限速（限速是给「反复打外部平台」准备的，
// 不该因为参数错把正常用户锁 15 分钟）。真正的权威校验仍在建单里，
// 这里只是提前一次同样的判断，两处共用同一组常量，不会漂移。
//
// 商品价格走 ValidateProductPrice（下限 0.01 元），不要用本函数——
// 那会把测试包挡在 1 元门外。
func ValidatePayAmount(amount int) error {
	if amount < PayMinTopupAmount || amount > payMaxAmount {
		return payUserErr("金额超出允许范围")
	}
	return nil
}

// ValidateProductPrice 校验商品价格（分）
//
// 下限 0.01 元而不是 1 元：允许管理员建「测试包」验证整条支付链路，
// 不必为此付真钱。上限与充值共用 payMaxAmount（防手滑多打几个零）。
//
// 文案刻意区分「价格」与「金额」：管理员在商品表单里看到「价格超出允许范围」
// 才知道改的是哪个字段。
func ValidateProductPrice(priceFen int) error {
	if priceFen < PayMinProductAmount || priceFen > payMaxAmount {
		return payUserErr("商品价格超出允许范围（0.01 ~ 50000 元）")
	}
	return nil
}

// PayOrder 一笔订单
//
// 只保留业务层需要的字段：金额一律是**分**（与平台交互全程整数分），
// 前端展示时自行除 100，避免前后端出现两套浮点口径。
type PayOrder struct {
	ID         int64
	OutTradeNo string // 我方单号（幂等键，唯一索引）
	OrderNo    string // 平台单号
	UserID     int
	Amount     int // 分
	Subject    string
	Status     string
	// PayURL 平台返回的支付内容串。**不保证是可跳转网址**：当面付是
	// https://qr.alipay.com/... 内容串、微信 Native 是 weixin:// 协议，
	// 只有电脑/手机网站支付才是跳转网址。所以前端优先跳平台支付页
	// （payPageURL），把它当网址用只对部分渠道成立。
	PayURL   string
	ExpireAt string
	PaidAt   string
	// PayAmount 平台回报的**实付**金额（分）= 订单金额 + 附加费。
	//
	// 必须与 Amount（我方订单金额，也是要入账的金额）分开存：附加费是
	// 平台按通道配的，我们既算不出也不该收进余额。两者混成一个字段的结果
	// 就是「平台开了附加费 → 下单金额校验失败 → 全部订单下不了单」，
	// 而平台侧订单已经建了，用户仍可能付钱（2026-12-03 修）。
	//
	// 为 0 表示「平台没回这个字段」（旧数据或旧平台版本），此时按
	// Amount 处理，与改造前行为一致。
	PayAmount int
	// CanPay 平台算好的「现在还能不能付」（不落库，只在本轮请求内有效）
	//
	// 只用于给前端一个「别展示收银台了」的结论，不参与入账判定——入账判据
	// 永远是 paystate.go 的状态机。nil 表示平台没返回该字段（旧平台版本），
	// 此时前端按状态自行兜底。
	CanPay *bool
	// PayType 用户选择的支付方式（空 = 用后台配置的默认值）
	//
	// 只在本轮建单内有效，不落库：它决定的是「平台用哪个渠道下单」，
	// 而这个结果已经体现在平台单号与回调报文里。存下来反而会与
	// 「用户实际用了什么付」产生两套真相（用户可能从支付页换了方式）。
	PayType string
	// JSAPI 微信内浏览器的调起参数（不落库，只在本轮请求内有效）
	//
	// 非 nil 时 pay_url 恒为空串——没有可扫的码，前端必须调起微信支付，
	// 不能再渲染二维码。它不参与入账判定（入账仍只看平台查单的 PAID）。
	JSAPI *PayJSAPIParams
	// ProductID 买的商品 id（空串 = 自定义金额充值，不挂商品）
	//
	// 存字符串而不是 int：pay_orders.product_id 是历史遗留的 varchar(64)
	// （当初留作「买了什么」的扩展位），改成 int 要动既有列类型，
	// 而超时归还只需要把它解析回 id，字符串完全够用。
	ProductID string
}
