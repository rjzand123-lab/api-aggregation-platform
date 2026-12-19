// 探测调度：新源保存后异步探测，以及调度器每轮补探一个模型。
// 候选顺序来自 probe_source_order.go 的内存快照，本文件不查库。
package app

import (
	"sync"
	"time"
)

// ScheduleProbeNewSource 保存源后异步探测（不阻塞调用方）。
// 探测思考形态与档位，以及模型目录（据此回填窗口/输出上限/工具能力）。
// 必须异步：探测要发若干条真实请求，同步做会让保存等十几秒。
func (a *App) ScheduleProbeNewSource(sourceID int) {
	if sourceID <= 0 || !a.AutoProbeEnabled() {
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

// ProbeMissingSources 补探「还有模型没探测过」的源（调度器每轮调用）。
// 每轮最多探 1 个模型：探测要真打上游，集中探会触发整体限流。
// 全程只读内存快照与能力缓存，不查库（详见文件头）。
func (a *App) ProbeMissingSources() int {
	if !a.AutoProbeEnabled() {
		return 0
	}
	rows := a.probeSourceOrder()
	for _, row := range rows {
		sid := intOf(row, "id")
		isRelay := relayProtoPassthrough(strOf(row, "protocol"))
		models := jsonStrings(strOf(row, "models"))
		if len(models) == 0 {
			continue
		}
		// 先找「还没有结论」的模型。只看两层缓存，**不查库**：
		// 这一步每分钟都要跑一遍，不能为每个源挂一次 SELECT。
		target := ""
		for _, m := range models {
			if !a.capabilityKnownCached(sid, m) {
				target = m
				break
			}
		}
		if target == "" {
			continue // 该源全部模型都有结论了
		}
		if _, busy := probeOnce.LoadOrStore(sid, true); busy {
			return 0
		}
		// 只有真的要探，才去读这一行源配置（每分钟最多一次）
		src := a.LoadSource(sid)
		if src == nil {
			probeOnce.Delete(sid)
			continue
		}
		ckey := probeCooldownKey("thinking", sid, target)
		if probeInCooldown(ckey) {
			probeOnce.Delete(sid)
			continue
		}
		sourceName := strOf(src, "name")
		if isRelay {
			ok := a.probeOneRelayModel(src, target)
			if ok {
				probeMarkSuccess(ckey)
			} else {
				probeMarkFailure(ckey)
			}
			a.RecordProbeLog(ProbeLogEntry{Kind: "relay_effort", SourceID: sid, SourceName: sourceName, Model: target, OK: ok})
		} else {
			cap, note := a.probeThinkWithBackoff(src, target)
			if cap.Known() {
				probeMarkSuccess(ckey)
			} else {
				probeMarkFailure(ckey)
			}
			a.RecordProbeLog(ProbeLogEntry{Kind: "thinking", SourceID: sid, SourceName: sourceName, Model: target, OK: cap.Known(), Note: note})
		}
		probeOnce.Delete(sid)
		return 1
	}
	return 0
}
