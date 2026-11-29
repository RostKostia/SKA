package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"

	"github.com/RostKostia/SKA/backend/internal/mail"
	"github.com/RostKostia/SKA/backend/internal/remind"
)

// Reminders per user: how they go out for the invoices a user created, the wording, and an
// override for a single invoice. Without any of it the company's policy and templates apply.

// ReminderSettings is how one user's automatic reminders go out.
type ReminderSettings struct {
	Enabled           bool   `json:"enabled"`
	BeforeDueDays     []int  `json:"before_due_days"`
	OnDueDate         bool   `json:"on_due_date"`
	FirstAfterDueDays int    `json:"first_after_due_days"`
	EveryDays         int    `json:"every_days"`
	MaxReminders      int    `json:"max_reminders"`
	Timezone          string `json:"timezone"`
	QuietFrom         string `json:"quiet_from"` // no automatic reminders from here...
	QuietTo           string `json:"quiet_to"`   // ...until here, in the user's timezone
	Custom            bool   `json:"custom"`     // saved by the user; false means these are the starting values
}

var startingSettings = ReminderSettings{
	Enabled: true, BeforeDueDays: []int{7, 1}, OnDueDate: true, FirstAfterDueDays: 3, EveryDays: 3, MaxReminders: 5,
	Timezone: remind.DefaultTimezone, QuietFrom: "21:00", QuietTo: "08:00",
}

func joinInts(v []int) string {
	s := make([]string, len(v))
	for i, n := range v {
		s[i] = strconv.Itoa(n)
	}
	return strings.Join(s, ",")
}

func splitInts(s string) []int {
	out := []int{}
	for _, p := range strings.Split(s, ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(p)); err == nil {
			out = append(out, n)
		}
	}
	return out
}

func validDays(days []int) error {
	if len(days) > 6 {
		return badRequest("bad_schedule", "choose at most 6 reminders before the due date")
	}
	seen := map[int]bool{}
	for _, d := range days {
		if d < 1 || d > 60 || seen[d] {
			return badRequest("bad_schedule", "days before the due date must be different numbers from 1 to 60")
		}
		seen[d] = true
	}
	return nil
}

func validRange(name string, n, lo, hi int) error {
	if n < lo || n > hi {
		return badRequest("bad_schedule", fmt.Sprintf("%s must be between %d and %d", name, lo, hi))
	}
	return nil
}

func (s ReminderSettings) validate() error {
	if err := validDays(s.BeforeDueDays); err != nil {
		return err
	}
	for _, e := range []error{
		validRange("the first reminder after the due date", s.FirstAfterDueDays, 0, 60),
		validRange("days between overdue reminders", s.EveryDays, 1, 60),
		validRange("the maximum number of reminders", s.MaxReminders, 1, 20),
	} {
		if e != nil {
			return e
		}
	}
	if !remind.ValidTimezone(s.Timezone) {
		return badRequest("bad_timezone", "that timezone is not recognised; use a name like Asia/Nicosia")
	}
	if !remind.ValidClock(s.QuietFrom) || !remind.ValidClock(s.QuietTo) {
		return badRequest("bad_time", "quiet hours must be times like 21:00 and 08:00")
	}
	return nil
}

// GetReminderSettings returns the user's own settings, or the starting values if they have none.
func (a *App) GetReminderSettings(ctx context.Context, userID string) (ReminderSettings, error) {
	s := startingSettings
	var days string
	err := a.DB.QueryRowContext(ctx, `SELECT enabled, array_to_string(before_due_days, ','), on_due_date, first_after_due_days, every_days,
			max_reminders, timezone, to_char(quiet_from, 'HH24:MI'), to_char(quiet_to, 'HH24:MI')
		FROM user_reminder_settings WHERE user_id = $1`, userID).
		Scan(&s.Enabled, &days, &s.OnDueDate, &s.FirstAfterDueDays, &s.EveryDays, &s.MaxReminders, &s.Timezone, &s.QuietFrom, &s.QuietTo)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	s.BeforeDueDays, s.Custom = splitInts(days), true
	return s, nil
}

