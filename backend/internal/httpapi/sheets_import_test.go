package httpapi_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/RostKostia/SKA/backend/internal/ai"
	"github.com/RostKostia/SKA/backend/internal/app"
	"github.com/RostKostia/SKA/backend/internal/google"
	"github.com/RostKostia/SKA/backend/internal/httpapi"
	"github.com/RostKostia/SKA/backend/internal/jinius"
	"github.com/RostKostia/SKA/backend/internal/sealed"
	"github.com/RostKostia/SKA/backend/internal/sheets"
	"github.com/RostKostia/SKA/backend/internal/sheets/sheetstest"
)

type importReply struct {
	URL            string `json:"url"`
	Token          string `json:"preview_token"`
	Ready          bool   `json:"ready"`
	Applied        bool   `json:"applied"`
	ResultsWritten bool   `json:"results_written"`
	Tabs           []struct {
		Tab                                  string
		Missing                              bool
		Add, Update, Unchanged, Skip, Errors int
	} `json:"tabs"`
	Rows []struct {
		Tab, Action, Message string
		Row                  int
	} `json:"rows"`
}

func (r importReply) action(tab string, row int) string {
	for _, x := range r.Rows {
		if x.Tab == tab && x.Row == row {
			return x.Action + ": " + x.Message
		}
	}
	return "(none)"
}

