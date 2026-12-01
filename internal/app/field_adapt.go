// 通用字段适配层：流水线调度
//
// 本文件只负责「调度」——按语义依次走识别 → 归一 → 渲染，
// 并在渲染不了时按密钥的三档策略收尾。具体语义的编解码在 field_codecs.go，
// 形态解析在 field_form.go + field_baseline.go，
// 上游拒绝的识别与学习在 field_reject.go / field_convert_retry.go。
//
// 三档策略的落点（见 field_compat.go 的说明）：
//
//	passthrough   整段跳过，body 一个字都不动
//	convert_only  尝试转换；转不了就**原样发送**，交给上游裁决
//	ensure        尝试转换；转不了就**丢弃该字段**，保证请求可用（默认）
//
// 注意「转换」本身始终要做（passthrough 除外）——三档的区别只在于
// 「转换失败之后怎么办」，不是「要不要转换」。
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
	case "workbuddy", "trae", "qoder", "gemini-cli", "kiro", "iflow", "doubao":
		return true
	}
	return false
}

// AdaptFields 通用字段适配主入口
//
// 流水线：对每种语义 → 识别 → 归一 → 渲染 → 按策略收尾。
// 语义之间的处理相互独立。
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
		// ① 识别：客户端没表达该语义就跳过，绝不主动干预
		value, ok := codec.Detect(body)
		if !ok {
			continue
		}

		// ② 原样透传档：一个字都不动，上游报错原样回传。
		//    必须在这里短路——下面所有分支都会改写 body。
		if ctx.Compat.PolicyFor(codec.Semantic()) == CompatPassthrough {
			res.Notes = append(res.Notes,
				string(codec.Semantic())+"：原样透传（密钥策略 passthrough）")
			continue
		}

		// ③ 摘掉该语义的所有客户端字段，准备按目标形态重建
		cleaned := copyMap(res.Body)
		removedAny := false
		for _, f := range codec.Fields() {
			if _, has := cleaned[f]; has {
				delete(cleaned, f)
				removedAny = true
			}
		}

		form := a.fieldFormFor(ctx, codec.Semantic())

		// ④ 尝试转换：形态已知且该源没被判为不支持时，按形态渲染
		if form != "" && form != string(FormNone) &&
			!a.fieldUnsupported(unsupported, codec.Semantic()) {

			// 「关不掉思考」优先按策略处理，不要盲目渲染后撞上游 400
			//
			// 2026-11-30 修（P0）：旧实现在 convert_only（默认档）下
			// 「原样透传 + continue」，于是客户端明确要求 OFF 却拿到思考结果。
			// 现在 thinkingDisableBlocked 只在「支持思考但关不掉」时返回非空，
			// 此时默认**明确拒绝**（不再静默），只有密钥显式配 ensure/passthrough
			// 才会走到这里（它返回空串，走正常流程）。
			if codec.Semantic() == SemThinking {
				if rj := a.thinkingDisableBlocked(ctx, value); rj != "" {
					res.Reject = rj
					res.RejectHint = "在后台「密钥 → 兼容设置」里把 thinking 策略改为 ensure 可接受降级"
					return res
				}
			}

			if codec.Render(cleaned, value, form) {
				res.Body = cleaned
				res.Applied = true
				res.Notes = append(res.Notes,
					string(codec.Semantic())+"：已按 "+form+" 渲染")
				continue
			}
		}

		// ⑤ 转换失败：按三档策略收尾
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
