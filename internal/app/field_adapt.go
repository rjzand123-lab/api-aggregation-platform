// 通用字段适配层：流水线调度
//
// 本文件只负责「调度」——按语义依次走识别 → 归一 → 渲染，
// 并决定「拒绝还是降级」。具体语义的编解码在 field_codecs.go，
// 形态解析在 field_form.go + field_baseline.go，
// 上游拒绝的识别与学习在 field_reject.go。
//
// 语义与接口定义见 field_semantic.go。
package app

import (
	"strings"
)

// relayProtoPassthrough 反代渠道原样透传（它们有各自的私有协议，
// 网关不该按 OpenAI 语义改写；见 prepare.go 里 workbuddy/trae 的历史处理）
func relayProtoPassthrough(proto string) bool {
	switch strings.ToLower(strings.TrimSpace(proto)) {
	case "workbuddy", "trae", "qoder", "gemini-cli", "kiro", "iflow":
		return true
	}
	return false
}

// AdaptFields 通用字段适配主入口
//
// 流水线：对每种语义 → 识别 → 归一 → 渲染 → 记忆。
// 语义之间的处理相互独立；任一语义拒绝即整体拒绝（宁可明确报错）。
func (a *App) AdaptFields(body map[string]any, ctx AdaptContext) AdaptResult {
	res := AdaptResult{Body: body}

	// 反代渠道：原样透传，不做语义改写。
	//
	// 这些渠道的私有协议与 OpenAI 语义并不等价（例如 trae 的 thinking 是
	// 它自己的层级），按 OpenAI 语义改写反而会破坏它们。
	if relayProtoPassthrough(ctx.Proto) {
		return res
	}

	// 已探测出的「该源不认的字段」：先记下来，渲染时避开
	unsupported := a.UnsupportedFields(ctx.SourceID)

	for _, codec := range allFieldCodecs() {
		// ① 识别
		value, ok := codec.Detect(body)
		if !ok {
			continue
		}
		// ② 归一由 codec.Detect 内部完成（返回的已是内部统一值）

		// ③ 渲染：先摘掉该语义的所有客户端字段，再按目标形态重建
		cleaned := copyMap(res.Body)
		removedAny := false
		for _, f := range codec.Fields() {
			if _, has := cleaned[f]; has {
				delete(cleaned, f)
				removedAny = true
			}
		}

		form := a.fieldFormFor(ctx, codec.Semantic())
		if form == "" {
			// ① 形态未知：不敢动，保留客户端原字段（清掉的不算）。
			//    未知 ≠ 不支持，猜一个形态反而可能让请求被 400。
			res.Notes = append(res.Notes,
				string(codec.Semantic())+"：上游形态未知，原样透传")
			continue
		}

		// ② 该源明确不支持该语义（FormNone）：走密钥级兼容策略
		//
		//    三种策略见 field_compat.go：严格报错 / 尝试转换 / 直接舍弃。
		//    必须由用户明确选择，不能悄悄替用户决定——静默舍弃会让客户端
		//    拿到与预期相反的结果（要关思考却拿到思考结果）。
		if form == string(FormNone) || a.fieldUnsupported(unsupported, codec.Semantic()) {
			handled, note, reject, hint := a.applyCompatPolicy(ctx, codec, value, cleaned, form)
			if reject != "" {
				res.Reject = reject
				res.RejectHint = hint
				return res
			}
			res.Notes = append(res.Notes, note)
			if handled {
				res.Body = cleaned
				res.Applied = res.Applied || removedAny
			}
			continue
		}

		// ③ 能力已知且可表达：渲染前再拦一次「关不掉思考」的情况
		if codec.Semantic() == SemThinking {
			if rj, hint := a.thinkingDisableGuard(ctx, value); rj != "" {
				res.Reject = rj
				res.RejectHint = hint
				return res
			}
		}

		if !codec.Render(cleaned, value, form) {
			// 渲染失败：同样交给兼容策略裁决
			handled, note, reject, hint := a.applyCompatPolicy(ctx, codec, value, cleaned, form)
			if reject != "" {
				res.Reject = reject
				res.RejectHint = hint
				return res
			}
			res.Notes = append(res.Notes, note)
			if handled {
				res.Body = cleaned
				res.Applied = res.Applied || removedAny
			}
			continue
		}
		res.Body = cleaned
		res.Applied = true
		res.Notes = append(res.Notes,
			string(codec.Semantic())+"：已按 "+form+" 渲染")
	}
	return res
}

// fieldUnsupported 该语义是否在该源的不支持清单里
func (a *App) fieldUnsupported(unsupported []string, sem FieldSemantic) bool {
	for _, f := range unsupported {
		if strings.HasPrefix(f, "sem:") && FieldSemantic(strings.TrimPrefix(f, "sem:")) == sem {
			return true
		}
	}
	return false
}

// allFieldCodecs 当前注册的所有语义编解码器
//
// 新增语义只要在这里注册即可接入流水线，无需改动调用方。
func allFieldCodecs() []FieldCodec {
	return []FieldCodec{
		thinkingCodec{},
		maxTokensCodec{},
		stopCodec{},
	}
}
