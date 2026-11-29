package app

import (
	"context"
	"database/sql"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RostKostia/SKA/backend/internal/jinius"
	"github.com/RostKostia/SKA/backend/internal/mail"
)

// captureMailer records what would be sent.
type captureMailer struct {
	mu   sync.Mutex
	sent []mail.Message
}

func (m *captureMailer) Send(_ context.Context, msg mail.Message) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, msg)
	return "id", nil
}
func (m *captureMailer) Provider() string { return "mock" }

func (m *captureMailer) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sent)
}

func reminderApp(t *testing.T) (*App, *sql.DB, *captureMailer) {
	t.Helper()
	a, db := testApp(t, jinius.Mock{})
	m := &captureMailer{}
	a.Mailer = m
	return a, db, m
}

func ownerID(t *testing.T, db *sql.DB) string {
	t.Helper()
	var id string
	if err := db.QueryRow(`SELECT id::text FROM users WHERE role = 'admin' ORDER BY created_at LIMIT 1`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func newUser(t *testing.T, db *sql.DB, email string) string {
	t.Helper()
	var id string
	if err := db.QueryRow(`INSERT INTO users (email, name, role) VALUES ($1, 'Second User', 'user') RETURNING id::text`, email).Scan(&id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec(`DELETE FROM users WHERE id = $1`, id) })
	return id
}

// openInvoices returns n unpaid receivables, soonest due first.
func openInvoices(t *testing.T, db *sql.DB, n int) []openInvoice {
	t.Helper()
	rows, err := db.Query(`SELECT id::text, pay_token, external_id FROM invoice_overview
		WHERE direction = 'receivable' AND status = 'sent' AND outstanding_cents > 0 ORDER BY due_date, number LIMIT $1`, n)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []openInvoice
	for rows.Next() {
		var o openInvoice
		if err := rows.Scan(&o.id, &o.token, &o.external); err != nil {
			t.Fatal(err)
		}
		out = append(out, o)
	}
	if len(out) < n {
		t.Fatalf("the demo has %d open receivables, need %d", len(out), n)
	}
	return out
}

// dueIn7Days makes an invoice owned by owner with a reminder 7 days before its due date, due now.
func dueIn7Days(t *testing.T, a *App, db *sql.DB, inv openInvoice, owner string) {
	t.Helper()
	if _, err := db.Exec(`UPDATE invoices SET due_date = kerdos_today() + 7, created_by = $2 WHERE id = $1`, inv.id, owner); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SaveReminderSettings(context.Background(), owner, ReminderSettings{Enabled: true, BeforeDueDays: []int{7},
		FirstAfterDueDays: 3, EveryDays: 3, MaxReminders: 5, Timezone: "Asia/Nicosia", QuietFrom: "21:00", QuietTo: "08:00"}); err != nil {
		t.Fatal(err)
	}
}

func messageText(t *testing.T, db *sql.DB, id string) (subject, body, status string) {
	t.Helper()
	if err := db.QueryRow(`SELECT subject, body, status FROM outbound_messages WHERE id = $1`, id).Scan(&subject, &body, &status); err != nil {
		t.Fatal(err)
	}
	return
}

func TestChangingOneUsersSettingsChangesOnlyTheirSchedule(t *testing.T) {
	a, db, _ := reminderApp(t)
	ctx := context.Background()
	alice := ownerID(t, db)
	bob := newUser(t, db, "bob-reminders@example.com")
	two := openInvoices(t, db, 2)
	for i, id := range []string{alice, bob} {
		if _, err := db.Exec(`UPDATE invoices SET created_by = $2 WHERE id = $1`, two[i].id, id); err != nil {
			t.Fatal(err)
		}
	}
	// Bob has his own schedule; Alice changes hers afterwards.
	if _, err := a.SaveReminderSettings(ctx, bob, ReminderSettings{Enabled: true, BeforeDueDays: []int{5}, FirstAfterDueDays: 2, EveryDays: 4,
		MaxReminders: 3, Timezone: "Asia/Nicosia", QuietFrom: "22:00", QuietTo: "07:00"}); err != nil {
		t.Fatal(err)
	}
	before := scheduleFor(t, a, two[1].id)
	if _, err := a.SaveReminderSettings(ctx, alice, ReminderSettings{Enabled: true, BeforeDueDays: []int{14, 3}, OnDueDate: true, FirstAfterDueDays: 1,
		EveryDays: 10, MaxReminders: 2, Timezone: "Europe/London", QuietFrom: "20:00", QuietTo: "09:00"}); err != nil {
		t.Fatal(err)
	}
	if a, b := scheduleFor(t, a, two[0].id), scheduleFor(t, a, two[1].id); a.Summary == b.Summary {
		t.Errorf("both invoices follow the same schedule: %q", a.Summary)
	}
	after := scheduleFor(t, a, two[1].id)
	if after.Summary != before.Summary || after.Source != "you" {
		t.Errorf("Bob's schedule changed when Alice saved hers: %q -> %q (%s)", before.Summary, after.Summary, after.Source)
	}
	if got := scheduleFor(t, a, two[0].id).Summary; !strings.Contains(got, "14 and 3 days before") || !strings.Contains(got, "every 10 days") {
		t.Errorf("Alice's schedule: %q", got)
	}
	if got, _ := a.GetReminderSettings(ctx, bob); got.EveryDays != 4 || got.Timezone != "Asia/Nicosia" {
		t.Errorf("Bob's saved settings: %+v", got)
	}
}

func scheduleFor(t *testing.T, a *App, invoiceID string) ReminderRow {
	t.Helper()
	rows, err := a.ReminderSchedule(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.InvoiceID == invoiceID {
			return r
		}
	}
	t.Fatalf("invoice %s is not in the reminder schedule", invoiceID)
	return ReminderRow{}
}

func TestSettingsAreValidated(t *testing.T) {
	a, db, _ := reminderApp(t)
	owner := ownerID(t, db)
	ok := ReminderSettings{Enabled: true, BeforeDueDays: []int{7}, FirstAfterDueDays: 3, EveryDays: 3, MaxReminders: 5, Timezone: "Asia/Nicosia", QuietFrom: "21:00", QuietTo: "08:00"}
	for name, mutate := range map[string]func(*ReminderSettings){
		"zero days before":       func(s *ReminderSettings) { s.BeforeDueDays = []int{0} },
		"repeated days":          func(s *ReminderSettings) { s.BeforeDueDays = []int{3, 3} },
		"too many before":        func(s *ReminderSettings) { s.BeforeDueDays = []int{1, 2, 3, 4, 5, 6, 7} },
		"every 0 days":           func(s *ReminderSettings) { s.EveryDays = 0 },
		"no maximum":             func(s *ReminderSettings) { s.MaxReminders = 0 },
		"an unknown timezone":    func(s *ReminderSettings) { s.Timezone = "Mars/Base" },
		"a malformed quiet time": func(s *ReminderSettings) { s.QuietFrom = "9pm" },
	} {
		bad := ok
		mutate(&bad)
		if _, err := a.SaveReminderSettings(context.Background(), owner, bad); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := a.SaveReminderSettings(context.Background(), owner, ok); err != nil {
		t.Fatalf("valid settings: %v", err)
	}
}

func TestWordingIsValidatedEscapedAndPreviewed(t *testing.T) {
	a, db, _ := reminderApp(t)
	ctx := context.Background()
	owner := ownerID(t, db)

	err := a.SaveReminderTemplate(ctx, owner, "upcoming", "", "Hello {{customerName}}", "Pay {{amuont}} to {{bogus}}")
	if code := errCode(err); code != "unknown_placeholder" || !strings.Contains(err.Error(), "{{amuont}}") || !strings.Contains(err.Error(), "{{bogus}}") {
		t.Fatalf("unknown placeholders: %v", err)
	}
	if err := a.SaveReminderTemplate(ctx, owner, "overdue", "", "x", "y"); errCode(err) != "bad_template" {
		t.Errorf("an overdue reminder needs a tone: %v", err)
	}
	if err := a.SaveReminderTemplate(ctx, owner, "upcoming", "", "Due {{dueDate}}", "Hi {{customerName}}, {{invoiceNumber}} is {{amount}} {{currency}}, {{daysOverdue}}."); err != nil {
		t.Fatal(err)
	}
	list, err := a.ListReminderTemplates(ctx, owner)
	if err != nil || len(list) != 4 || !list[0].Custom || list[0].Subject != "Due {{dueDate}}" || list[1].Custom {
		t.Fatalf("templates: %+v, %v", list, err)
	}

	p, err := a.PreviewReminder(ctx, "<b>Hi</b> {{customerName}}", "<script>alert(1)</script> {{nope}}")
	if err != nil || !strings.Contains(p.Body, "Kind regards,") || !strings.Contains(p.HTMLBody, "Kind regards,") {
		t.Fatalf("the preview should end with the company signature: %+v, %v", p, err)
	}
	if !strings.Contains(p.Subject, "Maria Savva") || strings.Contains(p.HTMLSubject, "<b>") || strings.Contains(p.HTMLBody, "<script>") {
		t.Errorf("preview must fill the sample values and escape HTML: %+v", p)
	}
	if len(p.Unknown) != 1 || p.Unknown[0] != "nope" {
		t.Errorf("preview should list the unknown placeholder: %v", p.Unknown)
	}

	if err := a.ResetReminderTemplate(ctx, owner, "upcoming", ""); err != nil {
		t.Fatal(err)
	}
	if list, _ := a.ListReminderTemplates(ctx, owner); list[0].Custom {
		t.Error("reset should bring the starting text back")
	}
}

func TestSendTestGoesOnlyToTheUser(t *testing.T) {
	a, db, m := reminderApp(t)
	ctx := context.Background()
	owner := User{ID: ownerID(t, db)}
	var email string
	_ = db.QueryRow(`SELECT email FROM users WHERE id = $1`, owner.ID).Scan(&email)

	if err := a.SendTestReminder(ctx, owner, "Hi {{customerName}}", "Pay {{nope}}"); errCode(err) != "unknown_placeholder" || m.count() != 0 {
		t.Fatalf("a wording with an unknown placeholder must not be sent: %v (%d sent)", err, m.count())
	}
	if err := a.SendTestReminder(ctx, owner, "Hi {{customerName}}", "Invoice {{invoiceNumber}} for {{amount}} {{currency}}"); err != nil {
		t.Fatal(err)
	}
	if m.count() != 1 || m.sent[0].To != email || !strings.HasPrefix(m.sent[0].Subject, "[Test] Hi Maria Savva") || !strings.Contains(m.sent[0].Body, "KRD-2026-0007") {
		t.Errorf("test email: %+v", m.sent)
	}
	var queued int
	_ = db.QueryRow(`SELECT count(*) FROM outbound_messages WHERE status = 'queued'`).Scan(&queued)
	if queued != 0 {
		t.Error("a test must not queue anything for a client")
	}
}

func TestUsersOwnWordingReachesTheEmailWithAnOptOutLink(t *testing.T) {
	a, db, _ := reminderApp(t)
	ctx := context.Background()
	alice := ownerID(t, db)
	bob := newUser(t, db, "bob-wording@example.com")
	two := openInvoices(t, db, 2)
	dueIn7Days(t, a, db, two[0], alice)
	dueIn7Days(t, a, db, two[1], bob)
	if err := a.SaveReminderTemplate(ctx, alice, "upcoming", "", "ALICE: {{invoiceNumber}} due {{dueDate}}", "ALICE says hi {{customerName}}: {{amount}} {{currency}}"); err != nil {
		t.Fatal(err)
	}
	queued, err := a.QueueDueReminders(ctx)
	if err != nil || len(queued) != 2 {
		t.Fatalf("queued %d, %v", len(queued), err)
	}
	for _, q := range queued {
		subject, body, _ := messageText(t, db, q.MessageID)
		var token string
		_ = db.QueryRow(`SELECT c.optout_token FROM invoices i JOIN counterparties c ON c.id = i.counterparty_id WHERE i.id = $1`, q.InvoiceID).Scan(&token)
		if !strings.Contains(body, "http://front/unsubscribe/"+token) {
			t.Errorf("every reminder must carry the opt-out link, got: %q", body)
		}
		if q.InvoiceID == two[0].id {
			if !strings.HasPrefix(subject, "ALICE: ") || !strings.Contains(body, "ALICE says hi") || !strings.Contains(body, "Pay online: ") || strings.Contains(body, "{{") {
				t.Errorf("Alice's wording: %q / %q", subject, body)
			}
		} else if strings.Contains(subject, "ALICE") || strings.Contains(body, "ALICE") {
			t.Errorf("Bob's reminder used Alice's wording: %q / %q", subject, body)
		}
	}
}

func TestOneInvoiceCanOverrideTheScheduleAndTheWording(t *testing.T) {
	a, db, _ := reminderApp(t)
	ctx := context.Background()
	owner := ownerID(t, db)
	user := User{ID: owner}
	two := openInvoices(t, db, 2)
	for _, o := range two {
		if _, err := db.Exec(`UPDATE invoices SET created_by = $2 WHERE id = $1`, o.id, owner); err != nil {
			t.Fatal(err)
		}
	}
	every3, subject, body := 3, "Custom {{invoiceNumber}}", "Just for this one, {{customerName}}"
	days := []int{2}
	if err := a.SaveInvoiceReminder(ctx, user, two[0].id, ReminderRuleInput{BeforeDueDays: &days, EveryDays: &every3, Subject: &subject, Body: &body}); err != nil {
		t.Fatal(err)
	}
	row := scheduleFor(t, a, two[0].id)
	if row.Source != "invoice" || !strings.Contains(row.Summary, "2 days before") || !row.CustomText {
		t.Errorf("the overridden invoice: %+v", row)
	}
	if other := scheduleFor(t, a, two[1].id); other.Source == "invoice" || other.CustomText {
		t.Errorf("another invoice was touched: %+v", other)
	}

	// Apply to the selected rows: both get the same schedule.
	every7 := 7
	if _, err := a.ApplyReminderRule(ctx, user, []string{two[0].id, two[1].id}, ReminderRuleInput{EveryDays: &every7}); err != nil {
		t.Fatal(err)
	}
	for _, o := range two {
		if r := scheduleFor(t, a, o.id); r.Source != "invoice" || !strings.Contains(r.Summary, "every 7 days") {
			t.Errorf("bulk apply: %+v", r)
		}
	}
	// All or nothing: a paid invoice in the selection means nobody is changed.
	if _, err := a.Pay(ctx, two[1].token); err != nil {
		t.Fatal(err)
	}
	every9 := 9
	if _, err := a.ApplyReminderRule(ctx, user, []string{two[0].id, two[1].id}, ReminderRuleInput{EveryDays: &every9}); errCode(err) != "not_open" {
		t.Fatalf("a paid invoice in the selection: %v", err)
	}
	if r := scheduleFor(t, a, two[0].id); strings.Contains(r.Summary, "every 9 days") {
		t.Error("a failed bulk apply must change nothing")
	}

	if err := a.ResetInvoiceReminder(ctx, user, two[0].id); err != nil {
		t.Fatal(err)
	}
	if r := scheduleFor(t, a, two[0].id); r.Source == "invoice" || r.CustomText {
		t.Errorf("after reset: %+v", r)
	}
}

func TestRemindersStopWhenTheInvoiceIsPaidOrVoided(t *testing.T) {
	ctx := context.Background()
	for _, how := range []string{"paid", "voided"} {
		t.Run(how, func(t *testing.T) {
			a, db, m := reminderApp(t)
			owner := ownerID(t, db)
			inv := openInvoices(t, db, 1)[0]
			dueIn7Days(t, a, db, inv, owner)
			queued, err := a.QueueDueReminders(ctx)
			if err != nil || len(queued) != 1 {
				t.Fatalf("queued %d, %v", len(queued), err)
			}
			// It is paid (through Jinius) or voided (Jinius reports it) before the email goes out.
			if how == "paid" {
				if _, err := a.Pay(ctx, inv.token); err != nil {
					t.Fatal(err)
				}
			} else if _, err := db.Exec(`UPDATE invoices SET status = 'cancelled' WHERE id = $1`, inv.id); err != nil {
				t.Fatal(err)
			}
			if _, err := a.SendQueued(ctx); err != nil {
				t.Fatal(err)
			}
			// A receipt may go out for a paid invoice; a reminder (it carries the opt-out link) may not.
			for _, msg := range m.sent {
				if strings.Contains(msg.Body, "/unsubscribe/") {
					t.Errorf("a reminder went out for a %s invoice: %+v", how, msg)
				}
			}
			if _, _, status := messageText(t, db, queued[0].MessageID); status != "cancelled" {
				t.Errorf("the queued reminder is %q, want cancelled", status)
			}
			if again, _ := a.QueueDueReminders(ctx); len(again) != 0 {
				t.Errorf("a %s invoice was queued again: %d", how, len(again))
			}
		})
	}
}

func TestTheSameReminderIsNeverSentTwice(t *testing.T) {
	a, db, m := reminderApp(t)
	ctx := context.Background()
	inv := openInvoices(t, db, 1)[0]
	dueIn7Days(t, a, db, inv, ownerID(t, db))
	for i := 0; i < 3; i++ {
		if _, err := a.QueueDueReminders(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := a.SendQueued(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	_ = db.QueryRow(`SELECT count(*) FROM outbound_messages WHERE invoice_id = $1 AND kind = 'upcoming'`, inv.id).Scan(&n)
	if n != 1 {
		t.Errorf("%d upcoming reminders for one slot, want 1", n)
	}
	var reminders int
	for _, msg := range m.sent {
		if strings.Contains(msg.Body, "unsubscribe") {
			reminders++
		}
	}
	if reminders != 1 {
		t.Errorf("%d reminder emails went out, want 1", reminders)
	}
}

func TestAutomaticRemindersWaitOutTheQuietHours(t *testing.T) {
	a, db, _ := reminderApp(t)
	ctx := context.Background()
	inv := openInvoices(t, db, 1)[0]
	dueIn7Days(t, a, db, inv, ownerID(t, db))

	// 23:30 in Nicosia in winter is 21:30 UTC: the user's night.
	a.Clock = func() time.Time { return time.Date(2026, 11, 28, 21, 30, 0, 0, time.UTC) }
	if got, err := a.QueueDueReminders(ctx); err != nil || len(got) != 0 {
		t.Fatalf("at night: queued %d, %v", len(got), err)
	}
	// 12:00 the next day.
	a.Clock = func() time.Time { return time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC) }
	if got, err := a.QueueDueReminders(ctx); err != nil || len(got) != 1 {
		t.Fatalf("in the morning: queued %d, %v", len(got), err)
	}
}

func TestOptingOutStopsReminders(t *testing.T) {
	a, db, m := reminderApp(t)
	ctx := context.Background()
	owner := ownerID(t, db)
	inv := openInvoices(t, db, 1)[0]
	dueIn7Days(t, a, db, inv, owner)
	queued, err := a.QueueDueReminders(ctx)
	if err != nil || len(queued) != 1 {
		t.Fatalf("queued %d, %v", len(queued), err)
	}
	var token string
	_ = db.QueryRow(`SELECT c.optout_token FROM invoices i JOIN counterparties c ON c.id = i.counterparty_id WHERE i.id = $1`, inv.id).Scan(&token)

	info, err := a.UnsubscribeInfo(ctx, token)
	if err != nil || info.OptedOut || info.Client == "" {
		t.Fatalf("opt-out page: %+v, %v", info, err)
	}
	if _, err := a.OptOut(ctx, "no-such-token"); errCode(err) != "not_found" {
		t.Errorf("a wrong link: %v", err)
	}
	if info, err = a.OptOut(ctx, token); err != nil || !info.OptedOut {
		t.Fatalf("opt out: %+v, %v", info, err)
	}
	if sent, _ := a.SendQueued(ctx); sent != 0 || m.count() != 0 {
		t.Errorf("a queued reminder went out after the client opted out (%d sent)", m.count())
	}
	if _, err := a.RemindNow(ctx, User{ID: owner}, inv.id); errCode(err) != "opted_out" {
		t.Errorf("a manual reminder to someone who opted out: %v", err)
	}
	if row := scheduleFor(t, a, inv.id); row.NextDate != nil || row.Stopped != "The client opted out" {
		t.Errorf("the table should say it stopped: %+v", row)
	}
}
