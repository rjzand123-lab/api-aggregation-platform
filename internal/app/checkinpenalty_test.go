package app

import "testing"

func TestCheckinPenaltyDays(t *testing.T) {
	cases := []struct {
		n         int
		wantDays  int
		permanent bool
	}{
		{1, 1, false}, {2, 2, false}, {3, 4, false}, {4, 8, false},
		{5, 16, false}, {6, 32, false},
	}
	for _, c := range cases {
		d, p := checkinPenaltyDays(c.n)
		if d != c.wantDays || p != c.permanent {
			t.Fatalf("第 %d 次失败应为 %d 天/永久=%v，得到 %d/%v", c.n, c.wantDays, c.permanent, d, p)
		}
	}
	if d, p := checkinPenaltyDays(16); d != 32768 || p {
		t.Fatalf("第 16 次应为 32768 天，得到 %d/%v", d, p)
	}
	if _, p := checkinPenaltyDays(17); !p {
		t.Fatal("第 17 次超过 100 年应永久")
	}
}