// SaveReminderSettings stores the user's settings. It changes nothing for anyone else.
func (a *App) SaveReminderSettings(ctx context.Context, userID string, in ReminderSettings) (ReminderSettings, error) {
	if in.BeforeDueDays == nil {
		in.BeforeDueDays = []int{}
	}
	if err := in.validate(); err != nil {
		return in, err
	}
	_, err := a.DB.ExecContext(ctx, `INSERT INTO user_reminder_settings (user_id, enabled, before_due_days, on_due_date, first_after_due_days,
			every_days, max_reminders, timezone, quiet_from, quiet_to)
		VALUES ($1, $2, string_to_array($3, ',')::int[], $4, $5, $6, $7, $8, $9::time, $10::time)
		ON CONFLICT (user_id) DO UPDATE SET enabled = EXCLUDED.enabled, before_due_days = EXCLUDED.before_due_days,
			on_due_date = EXCLUDED.on_due_date, first_after_due_days = EXCLUDED.first_after_due_days, every_days = EXCLUDED.every_days,
			max_reminders = EXCLUDED.max_reminders, timezone = EXCLUDED.timezone, quiet_from = EXCLUDED.quiet_from,
			quiet_to = EXCLUDED.quiet_to, updated_at = now()`,
		userID, in.Enabled, joinInts(in.BeforeDueDays), in.OnDueDate, in.FirstAfterDueDays, in.EveryDays, in.MaxReminders, in.Timezone, in.QuietFrom, in.QuietTo)
	if err != nil {
		return in, err
	}
	return a.GetReminderSettings(ctx, userID)
}

// ---------------------------------------------------------------- the wording

type reminderSlot struct{ Kind, Tone, Label, Subject, Body string }

// The starting wording of each reminder, in Kerdos's placeholders. Saving an edit makes it the user's.
var reminderSlots = []reminderSlot{
	{"upcoming", "", "Before the due date", "Payment reminder: invoice {{invoiceNumber}} due on {{dueDate}}",
		"Dear {{customerName}},\n\nThis is a courtesy reminder that invoice {{invoiceNumber}} is due for payment on {{dueDate}}.\n\nInvoice: {{invoiceNumber}}\nAmount due: {{amount}} {{currency}}\nDue date: {{dueDate}}\n\nIf you have already arranged payment, please disregard this message."},
	{"overdue", "polite", "Overdue: polite", "Payment reminder: invoice {{invoiceNumber}} is overdue",
		"Dear {{customerName}},\n\nOur records show that invoice {{invoiceNumber}} has not yet been paid and is now past its due date.\n\nInvoice: {{invoiceNumber}}\nAmount due: {{amount}} {{currency}}\nDue date: {{dueDate}}\nDays overdue: {{daysOverdue}}\n\nIf you have already made this payment, thank you, and please disregard this message. Otherwise, we would be grateful if you could arrange payment at your earliest convenience."},
	{"overdue", "firm", "Overdue: firm", "Overdue invoice {{invoiceNumber}}: payment required",
		"Dear {{customerName}},\n\nInvoice {{invoiceNumber}} remains unpaid despite our earlier reminder. Please arrange payment in full today, or reply to this email to let us know when we can expect it.\n\nInvoice: {{invoiceNumber}}\nAmount due: {{amount}} {{currency}}\nDue date: {{dueDate}}\nDays overdue: {{daysOverdue}}\n\nIf there is a problem with the invoice, please tell us so that we can resolve it."},
	{"overdue", "final", "Overdue: final", "Final notice: invoice {{invoiceNumber}}",
		"Dear {{customerName}},\n\nThis is our final reminder about invoice {{invoiceNumber}}, which remains unpaid after repeated reminders. Please settle the amount due today.\n\nInvoice: {{invoiceNumber}}\nAmount due: {{amount}} {{currency}}\nDue date: {{dueDate}}\nDays overdue: {{daysOverdue}}\n\nIf you are unable to pay in full, reply to this email today so that we can agree a payment plan. If we do not hear from you, we will have to consider further steps to recover the amount."},
}

