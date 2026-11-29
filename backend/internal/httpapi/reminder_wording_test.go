package httpapi_test

import (
	"strings"
	"testing"
)

// A reminder reads like a business letter: greeting, what it is about, the invoice details, the pay
// link, a signature with the company's name, and how to stop receiving them, in that order.
func TestReminderEmailStructure(t *testing.T) {
	b, _, db := newDevServer(t)
	var id, company string
	if err := db.QueryRow(`SELECT id::text FROM invoice_overview WHERE direction = 'receivable' AND status = 'sent' AND outstanding_cents > 0 ORDER BY due_date LIMIT 1`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT name FROM company`).Scan(&company); err != nil {
		t.Fatal(err)
	}
	var msg struct {
		Subject string `json:"subject"`
		Body    string `json:"body"`
	}
	b.call("POST", "/api/invoices/"+id+"/remind", nil, 201, &msg)

	order := []string{"Dear ", "Invoice: ", "Amount due: ", "Due date: ", "Pay online: ", "Kind regards,\n" + company}
	at := -1
	for _, part := range order {
		i := strings.Index(msg.Body, part)
		if i < 0 {
			t.Fatalf("the reminder lacks %q:\n%s", part, msg.Body)
		}
		if i < at {
			t.Errorf("%q is out of order:\n%s", part, msg.Body)
		}
		at = i
	}
	if i := strings.Index(msg.Body, "opt out here: "); i >= 0 && i < strings.Index(msg.Body, "Kind regards,") {
		t.Errorf("the opt-out line must come after the signature:\n%s", msg.Body)
	}

	// The signature carries whatever the company has filled in, and nothing for what it hasn't.
	var email, phone, vat, address string
	if err := db.QueryRow(`SELECT coalesce(email, ''), coalesce(phone, ''), coalesce(vat_number, ''), coalesce(address, '') FROM company`).Scan(&email, &phone, &vat, &address); err != nil {
		t.Fatal(err)
	}
	sig := msg.Body[strings.Index(msg.Body, "Kind regards,"):]
	for label, value := range map[string]string{"Email: ": email, "Phone: ": phone, "VAT no.: ": vat, "": address} {
		if value != "" && !strings.Contains(sig, label+value) {
			t.Errorf("the signature should carry %q:\n%s", label+value, sig)
		}
		if value == "" && label != "" && strings.Contains(sig, label) {
			t.Errorf("the signature should leave out %q when the company has none:\n%s", label, sig)
		}
	}
	for _, bad := range []string{"Hi ", "friendly", "one tap", "{", "}"} {
		if strings.Contains(msg.Subject+msg.Body, bad) {
			t.Errorf("the reminder should not contain %q:\n%s\n%s", bad, msg.Subject, msg.Body)
		}
	}
}
