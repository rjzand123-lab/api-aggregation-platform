// 全量权限矩阵回归测试：密钥类型 × 档位掩码 × 源 / 模型。
//
// 为什么要有这份测试：权限判定分散在三处（SourceAllowedFor 选源、
// ModelsList 列表、abilities 索引过滤），任何一处漏判都是越权。
// 这里穷举所有组合，把「某类型密钥看到了不该看的源」钉死为测试失败。
//
// 两个必须注意的测试陷阱（本文件因此不使用 SourceCandidates 判断权限）：
//
//  1. SourceRateLimited 每调用一次就 Redis INCR（默认 60/分钟上限）。
//     矩阵规模是 8类型×16掩码×15模型，同一个源会被打上百次 → 越过限流线
//     → 后续候选全空。若用它断言「能选到源」，会得到大量假阳性。
//     权限的真相是 SourceAllowedFor（不含限流/冷却）。
//
//  2. 模型列表行的 mid 是**源内真名**，不是对外请求名。配了别名时两者不同
//     （如 ID=deepseek/deepseek-flash，mid=DeepSeek-V4.1-Flash-1017-Event）。
//     要用 ID 去掉前缀后的裸名去比对，那才是客户端真正发送的名字。
package app

import (
	"fmt"
	"strings"
	"testing"
)

// keyTypeCases 全部 8 种密钥类型（nil=超级密钥）
func keyTypeCases() []struct {
	Name string
	KT   *int
} {
	p := func(v int) *int { return &v }
	return []struct {
		Name string
		KT   *int
	}{
		{"超级(nil)", nil}, {"免费(0)", p(0)}, {"中等(1)", p(1)}, {"高级(2)", p(2)},
		{"通用(3)", p(3)}, {"付费(4)", p(4)}, {"全权限(5)", p(5)}, {"反代(6)", p(6)},
	}
}

// canRelay 该密钥类型是否允许访问反代源
func canRelay(kt *int) bool { return kt == nil || *kt == 5 || *kt == 6 }

// TestPermissionMatrixNoEscalation 穷举权限矩阵，任何越权组合都失败
func TestPermissionMatrixNoEscalation(t *testing.T) {
	a := testApp(t)
	sources := a.SourcesEnabled()
	if len(sources) == 0 {
		t.Skip("库里没有启用源")
	}

	violations, checked := 0, 0
	seen := map[string]bool{}
	report := func(msg string) {
		if seen[msg] {
			return
		}
		seen[msg] = true
		violations++
		t.Error(msg)
	}

	for _, k := range keyTypeCases() {
		for mask := 0; mask < 16; mask++ {
			m := mask
			for _, src := range sources {
				ok := a.SourceAllowedFor(k.KT, src, &m)
				checked++
				if !ok {
					continue
				}
				relay := IsRelaySource(src)
				tier := intOf(src, "tier")
				// 越权 A：非反代权限的密钥看到反代源
				if relay && !canRelay(k.KT) {
					report(fmt.Sprintf("越权A: %s mask=%d 放行反代源 #%d(%s)",
						k.Name, m, intOf(src, "id"), strOf(src, "name")))
				}
				// 越权 B：普通源的档位位未授予却被放行
				if !relay && m&(1<<uint(tier)) == 0 {
					report(fmt.Sprintf("越权B: %s mask=%d 放行 tier=%d 源 #%d(%s)",
						k.Name, m, tier, intOf(src, "id"), strOf(src, "name")))
				}
			}
		}
	}
	fmt.Printf("权限矩阵：%d 组合（%d 类型 × 16 掩码 × %d 源），越权 %d 处\n",
		checked, len(keyTypeCases()), len(sources), violations)
}

