package httpapi_test

import (
	"testing"
	"time"
)

// A new invoice can be given its own due date; without one it follows the company's payment terms.
func TestInvoiceDueDateOnCreation(t *testing.T) {
	b, _, db := newDevServer(t)
	var client string
	var today time.Time
	var terms int
	if err := db.QueryRow(`SELECT id::text FROM counterparties WHERE email IS NOT NULL ORDER BY name LIMIT 1`).Scan(&client); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT kerdos_today(), payment_terms_days FROM company`).Scan(&today, &terms); err != nil {
		t.Fatal(err)
	}
	body := func(due string) map[string]any {
		in := map[string]any{"counterparty_id": client, "lines": []map[string]any{
			{"description": "Work", "quantity_milli": 1000, "unit": "service", "unit_price_cents": 10000, "tax_code": "NineteenPercent"},
		}}
		if due != "" {
			in["due_date"] = due
		}
		return in
	}
	type created struct {
		DueDate string `json:"due_date"`
	}
	day := func(n int) string { return today.AddDate(0, 0, n).Format("2006-01-02") }

	var got created
	b.call("POST", "/api/invoices", body(""), 201, &got)
	if got.DueDate != day(terms) {
		t.Errorf("no due date given: due %s, want %s (the payment terms)", got.DueDate, day(terms))
	}
	b.call("POST", "/api/invoices", body(day(45)), 201, &got)
	if got.DueDate != day(45) {
		t.Errorf("a due date given: due %s, want %s", got.DueDate, day(45))
	}
	b.call("POST", "/api/invoices", body(day(0)), 201, &got)
	if got.DueDate != day(0) {
		t.Errorf("due today: %s", got.DueDate)
	}
	if code := errCode(t, b, "POST", "/api/invoices", body(day(-1)), 400); code != "bad_due_date" {
		t.Errorf("a due date in the past: %q", code)
	}
	if code := errCode(t, b, "POST", "/api/invoices", body("next week"), 400); code != "bad_due_date" {
		t.Errorf("a due date that isn't a date: %q", code)
	}
}
