// 自用模式下管理端应隐藏的页面判定。
//
// 从 selfuse.go 拆出（原文件超 200 行硬上限）。
// 只存「后台目录内的相对文件名」，不存完整路径——后台目录改名后隐藏规则
// 必须自动跟随（见 httpsrv.Server.selfUseHidesAdminPath）。
package app

// selfUseHiddenAdminPages 自用模式下管理端应隐藏的页面。
//
// 管理端同样要「看不出端倪」：卡密、费率定价这类纯运营功能在自用场景
// 没有意义，留着反而暴露「这站原本对外运营」。
//
// **只存「后台目录内的相对文件名」，不存完整路径**：全局规则要求
// 「管理后台路径 = admin 目录名直映射，改目录名即换路径，禁止写死后台
// 路径字符串」。早期这里写的是 "/yqapi/prices.html" 这种完整路径，
// 一旦把后台目录改名（yqapi → 任意名字），自用模式的隐藏就全部失效，
// 且失效是静默的——运营功能会照常暴露。现在由调用方传入探测到的
// 后台目录名来拼接（见 httpsrv.Server.selfUseHidesAdminPath）。
var selfUseHiddenAdminPages = map[string]bool{
	"prices.html":   true, // 费率定价
	"redeem.html":   true, // 卡密
	"products.html": true, // 商品（自用模式没有「用户购买」这件事）
}

// SelfUseHidesAdminFile 该管理端**文件名**在自用模式下是否应视为不存在
//
// 入参是后台目录内的文件名（如 "prices.html"），不带目录名。
// 需要完整路径判定的场合用 httpsrv.Server.selfUseHidesAdminPath。
func SelfUseHidesAdminFile(name string) bool {
	return selfUseHiddenAdminPages[name]
}
