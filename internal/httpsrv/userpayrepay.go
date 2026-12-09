// 用户端续付：对一笔未支付订单重新下单（2026-12-05）。
//
// ## 为什么不复用原订单
//
// 「续付」听起来像是「把旧的支付链接再拿出来」，但那样做有三个硬问题：
//
//	① 平台侧那张单可能已经过期/关闭。pay_page 跳过去是一张付不了的单，
//	   用户点了没反应也不知道为什么
//	② 旧单的 expire_at 已过（或即将过），即便平台还能付，我方扫单任务
//	   也会在下一轮把它关掉并归还库存——用户付了钱，货已经没了
//	③ 库存是「下单即扣」的。旧单占着那份库存，新单再扣一次等于一件货
//	   占两份库存，用户点几次续付就能把货架空
//
// 所以正确做法是：**关掉旧单、归还库存、用同样的商品重新建一笔**。
// 用户看到的是「同一件商品、同样的价格」，只是订单号变了。
//
// ## 幂等与并发
//
// 关旧单用 UPDATE ... WHERE out_trade_no=? AND status='CREATED'，
// 只有影响 1 行才归还库存（与超时关单同一套判据）。并发两次点续付时，
// 第二次拿不到那 1 行，于是不会重复归还库存，但仍会建新单——
// 这可以接受：多出来的新单也会超时关闭并归还，不会丢货。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// userPayRepay 对指定订单续付
//
// 请求体：{ out_trade_no, app_type?, pay_type? }
// 响应：与 pay_create 同形状（含 pay_page / can_pay / jsapi），前端直接复用支付弹窗。
func (s *Server) userPayRepay(w http.ResponseWriter, r *http.Request, uid int) {
	if r.Method != http.MethodPost {
		apiErr(w, "仅支持 POST", 405)
		return
	}
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	outTradeNo := strings.TrimSpace(strOf(body, "out_trade_no"))
	if outTradeNo == "" || len(outTradeNo) > 64 {
		apiErr(w, "订单号无效", 400)
		return
	}

	// 归属校验写进 SQL 条件（PayOrderByNo + 比对 uid），
	// 与 pay_status 同口径：别人的单与不存在的单返回同一句话，
	// 免得被用来探测单号是否存在
	old, err := s.App.PayOrderByNo(outTradeNo)
	if err != nil || old == nil || old.UserID != uid {
		apiErr(w, "订单不存在", 400)
		return
	}
	// 只有待支付能续付：已支付的再付一次就是重复扣款；
	// 已关闭/失败的单在平台侧也关了，重开它等于伪造一张平台不认的单
	if old.Status != app.PayStatusCreated {
		apiErr(w, "这笔订单已不能支付（当前状态："+userOrderStatusText(old.Status)+"）", 400)
		return
	}

	// 这两处 err 只可能来自 parseAppType / parsePayType 里**手写的常量文案**
	// （"设备类型只能是 pc 或 mobile" / "不支持的支付方式"），不含驱动或路径
	// 原文，可以原样展示；它们哪天开始包装底层错误，就必须改成 serverErr。
	appType, err := parseAppType(strOf(body, "app_type"))
	if err != nil {
		apiErr(w, err.Error(), 400)
		return
	}
	payType, err := parsePayType(strOf(body, "pay_type"))
	if err != nil {
		apiErr(w, err.Error(), 400)
		return
	}

	// 限速（2026-12-09 用户端校验审查 #34）：续付会关旧单、归还库存、再打
	// 一次支付平台下单，此前**完全没有限速**，脚本可以反复关单建单刷库存、
	// 也能把平台下单接口当免费通道。与 pay_create 共用同一个 action 名，
	// 两个入口共用同一份 IP 计数（同一件事的两个按钮，分开计数等于给一倍额度）。
	ip := clientIP(r)
	if s.throttleLocked("pay_create", ip) {
		apiErr(w, "下单过于频繁，请稍后再试", 429)
		return
	}

	// 先关旧单并归还库存，再建新单。
	//
	// 顺序不能反：若先建新单再关旧单，中间那一刻同一件商品被两笔单各占
	// 一份库存，库存紧张时会直接建单失败（明明只有一个人要买）。
	if err := s.App.ClosePayOrderForRepay(old.OutTradeNo); err != nil {
		s.throttleFail("pay_create", ip)
		apiErr(w, "关闭原订单失败，请稍后重试", 500)
		return
	}

	// 关单后必须再查一次状态：用户可能在「点续付」到「关单」之间付款成功，
	// 此时旧单已是 PAID。若不复查就建新单，用户会为同一件商品付两次钱。
	// 这个窗口很窄但真实存在（收银台页面挂着，用户付完再回来点续付）。
	cur, err := s.App.PayOrderByNo(old.OutTradeNo)
	if err != nil || cur == nil {
		apiErr(w, "订单不存在", 400)
		return
	}
	if cur.Status == app.PayStatusPaid {
		apiErr(w, "这笔订单刚刚已支付成功，无需重复支付。请刷新页面查看", 400)
		return
	}

	newOrder, err := s.repayCreateOrder(uid, old, appType, payType)
	if err != nil {
		// 复用下单接口的错误收敛：只有「写给用户看」的固定句子才回原文，
		// 其余（平台/网络错误）一律笼统化，避免把内部细节交给前端
		s.throttleFail("pay_create", ip)
		msg, ok := payUserMessage(err)
		if !ok {
			msg = "下单失败，请稍后重试"
		}
		apiErr(w, msg, 400)
		return
	}
	apiOK(w, payCreateResponse(newOrder))
}

// repayCreateOrder 按原订单的「买的是什么」重新建单
//
// 分两支：挂商品的重建商品单（重新算价、重新扣库存），
// 不挂商品的是自定义金额充值（金额与标题都沿用原单）。
//
// 商品单**重新算价**而不是沿用 old.Amount：用户档位可能在这期间变了
// （管理员调价或用户升级），沿用旧价会让「续付」变成一条绕过定价的通道。
func (s *Server) repayCreateOrder(uid int, old *app.PayOrder, appType, payType string) (*app.PayOrder, error) {
	pid := app.AtoiSafe(old.ProductID)
	if pid > 0 {
		return s.App.CreatePayOrderWithProductFull(uid, pid, s.payNotifyURL(), appType, payType)
	}
	return s.App.CreatePayOrderFull(uid, old.Amount, old.Subject, s.payNotifyURL(), appType, payType)
}