// ReminderTemplate is one reminder's subject and body for a user.
type ReminderTemplate struct {
	Kind    string `json:"kind"` // upcoming or overdue
	Tone    string `json:"tone"` // overdue only
	Label   string `json:"label"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
	Custom  bool   `json:"custom"` // the user's own wording; otherwise the starting text
}

func findSlot(kind, tone string) (reminderSlot, bool) {
	for _, s := range reminderSlots {
		if s.Kind == kind && s.Tone == tone {
			return s, true
		}
	}
	return reminderSlot{}, false
}

func checkWording(subject, body string) (string, string, error) {
	subject, body = strings.TrimSpace(subject), strings.TrimSpace(body)
	switch {
	case subject == "" || len([]rune(subject)) > 200:
		return "", "", badRequest("bad_subject", "the subject must be 1 to 200 characters")
	case body == "" || len([]rune(body)) > 5000:
		return "", "", badRequest("bad_body", "the message must be 1 to 5000 characters")
	}
	if unknown := remind.Unknown(subject, body); len(unknown) > 0 {
		names := make([]string, len(unknown))
		for i, u := range unknown {
			names[i] = "{{" + u + "}}"
		}
		return "", "", badRequest("unknown_placeholder", fmt.Sprintf("Unknown placeholder %s. You can use: %s.",
			strings.Join(names, ", "), "{{"+strings.Join(remind.Placeholders, "}}, {{")+"}}"))
	}
	return subject, body, nil
}

// ListReminderTemplates returns the four reminder wordings the user sees: their own where they
// have edited one, the starting text otherwise.
func (a *App) ListReminderTemplates(ctx context.Context, userID string) ([]ReminderTemplate, error) {
	rows, err := a.DB.QueryContext(ctx, `SELECT kind, tone, subject, body FROM user_reminder_templates WHERE user_id = $1`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	custom := map[[2]string][2]string{}
	for rows.Next() {
		var kind, tone, subject, body string
		if err := rows.Scan(&kind, &tone, &subject, &body); err != nil {
			return nil, err
		}
		custom[[2]string{kind, tone}] = [2]string{subject, body}
	}
	out := make([]ReminderTemplate, 0, len(reminderSlots))
	for _, s := range reminderSlots {
		t := ReminderTemplate{Kind: s.Kind, Tone: s.Tone, Label: s.Label, Subject: s.Subject, Body: s.Body}
		if c, ok := custom[[2]string{s.Kind, s.Tone}]; ok {
			t.Subject, t.Body, t.Custom = c[0], c[1], true
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SaveReminderTemplate stores the user's wording for one reminder.
func (a *App) SaveReminderTemplate(ctx context.Context, userID, kind, tone, subject, body string) error {
	if _, ok := findSlot(kind, tone); !ok {
		return badRequest("bad_template", "unknown reminder")
	}
	subject, body, err := checkWording(subject, body)
	if err != nil {
		return err
	}
	_, err = a.DB.ExecContext(ctx, `INSERT INTO user_reminder_templates (user_id, kind, tone, subject, body) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (user_id, kind, tone) DO UPDATE SET subject = EXCLUDED.subject, body = EXCLUDED.body, updated_at = now()`,
		userID, kind, tone, subject, body)
	return err
}

// ResetReminderTemplate drops the user's wording, so Kerdos's standard email goes out again.
func (a *App) ResetReminderTemplate(ctx context.Context, userID, kind, tone string) error {
	_, err := a.DB.ExecContext(ctx, `DELETE FROM user_reminder_templates WHERE user_id = $1 AND kind = $2 AND tone = $3`, userID, kind, tone)
	return err
}

func sampleVars() map[string]string {
	return map[string]string{"customerName": "Maria Savva", "invoiceNumber": "KRD-2026-0007", "amount": "1,250.00",
		"currency": "EUR", "dueDate": "12 Dec 2026", "daysOverdue": "5"}
}

// ReminderPreview is a wording filled in with sample values.
type ReminderPreview struct {
	Subject     string `json:"subject"`
	Body        string `json:"body"`
	HTMLSubject string `json:"html_subject"` // escaped, safe to show as HTML
	HTMLBody    string `json:"html_body"`
	Unknown     []string `json:"unknown_placeholders"`
}

// PreviewReminder renders a wording with sample values and the company's signature, and says which
// placeholders are unknown.
func (a *App) PreviewReminder(ctx context.Context, subject, body string) (ReminderPreview, error) {
	sig, err := a.companySignature(ctx, a.DB)
	if err != nil {
		return ReminderPreview{}, err
	}
	v := sampleVars()
	return ReminderPreview{
		Subject: remind.Render(subject, v), Body: remind.Render(body, v) + "\n\n" + sig.text(),
		HTMLSubject: remind.RenderHTML(subject, v), HTMLBody: remind.RenderHTML(body, v) + "\n\n" + html.EscapeString(sig.text()),
		Unknown: append([]string{}, remind.Unknown(subject, body)...),
	}, nil
}

// SendTestReminder emails the wording, filled in with sample values, to the user themselves.
func (a *App) SendTestReminder(ctx context.Context, u User, subject, body string) error {
	subject, body, err := checkWording(subject, body)
	if err != nil {
		return err
	}
	acc, err := a.Account(ctx, u.ID)
	if err != nil {
		return err
	}
	sig, err := a.companySignature(ctx, a.DB)
	if err != nil {
		return err
	}
	v := sampleVars()
	text := remind.Render(body, v) + "\n\n" + sig.text() + "\n\n(This is a test with sample values. Nothing was sent to a client.)"
	if _, err := a.Mailer.Send(ctx, mail.Message{To: acc.Email, Subject: "[Test] " + remind.Render(subject, v), Body: text}); err != nil {
		return conflict("test_not_sent", "the test email could not be sent: "+emailProblem(err.Error()))
	}
	return nil
}

// ---------------------------------------------------------------- one invoice

// ReminderRuleInput is an invoice's own schedule and wording. A missing field means "use the
// user's setting". Saving replaces the invoice's whole override.
type ReminderRuleInput struct {
	Enabled           *bool   `json:"enabled"`
	BeforeDueDays     *[]int  `json:"before_due_days"`
	OnDueDate         *bool   `json:"on_due_date"`
	FirstAfterDueDays *int    `json:"first_after_due_days"`
	EveryDays         *int    `json:"every_days"`
	MaxReminders      *int    `json:"max_reminders"`
	Subject           *string `json:"subject"`
	Body              *string `json:"body"`
}

func (in ReminderRuleInput) validate() (subject, body any, days any, err error) {
	if in.BeforeDueDays != nil {
		if err = validDays(*in.BeforeDueDays); err != nil {
			return
		}
		days = joinInts(*in.BeforeDueDays)
	}
	for _, c := range []struct {
		name   string
		v      *int
		lo, hi int
	}{
		{"the first reminder after the due date", in.FirstAfterDueDays, 0, 60},
		{"days between overdue reminders", in.EveryDays, 1, 60},
		{"the maximum number of reminders", in.MaxReminders, 1, 20},
	} {
		if c.v != nil {
			if err = validRange(c.name, *c.v, c.lo, c.hi); err != nil {
				return
			}
		}
	}
	if (in.Subject == nil) != (in.Body == nil) {
		err = badRequest("bad_wording", "give both a subject and a message, or neither")
		return
	}
	if in.Subject != nil {
		var s, b string
		if s, b, err = checkWording(*in.Subject, *in.Body); err != nil {
			return
		}
		subject, body = s, b
	}
	return
}

func nullBool(b *bool) any {
	if b == nil {
		return nil
	}
	return *b
}

func nullInt(n *int) any {
	if n == nil {
		return nil
	}
	return *n
}

func (a *App) saveOverride(ctx context.Context, q querier, id string, in ReminderRuleInput) error {
	subject, body, days, err := in.validate()
	if err != nil {
		return err
	}
	res, err := q.ExecContext(ctx, `INSERT INTO invoice_reminder_overrides (invoice_id, enabled, before_due_days, on_due_date, first_after_due_days,
			every_days, max_reminders, subject, body)
		SELECT i.id, $2, string_to_array($3::text, ',')::int[], $4, $5, $6, $7, $8, $9 FROM invoices i
		WHERE i.id = $1 AND i.direction = 'receivable' AND i.status = 'sent'
		ON CONFLICT (invoice_id) DO UPDATE SET enabled = EXCLUDED.enabled, before_due_days = EXCLUDED.before_due_days,
			on_due_date = EXCLUDED.on_due_date, first_after_due_days = EXCLUDED.first_after_due_days, every_days = EXCLUDED.every_days,
			max_reminders = EXCLUDED.max_reminders, subject = EXCLUDED.subject, body = EXCLUDED.body, updated_at = now()`,
		id, nullBool(in.Enabled), days, nullBool(in.OnDueDate), nullInt(in.FirstAfterDueDays), nullInt(in.EveryDays), nullInt(in.MaxReminders), subject, body)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return conflict("not_open", "reminders can only be set for an open invoice you sent")
	}
	return nil
}

// SaveInvoiceReminder sets one invoice's own schedule and wording.
func (a *App) SaveInvoiceReminder(ctx context.Context, u User, invoiceID string, in ReminderRuleInput) error {
	if err := a.saveOverride(ctx, a.DB, invoiceID, in); err != nil {
		return err
	}
	a.audit(ctx, a.DB, u.ID, "reminder.rule", "invoice", invoiceID, nil)
	return nil
}

// ResetInvoiceReminder removes an invoice's override: it follows its owner's settings again.
func (a *App) ResetInvoiceReminder(ctx context.Context, u User, invoiceID string) error {
	if _, err := a.DB.ExecContext(ctx, `DELETE FROM invoice_reminder_overrides WHERE invoice_id = $1`, invoiceID); err != nil {
		return err
	}
	a.audit(ctx, a.DB, u.ID, "reminder.rule_reset", "invoice", invoiceID, nil)
	return nil
}

// ApplyReminderRule gives the same schedule and wording to every selected invoice, or all of them or none.
func (a *App) ApplyReminderRule(ctx context.Context, u User, ids []string, in ReminderRuleInput) (int, error) {
	if len(ids) == 0 || len(ids) > 200 {
		return 0, badRequest("bad_selection", "select between 1 and 200 invoices")
	}
	for _, id := range ids {
		if !ValidID(id) {
			return 0, badRequest("bad_selection", "that is not an invoice")
		}
	}
	err := a.tx(ctx, func(tx *sql.Tx) error {
		for _, id := range ids {
			if err := a.saveOverride(ctx, tx, id, in); err != nil {
				return err
			}
		}
		a.audit(ctx, tx, u.ID, "reminder.rule_bulk", "invoice", "", map[string]any{"invoices": len(ids)})
		return nil
	})
	return len(ids), err
}

// ---------------------------------------------------------------- the table

// ReminderRow is one open invoice's reminder state, for the invoices table.
type ReminderRow struct {
	InvoiceID  string `json:"invoice_id"`
	Source     string `json:"source"`  // invoice (its own override), you (the owner's settings) or company
	Summary    string `json:"summary"` // the frequency in words
	CustomText bool   `json:"custom_text"`
	NextDate   *Date  `json:"next_date"`
	NextKind   string `json:"next_kind,omitempty"`
	Stopped    string `json:"stopped,omitempty"` // why nothing more will go out
	// The schedule as the editor shows it.
	Enabled           bool   `json:"enabled"`
	BeforeDueDays     []int  `json:"before_due_days"`
	OnDueDate         bool   `json:"on_due_date"`
	FirstAfterDueDays int    `json:"first_after_due_days"`
	EveryDays         int    `json:"every_days"`
	MaxReminders      int    `json:"max_reminders"`
	Subject           string `json:"subject,omitempty"`
	Body              string `json:"body,omitempty"`
}

// ReminderSchedule returns the reminder state of every open receivable.
func (a *App) ReminderSchedule(ctx context.Context) ([]ReminderRow, error) {
	var today time.Time
	if err := a.DB.QueryRowContext(ctx, `SELECT kerdos_today()`).Scan(&today); err != nil {
		return nil, err
	}
	type sentHistory struct {
		upcoming map[int]bool
		overdue  int
		last     time.Time
	}
	history := map[string]*sentHistory{}
	hr, err := a.DB.QueryContext(ctx, `SELECT invoice_id::text, kind, coalesce(dedupe_key, ''), business_date FROM outbound_messages
		WHERE kind IN ('upcoming', 'overdue') AND status IN ('queued', 'sent') AND invoice_id IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	for hr.Next() {
		var id, kind, key string
		var on time.Time
		if err := hr.Scan(&id, &kind, &key, &on); err != nil {
			hr.Close()
			return nil, err
		}
		h := history[id]
		if h == nil {
			h = &sentHistory{upcoming: map[int]bool{}}
			history[id] = h
		}
		if kind == "overdue" {
			h.overdue++
			if on.After(h.last) {
				h.last = on
			}
		} else if parts := strings.Split(key, ":"); len(parts) == 4 && parts[2] == "upcoming" {
			if d, err := strconv.Atoi(parts[3]); err == nil {
				h.upcoming[d] = true
			}
		}
	}
	hr.Close()

	rows, err := a.DB.QueryContext(ctx, `SELECT o.id::text, o.due_date, ov.invoice_id IS NOT NULL, us.user_id IS NOT NULL,
			coalesce(ov.enabled, us.enabled, rp.enabled), array_to_string(coalesce(ov.before_due_days, us.before_due_days, rp.before_due_days), ','),
			coalesce(ov.on_due_date, us.on_due_date, false), coalesce(ov.first_after_due_days, us.first_after_due_days, rp.first_after_due_days),
			coalesce(ov.every_days, us.every_days, rp.every_days), coalesce(ov.max_reminders, us.max_reminders, rp.max_reminders, 0),
			coalesce(ov.subject, ''), coalesce(ov.body, ''), c.reminders_opted_out_at IS NOT NULL, o.is_financed,
			EXISTS (SELECT 1 FROM user_reminder_templates ut WHERE ut.user_id = inv.created_by)
		FROM invoice_overview o
		JOIN invoices inv ON inv.id = o.id
		JOIN counterparties c ON c.id = o.counterparty_id
		JOIN reminder_policies rp ON rp.id = coalesce(c.reminder_policy_id, (SELECT id FROM reminder_policies WHERE is_default))
		LEFT JOIN invoice_reminder_overrides ov ON ov.invoice_id = o.id
		LEFT JOIN user_reminder_settings us ON us.user_id = inv.created_by
		WHERE o.direction = 'receivable' AND o.status = 'sent' AND o.outstanding_cents > 0
		ORDER BY o.due_date, o.number`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReminderRow{}
	for rows.Next() {
		var r ReminderRow
		var due time.Time
		var hasOverride, hasUser, optedOut, financed, userText bool
		var days string
		if err := rows.Scan(&r.InvoiceID, &due, &hasOverride, &hasUser, &r.Enabled, &days, &r.OnDueDate, &r.FirstAfterDueDays, &r.EveryDays,
			&r.MaxReminders, &r.Subject, &r.Body, &optedOut, &financed, &userText); err != nil {
			return nil, err
		}
		r.BeforeDueDays = splitInts(days)
		r.CustomText = r.Subject != "" || userText
		switch {
		case hasOverride:
			r.Source = "invoice"
		case hasUser:
			r.Source = "you"
		default:
			r.Source = "company"
		}
		rule := remind.Rule{Enabled: r.Enabled, BeforeDueDays: r.BeforeDueDays, OnDueDate: r.OnDueDate,
			FirstAfterDueDays: r.FirstAfterDueDays, EveryDays: r.EveryDays, MaxReminders: r.MaxReminders}
		r.Summary = remind.Summary(rule)
		sent := remind.Sent{Upcoming: map[int]bool{}}
		if h := history[r.InvoiceID]; h != nil {
			sent = remind.Sent{Upcoming: h.upcoming, Overdue: h.overdue, LastOverdue: h.last}
		}
		switch next, ok := remind.NextReminder(due, today, rule, sent); {
		case optedOut:
			r.Stopped = "The client opted out"
		case financed:
			r.Stopped = "Financed invoices are not chased"
		case !r.Enabled:
			r.Stopped = "Reminders are off"
		case !ok:
			r.Stopped = "All reminders were sent"
		default:
			r.NextDate, r.NextKind = &Date{next.Date}, next.Kind
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- what the engine uses

// customReminderText is the wording an invoice's reminder should use instead of the company
// template: the invoice's own, else its owner's. ok is false when there is neither.
func (a *App) customReminderText(ctx context.Context, q querier, invoiceID, kind, tone string) (subject, body string, ok bool, err error) {
	var s1, b1, s2, b2 sql.NullString
	err = q.QueryRowContext(ctx, `SELECT ov.subject, ov.body, ut.subject, ut.body FROM invoices i
		LEFT JOIN invoice_reminder_overrides ov ON ov.invoice_id = i.id
		LEFT JOIN user_reminder_templates ut ON ut.user_id = i.created_by AND ut.kind = $2 AND ut.tone = $3
		WHERE i.id = $1`, invoiceID, kind, tone).Scan(&s1, &b1, &s2, &b2)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", "", false, nil
	case err != nil:
		return "", "", false, err
	case s1.Valid:
		return s1.String, b1.String, true, nil
	case s2.Valid:
		return s2.String, b2.String, true, nil
	}
	return "", "", false, nil
}

// quietNow reports whether it is night for the user whose invoice this is, so an automatic reminder
// should wait. Only the server sets Clock; without it (in tests) reminders are never held back.
func (a *App) quietNow(ctx context.Context, ownerID string) bool {
	if a.Clock == nil {
		return false
	}
	s := startingSettings
	if ownerID != "" {
		if got, err := a.GetReminderSettings(ctx, ownerID); err == nil {
			s = got
		}
	}
	return remind.Quiet(a.Clock(), s.Timezone, s.QuietFrom, s.QuietTo)
}

// ---------------------------------------------------------------- opting out

// Unsubscribe is what the opt-out page shows.
type Unsubscribe struct {
	Client   string `json:"client"`
	Company  string `json:"company"`
	OptedOut bool   `json:"opted_out"`
}

// UnsubscribeInfo says whose reminders the opt-out link in an email controls.
func (a *App) UnsubscribeInfo(ctx context.Context, token string) (Unsubscribe, error) {
	var u Unsubscribe
	err := a.DB.QueryRowContext(ctx, `SELECT c.name, co.name, c.reminders_opted_out_at IS NOT NULL
		FROM counterparties c CROSS JOIN company co WHERE c.optout_token = $1`, token).Scan(&u.Client, &u.Company, &u.OptedOut)
	if errors.Is(err, sql.ErrNoRows) {
		return u, notFound("opt-out link")
	}
	return u, err
}

// OptOut stops reminders to the client the link belongs to.
func (a *App) OptOut(ctx context.Context, token string) (Unsubscribe, error) {
	res, err := a.DB.ExecContext(ctx, `UPDATE counterparties SET reminders_opted_out_at = coalesce(reminders_opted_out_at, now()) WHERE optout_token = $1`, token)
	if err != nil {
		return Unsubscribe{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Unsubscribe{}, notFound("opt-out link")
	}
	a.audit(ctx, a.DB, "", "reminder.opt_out", "counterparty", "", nil)
	return a.UnsubscribeInfo(ctx, token)
}

// plainAmount is cents as "1,250.00": the number alone, for {{amount}} next to {{currency}}.
func plainAmount(cents int64) string {
	whole := strconv.FormatInt(cents/100, 10)
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	return fmt.Sprintf("%s.%02d", whole, cents%100)
}
