// 支付渠道查询（pay.yiqion.cn 的 /api/v1/pay/channels，2026-12-05 平台新增）。
//
// ## 这个接口解决什么问题
//
// 在此之前，「用户能用什么方式付、能付多大」只能靠配置里写死的 pay_type 猜：
//
//   - 微信关了，用户点下去才发现付不了（50002「该支付方式暂无可用通道」）
//   - 支付宝的「电脑网站支付」与「手机网站支付」是两个独立签约的产品，
//     只开了手机产品时，用户在电脑上根本付不了
//   - 某个产品的限额与顶层限额不同（顶层 1~500 元、手机产品 1~200 元），
//     只看顶层就会在手机上放行 300 元的单，用户付款失败
//
// 这个接口把这三件事一次说清：**哪些支付方式可用、每种方式下有哪些产品、
// 每个产品面向什么设备、各自的限额是多少**。
//
// ## 为什么不做长缓存
//
// 通道启停与限额由平台运营随时调整（文档 4.5「可用性是实时快照」）。
// 缓存久了会展示已停用的支付方式，用户点了才发现付不了。这里只在
// **渲染收银台时问一次**，不做进程内缓存。
//
// ## 为什么不返回给前端全部字段
//
// 平台返回的字段已经不含凭据与通道标识（只到支付方式 + 产品这一层），
// 因此可以原样透传给前端。唯一要做的是**过滤掉不可用项**，
// 免得前端还要各自判一遍 available。
package app

// AppTypePC / AppTypeMobile 下单时的付款人设备（文档 4.1 的 app_type）
const (
	AppTypePC     = "pc"
	AppTypeMobile = "mobile"
)

// PayChannels 查询平台当前可用的支付方式与限额
//
// 返回的是**原样数据**（含不可用项）：过滤留给调用方，因为管理后台想看
// 全貌（「微信有没有配」与「微信被停用了」是两件事），而用户端只想看
// 能用的那几个。在这里过滤等于替两种调用方做同一个决定。
func (c *PayClient) PayChannels() (*PayChannelsData, error) {
	raw, err := c.postRaw(payChannelsAPI, map[string]string{})
	if err != nil {
		return nil, err
	}
	var data PayChannelsData
	if err := decodePayData(raw, &data); err != nil {
		return nil, err
	}
	return &data, nil
}

// UsableChannels 过滤出「现在真的能付」的支付方式
//
// 判据是**顶层 available 且至少有一个 available 的产品**：
//
//   - 只看 available 不够：某支付方式顶层是 true，但所有产品都面向手机，
//     用户在电脑上照样付不了
//   - 只看 products 也不够：产品级 available 是「通道有没有勾选这个产品」，
//     顶层 available 才是「这条支付方式整体通不通」
//
// 两者都满足才算可用——这是「用户点了能付」的最小充分条件。
func (d *PayChannelsData) UsableChannels() []PayChannel {
	if d == nil {
		return nil
	}
	out := make([]PayChannel, 0, len(d.Channels))
	for _, ch := range d.Channels {
		if !ch.Available || !ch.hasUsableProduct() {
			continue
		}
		out = append(out, ch)
	}
	return out
}

// hasUsableProduct 该支付方式下是否至少有一个可用产品
func (ch PayChannel) hasUsableProduct() bool {
	for _, p := range ch.Products {
		if p.Available {
			return true
		}
	}
	return false
}

// SupportsDevice 该支付方式是否有面向指定设备的产品
//
// device 为空的产品（扫码）算**都支持**：扫码支付电脑和手机扫的是同一个码，
// 文档明确说不要把空当成 all 去特殊判断——但它确实两种设备都能用，
// 所以这里放行。
func (ch PayChannel) SupportsDevice(device string) bool {
	if device == "" {
		return true
	}
	for _, p := range ch.Products {
		if !p.Available {
			continue
		}
		if p.Device == "" || p.Device == device {
			return true
		}
	}
	return false
}

// LimitCovers 金额（分）是否落在该支付方式下**面向指定设备的产品**的限额内
//
// ## 为什么按产品而不是按顶层 limits
//
// 各产品限额独立（文档 4.5 明确举例：顶层 1~500 元，手机产品只有 1~200 元）。
// 用顶层限额判断会放行手机上付不了的金额，用户点了才失败。
//
// 没有面向该设备的可用产品时返回 false——「这个金额能不能用这种方式在
// 这台设备上付」的答案是否定的。
func (ch PayChannel) LimitCovers(device string, amountFen int) bool {
	matched := false
	for _, p := range ch.Products {
		if !p.Available {
			continue
		}
		// 与 SupportsDevice 同口径：device 为空的产品与设备无关
		if device != "" && p.Device != "" && p.Device != device {
			continue
		}
		matched = true
		// 限额列表为空 = 平台没给该产品的限额，按「不限」处理而不是判死：
		// 判死会让「平台少返回一个字段」变成「全站付不了钱」
		if len(p.Limits) == 0 {
			return true
		}
		for _, l := range p.Limits {
			if l.Covers(amountFen) {
				return true
			}
		}
	}
	_ = matched
	return false
}
