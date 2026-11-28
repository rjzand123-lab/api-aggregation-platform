// 输入预算探测的**调度**：什么时候探、探哪个、结果怎么落库。
//
// 与历史反推（inputbudget.go）的分工：
//
//	inputbudget.go      —— 有历史数据时用日志反推（零成本，优先）
//	本文件              —— 历史数据不足时才主动探测（有成本，兜底）
//
// ## 为什么必须「历史优先」
//
// 主动探测要发真实的大请求，既消耗上游额度，又有被限流的风险。
// 而历史日志里已经有「这个模型成功吃过多少 token」的事实——
// 拿事实当结论，比花额度去试更准也更安全。
//
// 所以调度顺序是：先跑一次全量反推，只对「反推不出结论」的模型主动探测。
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
	if sourceID <= 0 {
		return
	}
	key := itoa(sourceID)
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
//（与 field_probe_auto.go 的原则一致）。
func (a *App) probeInputBudgetForSource(sourceID int) int {
	src := a.LoadSource(sourceID)
	if src == nil {
		return 0
	}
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
		res := a.probeInputBudgetOnce(src, model)
		if res.Budget <= 0 {
			log.Printf("输入预算探测: 源%d 模型%s 未得出结论（%s，%d 步）",
				sourceID, model, res.Note, res.Steps)
			continue
		}
		a.writeInputBudgetIfTighter(sourceID, model, res.Budget)
		log.Printf("输入预算探测: 源%d 模型%s → %d token（%d 步）",
			sourceID, model, res.Budget, res.Steps)
		probed++
		// 逐模型之间留间隔：同一源连续请求过多会被上游限流
		time.Sleep(probeBackoff)
	}
	if probed > 0 {
		a.l1.del("model_meta_all")
	}
	return probed
}

// ProbeInputBudgetForSourceSync 同步探测单个源（供后台手动触发）
//
// 与 ScheduleInputBudgetProbe 的区别：那个是异步（保存源后用），
// 这个是同步（管理员点按钮后要立刻看到结果）。
//
// 有成本：每个还没有预算的已勾选模型都要发若干条真实大请求。
// 调用方必须是管理员显式操作，不能放在请求路径上。
func (a *App) ProbeInputBudgetForSourceSync(sourceID int) int {
	return a.probeInputBudgetForSource(sourceID)
}

// ProbeMissingInputBudgets 调度器每轮补探一个源（供定时任务调用）
//
// 每轮最多探 1 个源：探测会发真实大请求，集中探容易触发整体限流
//（与 ProbeMissingSources 的节流策略一致）。
//
// 排序按「最近 24h 调用量」降序：流量大的源优先拿到准确预算，
// 因为它们最可能踩到超限（见 field_probe_schedule.go 的同类说明）。
func (a *App) ProbeMissingInputBudgets() int {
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
