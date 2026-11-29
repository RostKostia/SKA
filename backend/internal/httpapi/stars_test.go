package httpapi_test

import (
	"fmt"
	"strings"
	"testing"
)

// When the receiver of an invoice is a user, paying it earns them stars, once the payment is
// confirmed. A client who isn't a user earns nobody anything.
func TestPayingAnInvoiceEarnsTheReceiverStars(t *testing.T) {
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
	member, stranger := invoices[0], invoices[1]
	// The first client is also a user.
	if _, err := db.Exec(`UPDATE counterparties SET email = (SELECT lower(email) FROM users ORDER BY created_at LIMIT 1)
		WHERE id = (SELECT counterparty_id FROM invoices WHERE id = $1)`, member.id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE counterparties SET email = 'nobody@example.org'
		WHERE id = (SELECT counterparty_id FROM invoices WHERE id = $1)`, stranger.id); err != nil {
		t.Fatal(err)
	}

	type stars struct {
		Balance int64 `json:"balance"`
		History []struct {
			Kind  string `json:"kind"`
			Stars int64  `json:"stars"`
		} `json:"history"`
	}
	var got stars
	b.call("GET", "/api/me/stars", nil, 200, &got)
	if got.Balance != 0 {
		t.Fatalf("a new user starts with %d stars", got.Balance)
	}

	var inv struct {
		StarsNow int64 `json:"stars_now"`
	}
	b.call("GET", "/api/invoices/"+member.id, nil, 200, &inv)
	if inv.StarsNow == 0 {
		t.Fatal("an open invoice that is not overdue should offer stars")
	}

	// The reminder tells the receiver what paying today earns.
	var msg struct {
		Body string `json:"body"`
	}
	b.call("POST", "/api/invoices/"+member.id+"/remind", nil, 201, &msg)
	if want := fmt.Sprintf("Paying today earns you %d stars.", inv.StarsNow); !strings.Contains(msg.Body, want) {
		t.Errorf("the reminder should say %q, got:\n%s", want, msg.Body)
	}

	// Declaring a payment is not a payment: no stars yet.
	b.call("POST", "/api/pay/"+member.token+"/declare", map[string]string{"note": "Paid"}, 200, nil)
	b.call("GET", "/api/me/stars", nil, 200, &got)
	if got.Balance != 0 {
		t.Fatalf("a declared payment earned %d stars", got.Balance)
	}

	b.call("POST", "/api/pay/"+stranger.token, nil, 200, nil)
	b.call("GET", "/api/me/stars", nil, 200, &got)
	if got.Balance != 0 {
		t.Fatalf("a client who is not a user earned the owner %d stars", got.Balance)
	}

	var declarations struct {
		Declarations []struct {
			ID        string `json:"id"`
			InvoiceID string `json:"invoice_id"`
		} `json:"declarations"`
	}
	b.call("GET", "/api/payment-declarations", nil, 200, &declarations)
	if len(declarations.Declarations) != 1 {
		t.Fatalf("declarations: %+v", declarations.Declarations)
	}
	b.call("POST", "/api/payment-declarations/"+declarations.Declarations[0].ID+"/accept", nil, 200, nil)
	b.call("GET", "/api/me/stars", nil, 200, &got)
	if got.Balance != inv.StarsNow || len(got.History) != 1 || got.History[0].Kind != "earned" {
		t.Errorf("after the accepted payment: %+v, want %d stars", got, inv.StarsNow)
	}
}

// The user who pays a bill earns the stars it offered at that moment, and sees them before paying.
func TestPayingABillEarnsTheUserStars(t *testing.T) {
	b, _, db := newDevServer(t)
	var bill string
	if err := db.QueryRow(`SELECT id::text FROM invoices WHERE direction = 'payable' AND description = 'Studio rent'`).Scan(&bill); err != nil {
		t.Fatal(err)
	}
	var offered struct {
		StarsNow int64 `json:"stars_now"`
	}
	b.call("GET", "/api/invoices/"+bill, nil, 200, &offered)
	if offered.StarsNow == 0 {
		t.Fatal("an open bill that is not overdue should offer stars before it is paid")
	}

	var res struct {
		Stars int64 `json:"stars_earned"`
	}
	b.call("POST", "/api/invoices/"+bill+"/pay-bill", nil, 200, &res)
	if res.Stars != offered.StarsNow {
		t.Fatalf("paying earned %d stars, the bill offered %d", res.Stars, offered.StarsNow)
	}
	var got struct {
		Balance int64 `json:"balance"`
	}
	b.call("GET", "/api/me/stars", nil, 200, &got)
	if got.Balance != res.Stars {
		t.Errorf("balance %d, want %d", got.Balance, res.Stars)
	}
}

// 100 stars buy a 5% discount, at most €50, that the user's next bill takes off, and the bill still ends up paid.
func TestStarDiscountOnTheNextBill(t *testing.T) {
	b, _, db := newDevServer(t)
	var user string
	if err := db.QueryRow(`SELECT id::text FROM users ORDER BY created_at LIMIT 1`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	type stars struct {
		Balance        int64 `json:"balance"`
		DiscountsReady int64 `json:"discounts_ready"`
	}
	var st stars
	if code := errCode(t, b, "POST", "/api/me/stars/redeem", map[string]string{"kind": "discount"}, 409); code != "not_enough_stars" {
		t.Fatalf("redeeming with no stars: %q", code)
	}
	if code := errCode(t, b, "POST", "/api/me/stars/redeem", map[string]string{"kind": "gift"}, 400); code != "bad_kind" {
		t.Fatalf("an unknown kind: %q", code)
	}

	// Give the user 130 stars the way they come: earned rows (on a made-up payment each).
	var pay string
	if err := db.QueryRow(`SELECT id::text FROM payments LIMIT 1`).Scan(&pay); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO star_ledger (user_id, kind, stars, payment_id) VALUES ($1, 'earned', 130, $2)`, user, pay); err != nil {
		t.Fatal(err)
	}
	b.call("POST", "/api/me/stars/redeem", map[string]string{"kind": "discount"}, 200, &st)
	if st.Balance != 30 || st.DiscountsReady != 1 {
		t.Fatalf("after buying a discount: %+v", st)
	}

	var bill string
	var amount int64
	if err := db.QueryRow(`SELECT id::text, amount_cents FROM invoices WHERE direction = 'payable' AND description = 'Studio rent'`).Scan(&bill, &amount); err != nil {
		t.Fatal(err)
	}
	var offered struct {
		StarsNow int64 `json:"stars_now"`
	}
	b.call("GET", "/api/invoices/"+bill, nil, 200, &offered)
	var res struct {
		Discount int64 `json:"discount_cents"`
		Stars    int64 `json:"stars_earned"`
		Invoice  struct {
			Status string `json:"status"`
		} `json:"invoice"`
	}
	b.call("POST", "/api/invoices/"+bill+"/pay-bill", nil, 200, &res)
	// The stars count the whole bill, the discounted part too: the cash alone would give fewer.
	if res.Stars != offered.StarsNow || res.Stars != amount*50/100000 {
		t.Errorf("a discounted bill earned %d stars, it offered %d and %d is its worth", res.Stars, offered.StarsNow, amount*50/100000)
	}
	if want := min(amount*5/100, int64(5000)); res.Discount != want || res.Discount != 5000 || res.Invoice.Status != "paid" {
		t.Fatalf("the discounted bill: %+v (amount %d)", res, amount)
	}
	var cash, discount int64
	if err := db.QueryRow(`SELECT coalesce(sum(amount_cents) FILTER (WHERE basis = 'paid_out'), 0), coalesce(sum(amount_cents) FILTER (WHERE basis = 'star_discount'), 0)
		FROM payments WHERE invoice_id = $1`, bill).Scan(&cash, &discount); err != nil {
		t.Fatal(err)
	}
	if cash+discount != amount || discount != res.Discount {
		t.Errorf("payments: cash %d + discount %d != %d", cash, discount, amount)
	}
	b.call("GET", "/api/me/stars", nil, 200, &st)
	if st.DiscountsReady != 0 {
		t.Errorf("the discount should be used up: %+v", st)
	}

	// What is left, 30 plus what paying earned, is now over 100: the marketplace takes all of it.
	b.call("GET", "/api/me/stars", nil, 200, &st)
	left := st.Balance
	if left < 100 {
		t.Fatalf("expected more than 100 stars after paying, got %d", left)
	}
	b.call("POST", "/api/me/stars/redeem", map[string]string{"kind": "transfer"}, 200, &st)
	if st.Balance != 0 {
		t.Errorf("a transfer should move all %d stars, %d left", left, st.Balance)
	}
	if code := errCode(t, b, "POST", "/api/me/stars/redeem", map[string]string{"kind": "transfer"}, 409); code != "not_enough_stars" {
		t.Errorf("transferring again with nothing left: %q", code)
	}
}

