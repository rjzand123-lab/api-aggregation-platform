// 支付订单的数据模型与业务常量（无逻辑，只有定义）。
// 豁免：209 行（200 目标线之上，240 死线之下）。原因：全文件是订单状态常量、人工复核/库存状态常量、金额上下限与 PayOrder 结构体定义，没有控制流；这类对外契约定义集中处拆开会让 app 与 httpsrv 两侧引用不同文件。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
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

// 人工复核标记（pay_orders.review_state 的取值）
const (
	// ReviewPaidLocalClosed 平台报已付，但本地订单已是 CLOSED/FAILED
	//
	// 典型成因：关单任务与到账回调并发。关单先成功 → 本地 CLOSED，
	// 随后查单拿到平台的 PAID。此时既不能自动入账（可能已人工补过），
	// 也不能只打日志（第二天没人知道），必须落库并可筛选。
	ReviewPaidLocalClosed = "PAID_LOCAL_CLOSED"
)

// 库存占用状态（pay_orders.stock_state 的取值）
const (
	// StockStateReserved 下单时已占用一份库存
	StockStateReserved = "RESERVED"
	// StockStateReleased 库存已归还（建单失败 / 超时关单）
	StockStateReleased = "RELEASED"
)

// errPayAmountMismatch 金额不一致（平台返回的实付金额与我方订单对不上）
//
// 单独一个错误值而不是每次 new：调用方（回调与轮询）需要把「金额不符」
// 与「平台调用失败」区分开——前者说明报文有问题，必须记日志并拒绝，
// 后者只是网络/平台抖动，重试即可。
var errPayAmountMismatch = errors.New("金额不一致")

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
	// —— 发货快照（2026-12-06）——
	//
	// 下单时把「决定发什么货」的商品字段抄进订单行，发货时优先用快照。
	// 否则管理员在付款前改了商品（改额度量/改档位/改有效期），用户拿到的
	// 货就与他付款时看到的成交条件不一致，且事后无法证明当时卖的是什么。
	//
	// HasSnapshot=false 表示历史订单（快照列为 NULL），发货侧回退到按
	// ProductID 回查商品，与改造前行为一致。
	HasSnapshot    bool
	ProductKind    string
	SnapTierMask   int
	SnapTokenLimit int64
	// 分项额度快照（2026-12-06）：下单时商品是分项包，就必须按这三项发货。
	// 否则「下单时分项包 → 付款前管理员清空三项 → 发货成历史包」，
	// 用户按分项价付钱却按旧口径扣额度，且事后无法证明当时卖的是什么。
	//
	// 三项全 0 有两种含义，由 HasSnapshot 区分：快照存在但商品本来就是
	// 历史商品（正常），与没有快照（历史单，回查商品）——所以不能用
	// 「三项全 0」单独判回退。
	SnapTokensHit  int64
	SnapTokensMiss int64
	SnapTokensOut  int64
	SnapExpireDays int
	// SnapVersion 下单时的额度包版本快照（"0" 谷价版 / "50" 均衡版 / "100" 或空 = 全峰版）。
	//
	// 发货侧重建的 Product 没有 Remark，而批次备注里的版本标记（峰时约束
	// 判据，usergrant.PeakMode）由版本推导——所以版本必须随快照走，
	// 否则所有订单发货后版本丢失，谷价版/均衡版峰时约束失效。
	SnapVersion string
	// ReviewState 人工复核标记（空 = 无需复核）
	//
	// 平台报 PAID 但本地已 CLOSED/FAILED 时置为 ReviewPaidLocalClosed：
	// 钱确实收了、货没发，必须留下可查询的锚点，而不是只打一行日志。
	ReviewState string
	// StockState 库存占用状态（RESERVED / RELEASED / 空=历史单或未挂商品）
	//
	// 归还库存前先做一次条件 UPDATE 抢占该状态，只有抢到的那一方才真正
	// 把货还回货架——建单失败与超时关单并发时，旧实现会把一份货还两次。
	StockState string
	// PayMethod 支付方式（空串 = 在线支付，balance = 充值余额直接支付）
	//
	// 只用于展示与筛选：入账/发货判定看的是 status 与 deliver_state，
	// 不看支付方式——否则「历史订单该列是空串」会被当成一种未知方式。
	PayMethod string
	// BalanceIdem 余额支付的幂等键（客户端生成；在线支付恒为空串）
	//
	// 与 user_id 一起构成唯一索引，是「重复提交不重复扣钱」的唯一保证。
	// 在线支付不需要它：那里重复回调由 out_trade_no 唯一键与状态条件挡住。
	BalanceIdem string
	// ProductID 买的商品 id（空串 = 自定义金额充值，不挂商品）
	//
	// 存字符串而不是 int：pay_orders.product_id 是历史遗留的 varchar(64)
	// （当初留作「买了什么」的扩展位），改成 int 要动既有列类型，
	// 而超时归还只需要把它解析回 id，字符串完全够用。
	ProductID string
}