// TestModelListMatchesPermissions /v1/models 列出的模型必须有权限可达的源
//
// 只泄漏模型名不致命，但「列出来却调不动」会让用户以为密钥配置错了；
// 反过来「列出来的模型对应他无权访问的源」则是权限展示错误。
func TestModelListMatchesPermissions(t *testing.T) {
	a := testApp(t)
	sources := a.SourcesEnabled()
	if len(sources) == 0 {
		t.Skip("库里没有启用源")
	}

	bad := 0
	for _, k := range keyTypeCases() {
		// mask=0 表示不授予任何公共档位（纯反代密钥），此时列表只该反代可达，
		// 而反代源模型不进 ModelsList（它按源 models 展开），故从 1 开始
		for mask := 1; mask < 16; mask++ {
			m := mask
			rows := a.ModelsList(k.KT, nil, &m, "chat")
			for _, row := range rows {
				if row.ID == "auto" || row.mid == "" {
					continue
				}
				// 对外 ID 去掉族前缀/档位前缀 → 客户端真正发送的请求名
				bare := row.ID
				if i := strings.Index(bare, "/"); i >= 0 {
					bare = bare[i+1:]
				}
				reachable := 0
				for _, s := range sources {
					if SourceSupports(s, bare) && a.SourceAllowedFor(k.KT, s, &m) {
						reachable++
					}
				}
				if reachable == 0 {
					bad++
					if bad <= 8 {
						t.Errorf("列表含 %q（请求名 %s）但无权限可达的源：%s mask=%d",
							row.ID, bare, k.Name, m)
					}
				}
			}
		}
	}
	fmt.Printf("模型列表一致性：不一致 %d 处\n", bad)
}

// TestFailoverKeepsTierHint 显式档位前缀的请求，切备源时不得漂到别的档位
//
// 事故：tryBackups 构造 SelectCtx 时漏传 TierHint，主源失败后 SourceCandidates
// 在**所有**可达档位里重排，于是「高级/deepseek-flash」可能落到 tier=0 的免费源。
// 这既是语义错误（用户用前缀表达的意图是「只要这一档」），也可能造成计费差异。
func TestFailoverKeepsTierHint(t *testing.T) {
	a := testApp(t)
	p := func(v int) *int { return &v }

	// 找跨档同名模型（同一对外名在多个档位都有源）
	modelTiers := map[string]map[int]bool{}
	for _, s := range a.SourcesEnabled() {
		if IsRelaySource(s) {
			continue
		}
		tier := intOf(s, "tier")
		am := SourceAliasMap(s)
		for _, m := range jsonStrings(strOf(s, "models")) {
			if m == "*" || m == "" {
				continue
			}
			pub := m
			if al, ok := am[m]; ok {
				pub = al
			}
			if modelTiers[pub] == nil {
				modelTiers[pub] = map[int]bool{}
			}
			modelTiers[pub][tier] = true
		}
	}

	tested := 0
	for model, tiers := range modelTiers {
		if len(tiers) < 2 {
			continue
		}
		for wantTier := range tiers {
			kt := p(5) // 全权限，保证各档都可见，才测得出漂移
			mask := 15
			hint := wantTier

			primary := a.PickSource(model, SelectCtx{KeyType: kt, TierMask: &mask, TierHint: &hint})
			if primary == nil {
				continue
			}
			if got := intOf(primary, "tier"); got != wantTier {
				t.Errorf("主源档位=%d，期望 %d（模型 %s）", got, wantTier, model)
			}

			// 模拟 tryBackups 的修复后调用：必须带 TierHint
			backup := a.PickSourceAfter(model, intOf(primary, "id"), SelectCtx{
				KeyType: kt, TierMask: &mask, TierHint: &hint,
			})
			tested++
			if backup == nil {
				continue // 该档没有第二个源，正确行为是不跨档
			}
			if got := intOf(backup, "tier"); got != wantTier {
				t.Errorf("❌ 档位漂移：模型 %s 请求档位=%d，备源 #%d 是 tier=%d",
					model, wantTier, intOf(backup, "id"), got)
			}
		}
	}
	fmt.Printf("failover 档位保持：验证 %d 个跨档场景\n", tested)
}