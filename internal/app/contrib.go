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
		// 已有源：**先实测再绑定**（2026-11-27 需求）。
		//
		// 用「用户提交的密钥 + 该源已勾选的模型」真发一次最小请求：
		// 跑通才绑定并发放回报。只看地址和密钥格式是不够的——密钥可能无效、
		// 可能没有该模型的权限、可能额度已耗尽，这些写库时都看不出来，
		// 等管理员点通过才发现，用户已经拿到回报。
		//
		// 只在这条路径实测：全新源此刻还没有模型清单，无从测起，
		// 由管理员导入模型后的审核环节负责（adminContribApprove）。
		if msg := a.VerifyContributionSource(sourceID, in.KeyValue); msg != "" {
			return ContribSubmitResult{Err: msg}
		}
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
	submissionID := int(lastID)

	// ⑦ 尝试自动审核（2026-11-27 需求：「自动程序审核通过后自动绑定上去」）
	//
	// 只对「能实测」的情形生效：这里刚判定过 sourceID<=0（全新源），
	// 没有模型清单就无法实测，因此**必然转人工**——但保留这次调用，
	// 让「以后新增了模型清单的源」自动获得这条能力，不必再改这里。
	//
	// 自动通过失败不改任何状态，记录照旧待审（原因写进 review_note）。
	auto := a.TryAutoApprove(submissionID)
	if auto.Approved {
		return ContribSubmitResult{
			AutoBound:   true,
			SourceID:    auto.SourceID,
			SourceKeyID: auto.SourceKeyID,
			SubmissionID: submissionID,
		}
	}
	return ContribSubmitResult{SubmissionID: submissionID}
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
