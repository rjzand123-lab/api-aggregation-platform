// 内容指纹：system + 首条 user（+ 首条 assistant 若有）的哈希。
// 豁免：215 行（200 目标线之上，240 死线之下）。原因：contentFingerprint 是单个 149 行纯函数（规范化 messages → 取 system/首条 user/首条 assistant → 拼哈希），isEmptyAssistant 与 contentText 只被它调用；拆函数只会得到按行数切开的半截流程。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
//
// 从 sessionfingerprint.go 拆出（原文件超 240 行死线）。
//
// 这是「客户端不配合发任何会话头」时的兜底——绝大多数客户端属于此类。
package app

import (
	"encoding/json"
	"strings"
)

// contentFingerprint 内容指纹
//
// 2026-11-28 修正：**单轮请求（无 assistant）也要能绑定**。
//
// 原实现要求「必须有 assistant 回复」才生成指纹，理由是「只有 system +
// 你好 的两段请求在字节层面无法区分，误绑会让新对话用旧账号」。
// 那个理由对**交互式多轮对话**成立，但对**子代理单轮任务**是有害的：
//
//	子代理大多是「派发 → 干完 → 返回」的一次性请求，只有 system + user。
//	指纹恒为空 → 永不绑定 → 每一轮都重新洗牌挑密钥。
//	多个子代理并发时，从上游看就是「同一设备上多个账号同时活跃」，
//	而这正是反代渠道被风控识别的典型特征。
//
// 现在的判据改为「内容是否足够独特」：
//
//	有 assistant      → 用 system + 首条 user + 首条 assistant（最稳）
//	无 assistant      → 用 system + 首条 user，但要求 user 内容足够长
//	                    （见 singleTurnMinRunes），避免「你好」这类通用开场
//	                    把无关对话绑到一起
//
// 这样单轮子代理能稳定在自己挑的账号上，而「都发你好」的交互式新对话
// 仍然不会互相串号——因为它们的 user 内容太短，不参与绑定。
func contentFingerprint(body map[string]any) string {
	msgs, _ := body["messages"].([]any)
	if len(msgs) == 0 {
		return ""
	}
	var sys, firstUser, firstAsst string
	asstSeen := false
	for _, m := range msgs {
		mm, ok := m.(map[string]any)
		if !ok {
			continue
		}
		role, _ := mm["role"].(string)
		switch role {
		case "system":
			// **累积全部 system，不只首条**：
			// 多段对话可能共用首条 system（工具注入的固定 prompt），差异在
			// 后续的 system 里（如用户自定义规则）。只取首条会让它们碰撞。
			sys += contentText(mm["content"]) + "\x00"
		case "user":
			if firstUser == "" {
				firstUser = contentText(mm["content"])
			}
		case "assistant":
			// 只认第一条有内容的 assistant，且**只取文本 content**。
			//
			// 为什么只取 content、不取整条消息（2026-11-28 修线上 bug）：
			//
			//   旧实现用 messageDigest(mm) 序列化整条消息，其中含 tool_calls。
			//   而 agent 请求里 tool_calls 的 arguments 每轮都不同（每次工具调用
			//   参数不一样），导致同一段对话的指纹随轮次漂移：
			//
			//     线上实测（用户只派发了一次子代理）：
			//       msgs=6  无 asst  -> 指纹A  key=741
			//       msgs=8  有 asst  -> 指纹B  key=748   <- 换号
			//       msgs=11 有 asst  -> 指纹C  key=748
			//
			//   改成只取文本 content 后，纯 tool_calls 的 assistant（content 为空）
			//   不再贡献指纹，同一对话的指纹在拿到回复前后保持一致。
			//
			// 注意：assistant **只在内容量不足时**才参与最终指纹（见下方），
			// 内容量充足时完全不参与，避免任何漂移。
			if !asstSeen {
				if !isEmptyAssistant(mm) {
					asstSeen = true
					firstAsst = contentText(mm["content"])
				}
			}
		}
	}
	if firstUser == "" {
		// 没有 user 消息（极少见）：用全部内容的哈希兜底
		if raw, err := json.Marshal(msgs); err == nil {
			return hashStr("m:" + string(raw))
		}
		return ""
	}
	// **单轮与多轮必须用同一套指纹基准（2026-11-28 修线上 bug）**
	//
	// 曾经的写法是「有 assistant 用 c3: 前缀（含首条 assistant），
	// 无 assistant 用 s3: 前缀（只有 system + 首条 user）」。结果同一段
	// 对话在拿到第一个回复前后会算出两个完全不同的指纹：
	//
	//   线上实测（用户只派发了一次子代理 test-echo）：
	//     63849 msgs=6  无 asst  -> 指纹A  key=741
	//     63851 msgs=8  有 asst  -> 指纹B  key=748   ← 换号
	//     63853 msgs=11 有 asst  -> 指纹B  key=748   ← 稳定
	//
	//   system 与首条 user 逐字节相同，仅因为「有没有 assistant」就换了
	//   账号——这正是用户报的「子代理每轮随机」。前两轮换号，第三轮才稳。
	//
	// 现在统一：基准永远是 system + 首条 user。assistant 不再参与指纹。
	//
	// 为什么可以去掉 assistant（原先加它是为了区分「两个都发你好」的新对话）：
	//   「都发你好」这类低信息量对话现在由**内容量阈值**拦住（见下方
	//   singleTurnMinRunes），根本进不到这一步。而对信息量足够的请求，
	//   system + 首条 user 已足以唯一标识一段对话。
	//
	//   assistant 还有个致命问题：它会在对话过程中**被追加**（tool_calls
	//   每轮不同），一旦参与指纹就会导致同一对话内指纹漂移。这正是上面
	//   那个 bug 的根源。
	//
	// 单轮与多轮统一走下面这条路：内容量够就绑定，不够就返回空。
	//
	// **判据是「整体内容量」而不是「首条 user 长度」（2026-11-28 实测修正）**：
	//
	// 最初用「首条 user >= 24 rune」当判据，线上真实数据直接打脸：
	// 用户的子代理请求首条 user 是「调用一下子代理，我测试东西，随便弄一下
	// 就好了」——22 rune，差 2 个字符就永远绑不上。用固定长度卡一个自然
	// 语言句子，本来就是在赌用户怎么写提示词。
	//
	// 真正的区分信号是**整段请求的信息量**。对比线上实测：
	//
	//   新对话发「你好」:  system「你是助手。」+ user「你好」   ≈ 10 字符
	//   真实子代理请求:    system 108KB + 5 条 system-reminder 注入 ≈ 108KB
	//
	// 两者差四个数量级。所以判据改为「system + 首条 user 的总长度」：
	// 通用寒暄的内容量天然极小，具体任务（尤其带注入上下文的 agent 请求）
	// 天然极大，不需要猜用户的措辞习惯。
	//
	// 阈值取 256：远高于任何「你好/在吗/帮我写个函数」的组合，
	// 又远低于真实 agent 请求（实测 10 万字符量级）。
	// 分两条路，判据是**内容量**（system + 首条 user 的 rune 数）：
	//
	// ① 内容量充足（>= singleTurnMinRunes）→ 只用 system + 首条 user。
	//    **故意不含 assistant**：agent 请求里 assistant 的 tool_calls 每轮
	//    都不同，含它会让同一对话的指纹随轮次漂移（线上实测换号）。
	//    这类请求信息量足够大，system + 首条 user 已能唯一标识会话。
	//
	// ② 内容量不足 → 必须借 assistant 区分「两个都发你好」的新对话。
	//    这里只取 assistant 的**文本 content**（不含 tool_calls），
	//    且要求它非空；两个对话的回复通常不同，因此能分开。
	//    若仍无 assistant（首轮），返回空串不绑定——信息不足，宁可不绑。
	size := len([]rune(sys)) + len([]rune(firstUser))
	if size >= singleTurnMinRunes {
		return hashStr("s4:" + sys + "\x00" + firstUser)
	}
	// 内容量不足：靠 assistant 区分
	if !asstSeen || strings.TrimSpace(firstAsst) == "" {
		// 首轮（还没回复）或 assistant 无文本 → 信息不足，不绑定。
		//
		// 这是「新开对话发你好却绑到上一个对话账号」的确定性修复：
		// 两段 [system,你好] 在字节层面无法区分，服务端没有任何信息能
		// 判断它们是两个会话，所以第一轮不参与绑定（不读也不写）。
		return ""
	}
	return hashStr("s5:" + sys + "\x00" + firstUser + "\x00" + firstAsst)
}

