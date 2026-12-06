// 下单失败的两类语义（2026-12-06）。
//
// 从 payorder_platform.go 拆出：那边讲「怎么调平台、怎么回填」，
// 本文件只回答「这次失败到底是确定的还是不确定的」。
//
// ## 为什么必须区分
//
// 建单顺序是「先扣库存 → 落 CREATED → 调平台」。调平台这一步有三种结局：
//
//	成功            → 回填平台单号与二维码
//	确定失败        → 平台明确拒绝（错误码/未配置），平台侧没有这笔单
//	结果不确定      → 网络超时、响应解析失败、连接中断
//
// 只有「确定失败」才能安全地把订单标成 FAILED 并归还库存。对「不确定」
// 也这么做会留下一条钱货两空的路径：
//
//	平台其实已建单 → 用户扫码付款成功 → 但本地已标 FAILED、库存已还
//	→ 回调/查单落到 payDecisionManual，钱收了货没发，只能人工补
//
// 而保持 CREATED 的代价只是「这份库存多锁一会儿」：定时查单会去问平台，
// 过期关单最终会把库存还回来。所以宁可保守。
package app

import (
	"errors"
	"net"
)

// payCreateDefiniteError 平台明确拒绝（平台侧没有这笔单）
type payCreateDefiniteError struct{ err error }

func (e *payCreateDefiniteError) Error() string { return e.err.Error() }
func (e *payCreateDefiniteError) Unwrap() error { return e.err }

// payCreateUncertainError 平台侧结果未知（可能已建单，也可能没有）
type payCreateUncertainError struct{ err error }

func (e *payCreateUncertainError) Error() string { return e.err.Error() }
func (e *payCreateUncertainError) Unwrap() error { return e.err }

// payCreateFailureCertain 这次下单失败是否「确定没有建单」
//
// 判据只依赖错误类型，不去猜平台状态：
//
//	*PayAPIError       平台回了非 0 code —— 平台自己说没建单
//	*PayUserError      本地校验/未配置 —— 请求根本没发出去
//	net.Error 超时/中断 —— **不确定**（请求可能已到达平台）
//	其它（JSON 解析等） —— **不确定**（响应丢了，不知道平台做了什么）
//
// 注意不能把「所有非 PayAPIError 都当不确定」写成默认分支后又漏掉
// 配置错误：那样「未配置」也会保留 CREATED 并占着库存，而它其实
// 永远不会成功。
func payCreateFailureCertain(err error) bool {
	if err == nil {
		return true
	}
	var apiErr *PayAPIError
	if errors.As(err, &apiErr) {
		return true
	}
	var userErr *PayUserError
	if errors.As(err, &userErr) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return false
	}
	// 其余一律按不确定处理：宁可多锁一会儿库存，也不能把「可能已建单」
	// 的订单标成失败并归还库存。
	return false
}
