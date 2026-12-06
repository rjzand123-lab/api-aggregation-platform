// Trae 账号接口的 PHP 语义映射层——对应 PHP common/trae-account.php 的调用方契约。
//
// 具体实现按职责拆到三个文件：
//   - trae_account_util.go  基址/域名白名单/数值归一/错误构造
//   - trae_checkin.go       签到状态查询
//   - trae_claim.go         签到领取（含 9074 换号重试）
//
// 本文件只保留 TraeCheckin：它是 relay_account_checkin 的适配层，
// 把 Trae 的业务状态翻译成 PHP 那套 claimed/already/unsupported/failed。
package app

// 重写 TraeCheckin：返回 PHP 语义的状态（对齐 relay_account_checkin）
//
// accountKey 用于签到换号后写回设备覆盖档；调用方拿不到时传空即可
// （签到照常，只是下次会再撞一轮 9074）。
func (a *App) TraeCheckin(c map[string]any, accountKey ...string) TraeCheckinResult {
	key := ""
	if len(accountKey) > 0 {
		key = accountKey[0]
	}
	status, msg, _ := a.TraeClaimCheckinKeyed(c, key)
	// PHP 映射：claimed→claimed, already-claimed→already, disabled→unsupported, failed→failed
	mapped := status
	switch status {
	case "claimed":
		mapped = "claimed"
	case "already-claimed":
		mapped = "already"
	case "disabled":
		mapped = "unsupported"
	default:
		mapped = "failed"
	}
	ok := mapped == "claimed" || mapped == "already" || mapped == "unsupported"
	return TraeCheckinResult{OK: ok, Status: mapped, Message: msg}
}
