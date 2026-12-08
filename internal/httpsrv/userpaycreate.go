// 下单请求的解析、分支与错误文案（从 userpay.go 按职责拆出）。
//
// 拆开理由：userpay.go 拆完后仍有 215 行，超 200 行目标线。而本文件这四段
// 与那一支的职责确实不同——userpay.go 管的是「一条 HTTP 路由怎么走完」
// （方法校验、限速、响应拼装），本文件管的是「请求体怎么翻译成一次建单」
// 以及「哪些错误能原样给用户看」。后者是安全边界，单独一处更好审。
package httpsrv

import (
	"errors"
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// payCreateReq 一次下单请求的解析结果
//
// 用结构体而不是多返回值：商品单与自定义金额单的字段集合不同，
// 三个返回值里总有一个对某条分支无意义（商品单没有用户填的金额），
// 结构体让「哪些字段对哪种单有意义」在类型上就看得出来。
type payCreateReq struct {
	// ProductID > 0 表示买商品；金额与标题都由商品表决定
	ProductID int
	// Amount 自定义金额（分），仅 ProductID == 0 时有意义
	Amount int
	// Subject 自定义标题，仅 ProductID == 0 时有意义
	Subject string
	// AppType 付款人设备：pc / mobile（空 = 不指定，维持平台原有选路）
	//
	// 由用户在收银台自己选，不是前端猜 UA：用户可能用手机浏览器开电脑版，
	// 也可能用平板——猜错的后果是「收银台打不开」且**不报错**，只表现为
	// 支付成功率下跌。宁可让用户自己点一下。
	AppType string
	// PayType 支付方式：alipay / wechat / alipayhk / alipayglobal（空 = 用配置的默认值）
	//
	// 空值不是「随便选」，而是「按后台配置的默认支付方式」——那是运营口径，
	// 与「用户主动选了某种方式」是两件事，不能混。
	PayType string
	// CustomTier 自定义额度包要买的档位掩码（1/2/4/8；0 = 不是自定义包）
	//
	// ## 为什么自定义包要单独一个字段，而不是「不传 product_id 就自动判断」
	//
	// 不传 product_id 的既有含义是**余额充值**，那是已经跑了很久的契约。
	// 靠金额或标题去猜「这单到底是充值还是额度包」必然出错（两者都可以是
	// 10 元），而猜错的后果是钱变成另一种东西——用户无法自行换回。
	// 显式给一个档位字段，判据只有「有没有值」这一条。
	CustomTier int
	// CustomTokens 用户按「我要多少 token」下单时的额度（0 = 按金额下单）
	CustomTokens int64
	// CustomVersion 自定义包的版本（"" 或 "100" = 标准版 / "50" = 均衡版）
	//
	// 空值等于标准版：老前端不传这个字段，行为必须与改造前一致。
	// 语义校验在 app 层（app.CustomVersionValid），这里只透传。
	CustomVersion string
}

// parsePayCreateBody 解析并校验下单入参
//
// 校验放在这里（而不是只靠建单函数）是有意的双重保险：建单函数是业务权威，
// 但处理器需要把「参数错」与「外部失败」分开处理——参数错不计进限速，
// 否则用户手滑输错一次金额就被锁 15 分钟。
//
// 商品单**不校验金额**：金额来自商品表，用户填的 amount 会被忽略。
// 若这里仍按 payMinAmount 校验，前端传 product_id 时还得凑一个合法金额，
// 那个数字既没用又容易被误当成真实价格。
func parsePayCreateBody(r *http.Request) (payCreateReq, error) {
	body, err := decodeJSONBody(r)
	if err != nil {
		return payCreateReq{}, errors.New("请求体必须是合法的 JSON")
	}
	// 设备与支付方式对两种下单形态都适用，先解析出来
	appType, err := parseAppType(strOf(body, "app_type"))
	if err != nil {
		return payCreateReq{}, err
	}
	payType, err := parsePayType(strOf(body, "pay_type"))
	if err != nil {
		return payCreateReq{}, err
	}
	if pid := appInt(body, "product_id"); pid > 0 {
		return payCreateReq{ProductID: pid, AppType: appType, PayType: payType}, nil
	}
	// 自定义额度包（2026-12-08）：有 custom_tier 就走这条，与余额充值分开。
	// 金额/token 的合法性由 app 层权威校验（那里知道四档倍率与跨档倍率），
	// 这里只做「字段有没有、形状对不对」。
	if ct := appInt(body, "custom_tier"); ct > 0 {
		if !app.CustomTierValid(ct) {
			return payCreateReq{}, app.ErrCustomTier
		}
		// tokens 走 int 再转 int64：本项目的 JSON 数字解析统一走 intOfAny
		// （它会处理 float64/string 两种形态），另起一个 int64 版本等于
		// 让「同一个字段有两种解析口径」，早晚有一处漏了。
		tokens := int64(appInt(body, "tokens"))
		amount := appInt(body, "amount")
		if tokens <= 0 && amount <= 0 {
			return payCreateReq{}, errors.New("请填写金额或额度")
		}
		// 版本（2026-12-08）：标准版 / 均衡版。形状校验在这里，语义校验
		// （是否两版之一）在 app 层——那里知道两个基准值。
		return payCreateReq{
			CustomTier: ct, CustomTokens: tokens, Amount: amount,
			CustomVersion: strings.TrimSpace(strOf(body, "custom_version")),
			AppType: appType, PayType: payType,
		}, nil
	}
	amount := appInt(body, "amount")
	subject := strings.TrimSpace(strOf(body, "subject"))
	if subject == "" {
		subject = "余额充值"
	}
	// ValidatePayAmount 的文案是我们自己写的固定句子，可以原样展示给用户
	if err := app.ValidatePayAmount(amount); err != nil {
		return payCreateReq{}, err
	}
	return payCreateReq{Amount: amount, Subject: subject, AppType: appType, PayType: payType}, nil
}

// parseAppType 校验付款人设备参数
//
// 空串是合法值（= 不指定，维持平台原有选路）。只接受 pc / mobile：
// 平台对不认识的值直接拒单，而那种错误在用户看来只是「下单失败」，
// 在这里提前挡掉能给出准确文案。
func parseAppType(v string) (string, error) {
	v = strings.TrimSpace(v)
	switch v {
	case "", app.AppTypePC, app.AppTypeMobile:
		return v, nil
	}
	return "", errors.New("设备类型只能是 pc 或 mobile")
}

// parsePayType 校验支付方式参数
//
// 空串合法（= 用后台配置的默认支付方式）。非空时必须是平台文档列出的四个值：
// 平台对不认识的值返回 40004 且**不会**静默回落——放过去就是每一笔都失败。
func parsePayType(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	if !app.PayTypeValid(v) {
		return "", errors.New("不支持的支付方式")
	}
	return v, nil
}

// createPayOrderByReq 按解析结果走对应的建单路径
//
// 两条路径的共同点是「落库 + 调平台」，差别只在金额从哪来、要不要扣库存。
// 合并成一个函数是为了让「哪条分支」只有一处判断——分散在多处判断时，
// 迟早有一处漏掉（比如只给商品单加限速、忘了给自定义单加）。
func (s *Server) createPayOrderByReq(uid int, req payCreateReq) (*app.PayOrder, error) {
	if req.ProductID > 0 {
		return s.App.CreatePayOrderWithProductFull(uid, req.ProductID, s.payNotifyURL(), req.AppType, req.PayType)
	}
	// 自定义额度包：金额与额度都由用户填，所以**必须**在服务端按同一套
	// 公式重算（见 app/plan_custom.go）。前端传来的 token 只用于展示。
	if req.CustomTier > 0 {
		if req.CustomTokens > 0 {
			return s.App.CreateCustomQuotaOrderByTokens(uid, req.CustomTokens, req.CustomTier,
				req.CustomVersion, s.payNotifyURL(), req.AppType, req.PayType)
		}
		return s.App.CreateCustomQuotaOrder(uid, req.Amount, req.CustomTier,
			req.CustomVersion, s.payNotifyURL(), req.AppType, req.PayType)
	}
	return s.App.CreatePayOrderFull(uid, req.Amount, req.Subject, s.payNotifyURL(), req.AppType, req.PayType)
}

// payUserMessage 把业务错误转成可展示的文案（不可展示的返回 false）
//
// 收口成一个函数而不是在每个调用点写 errors.As：支付域里「哪些错误能
// 原样给用户看」是**安全边界**（见 payorder_model.go 的 PayUserError 注释），
// 边界判定只该有一个实现。
func payUserMessage(err error) (string, bool) {
	var ue *app.PayUserError
	if errors.As(err, &ue) {
		return ue.Msg, true
	}
	// 商品的三种业务错误同样是写给用户看的固定句子（售罄 / 不存在 / 参数错）
	switch {
	case errors.Is(err, app.ErrProductSoldOut):
		return app.ErrProductSoldOut.Error(), true
	case errors.Is(err, app.ErrProductGone):
		return app.ErrProductGone.Error(), true
	case errors.Is(err, app.ErrProductBad):
		return app.ErrProductBad.Error(), true
	}
	return "", false
}
