package httpapi_test

import (
	"strings"
	"testing"
)

func TestReminderRoutes(t *testing.T) {
	b, _, db := newDevServer(t)
	if _, err := db.Exec(`TRUNCATE user_reminder_settings, user_reminder_templates`); err != nil {
		t.Fatal(err)
	}

	var mine struct {
		Settings struct {
			Custom        bool  `json:"custom"`
			BeforeDueDays []int `json:"before_due_days"`
			EveryDays     int   `json:"every_days"`
		} `json:"settings"`
		Templates []struct {
			Kind   string `json:"kind"`
			Custom bool   `json:"custom"`
		} `json:"templates"`
		Placeholders []string `json:"placeholders"`
	}
	b.call("GET", "/api/reminders/mine", nil, 200, &mine)
	if mine.Settings.Custom || len(mine.Templates) != 4 || len(mine.Placeholders) != 6 || mine.Placeholders[0] != "customerName" {
		t.Fatalf("starting point: %+v", mine)
	}

	settings := map[string]any{"enabled": true, "before_due_days": []int{10, 2}, "on_due_date": true, "first_after_due_days": 2, "every_days": 5,
		"max_reminders": 4, "timezone": "Asia/Nicosia", "quiet_from": "22:00", "quiet_to": "07:30"}
	b.call("PUT", "/api/reminders/mine", settings, 200, nil)
	b.call("GET", "/api/reminders/mine", nil, 200, &mine)
	if !mine.Settings.Custom || mine.Settings.EveryDays != 5 || len(mine.Settings.BeforeDueDays) != 2 {
		t.Errorf("saved settings: %+v", mine.Settings)
	}
	settings["timezone"] = "Mars/Base"
	if code := errCode(t, b, "PUT", "/api/reminders/mine", settings, 400); code != "bad_timezone" {
		t.Errorf("bad timezone: %q", code)
	}

	bad := map[string]string{"kind": "upcoming", "tone": "", "subject": "Hi {{customerName}}", "body": "Owe {{howMuch}}"}
	if code := errCode(t, b, "PUT", "/api/reminders/templates", bad, 400); code != "unknown_placeholder" {
		t.Errorf("unknown placeholder: %q", code)
	}
	bad["body"] = "You owe {{amount}} {{currency}} for {{invoiceNumber}}"
	b.call("PUT", "/api/reminders/templates", bad, 200, nil)
	b.call("GET", "/api/reminders/mine", nil, 200, &mine)
	if !mine.Templates[0].Custom {
		t.Error("the saved wording should show as the user's own")
	}

	var prev struct {
		HTMLBody string   `json:"html_body"`
		Unknown  []string `json:"unknown_placeholders"`
	}
	b.call("POST", "/api/reminders/preview", map[string]string{"subject": "s", "body": "<i>{{nope}}</i>"}, 200, &prev)
	if !strings.HasPrefix(prev.HTMLBody, "&lt;i&gt;{{nope}}&lt;/i&gt;\n\nKind regards,\n") || len(prev.Unknown) != 1 {
		t.Errorf("preview: %+v", prev)
	}

	var sched struct {
		Reminders []struct {
			InvoiceID string `json:"invoice_id"`
			Source    string `json:"source"`
			Summary   string `json:"summary"`
		} `json:"reminders"`
	}
	b.call("GET", "/api/reminders/schedule", nil, 200, &sched)
	if len(sched.Reminders) < 2 {
		t.Fatalf("schedule: %+v", sched)
	}
	id := sched.Reminders[0].InvoiceID
	b.call("PUT", "/api/invoices/"+id+"/reminders", map[string]any{"every_days": 9}, 200, nil)
	b.call("GET", "/api/reminders/schedule", nil, 200, &sched)
	if sched.Reminders[0].Source != "invoice" {
		t.Errorf("the override should show: %+v", sched.Reminders[0])
	}
	b.call("DELETE", "/api/invoices/"+id+"/reminders", nil, 200, nil)
	var upd struct {
		Updated int `json:"updated"`
	}
	b.call("POST", "/api/reminders/apply", map[string]any{"invoice_ids": []string{sched.Reminders[0].InvoiceID, sched.Reminders[1].InvoiceID}, "rule": map[string]any{"every_days": 6}}, 200, &upd)
	if upd.Updated != 2 {
		t.Errorf("bulk apply: %+v", upd)
	}
	if code := errCode(t, b, "POST", "/api/reminders/apply", map[string]any{"invoice_ids": []string{}, "rule": map[string]any{}}, 400); code != "bad_selection" {
		t.Errorf("empty selection: %q", code)
	}

	// The opt-out page works without signing in.
	var token string
	if err := db.QueryRow(`SELECT optout_token FROM counterparties ORDER BY name LIMIT 1`).Scan(&token); err != nil {
		t.Fatal(err)
	}
	var info struct {
		OptedOut bool `json:"opted_out"`
	}
	b.call("GET", "/api/unsubscribe/"+token, nil, 200, &info)
	if info.OptedOut {
		t.Error("not opted out yet")
	}
	b.call("POST", "/api/unsubscribe/"+token, nil, 200, &info)
	if !info.OptedOut {
		t.Error("opting out should stick")
	}
	if code := errCode(t, b, "GET", "/api/unsubscribe/nope", nil, 404); code != "not_found" {
		t.Errorf("wrong link: %q", code)
	}
}
