// 用户端取消未支付订单（2026-12-05）。
//
// ## 为什么需要它
//
// 库存是「下单即扣」的。用户点了下单却没付钱时，那份库存要等
// expire_at 到期后由扫单任务归还（payExpireFallback = 30 分钟）。
// 这 30 分钟里那件货在货架上显示售罄，别人买不到——用户只是反悔了，
// 却让一件商品白等半小时。
//
// 让用户自己点「取消」能立刻把库存放回去，比等超时快得多。
//
// ## 与「退款」的区别（必须分清）
//
//	取消订单：只对**未支付**的单生效。钱从没收到过，所以没有退款动作，
//	         只是把状态改成 CLOSED 并归还库存
//	退款：对**已支付**的单，要调平台 /api/v1/pay/refund 把钱退回去，
//	     还涉及扣回已发的额度——那是完全不同的流程，不在本文件范围
//
// 混在一起做会出现「用户点了取消，钱其实已经收了但系统当成没付」的
// 严重事故，所以这里用状态硬拦：非 CREATED 一律拒绝。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// userPayCancelHandler 路由适配器
func userPayCancelHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session, user map[string]any) {
	s.userPayCancel(w, r, appInt(user, "id"))
}

// userPayCancel 取消一笔未支付订单并立即归还库存
//
// 请求体：{ out_trade_no }
func (s *Server) userPayCancel(w http.ResponseWriter, r *http.Request, uid int) {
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

	// 归属校验：别人的单与不存在的单返回同一句话（与 pay_status 同口径），
	// 避免被用来探测单号是否存在
	order, err := s.App.PayOrderByNo(outTradeNo)
	if err != nil || order == nil || order.UserID != uid {
		apiErr(w, "订单不存在", 400)
		return
	}
	// 已支付的单绝不能走这里：钱已经收了，取消只会让订单变 CLOSED 而钱
	// 还在我们账上——那是最坏的一种不一致（用户以为取消了，其实付了钱）。
	if order.Status != app.PayStatusCreated {
		apiErr(w, "只能取消未支付的订单（当前状态："+userOrderStatusText(order.Status)+"）", 400)
		return
	}

	// 复用超时关单那条路径：同样的幂等判据（UPDATE ... WHERE status='CREATED'）
	// 与同样的库存归还逻辑。另写一套会让两条路径的竞态行为不一致。
	if err := s.App.ClosePayOrderForRepay(outTradeNo); err != nil {
		apiErr(w, "取消失败，请稍后重试", 500)
		return
	}

	// 复查：关单与「用户刚好付款成功」可能并发。若此刻已是 PAID，
	// 说明钱收到了、而我们已经把单关掉了 —— 必须明确告知用户，
	// 不能回「取消成功」让他以为没付。
	cur, err := s.App.PayOrderByNo(outTradeNo)
	if err != nil || cur == nil {
		apiErr(w, "订单状态异常，请刷新后查看", 500)
		return
	}
	if cur.Status == app.PayStatusPaid {
		apiErr(w, "这笔订单刚刚已支付成功，无法取消。请刷新页面查看", 400)
		return
	}
	apiOK(w, map[string]any{
		"out_trade_no": cur.OutTradeNo,
		"status":       cur.Status,
		"status_text":  userOrderStatusText(cur.Status),
	})
}
