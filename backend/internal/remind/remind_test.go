package remind

import (
	"reflect"
	"testing"
	"time"
)

func date(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestUnknownPlaceholders(t *testing.T) {
	got := Unknown("Hi {{customerName}}, invoice {{ invoiceNumber }} is {{foo}}", "{{Bar}} and {{foo}} again, {single} stays")
	if want := []string{"Bar", "foo"}; !reflect.DeepEqual(got, want) {
		t.Errorf("unknown = %v, want %v", got, want)
	}
	if got := Unknown("Hi {{customerName}}"); len(got) != 0 {
		t.Errorf("a known placeholder was reported: %v", got)
	}
}

func TestRenderFillsKnownPlaceholdersOnly(t *testing.T) {
	vars := map[string]string{"customerName": "Maria", "invoiceNumber": "KRD-1", "amount": "120.00", "currency": "EUR", "dueDate": "12 Dec 2026", "daysOverdue": "5"}
	got := Render("Hi {{customerName}}, {{ invoiceNumber }}: {{amount}} {{currency}} due {{dueDate}}, {{daysOverdue}} days, {{nope}}", vars)
	want := "Hi Maria, KRD-1: 120.00 EUR due 12 Dec 2026, 5 days, {{nope}}"
	if got != want {
		t.Errorf("render = %q, want %q", got, want)
	}
}

func TestRenderHTMLEscapesTheTemplateAndTheValues(t *testing.T) {
	got := RenderHTML("<b>Hi {{customerName}}</b>", map[string]string{"customerName": `A & <script>"B"`})
	want := "&lt;b&gt;Hi A &amp; &lt;script&gt;&#34;B&#34;&lt;/b&gt;"
	if got != want {
		t.Errorf("html = %q, want %q", got, want)
	}
}

func TestQuietHoursFollowTheUsersTimezone(t *testing.T) {
	// Asia/Nicosia is UTC+2 in winter, UTC+3 in summer.
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, tc := range []struct {
		name, now, tz string
		quiet         bool
	}{
		{"22:30 in Nicosia in winter is night", "2026-11-28T20:30:00Z", "Asia/Nicosia", true},
		{"10:00 in Nicosia is day", "2026-11-28T08:00:00Z", "Asia/Nicosia", false},
		{"the same instant is night in Nicosia but day in London", "2026-11-28T20:30:00Z", "Europe/London", false},
		{"the quiet window starts at 21:00 local", "2026-11-28T19:00:00Z", "Asia/Nicosia", true},
		{"20:59 local is still day", "2026-11-28T18:59:00Z", "Asia/Nicosia", false},
		{"the quiet window ends at 08:00 local", "2026-11-28T06:00:00Z", "Asia/Nicosia", false},
		{"07:59 local is still night", "2026-11-28T05:59:00Z", "Asia/Nicosia", true},
		{"summer time shifts it: 21:30 local is 18:30Z", "2026-07-15T18:30:00Z", "Asia/Nicosia", true},
	} {
		if got := Quiet(at(tc.now), tc.tz, "21:00", "08:00"); got != tc.quiet {
			t.Errorf("%s: quiet = %v, want %v", tc.name, got, tc.quiet)
		}
	}
	if !Quiet(at("2026-11-28T11:30:00Z"), "UTC", "11:00", "12:00") || Quiet(at("2026-11-28T12:00:00Z"), "UTC", "11:00", "12:00") {
		t.Error("a window that does not cross midnight")
	}
	if Quiet(at("2026-11-28T23:30:00Z"), "No/Such_Zone", "21:00", "08:00") != true {
		t.Error("an unknown timezone should fall back to Asia/Nicosia, where 23:30Z is 01:30 local")
	}
}

func TestValidation(t *testing.T) {
	if !ValidTimezone("Asia/Nicosia") || ValidTimezone("Mars/Base") || ValidTimezone("") {
		t.Error("timezone validation")
	}
	if !ValidClock("08:00") || !ValidClock("23:59") || ValidClock("24:00") || ValidClock("8am") || ValidClock("") {
		t.Error("clock validation")
	}
}

func TestNextReminder(t *testing.T) {
	rule := Rule{Enabled: true, BeforeDueDays: []int{7, 1}, OnDueDate: true, FirstAfterDueDays: 3, EveryDays: 3, MaxReminders: 2}
	due := date("2026-12-10")
	for _, tc := range []struct {
		name  string
		today string
		rule  Rule
		sent  Sent
		want  Next
		none  bool
	}{
		{"first the 7 day nudge", "2026-11-28", rule, Sent{}, Next{Kind: "upcoming", Days: 7, Date: date("2026-12-03")}, false},
		{"then the 1 day nudge", "2026-12-04", rule, Sent{Upcoming: map[int]bool{7: true}}, Next{Kind: "upcoming", Days: 1, Date: date("2026-12-09")}, false},
		{"then the one on the due date", "2026-12-09", rule, Sent{Upcoming: map[int]bool{7: true, 1: true}}, Next{Kind: "upcoming", Days: 0, Date: date("2026-12-10")}, false},
		{"after the due date, the first overdue reminder comes 3 days later", "2026-12-11", rule, Sent{Upcoming: map[int]bool{7: true, 1: true, 0: true}}, Next{Kind: "overdue", Sequence: 1, Date: date("2026-12-13")}, false},
		{"then every 3 days after the last one", "2026-12-14", rule, Sent{Upcoming: map[int]bool{7: true, 1: true, 0: true}, Overdue: 1, LastOverdue: date("2026-12-13")}, Next{Kind: "overdue", Sequence: 2, Date: date("2026-12-16")}, false},
		{"a missed slot is due now, not in the past", "2026-12-05", rule, Sent{}, Next{Kind: "upcoming", Days: 7, Date: date("2026-12-05")}, false},
		{"slots before the due date are dropped once it has passed", "2026-12-12", rule, Sent{}, Next{Kind: "overdue", Sequence: 1, Date: date("2026-12-13")}, false},
		{"stops at the maximum", "2026-12-20", rule, Sent{Upcoming: map[int]bool{7: true, 1: true, 0: true}, Overdue: 2, LastOverdue: date("2026-12-16")}, Next{}, true},
		{"off means off", "2026-11-28", Rule{Enabled: false, BeforeDueDays: []int{7}}, Sent{}, Next{}, true},
		{"no limit keeps going", "2026-12-30", Rule{Enabled: true, EveryDays: 3, FirstAfterDueDays: 3}, Sent{Overdue: 9, LastOverdue: date("2026-12-28")}, Next{Kind: "overdue", Sequence: 10, Date: date("2026-12-31")}, false},
	} {
		got, ok := NextReminder(due, date(tc.today), tc.rule, tc.sent)
		if ok == tc.none {
			t.Errorf("%s: found = %v", tc.name, ok)
			continue
		}
		if ok && !(got.Kind == tc.want.Kind && got.Days == tc.want.Days && got.Sequence == tc.want.Sequence && got.Date.Equal(tc.want.Date)) {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestSummary(t *testing.T) {
	got := Summary(Rule{Enabled: true, BeforeDueDays: []int{7, 1}, OnDueDate: true, FirstAfterDueDays: 3, EveryDays: 3, MaxReminders: 5})
	want := "7 and 1 days before, on the due date, then every 3 days from day 3 after, up to 5"
	if got != want {
		t.Errorf("summary = %q, want %q", got, want)
	}
	if got := Summary(Rule{Enabled: false}); got != "Off" {
		t.Errorf("off = %q", got)
	}
	if got := Summary(Rule{Enabled: true, FirstAfterDueDays: 3, EveryDays: 7}); got != "then every 7 days from day 3 after" {
		t.Errorf("no limit, nothing before = %q", got)
	}
}
