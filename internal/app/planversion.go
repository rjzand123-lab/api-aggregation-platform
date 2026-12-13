// 额度包版本判定（2026-12-11 从 planbaseunit.go 拆出并扩成三版）。
//
// ## 为什么要拆
//
// planbaseunit.go 加入谷价版后接近死线，而「怎么认版本」与「基准值是多少」
// 是两件事：前者是一串判据（备注 → 版本标记），后者是产品定价数字。
// 判据改动频率低、但每加一个版本都要动；数字则随定价调整。
//
// ## 三个版本
//
//	"100" 全峰版   备注不含任何版本标记（默认）。假设用户全在高峰跑。
//	"50"  均衡版   备注含「峰谷各半版」。峰时最多用掉一半额度。
//	"0"   谷价版   备注含「谷价版」。**只能谷时用**，峰时一分额度都不扣。
//
// ## 判据必须只有一处
//
// 备注子串是唯一判据（不加列，理由见 planVersionBalanced 的历史注释）。
// 后台换算器、商品重算、发货快照、用户端下发全部走本文件，任何一处
// 自己写 strings.Contains 都会在加版本时漏掉，而漏掉的表现是
// 「页面按 A 算、发货按 B 算」——两边都自洽，只有用户验算时才发现。
//
// ## 版本标记必须写进额度批次备注（2026-12-11 修的存量缺陷）
//
// 扣减侧的峰时约束（usergrant 的 PeakCapped）读的是**批次备注**，而
// grantRemarkOf 只写「订单 X 购买商品#N「商品名」」，从来没有版本标记。
// 于是均衡版包买到手之后，峰时上限**从未生效过**（线上 0 条批次含标记）。
// 现在发货时把标记一起写进备注，判据才有数据可读。
package app

import "strings"

// 版本标记（下发 JSON 与内部比较都用这三个字面量，不要另造短名）
const (
	PlanVersionFull     = "100" // 全峰版
	PlanVersionBalanced = "50"  // 均衡版（峰谷各半）
	PlanVersionValley   = "0"   // 谷价版（只能谷时用）
)

// 备注里代表版本的子串（发货写入、判据读取共用同一组常量）
const (
	versionMarkBalanced = "峰谷各半版"
	versionMarkValley   = "谷价版"
)

// planVersionBalanced 备注标记了「峰谷各半版」
//
// 判据用备注而不是加一列：版本只影响「入库时 token_limit 按哪个基准算」
// 与「峰时能用多少」，加列要动 products 表结构、后台表单、导入脚本、
// 发货快照四处；备注本来就存着这行包的来源说明，写进去零成本。
// 代价是备注被改掉时判据失效——测试会按备注反算额度，改错立刻报红。
func planVersionBalanced(remark string) bool {
	return strings.Contains(remark, versionMarkBalanced)
}

// planVersionValley 备注标记了「谷价版」
//
// 必须排在均衡版判据**之后**判断：两个标记互不包含，但若将来有人把
// 谷价包的备注写成「峰谷各半版·谷价版」，均衡版优先会让它变成
// 「峰时能用一半」而不是「峰时完全不能用」——方向上是放宽约束，
// 会直接破坏谷价版的成本假设。所以判据顺序固定：谷价版优先。
func planVersionValley(remark string) bool {
	return strings.Contains(remark, versionMarkValley)
}

// PlanVersionOfRemark 备注 → 版本标记（谷价版优先，其次均衡版，其余全峰版）
//
// 单独导出：迁移与重算手上只有 remark 字符串、没有 *Product，
// 它们必须与 PlanVersionOf 走同一条判据，否则迁移算出的额度与
// 用户端展示的会分叉。
func PlanVersionOfRemark(remark string) string {
	switch {
	case planVersionValley(remark):
		return PlanVersionValley
	case planVersionBalanced(remark):
		return PlanVersionBalanced
	}
	return PlanVersionFull
}

// PlanVersionOf 商品版本标记
//
// 供用户端下发：版本只影响标定基准与峰时可用性，不是敏感信息，但
// **备注本身**是管理员内部经营信息（渠道类型、包倍率），不能整段下发。
func PlanVersionOf(p *Product) string {
	if p == nil {
		return PlanVersionFull
	}
	return PlanVersionOfRemark(p.Remark)
}

// PlanVersionMark 备注里那句版本标记本身（"谷价版" / "峰谷各半版" / 空串）
//
// 存在理由：已上线的前端（user-shop-quota.js 的 isBalanced 与
// user-shop-card.js 的版本标签）仍按备注子串判断版本。后端不再下发整段
// remark 之后，这里只回**标记本身**——前端行为不变，而渠道名、包倍率
// 这类内部信息不再出库。
func PlanVersionMark(p *Product) string {
	switch PlanVersionOf(p) {
	case PlanVersionValley:
		return versionMarkValley
	case PlanVersionBalanced:
		return versionMarkBalanced
	}
	return ""
}

// PlanVersionLabel 版本的用户可见名（订单标题、批次备注、卡片标签共用）
func PlanVersionLabel(version string) string {
	switch version {
	case PlanVersionValley:
		return versionMarkValley
	case PlanVersionBalanced:
		return versionMarkBalanced
	}
	return ""
}

// PlanVersionMarkOf 版本标记 → 备注里的标记子串（发货快照回填用）
//
// 与 PlanVersionMark 的差别：入参是版本标记字符串而不是 *Product。
// 发货时重建的 Product 没有库存表里的 Remark，只有快照里存的版本，
// 用版本回填 remark 才能让批次备注带上版本标记（见
// productdeliver_snapshot.go 的文件头注释）。
// 空串/未知版本返回空串 = 全峰版，与「备注里没有版本标记 = 全峰版」
// 的既有判据一致。
func PlanVersionMarkOf(version string) string {
	return PlanVersionLabel(version)
}

// NormalizePlanVersion 规范化后台传来的版本值（不传/非法 → 全峰版）
//
// 后台发放额度包时传的是 "100"/"50"/"0" 或空串。空串归一成全峰版而不是
// 报错：老前端不带这个字段，报错会让「发一份普通额度」直接失败。
func NormalizePlanVersion(v string) string {
	switch v {
	case PlanVersionValley:
		return PlanVersionValley
	case PlanVersionBalanced:
		return PlanVersionBalanced
	}
	return PlanVersionFull
}

// PlanVersionNameOfRemark 备注 → 版本的用户可见名（后台批次列表用）。
// 全峰版返回「高峰版」而不是空串：空串会被读成「没版本」。
func PlanVersionNameOfRemark(remark string) string {
	switch PlanVersionOfRemark(remark) {
	case PlanVersionValley:
		return "谷价版"
	case PlanVersionBalanced:
		return "均衡版"
	}
	return "高峰版"
}

// ApplyPlanVersionToRemark 把版本写进批次备注（先清掉旧标记再拼）。
// 峰时约束的判据是备注里的版本子串，所以「发谷价包」= 备注带「谷价版」。
// 先清理旧标记再拼，避免双标记被判成更严的版本。
func ApplyPlanVersionToRemark(version, remark string) string {
	// 去掉用户/管理员原文里可能残留的版本词，再按选择重新拼
	clean := strings.ReplaceAll(remark, versionMarkValley, "")
	clean = strings.ReplaceAll(clean, versionMarkBalanced, "")
	clean = strings.Trim(clean, "· ")
	mark := PlanVersionMarkOf(NormalizePlanVersion(version))
	if mark == "" {
		return clean
	}
	if clean == "" {
		return mark
	}
	return mark + "·" + clean
}
