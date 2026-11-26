// 贡献申请：提交、审核、通过后自动建源/绑密钥（2026-11-27）。
//
// 需求流程（逐条对应）：
//
//	① 用户填上游地址 + 密钥提交
//	② 系统按 base_url 全量匹配已有源
//	   已存在 → 直接新增 source_keys 并绑定，管理员分配额度包
//	   不存在 → 密钥加密进待审表，管理员审核通过后自动建源
//	③ 管理员界面只显示密钥掩码，不显示明文
//	④ 只接受免费/限量渠道，按量付费渠道拒绝
//
// 安全边界（必须明确记录）：
//
//	「管理员看不到明文」可以实现（界面只显示掩码），
//	「程序不能解密」做不到——审核通过后要自动建源，程序必须能解密。
//	这是本设计的已知取舍，已在管理端界面文案中说明。
package app

import (
	"strings"
)

// 提交状态
const (
	ContribPending  = 0
	ContribApproved = 1
	ContribRejected = 2
)

// 回报方案
const (
	// RewardPlanA 免费调用自有账号（×0.1 平台费）+ 少量额度包
	RewardPlanA = 0
	// RewardPlanB 大额额度包（不能免费调用自有账号）
	RewardPlanB = 1
)

// ContribSubmitInput 提交贡献的入参
type ContribSubmitInput struct {
	UserID       int
	BaseURL      string
	Protocol     string
	KeyValue     string
	UpstreamKind string
	RewardPlan   int
}

// ContribSubmitResult 提交结果
type ContribSubmitResult struct {
	// AutoBound 是否自动绑定到已有源（无需审核）
	AutoBound bool
	// SourceID / SourceKeyID 自动绑定后的 id（AutoBound=true 时有效）
	SourceID    int
	SourceKeyID int
	// SubmissionID 待审核记录 id（AutoBound=false 时有效）
	SubmissionID int
	// Err 错误文案
	Err string
}

