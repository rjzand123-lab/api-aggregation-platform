// 输入预算探测的**调度**：什么时候探、探哪个、结果怎么落库。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"log"
	"sync"
	"time"
)

// inputProbeOnce 进程内去重：同一 (源,模型) 只探一次
//
// 与 maxoutput_probe.go 的 maxOutProbeState 同一思路：探测有成本，
// 探过就不再探（结论已落库，重启后由「库里已有值就跳过」兜住）。
var inputProbeOnce sync.Map

// ScheduleInputBudgetProbe 为某源安排一次异步输入预算探测
//
// 调用点可能在请求路径或保存源之后，因此必须**立即返回**。
func (a *App) ScheduleInputBudgetProbe(sourceID int) {
	if sourceID <= 0 || !a.AutoProbeEnabled() {
		return
	}
	key := Itoa(sourceID)
	if _, busy := inputProbeOnce.LoadOrStore(key, true); busy {
		return
	}
	go func() {
		defer inputProbeOnce.Delete(key)
		// 轻微延迟：等保存事务提交、缓存清理完成
		time.Sleep(2 * time.Second)
		a.probeInputBudgetForSource(sourceID)
	}()
}

// probeInputBudgetForSource 对该源「还没有输入预算」的已勾选模型逐个探测
//
// 只探 api_sources.models 里**已勾选启用**的模型：
// 未勾选的模型本来就不对外提供，探它纯属浪费上游额度
// （与 field_probe_auto.go 的原则一致）。
func (a *App) probeInputBudgetForSource(sourceID int) int {
	return a.probeInputBudgetForSourceEx(sourceID, false)
}

// probeInputBudgetForSourceEx force=true 时忽略失败冷却（管理员手动触发）。
func (a *App) probeInputBudgetForSourceEx(sourceID int, force bool) int {
	src := a.LoadSource(sourceID)
	if src == nil {
		return 0
	}
	sourceName := strOf(src, "name")
	models := jsonStrings(strOf(src, "models"))
	if len(models) == 0 {
		return 0
	}
	probed := 0
	for _, model := range models {
		// 已有预算值（人工填的或历史反推的）→ 不再探测
		if a.ModelCapInt(sourceID, model, "input_budget_tokens") != nil {
			continue
		}
		// 失败冷却：同一对象失败后逐步拉长间隔，避免每分钟重复消耗额度
		ckey := probeCooldownKey("input_budget", sourceID, model)
		if !force && probeInCooldown(ckey) {
			continue
		}
		res := a.probeInputBudgetOnce(src, model)
		if res.Budget <= 0 {
			probeMarkFailure(ckey)
			a.RecordProbeLog(ProbeLogEntry{
				Kind: "input_budget", SourceID: sourceID, SourceName: sourceName,
				Model: model, OK: false, Steps: res.Steps, Note: res.Note,
			})
			log.Printf("输入预算探测: 源%d 模型%s 未得出结论（%s，%d 步）",
				sourceID, model, res.Note, res.Steps)
			continue
		}
		probeMarkSuccess(ckey)
		a.writeInputBudgetIfTighter(sourceID, model, res.Budget)
		a.RecordProbeLog(ProbeLogEntry{
			Kind: "input_budget", SourceID: sourceID, SourceName: sourceName,
			Model: model, OK: true, Tokens: res.Budget, Steps: res.Steps, Note: res.Note,
		})
		log.Printf("输入预算探测: 源%d 模型%s → %d token（%d 步）",
			sourceID, model, res.Budget, res.Steps)
		probed++
		// 逐模型之间留间隔：同一源连续请求过多会被上游限流
		time.Sleep(probeBackoff)
	}
	if probed > 0 {
		a.ModelMetaInvalidate()
	}
	return probed
}

// ProbeInputBudgetForSourceSync 同步探测单个源（供后台手动触发）
// 详细决策记录已移入知识库与提交说明。
func (a *App) ProbeInputBudgetForSourceSync(sourceID int) int {
	return a.probeInputBudgetForSourceEx(sourceID, true)
}

// ProbeMissingInputBudgets 调度器每轮补探一个源（供定时任务调用）
// 详细决策记录已移入知识库与提交说明。
func (a *App) ProbeMissingInputBudgets() int {
	if !a.AutoProbeEnabled() {
		return 0
	}
	rows, err := a.DB.Query(
		`SELECT s.id, COALESCE(v.n, 0) AS recent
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
	for _, row := range rows {
		sid := intOf(row, "id")
		if sid <= 0 {
			continue
		}
		if a.probeInputBudgetForSource(sid) > 0 {
			return 1
		}
	}
	return 0
}
