package httpapi_test

import "testing"

// A new invoice never gets a number an imported or hand-made invoice already has, even when the
// counter lags behind them.
func TestNewInvoiceNumberSkipsTakenOnes(t *testing.T) {
	b, _, db := newDevServer(t)
	var client string
	if err := db.QueryRow(`SELECT id::text FROM counterparties WHERE email IS NOT NULL ORDER BY name LIMIT 1`).Scan(&client); err != nil {
		t.Fatal(err)
	}
	create := func() string {
		var inv struct {
			Number string `json:"number"`
		}
		b.call("POST", "/api/invoices", map[string]any{"counterparty_id": client, "lines": []map[string]any{
			{"description": "Work", "quantity_milli": 1000, "unit": "service", "unit_price_cents": 10000, "tax_code": "NineteenPercent"},
		}}, 201, &inv)
		return inv.Number
	}

	first := create()
	// The counter falls back to before that number, as if the invoice had come from outside.
	if _, err := db.Exec(`UPDATE invoice_counters SET last_value = last_value - 1`); err != nil {
		t.Fatal(err)
	}
	second := create()
	if second == first || second == "" {
		t.Fatalf("the second invoice got %q after %q", second, first)
	}
}
