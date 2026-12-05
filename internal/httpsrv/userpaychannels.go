// 用户端支付方式查询：pay_channels（2026-12-05，平台新增 /api/v1/pay/channels）。
//
// ## 为什么不直接复用管理端那张卡片的数据
//
// 用户端只需要「我能用哪些方式付、每个方式在**我当前设备**上能付多大」，
// 而管理端要看全貌（哪些产品没勾选、哪些被停用）。两者的过滤口径不同，
// 共用一份数据会让两边都多一层条件判断。
//
// ## 安全边界
//
// 平台这个接口本身不返回任何凭据（不含商户号、密钥、通道标识），因此可以
// 透传给前端。但**金额区间仍然只作展示与预检**：真正的金额校验在
// app.ValidatePayAmount / ValidateProductPrice，前端拿到什么都不能绕过它。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// userPayChannelsHandler 路由适配器（本接口不需要用户身份，但仍要求登录）
func userPayChannelsHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session, _ map[string]any) {
	s.userPayChannels(w, r)
}

// userPayChannels 返回「当前设备能用哪些支付方式、各自限额」
//
// 查询参数 device=pc|mobile 由前端按自己的 UA 判断后传入。
//
// 为什么由前端判断设备而不是服务端看 UA：用户可能用手机浏览器访问电脑版
// 页面，也可能用平板——UA 判断从来不可靠。让**下单时用户自己选的那个值**
// 与这里查询用的值同源，才能保证「查到的限额」与「实际下单用的产品」一致。
func (s *Server) userPayChannels(w http.ResponseWriter, r *http.Request) {
	device := strings.TrimSpace(r.URL.Query().Get("device"))
	if device != "" && device != app.AppTypePC && device != app.AppTypeMobile {
		apiErr(w, "device 只能是 pc 或 mobile", 400)
		return
	}
	client, err := s.App.NewPayClient()
	if err != nil {
		// 未配置在线支付：回空列表而不是报错。用户端据此不展示在线支付入口，
		// 而不是整页报「在线支付未配置」（那是给管理员看的信息）。
		apiOK(w, map[string]any{"channels": []any{}, "configured": false})
		return
	}
	data, err := client.PayChannels()
	if err != nil {
		// 平台抖动不该让用户看到 500：回空列表 + 让前端隐藏在线支付入口，
		// 管理员可在后台「在线支付」卡片看到真实状态
		apiOK(w, map[string]any{"channels": []any{}, "configured": true})
		return
	}
	apiOK(w, map[string]any{
		"channels":   payChannelView(data, device),
		"configured": true,
	})
}

// payChannelView 把平台返回的渠道数据整理成前端可直接渲染的形状
//
// 只保留「当前设备真的能用」的支付方式与产品：
//
//   - 顶层 available=false → 整个方式不展示（用户点了必然失败）
//   - 产品 device 与当前设备不符 → 该产品不展示（电脑网站支付在手机上打不开）
//   - 产品 device 为空（扫码）→ 两种设备都保留（扫的是同一个码）
//
// 金额区间原样带上（分），由前端按用户实际金额判断「这个方式能不能付」。
func payChannelView(data *app.PayChannelsData, device string) []map[string]any {
	usable := data.UsableChannels()
	out := make([]map[string]any, 0, len(usable))
	for _, ch := range usable {
		products := make([]map[string]any, 0, len(ch.Products))
		for _, p := range ch.Products {
			if !p.Available {
				continue
			}
			// device 为空 = 与设备无关（扫码），两种设备都保留
			if device != "" && p.Device != "" && p.Device != device {
				continue
			}
			products = append(products, map[string]any{
				"product": p.Product,
				"name":    p.Name,
				"device":  p.Device,
				"limits":  payLimitsView(p.Limits),
			})
		}
		// 过滤后没有可用产品 = 这种方式在当前设备上付不了，整个不展示
		if len(products) == 0 {
			continue
		}
		out = append(out, map[string]any{
			"pay_type": ch.PayType,
			"name":     ch.Name,
			"limits":   payLimitsView(ch.Limits),
			"products": products,
		})
	}
	return out
}

// payLimitsView 金额区间转成前端友好的形状（单位仍是分）
func payLimitsView(limits []app.PayLimit) []map[string]any {
	out := make([]map[string]any, 0, len(limits))
	for _, l := range limits {
		out = append(out, map[string]any{"min": l.Min, "max": l.Max})
	}
	return out
}