// An invoice earns at most 90 stars in total: what an earlier payment on it already earned counts.
func TestStarsCapIsSharedAcrossAnInvoice(t *testing.T) {
	b, _, db := newDevServer(t)
	var bill, user, other string
	if err := db.QueryRow(`SELECT id::text FROM invoices WHERE direction = 'payable' AND description = 'Studio rent'`).Scan(&bill); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT id::text FROM users ORDER BY created_at LIMIT 1`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT id::text FROM payments LIMIT 1`).Scan(&other); err != nil {
		t.Fatal(err)
	}
	// 70 stars already earned on this bill (by an earlier part-payment), so only 20 are left to earn.
	if _, err := db.Exec(`INSERT INTO star_ledger (user_id, kind, stars, payment_id, invoice_id) VALUES ($1, 'earned', 70, $2, $3)`, user, other, bill); err != nil {
		t.Fatal(err)
	}
	var res struct {
		Stars int64 `json:"stars_earned"`
	}
	b.call("POST", "/api/invoices/"+bill+"/pay-bill", nil, 200, &res)
	if res.Stars != 20 {
		t.Fatalf("the bill had 20 stars left under its cap, paying earned %d", res.Stars)
	}
	var total int64
	if err := db.QueryRow(`SELECT sum(stars) FROM star_ledger WHERE invoice_id = $1 AND kind = 'earned'`, bill).Scan(&total); err != nil {
		t.Fatal(err)
	}
	if total != 90 {
		t.Errorf("stars earned on the bill in total: %d, want 90", total)
	}
}
