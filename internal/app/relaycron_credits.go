// 本文件承接 RelayCronRun 的「积分刷新」阶段。
//
// 抽出来的原因：这段里有两个只能靠注释活下来的坑——
// nil 指针字段不能进 map（MySQL 1366），以及写库失败必须计入 Failed。
// 它们属于积分刷新的语义，不该混在调度主流程里。
package app

import "log"

// relayCronRunCredits 执行本轮积分刷新，最多 RelayCreditsPerRun 个
//
// 调用前 creditTasks 必须已排序（最久未刷新的在前）。
func (a *App) relayCronRunCredits(sum *RelayCronSummary, creditTasks []creditTask) {
	for i := 0; i < len(creditTasks) && i < RelayCreditsPerRun; i++ {
		t := creditTasks[i]
		r := a.RelayAccountCredits(t.protocol, t.plain, t.keyID)
		if r.OK {
			cv := relayCreditsSnapshot(r)
			// 不再丢弃写库错误：失败要计入 Failed，否则日志报「成功」而库里没变
			if e := a.RelayStateSaveCredits(t.sid, t.key, cv, ""); e != nil {
				log.Printf("积分保存失败 sid=%d: %v", t.sid, e)
				sum.CreditsFailed++
				continue
			}
			sum.Credits++
			a.RelayCreditsClearQuotaLock(t.keyID, r.Remain)
		} else {
			_ = a.RelayStateSaveCredits(t.sid, t.key, nil, r.Error)
			sum.CreditsFailed++
		}
	}
}

// relayCreditsSnapshot 把积分查询结果转成写库字段
//
// 只带非 nil 字段：Total/Consumed/Ratio 是指针，某些渠道只返回 remain。
// nil 指针塞进 map 会被拼成 '<nil>'，MySQL 1366 整条更新失败。
func relayCreditsSnapshot(r RelayCreditsResult) map[string]any {
	cv := map[string]any{"remain": r.Remain}
	if r.Total != nil {
		cv["total"] = *r.Total
	}
	if r.Consumed != nil {
		cv["consumed"] = *r.Consumed
	}
	if r.Ratio != nil {
		cv["ratio"] = *r.Ratio
	}
	if len(r.Packages) > 0 {
		cv["packages"] = r.Packages
	}
	return cv
}
