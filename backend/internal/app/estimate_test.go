package app

import (
	"testing"
	"time"
)

func TestCostReason(t *testing.T) {
	three := int64(3)
	cases := []struct {
		c    EstimateCost
		want string
	}{
		{EstimateCost{Category: "Utilities", Rhythm: "monthly", LowCents: 9500, HighCents: 12400}, "Utilities every month, €95 to €124"},
		{EstimateCost{Category: "Rent", Rhythm: "monthly", LowCents: 150000, HighCents: 150000}, "Rent every month, about €1,500"},
		{EstimateCost{Category: "Insurance", Rhythm: "every_months", EveryMonths: &three, LowCents: 60000, HighCents: 60000}, "Insurance every 3 months, about €600"},
		{EstimateCost{Category: "Supplies", Rhythm: "one_off", HighCents: 120000}, "Supplies with no steady rhythm: counted once, up to €1,200"},
	}
	for _, tc := range cases {
		if got := costReason(tc.c); got != tc.want {
			t.Errorf("costReason(%+v) = %q, want %q", tc.c, got, tc.want)
		}
	}
}

func TestLowestRange(t *testing.T) {
	if lowestRange(nil) != nil {
		t.Fatal("empty band should have no lowest point")
	}
	day := func(n int) Date { return Date{time.Date(2026, 12, n, 0, 0, 0, 0, time.UTC)} }
	band := []EstimateBandPoint{
		{Date: day(1), LowCents: 1000, HighCents: 1000},
		{Date: day(2), LowCents: -500, HighCents: 200},
		{Date: day(3), LowCents: -300, HighCents: -100},
	}
	l := lowestRange(band)
	if !l.Date.Equal(day(2).Time) || l.LowCents != -500 || l.HighCents != -100 {
		t.Errorf("lowestRange = %+v", l)
	}
}
