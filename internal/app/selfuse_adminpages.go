// 自用模式下管理端应隐藏的页面判定。
//
// 从 selfuse.go 拆出（原文件超 200 行硬上限）。
// 只存「后台目录内的相对文件名」，不存完整路径——后台目录改名后隐藏规则
// 必须自动跟随（见 httpsrv.Server.selfUseHidesAdminPath）。
package app

// selfUseHiddenAdminPages 自用模式下管理端应隐藏的页面。
//
// 详细决策记录已移入知识库与提交说明。
var selfUseHiddenAdminPages = map[string]bool{
	"prices.html":   true, // 费率定价
	"redeem.html":   true, // 卡密
	"products.html": true, // 商品（自用模式没有「用户购买」这件事）
	"orders.html":   true, // 2026-12-19：订单管理属付费运营
}

// SelfUseHidesAdminFile 该管理端**文件名**在自用模式下是否应视为不存在
//
// 入参是后台目录内的文件名（如 "prices.html"），不带目录名。
// 需要完整路径判定的场合用 httpsrv.Server.selfUseHidesAdminPath。
func SelfUseHidesAdminFile(name string) bool {
	return selfUseHiddenAdminPages[name]
}
