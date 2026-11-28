package httpapi_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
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

// fakeDriveTokens is Google's token endpoint for Drive access: codes give tokens (with or
// without the Drive scope), refresh tokens give new access tokens until revoked.
type fakeDriveTokens struct {
	mu        sync.Mutex
	sheets    *sheetstest.Fake
	refreshOK map[string]bool
	refreshes int
	n         int
}

func (f *fakeDriveTokens) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	f.mu.Lock()
	defer f.mu.Unlock()
	fail := func() {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`))
	}
	f.n++
	access := fmt.Sprintf("access-%d", f.n)
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		scope := "openid https://www.googleapis.com/auth/userinfo.email " + google.DriveFileScope
		switch r.PostForm.Get("code") {
		case "drive-ok":
		case "drive-no-scope":
			scope = "openid https://www.googleapis.com/auth/userinfo.email"
		default:
			fail()
			return
		}
		if r.PostForm.Get("code_verifier") == "" {
			fail()
			return
		}
		f.refreshOK["refresh-1"] = true
		f.sheets.Allow(access)
		claims, _ := json.Marshal(map[string]any{"iss": "https://accounts.google.com", "aud": "test-client", "sub": "g-owner",
			"email": "anna.books@gmail.com", "email_verified": true, "exp": time.Now().Add(time.Hour).Unix()})
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": access, "refresh_token": "refresh-1", "expires_in": 3599,
			"scope": scope, "id_token": "e30." + base64.RawURLEncoding.EncodeToString(claims) + ".sig"})
	case "refresh_token":
		if !f.refreshOK[r.PostForm.Get("refresh_token")] {
			fail()
			return
		}
		f.refreshes++
		f.sheets.Allow(access)
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": access, "expires_in": 3599, "scope": google.DriveFileScope})
	default:
		fail()
	}
}

func (f *fakeDriveTokens) refreshCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.refreshes
}

type exportReply struct {
	SpreadsheetID string `json:"spreadsheet_id"`
	URL           string `json:"url"`
	Created       bool   `json:"created"`
	GoogleEmail   string `json:"google_email"`
	AsOf          string `json:"as_of"`
	Tabs          []struct {
		Title string `json:"title"`
		Rows  int    `json:"rows"`
	} `json:"tabs"`
}

var kerdosTabs = []string{"About", "VAT by quarter", "Sales", "Purchases", "Payments", "Clients & suppliers", "Bank accounts",
	"Bank transactions", "Forecast", "Cash flows", "Financing"}

// TestSheetsExport walks connecting Google Drive and exporting the books, against a fake Google
// (token endpoint, Sheets and Drive), with KERDOS_AUTH=accounts.
func TestSheetsExport(t *testing.T) {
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
	if _, err := db.ExecContext(ctx, `TRUNCATE users, invites, oauth_states, login_codes, sessions, google_tokens, sheet_exports CASCADE`); err != nil {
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
	box, err := sealed.New(base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatal(err)
	}

	var logOut io.Writer = io.Discard
	if os.Getenv("KERDOS_TEST_LOG") != "" {
		logOut = os.Stderr
	}
	quiet := slog.New(slog.NewTextHandler(logOut, nil))
	a := &app.App{DB: db, Log: quiet, Parser: ai.Rules{}, Deliverer: jinius.Mock{PublicURL: "http://front"}, Mailer: &captureMailer{},
		PublicURL: "http://front", Demo: true, SeedFile: "../../../db/seed/sample.sql", FeeBP: 150,
		Google:   &google.Client{ClientID: "test-client", ClientSecret: "s", RedirectURI: "http://api/cb", AuthURL: "http://google.test/auth", TokenURL: tsrv.URL},
		TokenBox: box,
		Sheets:   &sheets.Client{SheetsURL: ssrv.URL, DriveURL: ssrv.URL}}
	srv := httptest.NewServer((&httpapi.Server{App: a, Log: quiet, AuthMode: "accounts", PublicURL: "http://front"}).Handler())
	defer srv.Close()
	a.ReturnOrigins = []string{"http://front", srv.URL}
	if err := a.ResetDemo(ctx); err != nil {
		t.Fatal(err)
	}

	// The seed's owner, signed in directly; and a team member.
	var ownerID, ownerEmail string
	if err := db.QueryRowContext(ctx, `SELECT id::text, email FROM users WHERE role = 'admin'`).Scan(&ownerID, &ownerEmail); err != nil {
		t.Fatal(err)
	}
	session := func(userID string) *browser {
		tok, err := a.NewSession(ctx, userID)
		if err != nil {
			t.Fatal(err)
		}
		return &browser{t: t, base: srv.URL, token: tok, http: &http.Client{}}
	}
	owner := session(ownerID)
	var memberID string
	if err := db.QueryRowContext(ctx, `INSERT INTO users (email, name, role, password_hash) VALUES ('nikos@example.com', 'Nikos', 'user', 'x')
		RETURNING id::text`).Scan(&memberID); err != nil {
		t.Fatal(err)
	}
	member := session(memberID)

	// ---- Owner only.
	if code := errCode(t, member, "POST", "/api/exports/sheets", nil, 403); code != "owner_only" {
		t.Errorf("member export: %s", code)
	}
	if code := errCode(t, member, "POST", "/api/exports/sheets/connect", map[string]string{"return_to": "http://front/settings"}, 403); code != "owner_only" {
		t.Errorf("member connect: %s", code)
	}

	// ---- Not set up on the server.
	a.TokenBox = nil
	var st app.SheetsStatus
	owner.call("GET", "/api/exports/sheets", nil, 200, &st)
	if st.Available || !strings.Contains(st.Problem, "KERDOS_TOKEN_KEY") {
		t.Errorf("status without a token key: %+v", st)
	}
	if code := errCode(t, owner, "POST", "/api/exports/sheets", nil, 409); code != "sheets_off" {
		t.Errorf("export without a token key: %s", code)
	}
	a.TokenBox = box

	// ---- Not connected yet.
	owner.call("GET", "/api/exports/sheets", nil, 200, &st)
	if !st.Available || st.Connected || st.SpreadsheetURL != "" {
		t.Errorf("status before connecting: %+v", st)
	}
	if code := errCode(t, owner, "POST", "/api/exports/sheets", nil, 409); code != "google_drive_not_connected" {
		t.Errorf("export before connecting: %s", code)
	}

	// ---- Connecting Drive: the consent asks for drive.file, offline, pre-filled with the owner's
	// address (later: with the Google account connected before).
	wantHint := ownerEmail
	start := func() string {
		var out struct {
			URL string `json:"url"`
		}
		owner.call("POST", "/api/exports/sheets/connect", map[string]string{"return_to": "http://front/settings"}, 200, &out)
		u, _ := url.Parse(out.URL)
		q := u.Query()
		if !strings.Contains(q.Get("scope"), google.DriveFileScope) || q.Get("access_type") != "offline" || q.Get("prompt") != "consent" ||
			q.Get("include_granted_scopes") != "true" || q.Get("login_hint") != wantHint || q.Get("code_challenge") == "" {
			t.Errorf("consent URL: %s", out.URL)
		}
		return out.URL
	}
	if code := errCode(t, owner, "POST", "/api/exports/sheets/connect", map[string]string{"return_to": "http://evil.example/x"}, 400); code != "bad_return_to" {
		t.Errorf("connect to a foreign page: %s", code)
	}
	if loc := googleSignIn(t, srv.URL, start, "drive-no-scope"); loc.Query().Get("auth_error") != "drive_not_granted" {
		t.Errorf("consent without the Drive box: %s", loc)
	}
	if loc := googleSignIn(t, srv.URL, start, "cancel"); loc.Query().Get("auth_error") != "google_cancelled" {
		t.Errorf("cancelled consent: %s", loc)
	}
	loc := googleSignIn(t, srv.URL, start, "drive-ok")
	if loc.Host != "front" || loc.Path != "/settings" || loc.Query().Get("google") != "drive_connected" {
		t.Fatalf("connected: %s", loc)
	}
	var refreshEnc, accessEnc []byte
	if err := db.QueryRowContext(ctx, `SELECT refresh_token_enc, access_token_enc FROM google_tokens WHERE user_id = $1`, ownerID).
		Scan(&refreshEnc, &accessEnc); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(refreshEnc, []byte("refresh-1")) || bytes.Contains(accessEnc, []byte("access-")) {
		t.Error("Google tokens are stored in plain text")
	}
	wantHint = "anna.books@gmail.com"
	owner.call("GET", "/api/exports/sheets", nil, 200, &st)
	if !st.Connected || st.GoogleEmail != "anna.books@gmail.com" {
		t.Errorf("status after connecting: %+v", st)
	}

	// ---- Data that tests the edges: VAT, a formula-looking Greek name, a cancelled invoice.
	if _, err := db.ExecContext(ctx, `UPDATE company SET vat_registered = true`); err != nil {
		t.Fatal(err)
	}
	evilName := `=HYPERLINK("http://evil.example","Κώστας")`
	var cp struct {
		ID string `json:"id"`
	}
	owner.call("POST", "/api/counterparties", map[string]any{"name": evilName, "email": "kostas@example.com"}, 201, &cp)
	var kept, dropped struct {
		ID     string `json:"id"`
		Number string `json:"number"`
	}
	owner.call("POST", "/api/invoices", map[string]any{"counterparty_id": cp.ID, "lines": []map[string]any{
		{"description": "Logo design", "quantity_milli": 2000, "unit": "hour", "unit_price_cents": 5000}}}, 201, &kept)
	owner.call("POST", "/api/invoices", map[string]any{"counterparty_id": cp.ID, "lines": []map[string]any{
		{"description": "Mistake", "quantity_milli": 1000, "unit": "item", "unit_price_cents": 3000}}}, 201, &dropped)
	owner.call("POST", "/api/invoices/"+dropped.ID+"/cancel", nil, 200, nil)

	// ---- First export creates the spreadsheet.
	var ex exportReply
	owner.call("POST", "/api/exports/sheets", nil, 200, &ex)
	if !ex.Created || ex.SpreadsheetID == "" || !strings.HasPrefix(ex.URL, "https://docs.google.com/") || ex.GoogleEmail != "anna.books@gmail.com" {
		t.Fatalf("first export: %+v", ex)
	}
	doc := fs.Doc(ex.SpreadsheetID)
	if strings.Join(doc.Titles(), "|") != strings.Join(kerdosTabs, "|") {
		t.Errorf("tabs: %v", doc.Titles())
	}
	if doc.Title != "Kerdos · Nicosia Studio · accounts" || doc.Locale != "en_GB" || doc.TimeZone != "Europe/Nicosia" {
		t.Errorf("spreadsheet properties: %q %q %q", doc.Title, doc.Locale, doc.TimeZone)
	}
	for _, s := range doc.Sheets {
		if s.Frozen != 1 || len(s.Locks) != 1 || s.Locks[0] != sheets.LockNote || !s.Warnings[0] {
			t.Errorf("tab %s: frozen %d, locks %v %v", s.Title, s.Frozen, s.Locks, s.Warnings)
		}
	}

	sales := doc.Tab("Sales")
	col := func(s *sheetstest.Sheet, header string) int {
		t.Helper()
		c := s.Column(header)
		if c < 0 {
			t.Fatalf("%s has no column %q", s.Title, header)
		}
		return c
	}
	r := sales.Find("Invoice", kept.Number)
	if r < 0 {
		t.Fatalf("%s is not in Sales: %v", kept.Number, sales.Table())
	}
	if got := sales.Value(r, col(sales, "Client")); got != evilName {
		t.Errorf("client name: %q", got)
	}
	for header, want := range map[string]string{"Net": "100", "VAT": "19", "Gross": "119", "VAT %": "19", "Quantity": "2", "Unit price": "50",
		"Status": "unpaid", "Description": "Logo design", "Financed": "No", "Line": "1"} {
		if got := sales.Value(r, col(sales, header)); got != want {
			t.Errorf("Sales %s %s = %q, want %q", kept.Number, header, got, want)
		}
	}
	if sales.Format(r, col(sales, "Net")) != "CURRENCY" || sales.Format(r, col(sales, "Issue date")) != "DATE" {
		t.Errorf("formats: %q %q", sales.Format(r, col(sales, "Net")), sales.Format(r, col(sales, "Issue date")))
	}
	if rd := sales.Find("Invoice", dropped.Number); rd < 0 || sales.Value(rd, col(sales, "Status")) != "cancelled" ||
		sales.Value(rd, col(sales, "Net")) != "" || sales.Value(rd, col(sales, "Gross")) != "" {
		t.Errorf("cancelled invoice row %d: %v", rd, sales.Table())
	}

	// The VAT tab adds up to the Sales and Purchases tabs (cancelled rows have no amounts).
	sum := func(s *sheetstest.Sheet, header string) float64 {
		c, total := col(s, header), 0.0
		for _, row := range s.Table()[1:] {
			f, _ := strconv.ParseFloat(row[c], 64)
			total += f
		}
		return total
	}
	vat := doc.Tab("VAT by quarter")
	purchases := doc.Tab("Purchases")
	if sum(vat, "Sales net") != sum(sales, "Net") || sum(vat, "Output VAT") != 19 || sum(vat, "Purchases net") != sum(purchases, "Net") ||
		sum(vat, "VAT due (output − input)") != 19 || sum(purchases, "Net") != 2100 {
		t.Errorf("VAT by quarter %v, sales net %v, purchases net %v", vat.Table(), sum(sales, "Net"), sum(purchases, "Net"))
	}
	if rr := purchases.Find("Supplier invoice", "RENT-2026-12"); rr < 0 || purchases.Value(rr, col(purchases, "Net")) != "1500" ||
		purchases.Value(rr, col(purchases, "Line")) != "" {
		t.Errorf("rent bill: %v", purchases.Table())
	}
	if pays := doc.Tab("Payments"); pays.Find("Confirmed by", "Sample data") < 0 {
		t.Errorf("payments don't say how they were confirmed: %v", pays.Table())
	}
	if n := len(doc.Tab("Forecast").Table()) - 1; n != 31 {
		t.Errorf("forecast rows: %d", n)
	}
	if n := len(doc.Tab("Bank transactions").Table()) - 1; n == 0 {
		t.Error("no bank transactions")
	}
	cps := doc.Tab("Clients & suppliers")
	if rc := cps.Find("Name", evilName); rc < 0 || cps.Value(rc, col(cps, "Owed to you")) != "119" || cps.Value(rc, col(cps, "Type")) != "Client" {
		t.Errorf("clients: %v", cps.Table())
	}
	for _, tab := range ex.Tabs {
		if got := len(doc.Tab(tab.Title).Table()) - 1; tab.Rows > 0 && got != tab.Rows {
			t.Errorf("%s: reply says %d rows, sheet has %d", tab.Title, tab.Rows, got)
		}
	}

	// ---- The accountant edits a Kerdos tab, adds their own and deletes one. Export again.
	fs.Edit(ex.SpreadsheetID, "Sales", r, col(sales, "Net"), "tampered")
	fs.AddTab(ex.SpreadsheetID, "Notes", "Ask about the rent")
	fs.DeleteTab(ex.SpreadsheetID, "Cash flows")
	var ex2 exportReply
	owner.call("POST", "/api/exports/sheets", nil, 200, &ex2)
	if ex2.Created || ex2.SpreadsheetID != ex.SpreadsheetID {
		t.Errorf("second export made a new spreadsheet: %+v", ex2)
	}
	doc = fs.Doc(ex.SpreadsheetID)
	if doc.Tab("Notes") == nil || doc.Tab("Notes").Value(0, 0) != "Ask about the rent" {
		t.Error("the accountant's own tab was changed")
	}
	if doc.Tab("Cash flows") == nil || len(doc.Tab("Cash flows").Locks) != 1 {
		t.Error("the deleted Kerdos tab wasn't added back with its lock")
	}
	if got := doc.Tab("Sales").Value(r, col(sales, "Net")); got != "100" {
		t.Errorf("edited cell after export: %q", got)
	}
	for _, s := range doc.Sheets {
		if s.Title != "Notes" && len(s.Locks) != 1 {
			t.Errorf("%s has %d locks after two exports", s.Title, len(s.Locks))
		}
	}

	// ---- An expired access token is refreshed; one Google rejects early is refreshed and retried.
	if _, err := db.ExecContext(ctx, `UPDATE google_tokens SET access_expires_at = now() - interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	owner.call("POST", "/api/exports/sheets", nil, 200, nil)
	if tokens.refreshCount() != 1 {
		t.Errorf("refreshes after expiry: %d", tokens.refreshCount())
	}
	for i := 1; i <= 10; i++ {
		fs.Revoke(fmt.Sprintf("access-%d", i))
	}
	owner.call("POST", "/api/exports/sheets", nil, 200, nil)
	if tokens.refreshCount() != 2 {
		t.Errorf("refreshes after a rejected token: %d", tokens.refreshCount())
	}

	// ---- The spreadsheet went to the trash: the next export makes a new one and remembers it.
	fs.Trash(ex.SpreadsheetID)
	var ex3 exportReply
	owner.call("POST", "/api/exports/sheets", nil, 200, &ex3)
	if !ex3.Created || ex3.SpreadsheetID == ex.SpreadsheetID {
		t.Errorf("export after trashing: %+v", ex3)
	}
	owner.call("GET", "/api/exports/sheets", nil, 200, &st)
	if st.SpreadsheetURL != ex3.URL || st.LastExportedAt == nil {
		t.Errorf("status after a new spreadsheet: %+v", st)
	}

	// ---- The owner removed Kerdos in their Google account: connect again.
	tokens.mu.Lock()
	tokens.refreshOK = map[string]bool{}
	tokens.mu.Unlock()
	if _, err := db.ExecContext(ctx, `UPDATE google_tokens SET access_expires_at = now() - interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	var e struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	owner.call("POST", "/api/exports/sheets", nil, 409, &e)
	if e.Error.Code != "google_drive_not_connected" || !strings.Contains(e.Error.Message, "again") {
		t.Errorf("revoked access: %+v", e)
	}
	owner.call("GET", "/api/exports/sheets", nil, 200, &st)
	if st.Connected {
		t.Error("still connected after Google revoked the access")
	}

	// ---- Connecting again finds the same spreadsheet; disconnecting forgets the access.
	googleSignIn(t, srv.URL, start, "drive-ok")
	var ex4 exportReply
	owner.call("POST", "/api/exports/sheets", nil, 200, &ex4)
	if ex4.Created || ex4.SpreadsheetID != ex3.SpreadsheetID {
		t.Errorf("export after reconnecting: %+v", ex4)
	}
	owner.call("DELETE", "/api/exports/sheets/connect", nil, 204, nil)
	owner.call("GET", "/api/exports/sheets", nil, 200, &st)
	if st.Connected || st.SpreadsheetURL != ex3.URL {
		t.Errorf("status after disconnecting: %+v", st)
	}

	// ---- A token sealed under another key (KERDOS_TOKEN_KEY changed) counts as disconnected.
	wantHint = ownerEmail // disconnected above, so the consent page is pre-filled with the Kerdos email again
	googleSignIn(t, srv.URL, start, "drive-ok")
	otherKey := make([]byte, 32)
	_, _ = rand.Read(otherKey)
	a.TokenBox, _ = sealed.New(base64.StdEncoding.EncodeToString(otherKey))
	if _, err := db.ExecContext(ctx, `UPDATE google_tokens SET access_expires_at = now() - interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	owner.call("POST", "/api/exports/sheets", nil, 409, &e)
	owner.call("GET", "/api/exports/sheets", nil, 200, &st)
	if e.Error.Code != "google_drive_not_connected" || !strings.Contains(e.Error.Message, "KERDOS_TOKEN_KEY") || st.Connected {
		t.Errorf("after the key changed: %+v, connected %v", e, st.Connected)
	}
	a.TokenBox = box

	// ---- Removing a member deletes their Google access too.
	if _, err := db.ExecContext(ctx, `INSERT INTO google_tokens (user_id, refresh_token_enc, scopes, key_version) VALUES ($1, '\x00', '{}', 1)`, memberID); err != nil {
		t.Fatal(err)
	}
	owner.call("DELETE", "/api/team/members/"+memberID, nil, 204, nil)
	var left int
	_ = db.QueryRowContext(ctx, `SELECT count(*) FROM google_tokens WHERE user_id = $1`, memberID).Scan(&left)
	if left != 0 {
		t.Error("a removed member's Google tokens are still stored")
	}
}
