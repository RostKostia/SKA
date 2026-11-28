package app

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/RostKostia/SKA/backend/internal/ai"
	"github.com/RostKostia/SKA/backend/internal/boc"
	"github.com/RostKostia/SKA/backend/internal/jinius"
)

// testApp is the app on a freshly reset demo database, with Jinius played by mock. It skips unless
// KERDOS_TEST_DATABASE_URL names a migrated database the test may reset.
func testApp(t *testing.T, mock jinius.Mock) (*App, *sql.DB) {
	t.Helper()
	dsn := os.Getenv("KERDOS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set KERDOS_TEST_DATABASE_URL to a migrated database this test may reset")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	a := &App{DB: db, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Parser: ai.Rules{}, Deliverer: mock,
		PublicURL: "http://front", Demo: true, SeedFile: "../../../db/seed/sample.sql", FeeBP: 150}
	if err := a.ResetDemo(context.Background()); err != nil {
		t.Fatal(err)
	}
	// A reset keeps accounts, and with them each user's reminder settings: start every test without any.
	if _, err := db.Exec(`TRUNCATE user_reminder_settings, user_reminder_templates`); err != nil {
		t.Fatal(err)
	}
	return a, db
}

type openInvoice struct{ id, token, external string }

// firstOpen is an unpaid receivable of the demo.
func firstOpen(t *testing.T, db *sql.DB) openInvoice {
	t.Helper()
	var o openInvoice
	err := db.QueryRow(`SELECT id::text, pay_token, external_id FROM invoice_overview
		WHERE direction = 'receivable' AND status = 'sent' AND outstanding_cents > 0 ORDER BY due_date DESC LIMIT 1`).Scan(&o.id, &o.token, &o.external)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func invoiceStatus(t *testing.T, db *sql.DB, id string) string {
	t.Helper()
	var s string
	if err := db.QueryRow(`SELECT status FROM invoices WHERE id = $1`, id).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// newPayments are the payments recorded after the demo seed, as "basis,basis".
func newPayments(t *testing.T, db *sql.DB, invoice string) string {
	t.Helper()
	var s string
	err := db.QueryRow(`SELECT coalesce(string_agg(basis, ','), '') FROM payments WHERE invoice_id = $1 AND basis <> 'demo_seed'`, invoice).Scan(&s)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func errCode(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func TestOneBankPaymentCompletedByJiniusMarksPaid(t *testing.T) {
	a, db := testApp(t, jinius.Mock{})
	inv := firstOpen(t, db)
	if _, err := a.Pay(context.Background(), inv.token); err != nil {
		t.Fatal(err)
	}
	if got := invoiceStatus(t, db, inv.id); got != "paid" {
		t.Errorf("status = %s, want paid", got)
	}
	if got := newPayments(t, db, inv.id); got != basisOneBank {
		t.Errorf("payments = %q, want %q", got, basisOneBank)
	}
	var ext string
	_ = db.QueryRow(`SELECT external_id FROM payments WHERE invoice_id = $1 AND basis = $2`, inv.id, basisOneBank).Scan(&ext)
	if ext != "mock-pay-"+inv.external {
		t.Errorf("the payment does not carry Jinius's payment id: %q", ext)
	}
}

func TestPendingOneBankPaymentChangesNothingUntilJiniusCompletesIt(t *testing.T) {
	a, db := testApp(t, jinius.Mock{Outcome: jinius.PaymentPending, Settled: jinius.PaymentPending})
	ctx := context.Background()
	inv := firstOpen(t, db)
	p, err := a.Pay(ctx, inv.token)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Processing || p.CanPay {
		t.Errorf("pay page while pending: processing=%v can_pay=%v", p.Processing, p.CanPay)
	}
	if invoiceStatus(t, db, inv.id) != "sent" || newPayments(t, db, inv.id) != "" {
		t.Fatal("a pending payment must not pay the invoice")
	}
	if _, err := a.Pay(ctx, inv.token); errCode(err) != "payment_processing" {
		t.Errorf("paying twice while pending: %v", err)
	}
	// Jinius still says pending: nothing happens.
	if n, err := a.SettlePendingPayments(ctx); err != nil || n != 0 {
		t.Fatalf("settle while pending: %d, %v", n, err)
	}
	// Jinius now says completed.
	a.Deliverer = jinius.Mock{Outcome: jinius.PaymentPending, Settled: jinius.PaymentCompleted}
	if n, err := a.SettlePendingPayments(ctx); err != nil || n != 1 {
		t.Fatalf("settle after completion: %d, %v", n, err)
	}
	if invoiceStatus(t, db, inv.id) != "paid" || newPayments(t, db, inv.id) != basisOneBank {
		t.Errorf("after Jinius completed it: %s, %q", invoiceStatus(t, db, inv.id), newPayments(t, db, inv.id))
	}
}

func TestPendingOneBankPaymentThatJiniusRejectsStaysUnpaid(t *testing.T) {
	a, db := testApp(t, jinius.Mock{Outcome: jinius.PaymentPending, Settled: jinius.PaymentRejected})
	ctx := context.Background()
	inv := firstOpen(t, db)
	if _, err := a.Pay(ctx, inv.token); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SettlePendingPayments(ctx); err != nil {
		t.Fatal(err)
	}
	var status string
	_ = db.QueryRow(`SELECT status FROM payment_initiations WHERE invoice_id = $1`, inv.id).Scan(&status)
	if status != "failed" || invoiceStatus(t, db, inv.id) != "sent" || newPayments(t, db, inv.id) != "" {
		t.Errorf("rejected: initiation %s, invoice %s, payments %q", status, invoiceStatus(t, db, inv.id), newPayments(t, db, inv.id))
	}
}

func TestRejectedOneBankPaymentChangesNothing(t *testing.T) {
	a, db := testApp(t, jinius.Mock{Outcome: jinius.PaymentRejected})
	inv := firstOpen(t, db)
	if _, err := a.Pay(context.Background(), inv.token); errCode(err) != "payment_rejected" {
		t.Fatalf("rejected payment: %v", err)
	}
	if invoiceStatus(t, db, inv.id) != "sent" || newPayments(t, db, inv.id) != "" {
		t.Error("a rejected payment must not pay the invoice")
	}
}

func TestDeclaredPaymentNeedsTheIssuerToAccept(t *testing.T) {
	a, db := testApp(t, jinius.Mock{})
	ctx := context.Background()
	user := User{}
	if err := db.QueryRow(`SELECT id::text, email, name, role FROM users ORDER BY created_at LIMIT 1`).Scan(&user.ID, &user.Email, &user.Name, &user.Role); err != nil {
		t.Fatal(err)
	}
	inv := firstOpen(t, db)

	p, err := a.DeclarePayment(ctx, inv.token, "  Paid by bank transfer on Monday  ")
	if err != nil {
		t.Fatal(err)
	}
	if !p.Declared {
		t.Error("the pay page should say a declaration is waiting")
	}
	if invoiceStatus(t, db, inv.id) != "sent" || newPayments(t, db, inv.id) != "" {
		t.Fatal("a declaration alone must not pay the invoice")
	}
	if _, err := a.DeclarePayment(ctx, inv.token, ""); errCode(err) != "already_declared" {
		t.Errorf("declaring twice: %v", err)
	}
	list, err := a.ListPaymentDeclarations(ctx)
	if err != nil || len(list) != 1 || list[0].Note != "Paid by bank transfer on Monday" {
		t.Fatalf("pending declarations: %+v, %v", list, err)
	}

	// The issuer declines: the invoice stays unpaid, and the payer can try again.
	d, err := a.DecidePaymentDeclaration(ctx, user, list[0].ID, false)
	if err != nil || d.Status != "declined" {
		t.Fatalf("decline: %+v, %v", d, err)
	}
	if invoiceStatus(t, db, inv.id) != "sent" || newPayments(t, db, inv.id) != "" {
		t.Fatal("a declined payment must leave the invoice unpaid")
	}
	if _, err := a.DecidePaymentDeclaration(ctx, user, list[0].ID, true); errCode(err) != "not_pending" {
		t.Errorf("answering a declined declaration again: %v", err)
	}

	// Declared again, and this time the issuer accepts.
	if _, err := a.DeclarePayment(ctx, inv.token, ""); err != nil {
		t.Fatal(err)
	}
	list, _ = a.ListPaymentDeclarations(ctx)
	d, err = a.DecidePaymentDeclaration(ctx, user, list[0].ID, true)
	if err != nil || d.Status != "accepted" {
		t.Fatalf("accept: %+v, %v", d, err)
	}
	if invoiceStatus(t, db, inv.id) != "paid" || newPayments(t, db, inv.id) != basisDeclared {
		t.Errorf("after accepting: %s, %q", invoiceStatus(t, db, inv.id), newPayments(t, db, inv.id))
	}
}

func TestJiniusSyncPaysOnlyWhenJiniusSaysPaid(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		status, wantInvoice, wantPayments string
	}{
		{jinius.StatusApproved, "sent", ""},
		{jinius.StatusWaitingApproval, "sent", ""},
		{jinius.StatusPaid, "paid", basisSync},
		{jinius.StatusVoided, "cancelled", ""},
	} {
		t.Run(tc.status, func(t *testing.T) {
			a, db := testApp(t, jinius.Mock{Status: tc.status})
			inv := firstOpen(t, db)
			if _, err := a.SyncJiniusInvoices(ctx); err != nil {
				t.Fatal(err)
			}
			if got := invoiceStatus(t, db, inv.id); got != tc.wantInvoice {
				t.Errorf("invoice = %s, want %s", got, tc.wantInvoice)
			}
			if got := newPayments(t, db, inv.id); got != tc.wantPayments {
				t.Errorf("payments = %q, want %q", got, tc.wantPayments)
			}
		})
	}
}

func TestBankStatementOnlySuggestsAMatch(t *testing.T) {
	a, db := testApp(t, jinius.Mock{})
	ctx := context.Background()
	inv := firstOpen(t, db)
	var number string
	_ = db.QueryRow(`SELECT number FROM invoices WHERE id = $1`, inv.id).Scan(&number)
	var txID string
	if err := db.QueryRow(`INSERT INTO bank_transactions (bank_account_id, boc_transaction_id, booked_date, dc_ind, amount_cents, description)
		VALUES ((SELECT id FROM bank_accounts LIMIT 1), 'stmt-1', kerdos_today(), 'credit', 12000, $1) RETURNING id::text`, "Transfer "+number).Scan(&txID); err != nil {
		t.Fatal(err)
	}
	tx := boc.Transaction{ID: "stmt-1", DCInd: "credit", AmountCents: 12000, Description: "Transfer " + number, PostingDate: time.Now()}
	if ok, err := a.suggestPayment(ctx, txID, tx); err != nil || !ok {
		t.Fatalf("suggest: %v, %v", ok, err)
	}
	if ok, _ := a.suggestPayment(ctx, txID, tx); ok {
		t.Error("the same statement line must not be suggested twice")
	}
	list, err := a.ListPaymentSuggestions(ctx)
	if err != nil || len(list) != 1 || list[0].InvoiceNumber != number {
		t.Fatalf("suggestions: %+v, %v", list, err)
	}
	if invoiceStatus(t, db, inv.id) != "sent" || newPayments(t, db, inv.id) != "" {
		t.Error("a bank statement line must never pay an invoice")
	}
}

func TestDatabaseRefusesPaymentsNobodyConfirmed(t *testing.T) {
	_, db := testApp(t, jinius.Mock{})
	inv := firstOpen(t, db)
	for name, stmt := range map[string]string{
		"cash":                "INSERT INTO payments (invoice_id, amount_cents, method, basis, external_id) VALUES ($1, 100, 'cash', 'jinius_onebank', 'x')",
		"other":               "INSERT INTO payments (invoice_id, amount_cents, method, basis, external_id) VALUES ($1, 100, 'other', 'jinius_onebank', 'x')",
		"demo seed outside it": "INSERT INTO payments (invoice_id, amount_cents, method, basis, provider) VALUES ($1, 100, 'bank_transfer', 'demo_seed', 'mock')",
		"onebank without a Jinius reference": "INSERT INTO payments (invoice_id, amount_cents, method, basis, provider) VALUES ($1, 100, 'pay_by_bank', 'jinius_onebank', 'mock')",
		"declared without acceptance":        "INSERT INTO payments (invoice_id, amount_cents, method, basis) VALUES ($1, 100, 'declared', 'declared_and_accepted')",
		"no basis":                           "INSERT INTO payments (invoice_id, amount_cents, method) VALUES ($1, 100, 'pay_by_bank')",
		"paid by hand":                       "UPDATE invoices SET status = 'paid', paid_at = now() WHERE id = $1",
	} {
		if _, err := db.Exec(stmt, inv.id); err == nil {
			t.Errorf("%s: the database accepted it", name)
		}
	}
	// A recorded payment cannot be rewritten either.
	a, db2 := testApp(t, jinius.Mock{})
	inv = firstOpen(t, db2)
	if _, err := a.Pay(context.Background(), inv.token); err != nil {
		t.Fatal(err)
	}
	if _, err := db2.Exec(`UPDATE payments SET amount_cents = amount_cents + 1 WHERE invoice_id = $1 AND basis = 'jinius_onebank'`, inv.id); err == nil {
		t.Error("a recorded payment was changed")
	}
	if _, err := db2.Exec(`UPDATE payments SET basis = 'demo_seed' WHERE invoice_id = $1 AND basis = 'jinius_onebank'`, inv.id); err == nil {
		t.Error("a payment's basis was rewritten")
	}
}