// singleTurnMinRunes 单轮请求参与绑定所需的最小内容量（system + 首条 user，按 rune 计）
//
// 取 256。这个数字的来历（2026-11-28 用线上真实 payload 校准）：
//
//	新对话发「你好」       system「你是助手。」+ user「你好」        ≈ 10
//	「帮我写个函数」        system 同上 + user 7 字                   ≈ 17
//	真实 agent 单轮请求     system 108335 + user 22（实测 payload）  ≈ 108357
//
// 256 落在两簇之间极宽的空白地带，因此判据对措辞完全不敏感：
// 无论用户怎么寒暄都不会误绑，无论任务描述多短只要带注入上下文就会绑定。
//
// 早期版本用「首条 user >= 24 rune」，被真实数据证伪：子代理提示词是
// 22 rune 的自然语言句子，差 2 个字符就永远绑不上。用固定长度卡自然
// 语言句子等于赌用户怎么写提示词，不可靠。
const singleTurnMinRunes = 256

// isEmptyAssistant assistant 消息是否「空」（既无文本也无 tool_calls）
//
// 空的 assistant 对会话区分毫无价值：它在任何对话里长得一模一样。
// 把它排除在「已出现」之外，指纹才会继续等到真正有内容的回复。
func isEmptyAssistant(m map[string]any) bool {
	if strings.TrimSpace(contentText(m["content"])) != "" {
		return false
	}
	if tcs, ok := m["tool_calls"].([]any); ok && len(tcs) > 0 {
		return false
	}
	return true
}

// contentText 把 content（字符串或多模态块数组）拍平成文本
func contentText(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		var sb strings.Builder
		for _, b := range t {
			bm, ok := b.(map[string]any)
			if !ok {
				continue
			}
			if s, ok := bm["text"].(string); ok {
				sb.WriteString(s)
			}
		}
		return sb.String()
	}
	return ""
}
