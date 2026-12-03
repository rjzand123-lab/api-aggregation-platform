// 支付订单的数据模型与业务常量（无逻辑，只有定义）。
//
// 为什么单独一个文件：状态常量与金额上下限会被 app 与 httpsrv 两侧同时
// 引用（前端展示状态、后端做判定），把它们和「建单流程」放在同一个文件里，
// 会让那个文件既承担「对外契约」又承担「流程编排」两种职责——
// 契约变更（加一个状态）与流程变更（多一次平台调用）的审查关注点完全不同。
package app

import "errors"

// 订单状态（与平台状态表一致；只有 PAID 代表钱到账）
const (
	PayStatusCreated  = "CREATED"
	PayStatusPaying   = "PAYING"
	PayStatusPaid     = "PAID"
	PayStatusClosed   = "CLOSED"
	PayStatusRefunded = "REFUNDED"
	PayStatusFailed   = "FAILED"
)

// errPayAmountMismatch 金额不一致（回调/查单返回的金额与订单不符）
//
// 单独一个错误值而不是每次 new：调用方（回调与轮询）需要把「金额不符」
// 与「平台调用失败」区分开——前者说明报文有问题，必须记日志并拒绝，
// 后者只是网络/平台抖动，重试即可。
var errPayAmountMismatch = errors.New("金额不一致")

// 建单参数约束（单位：分）
const (
	// payMinAmount 单笔下限 1 元。平台本身只要求正整数，下限是运营侧口径：
	// 金额过小的单子手续费占比过高，也容易被拿来刷单占号段
	payMinAmount = 100
	// payMaxAmount 单笔上限 50000 元。上限防「手滑多打几个零」
	payMaxAmount = 5000000
	// paySubjectMax 标题最大字符数（数据库是 varchar(200)，这里按业务收窄）
	paySubjectMax = 60
)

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

// ValidatePayAmount 校验下单金额（分）
//
// 导出给 httpsrv 用：处理器需要在**调用建单之前**先判一次，这样「用户手滑
// 输错金额」不会被计进下单限速（限速是给「反复打外部平台」准备的，
// 不该因为参数错把正常用户锁 15 分钟）。真正的权威校验仍在建单里，
// 这里只是提前一次同样的判断，两处共用同一组常量，不会漂移。
func ValidatePayAmount(amount int) error {
	if amount < payMinAmount || amount > payMaxAmount {
		return payUserErr("金额超出允许范围")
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
	PayURL     string // 二维码内容串（不是图片地址）
	ExpireAt   string
	PaidAt     string
	// ProductID 买的商品 id（空串 = 自定义金额充值，不挂商品）
	//
	// 存字符串而不是 int：pay_orders.product_id 是历史遗留的 varchar(64)
	// （当初留作「买了什么」的扩展位），改成 int 要动既有列类型，
	// 而超时归还只需要把它解析回 id，字符串完全够用。
	ProductID string
}
