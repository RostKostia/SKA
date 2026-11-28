package httpapi_test

import "testing"

// A payer's "I paid" reaches the issuer over HTTP, and only the issuer's answer decides.
func TestPaymentDeclarationRoutes(t *testing.T) {
	b, _, db := newDevServer(t)
	type open struct{ id, token string }
	var invoices []open
	rows, err := db.Query(`SELECT id::text, pay_token FROM invoice_overview
		WHERE direction = 'receivable' AND status = 'sent' AND outstanding_cents > 0 ORDER BY due_date DESC LIMIT 2`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var o open
		if err := rows.Scan(&o.id, &o.token); err != nil {
			t.Fatal(err)
		}
		invoices = append(invoices, o)
	}
	rows.Close()
	if len(invoices) < 2 {
		t.Fatalf("the demo should have two open receivables, got %d", len(invoices))
	}
	status := func(id string) string {
		var s string
		if err := db.QueryRow(`SELECT status FROM invoices WHERE id = $1`, id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}

	var pub struct {
		Declared bool `json:"payment_declared"`
	}
	if code := errCode(t, b, "POST", "/api/pay/no-such-token/declare", map[string]string{"note": "x"}, 404); code != "not_found" {
		t.Errorf("unknown pay link: %q", code)
	}
	for _, o := range invoices {
		b.call("POST", "/api/pay/"+o.token+"/declare", map[string]string{"note": "Paid by transfer"}, 200, &pub)
		if !pub.Declared {
			t.Error("the pay page should show the declaration")
		}
		if status(o.id) != "sent" {
			t.Fatal("declaring must not pay the invoice")
		}
	}

	var list struct {
		Declarations []struct {
			ID        string `json:"id"`
			InvoiceID string `json:"invoice_id"`
			Status    string `json:"status"`
		} `json:"declarations"`
	}
	b.call("GET", "/api/payment-declarations", nil, 200, &list)
	if len(list.Declarations) != 2 {
		t.Fatalf("pending declarations: %+v", list.Declarations)
	}
	accepted, declined := list.Declarations[0], list.Declarations[1]

	b.call("POST", "/api/payment-declarations/"+declined.ID+"/decline", nil, 200, nil)
	if status(declined.InvoiceID) != "sent" {
		t.Error("a declined payment must leave the invoice unpaid")
	}
	b.call("POST", "/api/payment-declarations/"+accepted.ID+"/accept", nil, 200, nil)
	if status(accepted.InvoiceID) != "paid" {
		t.Error("an accepted payment should pay the invoice")
	}
	if code := errCode(t, b, "POST", "/api/payment-declarations/"+accepted.ID+"/accept", nil, 409); code != "not_pending" {
		t.Errorf("accepting twice: %q", code)
	}
	b.call("GET", "/api/payment-declarations", nil, 200, &list)
	if len(list.Declarations) != 0 {
		t.Errorf("answered declarations should leave the list: %+v", list.Declarations)
	}
}
