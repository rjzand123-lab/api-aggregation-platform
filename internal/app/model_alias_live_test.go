// 模块 F 端到端验证：用**真实数据库里的源**验证别名在选源层的实际行为。
//
// 纯单元测试（model_alias_test.go）只能证明函数逻辑对，证明不了
// 「配了别名之后选源真的把两条源当成一组」。这里直接读库：
//   - 找一个配了别名的源 → 用别名请求，必须能选中它（证明别名进得了候选）
//   - 用真名请求，同样必须能选中（证明真名没被别名吃掉）
//   - 拿一个不存在的名字，必须选不到（防止「别名把一切都当成可用」的过度匹配）
//
// 库里没有配别名的源时自动跳过（例如全新安装环境）。
package app

import (
	"testing"
)

// aliasFixture 从库里找一组「源 A 真名 M + 别名 AL」的样本
type aliasFixture struct {
	src  map[string]any
	real string
	al   string
}

func findAliasFixture(t *testing.T, a *App) aliasFixture {
	t.Helper()
	for _, src := range a.SourcesEnabled() {
		am := SourceAliasMap(src)
		for realName, alias := range am {
			// 跳过「别名恰好等于本源另一个真名」的样本：那种配置按设计就是
			// 真名优先、别名不生效（SourceAliasConflicts 会给出提示），
			// 拿它当正例验证「别名生效」测的是一个永远不成立的假设。
			if SourceDeclaresRealModel(src, alias) {
				continue
			}
			return aliasFixture{src: src, real: realName, al: alias}
		}
	}
	return aliasFixture{}
}

// TestLiveAliasSelection 别名必须能把请求路由到声明它的源
func TestLiveAliasSelection(t *testing.T) {
	a := testApp(t)
	fx := findAliasFixture(t, a)
	if fx.src == nil {
		t.Skip("库里没有任何配了别名的源，跳过（先给某个源配 model_aliases）")
	}
	sid := intOf(fx.src, "id")
	t.Logf("样本：源 #%d(%s) 真名 %q 别名 %q", sid, strOf(fx.src, "name"), fx.real, fx.al)

	// ① 别名请求：该源必须出现在候选里
	cands := a.SourceCandidates(fx.al, nil, SelectCtx{})
	found := false
	for _, c := range cands {
		if intOf(c, "id") == sid {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("用别名 %q 请求时，声明了该别名的源 #%d 未进入候选（共 %d 个候选）",
			fx.al, sid, len(cands))
	}

	// ② 真名请求：同样必须可选（别名不得吃掉真名）
	cands2 := a.SourceCandidates(fx.real, nil, SelectCtx{})
	found2 := false
	for _, c := range cands2 {
		if intOf(c, "id") == sid {
			found2 = true
			break
		}
	}
	if !found2 {
		t.Errorf("用真名 %q 请求时，源 #%d 未进入候选", fx.real, sid)
	}

	// ③ 落源换名：别名请求打到本源时必须换成上游真名
	mapped := SourceMapModel(fx.src, fx.al)
	if mapped == fx.al && fx.al != fx.real {
		t.Errorf("别名 %q 落源后仍是 %q，未换成源内真名 %q", fx.al, mapped, fx.real)
	}

	// ④ 计费名：必须是源内真名，而不是别名
	if bill := SourceRequestModelName(fx.src, fx.al); bill != fx.real {
		t.Errorf("计费模型名应为源内真名 %q，实际 %q", fx.real, bill)
	}
}

// TestLiveAliasNoOverMatch 别名不得让无关名字变得可用（防过度匹配）
func TestLiveAliasNoOverMatch(t *testing.T) {
	a := testApp(t)
	fx := findAliasFixture(t, a)
	if fx.src == nil {
		t.Skip("库里没有任何配了别名的源")
	}
	bogus := "definitely-not-a-real-model-" + fx.al
	if SourceSupports(fx.src, bogus) {
		t.Errorf("源 #%d 不应支持无关模型名 %q", intOf(fx.src, "id"), bogus)
	}
	cands := a.SourceCandidates(bogus, nil, SelectCtx{})
	if len(cands) != 0 {
		t.Errorf("用不存在的模型名请求时不应有候选，实际 %d 个", len(cands))
	}
}
