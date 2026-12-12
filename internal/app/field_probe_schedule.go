// 探测调度：新源保存后的异步探测、以及调度器的逐轮补探。
//
// 从 field_probe_auto.go 按职责拆出（原文件超 200 行硬上限）：
// 那个文件管「怎么探」（探测执行与退避），本文件管「什么时候探」。
//
// 两条自动路径：
//  1. 保存源后立即异步探测（不阻塞保存响应，失败不影响保存）
//  2. 调度器每轮补探一个源，兜住漏网的与新勾选的模型
//
// 关联：field_probe_auto.go（ProbeThinkingForSource / probeThinkWithBackoff）、
// thinking_probe.go（单模型探测本体）、thinking_cap_persist.go（档位落库）。
package app

import (
	"sync"
	"time"
)

// ScheduleProbeNewSource 保存源后异步探测（不阻塞调用方）
//
// 为什么异步：探测要发若干条真实请求、耗时数秒。若同步做，
// 管理员保存一个源要等十几秒，体验很差，而且探测失败不该影响保存结果。
//
// 探测两件事：
//  1. 思考形态与档位（thinking 字段认哪种写法、支持哪几档强度）
//  2. **模型目录** —— 拉 /models（反代走各自专属目录），据此自动填充
//     上下文窗口 / 最大输出 / 工具调用能力。
func (a *App) ScheduleProbeNewSource(sourceID int) {
	if sourceID <= 0 {
		return
	}
	go func() {
		// 轻微延迟：等保存事务提交、缓存清理完成
		time.Sleep(2 * time.Second)
		a.ProbeThinkingForSource(sourceID)
		// 再拉一次模型目录：内部会按协议分派（反代走专属目录），
		// 并在解析时自动把窗口/输出上限/工具能力写入 model_meta。
		if src := a.LoadSource(sourceID); src != nil {
			a.ProbeModels(src)
		}
	}()
}

// probeOnce 进程内去重：同一轮调度里不重复探同一个源
var probeOnce sync.Map

// ProbeMissingSources 补探「还有模型没探测过」的源（供调度器每轮调用）
//
// 返回本轮探测了多少个源。为防止拖慢调度，每轮最多探 1 个——
// 这样即使很多源未探测，也不会在某一轮里集中打上游（容易触发整体限流）。
//
// 目标模型的选择：取该源**第一个还没有能力结论的已勾选模型**，
// 逐轮推进即可覆盖全部已勾选模型；不去遍历 model_meta 的全量目录，
// 未勾选的模型不该消耗上游额度（详见 file_probe_auto.go 的说明）。
func (a *App) ProbeMissingSources() int {
	// 按「最近 24h 实际调用量」降序：流量大的源优先拿到档位数据。
	//
	// 为什么不能按 id 排：线上表现是 WorkBuddy 占 87% 流量、id 却排在第 10 位，
	// 每个源一轮要等一分钟，于是最该修的源最后才被探到——档位数据晚到多久，
	// 客户端就在「思考被压到最低档」的状态下多跑多久。
	// 流量为准也让「没人用的源」自然排到队尾，不浪费上游额度。
	rows, err := a.DB.Query(
		`SELECT s.id, s.name, s.models, s.protocol, COALESCE(v.n, 0) AS recent
		   FROM api_sources s
		   LEFT JOIN (
		     SELECT source_id, COUNT(*) AS n FROM request_logs
		      WHERE created_at >= NOW() - INTERVAL 24 HOUR
		      GROUP BY source_id
		   ) v ON v.source_id = s.id
		  WHERE s.status = 1
		  ORDER BY recent DESC, s.id`)
	if err != nil {
		return 0
	}
	probed := 0
	for _, row := range rows {
		if probed >= 1 {
			break // 每轮最多一个，避免集中探测触发限流
		}
		sid := intOf(row, "id")
		isRelay := relayProtoPassthrough(strOf(row, "protocol"))
		models := jsonStrings(strOf(row, "models"))
		if len(models) == 0 {
			continue
		}
		if _, busy := probeOnce.LoadOrStore(sid, true); busy {
			continue
		}
		src := a.LoadSource(sid)
		if src == nil {
			probeOnce.Delete(sid)
			continue
		}
		// 找第一个还没有结论的已勾选模型；全都探过就跳过该源。
		// 用 Resolve 而不是只看 Redis：结论落库能撑 7 天，只看 Redis
		// 会在 24h 后把「已经知道」误判成「没探过」，天天白探一轮。
		for _, m := range models {
			if a.ResolveThinkCapability(src, m).Known() {
				continue
			}
			if isRelay {
				a.probeOneRelayModel(src, m)
			} else {
				a.probeThinkWithBackoff(src, m)
			}
			probed++
			break
		}
		probeOnce.Delete(sid)
		if probed > 0 {
			break
		}
	}
	return probed
}
