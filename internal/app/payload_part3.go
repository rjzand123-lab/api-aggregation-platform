// 本文件由 payload.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"os"
	"time"
)

// PayloadPurgeAll 清空全部载荷文件；返回删除文件数
func (a *App) PayloadPurgeAll() int {
	root := a.PayloadRoot()
	entries, err := os.ReadDir(root)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		name := e.Name()
		if !payloadRelRe.MatchString(name + "/x") {
			continue
		}
		n += a.PayloadPurgeDay(name)
	}
	return n
}

// ---------------------------------------------------------------- 降级告警

// PayloadAlertKey settings 键名：载荷落盘降级状态
const PayloadAlertKey = "payload_degraded"

// payloadAlertThrottle 降级重试写入间隔（秒）
//
// 失败路径很热（每条请求都失败），节流避免每条失败都写库。
const payloadAlertThrottle = 60

// PayloadAlertState 载荷落盘降级状态
type PayloadAlertState struct {
	Since  string
	Last   string
	Count  int
	Reason string
}

// PayloadAlertGet 读取当前降级状态；正常状态返回 nil
func (a *App) PayloadAlertGet() *PayloadAlertState {
	raw := a.SettingGet(PayloadAlertKey, "")
	if raw == "" {
		return nil
	}
	var d map[string]any
	if json.Unmarshal([]byte(raw), &d) != nil {
		// 值不是 JSON：原样当原因返回，避免告警信息丢失
		return &PayloadAlertState{Reason: raw}
	}
	return &PayloadAlertState{
		Since:  strOf(d, "since"),
		Last:   strOf(d, "last"),
		Count:  intOf(d, "count"),
		Reason: strOf(d, "reason"),
	}
}

// PayloadAlertMark 标记一次载荷落盘失败（节流写入）
func (a *App) PayloadAlertMark(reason string) {
	now := a.Now()
	nowStr := now.Format("2006-01-02 15:04:05")
	cur := a.PayloadAlertGet()

	if cur != nil && cur.Last != "" {
		if t, err := a.ParseLocal(cur.Last); err == nil {
			if now.Sub(t) < payloadAlertThrottle*1e9 {
				return // 节流窗口内：状态已记过，不重复写库
			}
		}
	}

	since := nowStr
	count := 1
	if cur != nil {
		if cur.Since != "" {
			since = cur.Since
		}
		count = cur.Count + 1
	}
	reason = truncateRunes(reason, 300)
	state := map[string]any{
		"since":  since,
		"last":   nowStr,
		"count":  count,
		"reason": reason,
	}
	b, _ := json.Marshal(state)
	_ = a.SettingPut(PayloadAlertKey, string(b))
}

// PayloadAlertClear 载荷重新落盘成功 → 清除降级状态
//
// 正常状态下只多一条 settings 主键查询，不产生写入。
func (a *App) PayloadAlertClear() {
	if a.PayloadAlertGet() == nil {
		return
	}
	_ = a.SettingPut(PayloadAlertKey, "")
}

// truncateRunes 按字符截断（不切坏多字节字符）
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// ParseLocal 解析站点时区的 "YYYY-MM-DD HH:MM:SS"
func (a *App) ParseLocal(s string) (time.Time, error) {
	return time.ParseInLocation("2006-01-02 15:04:05", s, a.locOrUTC())
}

// PayloadStore 一次请求载荷的存储编排（写文件失败自动降级并告警）
//
// 这是给调用方（写日志处）用的高层入口：
//   - 落盘成功 → 清除降级告警，返回相对路径
//   - 落盘失败 → 标记降级，返回内联正文/分段（调用方写库）
func (a *App) PayloadStore(body, errorBody *string) (relPath string, inlineBody, inlineError *string, parts []PayloadPart) {
	if body == nil && errorBody == nil {
		return
	}
	res := a.PayloadWrite(body, errorBody)
	if res.Error == "" {
		a.PayloadAlertClear()
		return res.Path, nil, nil, nil
	}
	a.PayloadAlertMark(res.Error)
	inlineBody, inlineError, parts = PayloadDBFallback(body, errorBody)
	return
}

// PayloadDetail 后台「查看请求」用：文件优先，缺失则回落到库里正文
func (a *App) PayloadDetail(logID int64) (requestBody, upstreamError, path string) {
	row, err := a.DB.QueryRow(
		"SELECT request_body, upstream_error, payload_path FROM request_logs WHERE id = ?", logID)
	if err != nil || row == nil {
		return "", "", ""
	}
	requestBody = strOf(row, "request_body")
	upstreamError = strOf(row, "upstream_error")
	path = strOf(row, "payload_path")

	// 文件优先（完整无截断）；读不到再用库里的
	if path != "" {
		if d := a.PayloadRead(path); d != nil {
			if v, ok := d["request_body"].(string); ok && v != "" {
				requestBody = v
			}
			if v, ok := d["upstream_error"].(string); ok && v != "" {
				upstreamError = v
			}
		}
	}
	// 库内分段正文（落盘降级场景）
	if p := a.PayloadPartsRead(logID, "request"); p != "" {
		requestBody = p
	}
	if p := a.PayloadPartsRead(logID, "error"); p != "" {
		upstreamError = p
	}
	return
}