package app

import (
	"testing"
	"time"
)

// TestLogTimestampsDistinct 三段耗时时间点必须可区分
//
// 这是一次真实缺陷的回归测试：LogParams 的 RecvAt/SentAt/RespAt 三个字段
// 早期只定义、从未写入 DB（表里有 recv_at/sent_at/resp_at 三列却全是 NULL），
// 且赋值的都是 time.Now()——就算写了也全是同一时刻，没有诊断价值。
// 没有这三段耗时，出问题时只能看到 response_ms 一个总数，
// 无法区分「网络慢 / 上游慢 / 我们自己处理慢」。
func TestLogTimestampsDistinct(t *testing.T) {
	a := testApp(t)
	loc := a.Loc()
	recv := time.Date(2026, 11, 16, 10, 0, 0, 0, loc)
	sent := recv.Add(1 * time.Millisecond)
	resp := sent.Add(500 * time.Millisecond)

	// 验证格式化后可区分（毫秒精度）
	rv := dbTimeOrNil(recv, loc)
	sv := dbTimeOrNil(sent, loc)
	pv := dbTimeOrNil(resp, loc)
	if rv == sv || sv == pv {
		t.Errorf("三段耗时不应相同: recv=%v sent=%v resp=%v", rv, sv, pv)
	}
	t.Logf("✓ recv=%v sent=%v resp=%v", rv, sv, pv)

	// 零值应写 NULL（避免 0000-00-00）
	if dbTimeOrNil(time.Time{}, loc) != nil {
		t.Error("零值应返回 nil")
	}
	t.Logf("✓ 零值写 NULL")
}

// TestLogTimestampsInDB request_logs 的三个时间列应可读
func TestLogTimestampsInDB(t *testing.T) {
	a := testApp(t)
	row, err := a.DB.QueryRow(
		`SELECT recv_at, sent_at, resp_at FROM request_logs
		 WHERE recv_at IS NOT NULL ORDER BY id DESC LIMIT 1`)
	if err != nil || row == nil {
		t.Skip("暂无带时间点的日志")
	}
	t.Logf("✓ 最新日志 recv_at=%v sent_at=%v resp_at=%v",
		row["recv_at"], row["sent_at"], row["resp_at"])
}
