// 判定参数读取的单测：默认值、越界钳位、Min>Max 回退、正常读取。
package app

import (
	"testing"
	"time"
)

// tuningApp 构造带一份内存 settings 的 App，不碰数据库。
// SettingGet 先查 l1 缓存，所以预置的键会原样读回，等价于库里存的值。
func tuningApp(kv map[string]string) *App {
	a := &App{l1: newTTLCache()}
	for k, v := range kv {
		a.l1.set("setting:"+k, v, time.Hour)
	}
	return a
}

func TestModerationTuningDefaults(t *testing.T) {
	got := (&App{}).ModerationTuningLoad()
	want := ModerationTuning{
		BlockMinWeight:   6,
		AIJudgeTimeoutMs: DefaultModerationAIJudgeTimeout,
		AIContextRunes:   1500,
		CircuitTTLMin:    360,
		AIEnabled:        false,
		AIModelTierMin:   0,
		AIModelTierMax:   3,
		AIModelOverride:  "",
	}
	if got != want {
		t.Fatalf("默认值不符：got=%+v want=%+v", got, want)
	}
}

func TestModerationTuningLoadNormal(t *testing.T) {
	a := tuningApp(map[string]string{
		SettingModerationBlockMinWeight:  "8",
		SettingModerationAIJudgeTimeout:  "3500",
		SettingModerationAIContextRunes:  "600",
		SettingModerationCircuitTTLMin:   "60",
		SettingModerationAIEnabled:       "1",
		SettingModerationAIModelTierMin:  "1",
		SettingModerationAIModelTierMax:  "2",
		SettingModerationAIModelOverride: "  deepseek-flash  ",
	})
	got := a.ModerationTuningLoad()
	want := ModerationTuning{
		BlockMinWeight:   8,
		AIJudgeTimeoutMs: 3500,
		AIContextRunes:   600,
		CircuitTTLMin:    60,
		AIEnabled:        true,
		AIModelTierMin:   1,
		AIModelTierMax:   2,
		AIModelOverride:  "deepseek-flash",
	}
	if got != want {
		t.Fatalf("正常读取不符：got=%+v want=%+v", got, want)
	}
}

func TestModerationTuningClamp(t *testing.T) {
	cases := []struct {
		name string
		kv   map[string]string
		want ModerationTuning
	}{
		{
			name: "全部低于下限",
			kv: map[string]string{
				SettingModerationBlockMinWeight: "0",
				SettingModerationAIJudgeTimeout: "1",
				SettingModerationAIContextRunes: "0",
				SettingModerationCircuitTTLMin:  "-5",
			},
			want: ModerationTuning{
				BlockMinWeight:   1,
				AIJudgeTimeoutMs: 200,
				AIContextRunes:   200,
				CircuitTTLMin:    5,
				AIModelTierMin:   0,
				AIModelTierMax:   3,
			},
		},
		{
			name: "全部高于上限",
			kv: map[string]string{
				SettingModerationBlockMinWeight: "999",
				SettingModerationAIJudgeTimeout: "999999",
				SettingModerationAIContextRunes: "999999",
				SettingModerationCircuitTTLMin:  "999999",
			},
			want: ModerationTuning{
				BlockMinWeight:   20,
				AIJudgeTimeoutMs: 10000,
				AIContextRunes:   8000,
				CircuitTTLMin:    1440,
				AIModelTierMin:   0,
				AIModelTierMax:   3,
			},
		},
		{
			name: "档位越界各自钳位且仍满足 Min<=Max",
			kv: map[string]string{
				SettingModerationAIModelTierMin: "-1",
				SettingModerationAIModelTierMax: "9",
			},
			want: ModerationTuning{
				BlockMinWeight:   6,
				AIJudgeTimeoutMs: DefaultModerationAIJudgeTimeout,
				AIContextRunes:   1500,
				CircuitTTLMin:    360,
				AIModelTierMin:   0,
				AIModelTierMax:   3,
			},
		},
		{
			name: "Min>Max 回退两项默认",
			kv: map[string]string{
				SettingModerationAIModelTierMin: "3",
				SettingModerationAIModelTierMax: "1",
			},
			want: ModerationTuning{
				BlockMinWeight:   6,
				AIJudgeTimeoutMs: DefaultModerationAIJudgeTimeout,
				AIContextRunes:   1500,
				CircuitTTLMin:    360,
				AIModelTierMin:   0,
				AIModelTierMax:   3,
			},
		},
		{
			name: "非数字落回默认不变成 0",
			kv: map[string]string{
				SettingModerationBlockMinWeight: "abc",
				SettingModerationAIJudgeTimeout: "",
				SettingModerationCircuitTTLMin:  "3.5",
			},
			want: ModerationTuning{
				BlockMinWeight:   6,
				AIJudgeTimeoutMs: DefaultModerationAIJudgeTimeout,
				AIContextRunes:   1500,
				CircuitTTLMin:    360,
				AIModelTierMin:   0,
				AIModelTierMax:   3,
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := tuningApp(c.kv).ModerationTuningLoad()
			if got != c.want {
				t.Fatalf("got=%+v want=%+v", got, c.want)
			}
			if got.AIModelTierMin > got.AIModelTierMax {
				t.Fatalf("档位区间自相矛盾：%+v", got)
			}
		})
	}
}

// 开关只为 1 才开：其它值（2、0、空）都不能意外打开 AI 判定。
func TestModerationTuningAIEnabledStrictOne(t *testing.T) {
	for _, v := range []string{"0", "2", "", "true"} {
		a := tuningApp(map[string]string{SettingModerationAIEnabled: v})
		if a.ModerationTuningLoad().AIEnabled {
			t.Fatalf("AIEnabled 值 %q 不应视为开启", v)
		}
	}
	a := tuningApp(map[string]string{SettingModerationAIEnabled: "1"})
	if !a.ModerationTuningLoad().AIEnabled {
		t.Fatal("AIEnabled=1 应为开启")
	}
}
