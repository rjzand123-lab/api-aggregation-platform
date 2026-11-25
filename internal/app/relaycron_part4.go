// 本文件由 relaycron.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

// sortCreditTasks 按 at 升序（最久未刷新的优先）
func sortCreditTasks(tasks []creditTask) {
	for i := 1; i < len(tasks); i++ {
		for j := i; j > 0 && tasks[j].at < tasks[j-1].at; j-- {
			tasks[j], tasks[j-1] = tasks[j-1], tasks[j]
		}
	}
}

// sortCheckinTasks 按 next 升序（最先到的优先）
func sortCheckinTasks(tasks []checkinTask) {
	for i := 1; i < len(tasks); i++ {
		for j := i; j > 0 && tasks[j].next < tasks[j-1].next; j-- {
			tasks[j], tasks[j-1] = tasks[j-1], tasks[j]
		}
	}
}