// TestSheetsImport walks the import from Google Sheets: the template, a preview with errors, a
// clean preview, apply, and the guards around it (changed sheet, a second apply, a deleted
// tab, a trashed spreadsheet), against a fake Google.
func TestSheetsImport(t *testing.T) {
	dsn := os.Getenv("KERDOS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set KERDOS_TEST_DATABASE_URL to a migrated database this test may reset")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `TRUNCATE users, invites, oauth_states, login_codes, sessions, google_tokens, sheet_exports, sheet_imports CASCADE`); err != nil {
		t.Fatal(err)
	}
	fs := sheetstest.New()
	ssrv := httptest.NewServer(fs)
	defer ssrv.Close()
	tokens := &fakeDriveTokens{sheets: fs, refreshOK: map[string]bool{}}
	tsrv := httptest.NewServer(tokens)
	defer tsrv.Close()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	box, _ := sealed.New(base64.StdEncoding.EncodeToString(key))
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	a := &app.App{DB: db, Log: quiet, Parser: ai.Rules{}, Deliverer: jinius.Mock{PublicURL: "http://front"}, Mailer: &captureMailer{},
		PublicURL: "http://front", Demo: true, SeedFile: "../../../db/seed/sample.sql", FeeBP: 150,
		Google:   &google.Client{ClientID: "test-client", ClientSecret: "s", RedirectURI: "http://api/cb", AuthURL: "http://google.test/auth", TokenURL: tsrv.URL},
		TokenBox: box, Sheets: &sheets.Client{SheetsURL: ssrv.URL, DriveURL: ssrv.URL}}
	srv := httptest.NewServer((&httpapi.Server{App: a, Log: quiet, AuthMode: "accounts", PublicURL: "http://front"}).Handler())
	defer srv.Close()
	a.ReturnOrigins = []string{"http://front", srv.URL}
	if err := a.ResetDemo(ctx); err != nil {
		t.Fatal(err)
	}
	var ownerID string
	if err := db.QueryRowContext(ctx, `SELECT id::text FROM users WHERE role = 'admin'`).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	session := func(id string) *browser {
		tok, err := a.NewSession(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return &browser{t: t, base: srv.URL, token: tok, http: &http.Client{}}
	}
	owner := session(ownerID)
	var memberID string
	_ = db.QueryRowContext(ctx, `INSERT INTO users (email, name, role, password_hash) VALUES ('nikos@example.com', 'Nikos', 'user', 'x') RETURNING id::text`).Scan(&memberID)
	member := session(memberID)

	if code := errCode(t, member, "POST", "/api/imports/sheets/template", nil, 403); code != "owner_only" {
		t.Errorf("member: %s", code)
	}
	if code := errCode(t, owner, "POST", "/api/imports/sheets/template", nil, 409); code != "google_drive_not_connected" {
		t.Errorf("template before connecting Drive: %s", code)
	}
	googleSignIn(t, srv.URL, func() string {
		var out struct {
			URL string `json:"url"`
		}
		owner.call("POST", "/api/exports/sheets/connect", map[string]string{"return_to": "http://front/account"}, 200, &out)
		return out.URL
	}, "drive-ok")
	if code := errCode(t, owner, "POST", "/api/imports/sheets/preview", nil, 409); code != "no_import_sheet" {
		t.Errorf("preview before the template: %s", code)
	}

	// ---- The template.
	var tpl struct {
		URL     string `json:"url"`
		Created bool   `json:"created"`
	}
	owner.call("POST", "/api/imports/sheets/template", nil, 200, &tpl)
	if !tpl.Created || tpl.URL == "" {
		t.Fatalf("template: %+v", tpl)
	}
	id := strings.TrimSuffix(strings.TrimPrefix(tpl.URL, "https://docs.google.com/spreadsheets/d/"), "/edit")
	doc := fs.Doc(id)
	if strings.Join(doc.Titles(), "|") != "How to import|Clients & suppliers|Payments|Cash flows" {
		t.Fatalf("template tabs: %v", doc.Titles())
	}
	if doc.Tab("Payments").Value(0, 0) != "Invoice" || doc.Tab("Payments").Column("Kerdos result") < 0 || doc.Tab("Payments").Frozen != 1 ||
		len(doc.Tab("Payments").Locks) != 1 || doc.Tab("Payments").Locks[0] != sheets.HeaderNote || doc.Tab("How to import").Locks[0] != sheets.LockNote {
		t.Errorf("template layout: %v %v", doc.Tab("Payments").Table(), doc.Tab("Payments").Locks)
	}
	var again struct {
		URL     string `json:"url"`
		Created bool   `json:"created"`
	}
	owner.call("POST", "/api/imports/sheets/template", nil, 200, &again)
	if again.Created || again.URL != tpl.URL {
		t.Errorf("second template call: %+v", again)
	}

	// ---- The owner types data, with mistakes.
	var today time.Time
	_ = db.QueryRowContext(ctx, `SELECT kerdos_today()`).Scan(&today)
	serial := func(days int) float64 {
		return float64(today.AddDate(0, 0, days).Sub(time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)) / (24 * time.Hour))
	}
	clients, payments, cash := "Clients & suppliers", "Payments", "Cash flows"
	fs.Type(id, clients, 1, "Μαρία Σάββα", "maria@example.com", 99123456.0, "CY10203040X", "Maria, Μαρία", "el")
	fs.Type(id, clients, 2, "elena's bakery", "", "+357 22 000000", "", "Elena, Elena B.", "")
	fs.Type(id, clients, 3, "", "not-an-email")
	fs.Type(id, clients, 4, "Andreas Electric", "andreas@example.com")
	fs.Type(id, payments, 1, "KRD-2026-0004", "", serial(-1), 100.0, "cash", "R1")
	fs.Type(id, payments, 2, "KRD-2026-0004", "", serial(0), "€380.00")
	fs.Type(id, payments, 3, "NOPE-1", "", serial(0), 10.0)
	fs.Type(id, payments, 4, "KRD-2026-0001", "", serial(0), 10.0)
	fs.Type(id, payments, 5, "RENT-2026-12", "Studio Landlord", "28/11/2000", "1,500.00", "bank transfer") // before the bill: error
	fs.Type(id, payments, 6, "KRD-2026-0005", "", serial(3), 10.0)
	fs.Type(id, cash, 1, "Salaries", "out", 2000.0, serial(5), "monthly")
	fs.Type(id, cash, 2, "salaries", "out", 2000.0, serial(5), "monthly")
	fs.Type(id, cash, 3, "Old thing", "in", 50.0, serial(-3))

	var pv importReply
	owner.call("POST", "/api/imports/sheets/preview", nil, 200, &pv)
	if pv.Ready || pv.Token != "" || !pv.ResultsWritten {
		t.Errorf("preview with errors: ready %v token %q written %v", pv.Ready, pv.Token, pv.ResultsWritten)
	}
	for _, c := range []struct {
		tab  string
		row  int
		want string
	}{
		{clients, 2, "add"}, {clients, 3, "update: phone, other names"}, {clients, 4, "error: Name is missing; Email"}, {clients, 5, "unchanged"},
		{payments, 2, "add: €100"}, {payments, 3, "error: More than the €280"}, {payments, 4, "error: No invoice NOPE-1"},
		{payments, 5, "error: KRD-2026-0001 is already paid"}, {payments, 6, "error: Date is before RENT-2026-12 was issued"}, {payments, 7, "error: Date is after today"},
		{cash, 2, "add"}, {cash, 3, "skip: same as row 2"}, {cash, 4, "error: Next date is in the past"},
	} {
		if got := pv.action(c.tab, c.row); !strings.HasPrefix(got, c.want) {
			t.Errorf("preview %s row %d: %q, want %q…", c.tab, c.row, got, c.want)
		}
	}
	doc = fs.Doc(id)
	res := doc.Tab(payments).Column("Kerdos result")
	if got := doc.Tab(payments).Value(3, res); !strings.HasPrefix(got, "Error: No invoice NOPE-1") {
		t.Errorf("result cell: %q", got)
	}
	if got := doc.Tab(payments).Value(1, res); got != "Will add" {
		t.Errorf("result cell: %q", got)
	}

	// ---- Fix the errors, preview again, and import.
	fs.Type(id, clients, 3, "", "")
	for _, r := range []int{2, 3, 4, 6} {
		fs.Type(id, payments, r, "", "", "", "", "", "")
	}
	fs.Type(id, payments, 5, "RENT-2026-12", "Studio Landlord", today.Format("02/01/2006"), "1,500.00", "bank transfer")
	fs.Type(id, cash, 3, "", "", "", "")
	owner.call("POST", "/api/imports/sheets/preview", nil, 200, &pv)
	if !pv.Ready || pv.Token == "" {
		t.Fatalf("clean preview: %+v", pv)
	}
	if code := errCode(t, owner, "POST", "/api/imports/sheets/apply", map[string]string{"preview_token": ""}, 400); code != "no_preview_token" {
		t.Errorf("apply without a token: %s", code)
	}
	if code := errCode(t, owner, "POST", "/api/imports/sheets/apply", map[string]string{"preview_token": "made-up"}, 409); code != "import_changed" {
		t.Errorf("apply with a wrong token: %s", code)
	}
	fs.Type(id, payments, 1, "KRD-2026-0004", "", serial(-1), 200.0, "cash", "R1") // edited after the preview
	if code := errCode(t, owner, "POST", "/api/imports/sheets/apply", map[string]string{"preview_token": pv.Token}, 409); code != "import_changed" {
		t.Errorf("apply after the sheet changed: %s", code)
	}
	owner.call("POST", "/api/imports/sheets/preview", nil, 200, &pv)

	var messagesBefore int
	_ = db.QueryRowContext(ctx, `SELECT count(*) FROM outbound_messages`).Scan(&messagesBefore)
	var ap importReply
	owner.call("POST", "/api/imports/sheets/apply", map[string]string{"preview_token": pv.Token}, 200, &ap)
	if !ap.Applied || !ap.ResultsWritten {
		t.Fatalf("apply: %+v", ap)
	}
	var lang, phone, aliases string
	if err := db.QueryRowContext(ctx, `SELECT language, phone, array_to_string(aliases, '|') FROM counterparties WHERE name = 'Μαρία Σάββα'`).Scan(&lang, &phone, &aliases); err != nil ||
		lang != "el" || phone != "99123456" || aliases != "Maria|Μαρία" {
		t.Errorf("new client: %q %q %q %v", lang, phone, aliases, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT phone, array_to_string(aliases, '|') FROM counterparties WHERE name = 'Elena''s Bakery'`).Scan(&phone, &aliases); err != nil ||
		phone != "+357 22 000000" || aliases != "Elena|Elena's Bakery|Elena B." {
		t.Errorf("updated client: %q %q %v", phone, aliases, err)
	}
	var paid int64
	var rentStatus string
	_ = db.QueryRowContext(ctx, `SELECT coalesce(sum(p.amount_cents), 0) FROM payments p JOIN invoices i ON i.id = p.invoice_id
		WHERE i.number = 'KRD-2026-0004' AND p.method = 'cash' AND p.external_id = 'R1'`).Scan(&paid)
	_ = db.QueryRowContext(ctx, `SELECT status FROM invoices WHERE number = 'RENT-2026-12'`).Scan(&rentStatus)
	if paid != 20000 || rentStatus != "paid" {
		t.Errorf("payments: %d cents on KRD-2026-0004, rent %s", paid, rentStatus)
	}
	var flows int
	_ = db.QueryRowContext(ctx, `SELECT count(*) FROM cashflows WHERE label = 'Salaries' AND source = 'import' AND recurrence = 'monthly'`).Scan(&flows)
	if flows != 1 {
		t.Errorf("imported cash flows: %d", flows)
	}
	var messagesAfter int
	_ = db.QueryRowContext(ctx, `SELECT count(*) FROM outbound_messages`).Scan(&messagesAfter)
	if messagesAfter != messagesBefore {
		t.Errorf("the import queued %d emails", messagesAfter-messagesBefore)
	}
	if got := fs.Doc(id).Tab(payments).Value(1, res); !strings.HasPrefix(got, "Added ") {
		t.Errorf("result after apply: %q", got)
	}

	// ---- Applying twice does nothing; previewing again finds nothing to do.
	if code := errCode(t, owner, "POST", "/api/imports/sheets/apply", map[string]string{"preview_token": pv.Token}, 409); code != "import_changed" {
		t.Errorf("second apply: %s", code)
	}
	owner.call("POST", "/api/imports/sheets/preview", nil, 200, &pv)
	if pv.Ready || pv.action(payments, 2) != "skip: already in Kerdos" || pv.action(clients, 2) != "unchanged: " || pv.action(cash, 2) != "skip: already in Kerdos" {
		t.Errorf("preview after import: %+v", pv.Rows)
	}

	// ---- A deleted tab comes back; data in the others stays.
	fs.DeleteTab(id, cash)
	owner.call("POST", "/api/imports/sheets/preview", nil, 200, &pv)
	for _, s := range pv.Tabs {
		if s.Tab == cash && !s.Missing {
			t.Errorf("deleted tab not reported missing: %+v", s)
		}
	}
	owner.call("POST", "/api/imports/sheets/template", nil, 200, &again)
	doc = fs.Doc(id)
	if again.Created || doc.Tab(cash) == nil || doc.Tab(clients).Value(1, 0) != "Μαρία Σάββα" {
		t.Errorf("template after deleting a tab: %+v %v", again, doc.Titles())
	}

	// ---- The spreadsheet went to the trash.
	fs.Trash(id)
	if code := errCode(t, owner, "POST", "/api/imports/sheets/preview", nil, 409); code != "no_import_sheet" {
		t.Errorf("preview of a trashed spreadsheet: %s", code)
	}
	owner.call("POST", "/api/imports/sheets/template", nil, 200, &again)
	if !again.Created || again.URL == tpl.URL {
		t.Errorf("template after trashing: %+v", again)
	}
	var st app.ImportStatus
	owner.call("GET", "/api/imports/sheets", nil, 200, &st)
	if !st.Connected || st.TemplateURL != again.URL || st.LastImportedAt == nil {
		t.Errorf("status: %+v", st)
	}
}

// TestCSVImport imports from CSV files, without Google: kinds recognised by their header,
// semicolons, errors, preview then apply, and a second apply that does nothing.
func TestCSVImport(t *testing.T) {
	dsn := os.Getenv("KERDOS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set KERDOS_TEST_DATABASE_URL to a migrated database this test may reset")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `TRUNCATE users, invites, oauth_states, login_codes, sessions, google_tokens, sheet_exports, sheet_imports CASCADE`); err != nil {
		t.Fatal(err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	a := &app.App{DB: db, Log: quiet, Parser: ai.Rules{}, Deliverer: jinius.Mock{PublicURL: "http://front"}, Mailer: &captureMailer{},
		PublicURL: "http://front", Demo: true, SeedFile: "../../../db/seed/sample.sql", FeeBP: 150}
	srv := httptest.NewServer((&httpapi.Server{App: a, Log: quiet, AuthMode: "accounts", PublicURL: "http://front"}).Handler())
	defer srv.Close()
	if err := a.ResetDemo(ctx); err != nil {
		t.Fatal(err)
	}
	var ownerID, memberID string
	_ = db.QueryRowContext(ctx, `SELECT id::text FROM users WHERE role = 'admin'`).Scan(&ownerID)
	_ = db.QueryRowContext(ctx, `INSERT INTO users (email, name, role, password_hash) VALUES ('nikos@example.com', 'Nikos', 'user', 'x') RETURNING id::text`).Scan(&memberID)
	session := func(id string) *browser {
		tok, err := a.NewSession(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return &browser{t: t, base: srv.URL, token: tok, http: &http.Client{}}
	}
	owner, member := session(ownerID), session(memberID)
	var today time.Time
	_ = db.QueryRowContext(ctx, `SELECT kerdos_today()`).Scan(&today)
	day := func(d int) string { return today.AddDate(0, 0, d).Format("02/01/2006") }

	if code := errCode(t, member, "POST", "/api/imports/csv/preview", map[string]string{"content": "Name\nX\n"}, 403); code != "owner_only" {
		t.Errorf("member: %s", code)
	}
	for content, want := range map[string]string{"": "csv_empty", "Colour,Size\nred,9\n": "csv_unknown", "Name\x00\n": "csv_not_text"} {
		if code := errCode(t, owner, "POST", "/api/imports/csv/preview", map[string]string{"content": content}, 400); code != want {
			t.Errorf("preview %q: %s, want %s", content, code, want)
		}
	}

	// Payments with mistakes, separated by semicolons the way Excel saves in Cyprus, with a BOM.
	bad := "\ufeffInvoice;Client or supplier;Date;Amount;Method;Reference\n" +
		"KRD-2026-0004;;" + day(0) + ";999,00;bank transfer;\n" +
		"NOPE-123;;" + day(0) + ";10;cash;\n" +
		"KRD-2026-0005;;" + day(3) + ";10;card;\n"
	var pv importReply
	owner.call("POST", "/api/imports/csv/preview", map[string]string{"content": bad}, 200, &pv)
	if pv.Ready || pv.Token != "" || len(pv.Tabs) != 1 || pv.Tabs[0].Tab != "Payments" || pv.Tabs[0].Errors != 3 {
		t.Errorf("bad payments preview: %+v", pv)
	}
	if got := pv.action("Payments", 3); !strings.HasPrefix(got, "error: No invoice NOPE-123") {
		t.Errorf("row 3: %q", got)
	}

	// A good file: preview, apply, and a second apply that changes nothing.
	good := "Invoice,Client or supplier,Date,Amount,Method,Reference\n" +
		"KRD-2026-0004,," + day(-1) + ",200.00,bank transfer,BOC-TRX-1\n" +
		"INS-88213,Cyprus Insurance," + day(-1) + ",\"600.00\",bank transfer,BOC-TRX-2\n"
	owner.call("POST", "/api/imports/csv/preview", map[string]string{"content": good}, 200, &pv)
	if !pv.Ready || pv.Token == "" || pv.Tabs[0].Add != 2 {
		t.Fatalf("good preview: %+v", pv)
	}
	edited := strings.Replace(good, "200.00", "250.00", 1)
	if code := errCode(t, owner, "POST", "/api/imports/csv/apply", map[string]string{"content": edited, "preview_token": pv.Token}, 409); code != "import_changed" {
		t.Errorf("apply of a different file: %s", code)
	}
	var ap importReply
	owner.call("POST", "/api/imports/csv/apply", map[string]string{"content": good, "preview_token": pv.Token}, 200, &ap)
	if !ap.Applied || ap.Tabs[0].Add != 2 {
		t.Fatalf("apply: %+v", ap)
	}
	var insStatus string
	var paid int64
	_ = db.QueryRowContext(ctx, `SELECT status FROM invoices WHERE number = 'INS-88213'`).Scan(&insStatus)
	_ = db.QueryRowContext(ctx, `SELECT coalesce(sum(p.amount_cents), 0) FROM payments p JOIN invoices i ON i.id = p.invoice_id WHERE i.number = 'KRD-2026-0004'`).Scan(&paid)
	if insStatus != "paid" || paid != 20000 {
		t.Errorf("after apply: insurance %s, %d cents on KRD-2026-0004", insStatus, paid)
	}
	if code := errCode(t, owner, "POST", "/api/imports/csv/apply", map[string]string{"content": good, "preview_token": pv.Token}, 409); code != "import_changed" {
		t.Errorf("second apply: %s", code)
	}

	// Clients and cash flows are recognised by their columns too.
	owner.call("POST", "/api/imports/csv/preview", map[string]string{"content": "Name,Email,Phone\nΜαρία Σάββα,maria@example.com,99123456\n"}, 200, &pv)
	if len(pv.Tabs) != 1 || pv.Tabs[0].Tab != "Clients & suppliers" || pv.Tabs[0].Add != 1 {
		t.Errorf("clients preview: %+v", pv)
	}
	owner.call("POST", "/api/imports/csv/preview", map[string]string{"content": "Label,In or out,Amount,Next date,Repeats\nSalaries,out,2400," + day(5) + ",monthly\n"}, 200, &pv)
	if len(pv.Tabs) != 1 || pv.Tabs[0].Tab != "Cash flows" || pv.Tabs[0].Add != 1 {
		t.Errorf("cash flows preview: %+v", pv)
	}

	// Templates: the header row only.
	req, _ := http.NewRequest("GET", srv.URL+"/api/imports/csv/template?kind=payments", nil)
	req.Header.Set("Authorization", "Bearer "+owner.token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || string(body) != "\ufeffInvoice,Client or supplier,Date,Amount,Method,Reference\n" ||
		!strings.Contains(res.Header.Get("Content-Disposition"), "kerdos-import-payments.csv") {
		t.Errorf("template: %d %q %q", res.StatusCode, body, res.Header.Get("Content-Disposition"))
	}
}
