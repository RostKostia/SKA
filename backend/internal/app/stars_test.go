package app

import (
	"testing"
	"time"
)

func TestStarsFor(t *testing.T) {
	issue := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	due := issue.AddDate(0, 0, 36) // a 36-day life: the halves meet on day 18
	day := func(n int) time.Time { return issue.AddDate(0, 0, n) }
	const invoice = 150000 // €1,500: 150 stars in the first half (2 per €20) but capped at 90, 75 in the second (1 per €20)

	timing := []struct {
		name  string
		today time.Time
		want  int64
	}{
		{"before it was issued", day(-3), 90},
		{"the day it is issued", day(0), 90},
		{"just before halfway", day(17), 90},
		{"halfway", day(18), 75},
		{"the last day", due, 75},
		{"a day late", day(37), 0},
	}
	for _, c := range timing {
		if got := starsFor(issue, due, c.today, invoice, invoice); got != c.want {
			t.Errorf("%s: %d stars, want %d", c.name, got, c.want)
		}
	}

	amounts := []struct {
		name          string
		invoice, paid int64
		want          int64
	}{
		{"exactly €100 earns nothing", 10000, 10000, 0},
		{"€100.01 earns the first star", 10001, 10001, 10},
		{"€120 early", 12000, 12000, 12},
		{"only what is paid counts", 150000, 60000, 60},
		{"no invoice earns more than 90", 1000000, 1000000, 90},
		{"a paid amount below a star", 150000, 999, 0},
	}
	for _, c := range amounts {
		if got := starsFor(issue, due, issue, c.invoice, c.paid); got != c.want {
			t.Errorf("%s: %d stars, want %d", c.name, got, c.want)
		}
	}
	if got := starsFor(issue, issue, issue, invoice, invoice); got != 75 {
		t.Errorf("due the day it was issued: %d stars, want the second half's 75", got)
	}
}
