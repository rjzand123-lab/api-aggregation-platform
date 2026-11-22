package app

import (
	"testing"
	"time"
)

const phpSchedBoot = `require '/www/wwwroot/aiapi.yiqit.top/common/bootstrap.php'; require_once '/www/wwwroot/aiapi.yiqit.top/common/relay-schedule.php'; `

// TestScheduleTimeValid 时间格式校验与 PHP 一致

func TestScheduleNextInWindow(t *testing.T) {
	a := testApp(t)
	loc := a.Loc()
	now := time.Now().Unix()
	for i := 0; i < 20; i++ {
		next := RelayScheduleNext(now, "09:00", "18:00", loc)
		nt := time.Unix(next, 0).In(loc)
		h, m := nt.Hour(), nt.Minute()
		// 必须落在窗口内（或明天窗口）
		secOfDay := h*3600 + m*60
		if secOfDay < 9*3600 || secOfDay > 18*3600 {
			t.Errorf("下次时间 %s 不在 09:00-18:00 窗口内", nt.Format("15:04"))
		}
		if next < now {
			t.Errorf("下次时间不应早于现在")
		}
	}
	t.Logf("✓ 20 次随机调度全部落在窗口内")
}

// TestScheduleRetryValid 失败重试时间合理
func TestScheduleRetryValid(t *testing.T) {
	a := testApp(t)
	loc := a.Loc()
	now := time.Now().Unix()
	retry := RelayScheduleRetry(now, "09:00", "18:00", loc)
	el := retry - now
	if el < 60 || el > 86400+7200 {
		t.Errorf("重试间隔异常: %d 秒", el)
	}
	t.Logf("✓ 重试间隔 %d 秒（%.1f 小时）", el, float64(el)/3600)
}

// TestScheduleTimeValidBoundaries 时间格式边界判定（单端断言）
//
// 原为「与 PHP relay_schedule_time_valid 对拍」，PHP 删除后改为直接断言期望值。
// 边界值沿用原用例：这些是真实运维输入（用户可能填 1:30、09:00:00、带空格等），
// 判定错了会让签到调度窗口算歪。
func TestScheduleTimeValidBoundaries(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"00:00", true},
		{"23:59", true},
		{"1:30", false},  // 必须补零（Go 实现刻意拒绝，与运维表单输入规范一致）
		{"12:60", false}, // 分钟越界
		{"24:00", false}, // 小时越界
		{"ab:cd", false},
		{"", false},
		{" 09:00 ", false}, // 未 trim 的原串不合法；归一由 RelayScheduleTimeNorm 负责
		{"09:00:00", false}, // 秒不接受
	}
	for _, c := range cases {
		if got := RelayScheduleTimeValid(c.in); got != c.want {
			t.Errorf("RelayScheduleTimeValid(%q) = %v，期望 %v", c.in, got, c.want)
		}
	}
}

// TestScheduleWindowBoundaries 时间窗判定（单端断言）
//
// 跨零点窗口（18:00-09:00）与非法输入是易错点。
func TestScheduleWindowBoundaries(t *testing.T) {
	cases := []struct {
		start, end string
		wantNil    bool
	}{
		{"09:00", "18:00", false},
		{"18:00", "09:00", true}, // 跨零点视为无效窗口（Go 要求 end > start）
		{"00:00", "23:59", false},
		{"12:00", "12:00", true}, // 零长度窗口无效
		{"bad", "18:00", true},
		{"09:00", "bad", true},
	}
	for _, c := range cases {
		w := RelayScheduleWindow(c.start, c.end)
		if c.wantNil && w != nil {
			t.Errorf("RelayScheduleWindow(%q,%q) 应返回 nil，得到 %v", c.start, c.end, w)
		}
		if !c.wantNil && w == nil {
			t.Errorf("RelayScheduleWindow(%q,%q) 不该返回 nil", c.start, c.end)
		}
	}
}