// SubmitContribution 提交贡献申请
//
// 分两条路径：
//
//	已有源（base_url 精确匹配）→ 直接绑定，无需审核（需求：「直接自动发放」）
//	新源 → 加密入库，等管理员审核
//
// 为什么要「已有源直接自动发放」：需求明确「假如说是已存在的，就自动发放，
// 懂吗？让他自己选择嘛……由系统自动发放，这也就意味着我们这个千万不要出问题」。
// 因此这条路径必须严格校验（归属、重复提交、上游类型），不能放宽。
func (a *App) SubmitContribution(in ContribSubmitInput) ContribSubmitResult {
	// ① 上游类型：只接受免费/限量（需求明确拒绝按量付费）
	if !UpstreamKindAccepted(in.UpstreamKind) {
		return ContribSubmitResult{Err: "只接受免费或限量渠道，按量付费/扣量包渠道不在接受范围内"}
	}
	// ② 必填校验
	url := strings.TrimSpace(in.BaseURL)
	if url == "" {
		return ContribSubmitResult{Err: "上游 API 地址不能为空"}
	}
	if strings.TrimSpace(in.KeyValue) == "" {
		return ContribSubmitResult{Err: "上游密钥不能为空"}
	}
	if in.UserID <= 0 {
		return ContribSubmitResult{Err: "用户无效"}
	}
	// ③ SSRF 防护：用户端是主要攻击面，与建源同一套白名单
	if msg := UrlGuardError(url, "上游 API 地址"); msg != "" {
		return ContribSubmitResult{Err: msg}
	}
	// ④ 回报方案白名单
	if in.RewardPlan != RewardPlanA && in.RewardPlan != RewardPlanB {
		return ContribSubmitResult{Err: "回报方案只能是 A 或 B"}
	}

	proto := strings.ToLower(strings.TrimSpace(in.Protocol))
	if proto == "" {
		proto = "openai"
	}
	// 归一化地址（与建源同一套规则，避免「匹配不到但其实是同一个源」）
	url = NormalizeBaseURL(url, proto)

	// ⑤ 匹配已有源：base_url 全量精确匹配（需求：「直接做全量匹配」）
	sourceID := a.matchSourceByURL(url)

	if sourceID > 0 {
		// 已有源：直接绑定，无需审核
		keyID, errMsg := a.bindContributionKey(sourceID, in.UserID, in.KeyValue, in.RewardPlan)
		if errMsg != "" {
			return ContribSubmitResult{Err: errMsg}
		}
		return ContribSubmitResult{AutoBound: true, SourceID: sourceID, SourceKeyID: keyID}
	}

	// ⑥ 新源：加密入库待审
	enc, err := a.KeyEncrypt(in.KeyValue)
	if err != nil {
		return ContribSubmitResult{Err: "密钥加密失败"}
	}
	_, lastID, err := a.DB.Exec(
		`INSERT INTO contrib_submissions
		 (user_id, base_url, protocol, key_mask, key_value_enc, upstream_kind, reward_plan, status)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		in.UserID, url, proto, ContribKeyMask(in.KeyValue), enc, UpstreamKindFree, in.RewardPlan, ContribPending)
	if err != nil {
		return ContribSubmitResult{Err: "提交失败，请稍后重试"}
	}
	return ContribSubmitResult{SubmissionID: int(lastID)}
}

// matchSourceByURL 按 base_url 精确匹配已有源（0 = 未匹配）
//
// 只匹配全局源（user_id IS NULL）与任意用户源——用户贡献的是「上游」，
// 与源归属无关。禁用源不参与匹配：绑到一个已停用的源上等于白绑。
//
// 为什么用 TRIM 与大小写不敏感：用户手填地址常有大小写/尾随空格差异，
// 严格字节比较会把同一个源判成两个。
func (a *App) matchSourceByURL(url string) int {
	if url == "" {
		return 0
	}
	row, err := a.DB.QueryRow(
		"SELECT id FROM api_sources WHERE status = 1 AND LOWER(TRIM(base_url)) = LOWER(?) LIMIT 1",
		strings.TrimSpace(url))
	if err != nil || row == nil {
		return 0
	}
	return intOf(row, "id")
}

// bindContributionKey 把用户贡献的密钥写入 source_keys 并建立归属
//
// 返回 (source_key_id, 错误文案)。
//
// 校验：
//   - 同一用户对同一源不能重复提交同一把密钥（避免重复绑定刷额度包）
//   - 同一把密钥不能被两个用户同时认领（唯一索引 uk_source_key 兜底）
func (a *App) bindContributionKey(sourceID, userID int, keyValue string, rewardPlan int) (int, string) {
	enc, err := a.KeyEncrypt(keyValue)
	if err != nil {
		return 0, "密钥加密失败"
	}
	// 该用户在本源是否已有贡献密钥：有则拒绝重复提交
	// （需求：「千万不要出问题」——重复提交会重复发额度包）
	if row, err := a.DB.QueryRow(
		"SELECT id FROM source_key_owners WHERE source_id = ? AND owner_user_id = ? AND status = 1 LIMIT 1",
		sourceID, userID); err == nil && row != nil {
		return 0, "你在该上游已有贡献记录，无需重复提交"
	}

	_, lastID, err := a.DB.Exec(
		"INSERT INTO source_keys (source_id, note, key_value, enabled) VALUES (?, ?, ?, 1)",
		sourceID, "贡献者 "+itoaSafe(userID), enc)
	if err != nil {
		return 0, "保存密钥失败"
	}
	keyID := int(lastID)
	if err := a.UpsertKeyOwner(sourceID, keyID, userID, rewardPlan); err != nil {
		return 0, "建立归属失败"
	}
	return keyID, ""
}

// ContribKeyMask 生成密钥掩码（仅用于界面展示，**绝不返回明文**）
//
// 需求：「我们这边首先一定不能看到密钥，只有管理员的审核通过了之后，
// 才会自动把密钥弄过去」——界面只能看到掩码。
//
// 保留前 4 位 + 后 4 位：前 4 位用于识别厂商/类型（如 sk-a），
// 后 4 位让贡献者能自己核对「提交的是不是这把」，中间全部打码。
// 长度不足 12 位时只保留前 4 位，避免后 4 位反向暴露过多内容。
func ContribKeyMask(key string) string {
	n := len(key)
	if n == 0 {
		return "(空)"
	}
	if n <= 4 {
		return "****"
	}
	if n < 12 {
		return key[:4] + "****"
	}
	return key[:4] + "****" + key[n-4:]
}
