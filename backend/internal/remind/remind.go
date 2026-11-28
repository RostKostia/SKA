// Package remind is the pure logic of payment reminders: when the next one goes out, what its
// placeholders may be, and when it is too late at night to send. It touches no database.
package remind

import (
	"fmt"
	"html"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // so timezones work on a machine without a zoneinfo database
)

// DefaultTimezone is where Kerdos's users are unless they say otherwise.
const DefaultTimezone = "Asia/Nicosia"

// Placeholders a reminder's subject and body may use, written {{name}}.
var Placeholders = []string{"customerName", "invoiceNumber", "amount", "currency", "dueDate", "daysOverdue"}

var placeholderRe = regexp.MustCompile(`\{\{\s*([A-Za-z]+)\s*\}\}`)

func known(name string) bool {
	for _, p := range Placeholders {
		if p == name {
			return true
		}
	}
	return false
}

// Unknown returns the placeholders used in texts that Kerdos does not know, sorted and without repeats.
func Unknown(texts ...string) []string {
	seen := map[string]bool{}
	var out []string
	for _, text := range texts {
		for _, m := range placeholderRe.FindAllStringSubmatch(text, -1) {
			if !known(m[1]) && !seen[m[1]] {
				seen[m[1]] = true
				out = append(out, m[1])
			}
		}
	}
	sort.Strings(out)
	return out
}

// Render fills the known placeholders and leaves any other {{text}} as it is.
func Render(text string, vars map[string]string) string {
	return placeholderRe.ReplaceAllStringFunc(text, func(m string) string {
		name := placeholderRe.FindStringSubmatch(m)[1]
		if v, ok := vars[name]; ok && known(name) {
			return v
		}
		return m
	})
}

// RenderHTML is Render for output shown as HTML: the template's own text and every value are
// escaped, so nothing typed into a template or a client's name can inject markup.
func RenderHTML(text string, vars map[string]string) string {
	escaped := make(map[string]string, len(vars))
	for k, v := range vars {
		escaped[k] = html.EscapeString(v)
	}
	return Render(html.EscapeString(text), escaped)
}

// ValidTimezone reports whether tz is an IANA timezone name such as "Asia/Nicosia".
func ValidTimezone(tz string) bool {
	if tz == "" {
		return false
	}
	_, err := time.LoadLocation(tz)
	return err == nil
}

// ValidClock reports whether s is a time of day written HH:MM.
func ValidClock(s string) bool {
	_, ok := minutes(s)
	return ok
}

func minutes(s string) (int, bool) {
	h, m, ok := strings.Cut(s, ":")
	if !ok || len(h) != 2 || len(m) != 2 {
		return 0, false
	}
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, false
	}
	return hh*60 + mm, true
}

// Quiet reports whether now falls in the quiet hours [from, to) of the timezone tz, when no
// automatic reminder should go out. The window may cross midnight (21:00 to 08:00). An unknown
// timezone counts as DefaultTimezone, and an unreadable window as never quiet.
func Quiet(now time.Time, tz, from, to string) bool {
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc, _ = time.LoadLocation(DefaultTimezone)
	}
	f, ok1 := minutes(from)
	t, ok2 := minutes(to)
	if !ok1 || !ok2 || f == t {
		return false
	}
	local := now.In(loc)
	m := local.Hour()*60 + local.Minute()
	if f < t {
		return m >= f && m < t
	}
	return m >= f || m < t
}

// Rule is when reminders go out for one invoice.
type Rule struct {
	Enabled           bool
	BeforeDueDays     []int // reminders this many days before the due date
	OnDueDate         bool  // and one on the due date itself
	FirstAfterDueDays int   // the first overdue reminder, this many days after the due date
	EveryDays         int   // then one every this many days
	MaxReminders      int   // overdue reminders at most; 0 means no limit
}

// Sent is what has already gone out for the invoice.
type Sent struct {
	Upcoming    map[int]bool // days-before slots already used (0 is the due date)
	Overdue     int          // overdue reminders sent so far
	LastOverdue time.Time    // the date of the last one
}

// Next is the next reminder to go out.
type Next struct {
	Kind     string // "upcoming" or "overdue"
	Days     int    // upcoming: days before the due date (0 is the due date)
	Sequence int    // overdue: which one
	Date     time.Time
}

func day(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC) }

// NextReminder returns the next reminder for an invoice due on due, as of today, or false when
// none is left: reminders are off, or the maximum was reached. A slot already past counts as due today.
func NextReminder(due, today time.Time, r Rule, s Sent) (Next, bool) {
	if !r.Enabled {
		return Next{}, false
	}
	due, today = day(due), day(today)
	var best Next
	found := false
	consider := func(n Next) {
		if n.Date.Before(today) {
			n.Date = today
		}
		if !found || n.Date.Before(best.Date) {
			best, found = n, true
		}
	}
	if !today.After(due) {
		days := append([]int(nil), r.BeforeDueDays...)
		if r.OnDueDate {
			days = append(days, 0)
		}
		sort.Sort(sort.Reverse(sort.IntSlice(days))) // the earliest date first
		for _, d := range days {
			if !s.Upcoming[d] {
				consider(Next{Kind: "upcoming", Days: d, Date: due.AddDate(0, 0, -d)})
				break
			}
		}
	}
	if seq := s.Overdue + 1; r.MaxReminders == 0 || seq <= r.MaxReminders {
		date := due.AddDate(0, 0, r.FirstAfterDueDays)
		if s.Overdue > 0 {
			date = day(s.LastOverdue).AddDate(0, 0, r.EveryDays)
		}
		consider(Next{Kind: "overdue", Sequence: seq, Date: date})
	}
	return best, found
}

// Summary describes a rule in a line, for the invoices table.
func Summary(r Rule) string {
	if !r.Enabled {
		return "Off"
	}
	var parts []string
	if len(r.BeforeDueDays) > 0 {
		days := append([]int(nil), r.BeforeDueDays...)
		sort.Sort(sort.Reverse(sort.IntSlice(days)))
		strs := make([]string, len(days))
		for i, d := range days {
			strs[i] = strconv.Itoa(d)
		}
		list := strs[0]
		if len(strs) > 1 {
			list = strings.Join(strs[:len(strs)-1], ", ") + " and " + strs[len(strs)-1]
		}
		unit := "days"
		if len(days) == 1 && days[0] == 1 {
			unit = "day"
		}
		parts = append(parts, fmt.Sprintf("%s %s before", list, unit))
	}
	if r.OnDueDate {
		parts = append(parts, "on the due date")
	}
	after := fmt.Sprintf("then every %d days from day %d after", r.EveryDays, r.FirstAfterDueDays)
	if len(parts) == 0 {
		after = strings.TrimPrefix(after, "then ")
		after = "then " + after
	}
	if r.MaxReminders > 0 {
		after += fmt.Sprintf(", up to %d", r.MaxReminders)
	}
	return strings.Join(append(parts, after), ", ")
}
