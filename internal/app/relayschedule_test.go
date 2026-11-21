package app

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"
)

const phpSchedBoot = `require '/www/wwwroot/aiapi.yiqit.top/common/bootstrap.php'; require_once '/www/wwwroot/aiapi.yiqit.top/common/relay-schedule.php'; `

// TestScheduleTimeValid 时间格式校验与 PHP 一致
func TestScheduleTimeValid(t *testing.T) {
	cases := []string{"00:00", "23:59", "1:30", "12:60", "24:00", "ab:cd", "", " 09:00 ", "09:00:00"}
	for _, c := range cases {
		code := phpSchedBoot + fmt.Sprintf(`echo relay_schedule_time_valid('%s') ? '1' : '0';`, c)
		out, _ := exec.Command("php", "-r", code).CombinedOutput()
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		phpOk := lines[len(lines)-1] == "1"
		goOk := RelayScheduleTimeValid(c)
		if goOk != phpOk {
			t.Errorf("%q: go=%v php=%v", c, goOk, phpOk)
		}
	}
	t.Logf("✓ %d 种时间格式判定与 PHP 一致", len(cases))
}

// TestScheduleWindow 时间窗校验与 PHP 一致
func TestScheduleWindow(t *testing.T) {
	cases := [][2]string{
		{"09:00", "18:00"}, {"18:00", "09:00"}, {"00:00", "23:59"},
		{"12:00", "12:00"}, {"bad", "18:00"}, {"09:00", "bad"},
	}
	for _, c := range cases {
		code := phpSchedBoot + fmt.Sprintf(`$w = relay_schedule_window('%s','%s');
echo $w === null ? 'null' : $w[0] . ',' . $w[1];`, c[0], c[1])
		out, _ := exec.Command("php", "-r", code).CombinedOutput()
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		phpRes := lines[len(lines)-1]
		goW := RelayScheduleWindow(c[0], c[1])
		if phpRes == "null" {
			if goW != nil {
				t.Errorf("%v: PHP 返回 null 但 Go 返回 %v", c, *goW)
			}
		} else {
			var a, b int
			fmt.Sscanf(phpRes, "%d,%d", &a, &b)
			if goW == nil {
				t.Errorf("%v: Go 返回 nil 但 PHP 返回 %s", c, phpRes)
			} else if goW[0] != a || goW[1] != b {
				t.Errorf("%v: go=[%d,%d] php=[%d,%d]", c, goW[0], goW[1], a, b)
			}
		}
	}
	t.Logf("✓ %d 组时间窗判定与 PHP 一致", len(cases))
}

// TestScheduleNextInWindow 下次时间必须落在窗口内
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
