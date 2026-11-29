package httpapi_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/RostKostia/SKA/backend/internal/ai"
	"github.com/RostKostia/SKA/backend/internal/app"
	"github.com/RostKostia/SKA/backend/internal/httpapi"
	"github.com/RostKostia/SKA/backend/internal/jinius"
)

// fakeJinius is the Jinius Integrations API as far as Kerdos uses it.
type fakeJinius struct {
	mu      sync.Mutex
	docs    map[string]map[string]any // by Jinius id
	pdfs    map[string]int            // bytes attached, by Jinius id
	status  map[string]string
	created []map[string]any
	// Invoices made on Jinius itself, for the import.
	extraReceivable []map[string]any
	payable         []map[string]any
	marked          []string // invoices we told Jinius we paid
}

func startFakeJinius(t *testing.T) (*fakeJinius, string) {
	f := &fakeJinius{docs: map[string]map[string]any{}, pdfs: map[string]int{}, status: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		c := map[string]any{"vatNumber": "10101011C", "taxIdNumber": "10101011C"}
		if r.Form.Get("client_id") == "kostas-account" {
			c = map[string]any{"sub": "kostas"} // a token that doesn't say who the account is
		}
		claims, _ := json.Marshal(c)
		tok := "e30." + base64.RawURLEncoding.EncodeToString(claims) + ".x"
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": tok, "expires_in": 3600})
	})
	mux.HandleFunc("GET /v3/legalEntities", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case q.Get("VatNumber") == "10101011C":
			_, _ = io.WriteString(w, `{"legalEntities":[{"name":"Kerdos Demo Ltd","taxIdNumber":"10101011C","vatNumber":"10101011C","companyRegistrationNumber":"HE101011","businessUnits":[{"address":"1 Makariou Ave","city":"Nicosia","postcode":"1065","countryCode":"CY"}]}]}`)
		case q.Get("VatNumber") == "10202020K":
			_, _ = io.WriteString(w, `{"legalEntities":[{"name":"Kostas Hadjis Plumbing Ltd","taxIdNumber":"10202020K","vatNumber":"10202020K","companyRegistrationNumber":"HE202020","businessUnits":[{"address":"12 Anexartisias","city":"Limassol","postcode":"3036","countryCode":"CY"}]}]}`)
		default:
			w.WriteHeader(404)
		}
	})
	mux.HandleFunc("POST /v3/invoices", func(w http.ResponseWriter, r *http.Request) {
		var d map[string]any
		_ = json.NewDecoder(r.Body).Decode(&d)
		f.mu.Lock()
		defer f.mu.Unlock()
		id := "jin-" + d["documentNumber"].(string)
		d["id"], d["status"] = id, "WaitingApproval"
		f.docs[id], f.status[id] = d, "WaitingApproval"
		f.created = append(f.created, d)
		w.WriteHeader(201)
		_ = json.NewEncoder(w).Encode(d)
	})
	mux.HandleFunc("GET /v3/invoices/receivable", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		docs := []map[string]any{}
		for id, d := range f.docs {
			d["status"] = f.status[id]
			docs = append(docs, d)
		}
		docs = append(docs, f.extraReceivable...)
		_ = json.NewEncoder(w).Encode(map[string]any{"documents": docs, "pageResponse": map[string]any{"currentPage": 1, "totalPages": 1}})
	})
	mux.HandleFunc("GET /v3/remittances/sent/payments", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"payments":[{"company":"Office Supplies Cyprus","email":"accounts@officesupplies.cy",
			"legalEntityTaxationFields":{"vatNumber":"10404040Q"}},{"company":"Kostas Georgiou Ltd","email":"kostas@georgiou.cy"}],
			"pageResponse":{"currentPage":1,"totalPages":1}}`)
	})
	mux.HandleFunc("POST /v3/invoices/{id}/markAsPaid", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.marked = append(f.marked, r.PathValue("id"))
		f.mu.Unlock()
		if body["paymentMethod"] != "Other" || body["paymentAmount"] == nil {
			w.WriteHeader(400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": r.PathValue("id"), "documentNumber": "x", "status": "InReview"})
	})
	mux.HandleFunc("GET /v3/invoices/payable", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"documents": f.payable, "pageResponse": map[string]any{"currentPage": 1, "totalPages": 1}})
	})
	mux.HandleFunc("POST /v3/invoices/{id}/attachPdf", func(w http.ResponseWriter, r *http.Request) {
		file, _, err := r.FormFile("file")
		if err != nil {
			w.WriteHeader(400)
			return
		}
		b, _ := io.ReadAll(file)
		f.mu.Lock()
		f.pdfs[r.PathValue("id")] = len(b)
		f.mu.Unlock()
		_, _ = io.WriteString(w, `{"fileId":"f"}`)
	})
	mux.HandleFunc("GET /v3/invoices/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		d, ok := f.docs[r.PathValue("id")]
		if !ok {
			w.WriteHeader(404)
			return
		}
		d["status"] = f.status[r.PathValue("id")]
		_ = json.NewEncoder(w).Encode(d)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return f, srv.URL
}

// TestEInvoicingThroughJinius: an invoice is issued on Jinius with its serial number and correct
// VAT per line, its PDF is attached there and to the email, a client not on Jinius still gets it by
// email, and the sync job brings back "Paid".
func TestEInvoicingThroughJinius(t *testing.T) {
	dsn := os.Getenv("KERDOS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set KERDOS_TEST_DATABASE_URL to a migrated database this test may reset")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	fj, jurl := startFakeJinius(t)
	mailer := &captureMailer{}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	a := &app.App{DB: db, Log: quiet, Parser: ai.Rules{}, Mailer: mailer, PublicURL: "http://front", Demo: true,
		SeedFile: "../../../db/seed/sample.sql", FeeBP: 150,
		Deliverer: &jinius.HTTP{Tokens: &jinius.TokenSource{BaseURL: jurl, ClientID: "id", ClientSecret: "secret"}, PublicURL: "http://front"}}
	srv := httptest.NewServer((&httpapi.Server{App: a, Log: quiet, AuthMode: "dev", PublicURL: "http://front"}).Handler())
	t.Cleanup(srv.Close)
	if err := a.ResetDemo(context.Background()); err != nil {
		t.Fatal(err)
	}
	b := &browser{t: t, base: srv.URL, http: &http.Client{}}

	// Our own company comes from Jinius.
	var res app.JiniusSyncResult
	b.call("POST", "/api/jinius/sync", nil, 200, &res)
	if res.Provider != "jinius" {
		t.Fatalf("sync: %+v", res)
	}
	var vat, reg, city string
	if err := db.QueryRow(`SELECT coalesce(vat_number,''), coalesce(company_reg_number,''), coalesce(city,'') FROM company`).Scan(&vat, &reg, &city); err != nil {
		t.Fatal(err)
	}
	if vat != "10101011C" || reg != "HE101011" || city != "Nicosia" {
		t.Fatalf("company from Jinius: %q %q %q", vat, reg, city)
	}

	var kostas, andreas string
	_ = db.QueryRow(`SELECT id::text FROM counterparties WHERE name = 'Kostas Hadjis'`).Scan(&kostas)
	_ = db.QueryRow(`SELECT id::text FROM counterparties WHERE name = 'Andreas Electric'`).Scan(&andreas)

	// Kostas's tax details: found on Jinius, which fills his address.
	var tax app.CounterpartyTax
	b.call("PUT", "/api/counterparties/"+kostas+"/tax", map[string]any{"vat_number": "10202020k", "tax_id": "10202020K"}, 200, &tax)
	if tax.OnJinius == nil || !*tax.OnJinius || tax.City != "Limassol" || tax.VATNumber != "10202020K" {
		t.Fatalf("tax: %+v", tax)
	}

	// An invoice with three VAT categories.
	var sent struct {
		app.Invoice
		Email *app.Message `json:"email"`
	}
	b.call("POST", "/api/invoices", map[string]any{"counterparty_id": kostas, "lines": []map[string]any{
		{"description": "Plumbing work", "quantity_milli": 3000, "unit": "hour", "unit_price_cents": 4000, "tax_code": "NineteenPercent"},
		{"description": "Pipe fittings", "quantity_milli": 1500, "unit": "item", "unit_price_cents": 333, "tax_code": "FivePercent"},
		{"description": "Safety training", "quantity_milli": 1000, "unit": "service", "unit_price_cents": 5000, "tax_code": "Exempted"},
	}}, 201, &sent)
	if sent.JiniusStatus != "WaitingApproval" || sent.AmountCents != 19805 || sent.VATCents != 2305 {
		t.Fatalf("invoice: status %q amount %d vat %d", sent.JiniusStatus, sent.AmountCents, sent.VATCents)
	}
	if sent.Email == nil || sent.Email.Status != "sent" {
		t.Fatalf("email: %+v", sent.Email)
	}
	doc := fj.created[len(fj.created)-1]
	if doc["documentNumber"] != sent.Number || doc["vatAmount"] != 23.05 || doc["totalAmount"] != 198.05 || doc["net"] != 175.0 ||
		doc["recipientVatNumber"] != "10202020K" || doc["issuerCompanyRegistrationNumber"] != "HE101011" {
		t.Fatalf("Jinius document: %v", doc)
	}
	if fj.pdfs["jin-"+sent.Number] < 1000 {
		t.Fatal("PDF not attached on Jinius")
	}
	msgs := mailer.to("kostas@example.com")
	last := msgs[len(msgs)-1]
	if len(last.Attachments) != 1 || last.Attachments[0].Name != sent.Number+".pdf" || !bytes.HasPrefix(last.Attachments[0].Data, []byte("%PDF")) {
		t.Fatalf("email attachment: %+v", last.Attachments)
	}

	// The form and the PDF.
	var form struct {
		Number     string `json:"Number"`
		TotalCents int64  `json:"TotalCents"`
		VATRows    []struct {
			Label    string
			VATCents int64
		}
	}
	b.call("GET", "/api/invoices/"+sent.ID+"/form", nil, 200, &form)
	if form.Number != sent.Number || form.TotalCents != 19805 || len(form.VATRows) != 3 || form.VATRows[0].VATCents != 2280 {
		t.Fatalf("form: %+v", form)
	}
	resp, err := http.Get(srv.URL + "/api/invoices/" + sent.ID + "/pdf")
	if err != nil {
		t.Fatal(err)
	}
	pdf, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/pdf" || !bytes.HasPrefix(pdf, []byte("%PDF")) {
		t.Fatalf("pdf: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	// Andreas has no tax details: the invoice goes by email only, still with the PDF.
	b.call("POST", "/api/invoices", map[string]any{"counterparty_id": andreas, "lines": []map[string]any{
		{"description": "Wiring check", "quantity_milli": 1000, "unit": "service", "unit_price_cents": 10000},
	}}, 201, &sent)
	if sent.JiniusStatus != "email_only" || sent.Status != "sent" || sent.VATCents != 1900 {
		t.Fatalf("email-only invoice: %+v", sent.Invoice)
	}
	am := mailer.to("andreas@example.com")
	if len(am[len(am)-1].Attachments) != 1 {
		t.Fatal("no PDF on the email-only invoice")
	}

	// Reminders carry the PDF too.
	var overdue string
	_ = db.QueryRow(`SELECT id::text FROM invoice_overview WHERE display_status = 'overdue' AND counterparty_name = 'Andreas Electric' LIMIT 1`).Scan(&overdue)
	var reminder app.Message
	b.call("POST", "/api/invoices/"+overdue+"/remind", nil, 201, &reminder)
	am = mailer.to("andreas@example.com")
	if reminder.Status != "sent" || len(am[len(am)-1].Attachments) != 1 {
		t.Fatalf("reminder: %+v, attachments %d", reminder, len(am[len(am)-1].Attachments))
	}

	// Kostas pays on Jinius: the sync job marks the invoice paid.
	fj.mu.Lock()
	fj.status["jin-"+fj.created[0]["documentNumber"].(string)] = "Paid"
	fj.mu.Unlock()
	b.call("POST", "/api/jinius/sync", nil, 200, &res)
	if res.Updated < 1 || len(res.Errors) != 0 {
		t.Fatalf("sync: %+v", res)
	}
	var status string
	_ = db.QueryRow(`SELECT status FROM invoices WHERE external_id = $1`, fj.created[0]["id"]).Scan(&status)
	if status != "paid" {
		t.Fatalf("after sync: %s", status)
	}
}

// TestSyncUsesAccountConnection: with no keys in the environment, the Jinius account connected on
// the Account page is what invoices go through; before it is connected, the mock.
func TestSyncUsesAccountConnection(t *testing.T) {
	b, a, db := newDevServer(t)
	if _, err := db.Exec(`DELETE FROM jinius_connections`); err != nil {
		t.Fatal(err)
	}
	fj, jurl := startFakeJinius(t)
	a.TokenBox = testBox(t, 5)
	a.JiniusURL = jurl
	a.Deliverer = &app.JiniusSwitch{App: a, Mock: jinius.Mock{PublicURL: "http://front"}}

	var res app.JiniusSyncResult
	b.call("POST", "/api/jinius/sync", nil, 200, &res)
	if res.Provider != "mock" {
		t.Fatalf("before connecting: %+v", res)
	}
	b.call("PUT", "/api/me/jinius", map[string]string{"environment": "integration", "client_id": "id", "client_secret": "secret"}, 200, nil)
	b.call("POST", "/api/jinius/sync", nil, 200, &res)
	if res.Provider != "jinius" || len(res.Errors) != 0 {
		t.Fatalf("after connecting: %+v", res)
	}
	_ = fj
}

// TestImportFromJinius: invoices made on Jinius itself come into Kerdos, with lines when they add
// up, paid when Jinius says so, and only once.
func TestImportFromJinius(t *testing.T) {
	b, a, db := newDevServer(t)
	fj, jurl := startFakeJinius(t)
	a.TokenBox = testBox(t, 5)
	a.JiniusURL = jurl
	if _, err := db.Exec(`DELETE FROM jinius_connections`); err != nil {
		t.Fatal(err)
	}
	a.Deliverer = &app.JiniusSwitch{App: a, Mock: jinius.Mock{PublicURL: "http://front"}}
	var res app.JiniusImportResult
	b.call("POST", "/api/jinius/import", nil, 200, &res)
	if res.Provider != "mock" || res.Imported != 0 {
		t.Fatalf("not connected: %+v", res)
	}
	b.call("PUT", "/api/me/jinius", map[string]string{"environment": "integration", "client_id": "id", "client_secret": "secret"}, 200, nil)

	fj.extraReceivable = []map[string]any{{
		"id": "j-100", "documentNumber": "JIN-100", "status": "Paid", "issueDate": "2026-11-01T00:00:00Z", "dueDate": "2026-11-15T00:00:00Z",
		"recipientVatNumber": "10303030Z", "recipientTaxIdNumber": "10303030Z",
		"recipientLegalEntityDetails": map[string]any{"registeredBusinessName": "Limassol Marina Cafe Ltd", "registeredAddress": "1 Marina", "registeredAddressCity": "Limassol", "registeredAddressPostalCode": "3036", "registeredCountry": "Cyprus", "registeredCountryCode": "CY"},
		"lineItems": []map[string]any{
			{"code": "A", "description": "Coffee machine service", "quantity": 2, "unit": 7, "price": 45, "taxPercentage": 4, "discount": 0, "lineTotal": 107.1, "taxAmount": 17.1},
			{"code": "B", "description": "Filters", "quantity": 1, "unit": "Pieces", "price": 10, "taxPercentage": "FivePercent", "discount": 0, "lineTotal": 10.5, "taxAmount": 0.5},
		},
		"net": 100, "vatAmount": 17.6, "totalAmount": 117.6, "discount": 0, "initial": 100,
	}, {
		"id": "j-101", "documentNumber": "JIN-101", "status": "Voided", "issueDate": "2026-11-02T00:00:00Z", "dueDate": "2026-11-16T00:00:00Z",
		"recipientVatNumber": "10303030Z", "net": 10, "vatAmount": 1.9, "totalAmount": 11.9, "discount": 0, "initial": 10,
	}}
	fj.payable = []map[string]any{{
		"id": "j-200", "documentNumber": "SUP-77", "status": "Approved", "issueDate": "2026-11-20T00:00:00Z", "dueDate": "2026-12-20T00:00:00Z",
		"issuerVatNumber": "10404040Q", "issuerTaxIdNumber": "10404040Q",
		"issuerLegalEntityDetails": map[string]any{"registeredBusinessName": "Office Supplies Cyprus Ltd", "registeredAddress": "2 Road", "registeredAddressCity": "Nicosia", "registeredAddressPostalCode": "1000", "registeredCountry": "Cyprus", "registeredCountryCode": "CY"},
		"lineItems":                []map[string]any{{"code": "X", "description": "Paper", "quantity": 1, "unit": "Boxes", "price": 100, "taxPercentage": "NineteenPercent", "discount": 10, "lineTotal": 107.1, "taxAmount": 17.1}},
		"net":                      90, "vatAmount": 17.1, "totalAmount": 107.1, "discount": 10, "initial": 100,
	}}
	b.call("POST", "/api/jinius/import", nil, 200, &res)
	if res.Provider != "jinius" || res.Imported != 2 || res.Skipped != 1 || len(res.Errors) != 0 || res.Emails < 1 {
		t.Fatalf("import: %+v", res)
	}
	var supplierEmail string
	_ = db.QueryRow(`SELECT coalesce(email, '') FROM counterparties WHERE name = 'Office Supplies Cyprus Ltd'`).Scan(&supplierEmail)
	if supplierEmail != "accounts@officesupplies.cy" {
		t.Fatalf("supplier email from Jinius: %q", supplierEmail)
	}
	// A brand-new client typed on the form: created, and its email found on Jinius by name.
	var sent struct {
		app.Invoice
		Email *app.Message `json:"email"`
	}
	b.call("POST", "/api/invoices", map[string]any{"counterparty_name": "Kostas Georgiou", "lines": []map[string]any{
		{"description": "Work", "quantity_milli": 1000, "unit": "service", "unit_price_cents": 1000, "tax_code": "NineteenPercent"}}}, 201, &sent)
	if sent.CounterpartyName != "Kostas Georgiou" || sent.Email == nil || sent.Email.Recipient != "kostas@georgiou.cy" {
		t.Fatalf("new client: %+v %+v", sent.Invoice, sent.Email)
	}
	var found map[string]string
	b.call("POST", "/api/counterparties/"+sent.CounterpartyID+"/jinius-email", nil, 200, &found)
	if found["email"] != "kostas@georgiou.cy" {
		t.Fatalf("lookup: %v", found)
	}
	var status, client string
	var amount, vat, lines int64
	if err := db.QueryRow(`SELECT i.status, c.name, i.amount_cents, i.vat_cents, (SELECT count(*) FROM invoice_lines l WHERE l.invoice_id = i.id)
		FROM invoices i JOIN counterparties c ON c.id = i.counterparty_id WHERE i.external_id = 'j-100'`).Scan(&status, &client, &amount, &vat, &lines); err != nil {
		t.Fatal(err)
	}
	if status != "paid" || client != "Limassol Marina Cafe Ltd" || amount != 11760 || vat != 1760 || lines != 2 {
		t.Fatalf("receivable: %s %s %d %d %d", status, client, amount, vat, lines)
	}
	var dir string
	if err := db.QueryRow(`SELECT direction, status, amount_cents, (SELECT count(*) FROM invoice_lines l WHERE l.invoice_id = i.id) FROM invoices i WHERE external_id = 'j-200'`).
		Scan(&dir, &status, &amount, &lines); err != nil {
		t.Fatal(err)
	}
	if dir != "payable" || status != "sent" || amount != 10710 || lines != 0 { // a discount: totals kept, no lines
		t.Fatalf("payable: %s %s %d %d", dir, status, amount, lines)
	}
	b.call("POST", "/api/jinius/import", nil, 200, &res)
	if res.Imported != 0 || res.Existing != 2 {
		t.Fatalf("second import: %+v", res)
	}
}

// TestInvoiceFormSavesEmail: an email typed on the invoice form is saved on the client and used.
func TestInvoiceFormSavesEmail(t *testing.T) {
	b, _, db := newDevServer(t)
	var id string
	if err := db.QueryRow(`INSERT INTO counterparties (name) VALUES ('No Mail Ltd') RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	line := []map[string]any{{"description": "Work", "quantity_milli": 1000, "unit": "service", "unit_price_cents": 1000, "tax_code": "NineteenPercent"}}
	if code := errCode(t, b, "POST", "/api/invoices", map[string]any{"counterparty_id": id, "lines": line, "email": "not an email"}, 400); code != "bad_email" {
		t.Fatalf("bad email: %q", code)
	}
	var sent struct {
		app.Invoice
		Email *app.Message `json:"email"`
	}
	b.call("POST", "/api/invoices", map[string]any{"counterparty_id": id, "lines": line, "email": "billing@nomail.cy"}, 201, &sent)
	if sent.Email == nil || sent.Email.Recipient != "billing@nomail.cy" {
		t.Fatalf("email: %+v", sent.Email)
	}
	var saved string
	_ = db.QueryRow(`SELECT email FROM counterparties WHERE id = $1`, id).Scan(&saved)
	if saved != "billing@nomail.cy" {
		t.Fatalf("saved %q", saved)
	}
}

// TestSendAllAndGoLive: "Send all to Jinius" puts emailed invoices on Jinius without a second
// email; going live deletes the sample invoices and mock invoices can't come back.
func TestSendAllAndGoLive(t *testing.T) {
	b, a, db := newDevServer(t)
	t.Cleanup(func() { _, _ = db.Exec(`UPDATE company SET live = false`) })
	if _, err := db.Exec(`DELETE FROM jinius_connections`); err != nil {
		t.Fatal(err)
	}
	fj, jurl := startFakeJinius(t)
	a.TokenBox = testBox(t, 5)
	a.JiniusURL = jurl
	sw := &app.JiniusSwitch{App: a, Mock: jinius.Mock{PublicURL: "http://front"}}
	a.Deliverer = sw
	b.call("PUT", "/api/me/jinius", map[string]string{"environment": "integration", "client_id": "id", "client_secret": "secret"}, 200, nil)

	var andreas string
	_ = db.QueryRow(`SELECT id::text FROM counterparties WHERE name = 'Andreas Electric'`).Scan(&andreas)
	line := []map[string]any{{"description": "Wiring", "quantity_milli": 1000, "unit": "service", "unit_price_cents": 10000, "tax_code": "NineteenPercent"}}
	var sent struct {
		app.Invoice
		Email *app.Message `json:"email"`
	}
	b.call("POST", "/api/invoices", map[string]any{"counterparty_id": andreas, "lines": line}, 201, &sent)
	if sent.JiniusStatus != "email_only" {
		t.Fatalf("first: %+v", sent.Invoice)
	}
	var all app.SendAllResult
	b.call("POST", "/api/jinius/send-all", nil, 200, &all)
	if all.Sent != 0 || len(all.Skipped) == 0 {
		t.Fatalf("no ids yet: %+v", all)
	}
	b.call("PUT", "/api/counterparties/"+andreas+"/tax", map[string]any{"vat_number": "10202020K", "tax_id": "10202020K"}, 200, nil)
	emailsBefore := len((&mailCount{db}).count(t, sent.ID))
	b.call("POST", "/api/jinius/send-all", nil, 200, &all)
	if all.Sent != 1 || len(all.Errors) != 0 {
		t.Fatalf("send all: %+v", all)
	}
	var provider, status string
	_ = db.QueryRow(`SELECT coalesce(provider, ''), coalesce(jinius_status, '') FROM invoices WHERE id = $1`, sent.ID).Scan(&provider, &status)
	if provider != "jinius" || status != "WaitingApproval" || fj.pdfs["jin-"+sent.Number] == 0 {
		t.Fatalf("after send all: %q %q", provider, status)
	}
	if got := len((&mailCount{db}).count(t, sent.ID)); got != emailsBefore {
		t.Fatalf("a second email went out: %d → %d", emailsBefore, got)
	}

	var live app.GoLiveResult
	b.call("POST", "/api/company/go-live", nil, 200, &live)
	if !live.Live || live.Removed < 5 {
		t.Fatalf("go live: %+v", live)
	}
	// The sample balance stays (migration 16).
	var balance int64
	if err := db.QueryRow(`SELECT available_cents FROM current_balance`).Scan(&balance); err != nil || balance <= 0 {
		t.Fatalf("sample balance after going live: %d %v", balance, err)
	}
	var mocks, kept int
	_ = db.QueryRow(`SELECT count(*) FROM invoices WHERE provider = 'mock' OR source = 'manual' AND direction = 'payable'`).Scan(&mocks)
	_ = db.QueryRow(`SELECT count(*) FROM invoices WHERE id = $1`, sent.ID).Scan(&kept)
	if mocks != 0 || kept != 1 {
		t.Fatalf("after go live: %d sample left, real kept %d", mocks, kept)
	}
	if _, err := db.Exec(`UPDATE invoices SET provider = 'mock' WHERE id = $1`, sent.ID); err == nil {
		t.Fatal("the database took a mock invoice while live")
	}
	if code := errCode(t, b, "POST", "/api/demo/reset", nil, 403); code != "live" {
		t.Fatalf("reset while live: %q", code)
	}
	// Jinius disconnected: no invoice at all rather than a mock one.
	b.call("DELETE", "/api/me/jinius", nil, 200, nil)
	if code := errCode(t, b, "POST", "/api/invoices", map[string]any{"counterparty_id": andreas, "lines": line}, 409); code != "jinius_required" {
		t.Fatalf("mock while live: %q", code)
	}
}

type mailCount struct{ db *sql.DB }

func (m *mailCount) count(t *testing.T, invoiceID string) []string {
	rows, err := m.db.Query(`SELECT id::text FROM outbound_messages WHERE invoice_id = $1`, invoiceID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		out = append(out, s)
	}
	return out
}

// TestPayBill: "Pay now" on a supplier's invoice takes the money off the balance, marks it paid,
// and tells Jinius for a Jinius invoice; "Delay decision" changes nothing.
func TestPayBill(t *testing.T) {
	b, a, db := newDevServer(t)
	if _, err := db.Exec(`DELETE FROM jinius_connections`); err != nil {
		t.Fatal(err)
	}
	fj, jurl := startFakeJinius(t)
	a.TokenBox = testBox(t, 5)
	a.JiniusURL = jurl
	a.Deliverer = &app.JiniusSwitch{App: a, Mock: jinius.Mock{PublicURL: "http://front"}}
	balance := func() int64 {
		var c int64
		_ = db.QueryRow(`SELECT available_cents FROM current_balance`).Scan(&c)
		return c
	}

	// A sample bill, not on Jinius.
	var rent string
	_ = db.QueryRow(`SELECT id::text FROM invoices WHERE direction = 'payable' AND description = 'Studio rent'`).Scan(&rent)
	var inv app.Invoice
	b.call("POST", "/api/invoices/"+rent+"/delay", nil, 200, &inv)
	before := balance()
	var res app.PayBillResult
	b.call("POST", "/api/invoices/"+rent+"/pay-bill", nil, 200, &res)
	if res.Invoice.Status != "paid" || res.Jinius != "" || res.BalanceCents == nil || *res.BalanceCents != before-150000 || balance() != before-150000 {
		t.Fatalf("rent: %+v balance %d → %d", res, before, balance())
	}
	if code := errCode(t, b, "POST", "/api/invoices/"+rent+"/pay-bill", nil, 409); code != "not_open" {
		t.Fatalf("paid twice: %q", code)
	}
	var form struct{ Seller, Buyer struct{ Name string } }
	b.call("GET", "/api/invoices/"+rent+"/form", nil, 200, &form)
	if form.Seller.Name != "Studio Landlord" {
		t.Fatalf("a bill's seller is the supplier: %+v", form)
	}

	// A bill received on Jinius: Jinius is told.
	b.call("PUT", "/api/me/jinius", map[string]string{"environment": "integration", "client_id": "id", "client_secret": "secret"}, 200, nil)
	fj.payable = []map[string]any{{"id": "j-300", "documentNumber": "SUP-300", "status": "Approved", "issueDate": "2026-11-20T00:00:00Z",
		"dueDate": "2026-12-20T00:00:00Z", "issuerVatNumber": "10505050R", "issuerTaxIdNumber": "10505050R",
		"net": 100, "vatAmount": 19, "totalAmount": 119, "discount": 0, "initial": 100}}
	var imp app.JiniusImportResult
	b.call("POST", "/api/jinius/import", nil, 200, &imp)
	var bill string
	if err := db.QueryRow(`SELECT id::text FROM invoices WHERE external_id = 'j-300'`).Scan(&bill); err != nil {
		t.Fatal(err)
	}
	before = balance()
	b.call("POST", "/api/invoices/"+bill+"/pay-bill", nil, 200, &res)
	if res.Jinius != "marked_paid" || res.JiniusStatus != "InReview" || res.Invoice.Status != "paid" || balance() != before-11900 {
		t.Fatalf("jinius bill: %+v", res)
	}
	if len(fj.marked) != 1 || fj.marked[0] != "j-300" {
		t.Fatalf("Jinius not told: %v", fj.marked)
	}
	// Receivables can't be paid out.
	var recv string
	_ = db.QueryRow(`SELECT id::text FROM invoices WHERE direction = 'receivable' AND status = 'sent' LIMIT 1`).Scan(&recv)
	if code := errCode(t, b, "POST", "/api/invoices/"+recv+"/pay-bill", nil, 409); code != "not_payable" {
		t.Fatalf("receivable: %q", code)
	}
}

// TestMockPayments (TEMPORARY, KERDOS_MOCK_PAYMENTS): "Pay now" works on our own invoices too,
// moves the balance, and never calls Jinius.
func TestMockPayments(t *testing.T) {
	b, a, db := newDevServer(t)
	a.MockPayments = true
	balance := func() int64 {
		var c int64
		_ = db.QueryRow(`SELECT available_cents FROM current_balance`).Scan(&c)
		return c
	}
	var recv string
	var owed int64
	_ = db.QueryRow(`SELECT id::text, outstanding_cents FROM invoice_overview WHERE direction = 'receivable' AND status = 'sent' AND outstanding_cents > 0 ORDER BY number LIMIT 1`).Scan(&recv, &owed)
	before := balance()
	var res app.PayBillResult
	b.call("POST", "/api/invoices/"+recv+"/pay-bill", nil, 200, &res)
	if res.Invoice.Status != "paid" || res.Jinius != "mock" || balance() != before+owed {
		t.Fatalf("receivable: %+v balance %d → %d (owed %d)", res, before, balance(), owed)
	}
	var rent string
	_ = db.QueryRow(`SELECT id::text FROM invoices WHERE direction = 'payable' AND description = 'Studio rent'`).Scan(&rent)
	before = balance()
	b.call("POST", "/api/invoices/"+rent+"/pay-bill", nil, 200, &res)
	if res.Invoice.Status != "paid" || res.Jinius != "mock" || balance() != before-150000 {
		t.Fatalf("payable: %+v", res)
	}
}

// TestRemindersAlwaysLinkThePayPage: a reminder carries the invoice's pay link even when the
// template leaves it out and the invoice was stored without one.
func TestRemindersAlwaysLinkThePayPage(t *testing.T) {
	b, a, db := newDevServer(t)
	var id, token string
	if err := db.QueryRow(`SELECT o.id::text, o.pay_token FROM invoice_overview o WHERE o.direction = 'receivable' AND o.display_status = 'overdue' LIMIT 1`).Scan(&id, &token); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE invoices SET payment_link_url = NULL WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE message_templates SET body = replace(body, '{payment_link}', '') WHERE kind IN ('upcoming', 'overdue')`); err != nil {
		t.Fatal(err)
	}
	var m app.Message
	b.call("POST", "/api/invoices/"+id+"/remind", nil, 201, &m)
	if want := "/pay/" + token; !strings.Contains(m.Body, want) || strings.Count(m.Body, want) != 1 {
		t.Fatalf("reminder body has no single pay link %s:\n%s", want, m.Body)
	}
	// With a presentable address for emails, the link shows under it.
	a.PayLinkURL = "https://pay.kerdos.cy"
	if _, err := db.Exec(`DELETE FROM outbound_messages WHERE invoice_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	b.call("POST", "/api/invoices/"+id+"/remind", nil, 201, &m)
	if want := "https://pay.kerdos.cy/" + token; !strings.Contains(m.Body, want) || strings.Contains(m.Body, "/pay/"+token) {
		t.Fatalf("reminder body should link %s:\n%s", want, m.Body)
	}
}

// TestJiniusAccountsAreKeptApart: an invoice issued with one Jinius account isn't listed when
// another account is connected; that account imports the same Jinius document as its own payable.
func TestJiniusAccountsAreKeptApart(t *testing.T) {
	b, a, db := newDevServer(t)
	if _, err := db.Exec(`DELETE FROM jinius_connections`); err != nil {
		t.Fatal(err)
	}
	fj, jurl := startFakeJinius(t)
	a.TokenBox = testBox(t, 5)
	a.JiniusURL = jurl
	a.Deliverer = &app.JiniusSwitch{App: a, Mock: jinius.Mock{PublicURL: "http://front"}}
	connect := func(id string) {
		b.call("PUT", "/api/me/jinius", map[string]string{"environment": "integration", "client_id": id, "client_secret": "secret"}, 200, nil)
	}
	listed := func(direction, number string) bool {
		var out struct{ Invoices []app.Invoice }
		b.call("GET", "/api/invoices?direction="+direction, nil, 200, &out)
		for _, i := range out.Invoices {
			if i.Number == number {
				return true
			}
		}
		return false
	}

	connect("kerdos-account")
	var kostas string
	_ = db.QueryRow(`SELECT id::text FROM counterparties WHERE name = 'Kostas Hadjis'`).Scan(&kostas)
	b.call("PUT", "/api/counterparties/"+kostas+"/tax", map[string]any{"vat_number": "10202020K", "tax_id": "10202020K"}, 200, nil)
	var sent struct {
		app.Invoice
		Email *app.Message `json:"email"`
	}
	b.call("POST", "/api/invoices", map[string]any{"counterparty_id": kostas, "lines": []map[string]any{
		{"description": "Work", "quantity_milli": 1000, "unit": "service", "unit_price_cents": 10000, "tax_code": "NineteenPercent"}}}, 201, &sent)
	if sent.JiniusAccount != "kerdos-account" || !listed("receivable", sent.Number) {
		t.Fatalf("issued with the first account: %+v", sent.Invoice)
	}

	// The recipient's account: our receivable is not theirs; the same document is their payable.
	connect("kostas-account")
	if listed("receivable", sent.Number) {
		t.Fatal("the other account's invoice is still listed")
	}
	doc := fj.created[len(fj.created)-1]
	doc["issuerLegalEntityDetails"] = map[string]any{"registeredBusinessName": "Kerdos Demo Ltd", "registeredAddress": "1 Makariou Ave",
		"registeredAddressCity": "Nicosia", "registeredAddressPostalCode": "1065", "registeredCountry": "Cyprus", "registeredCountryCode": "CY"}
	fj.payable = []map[string]any{doc}
	fj.mu.Lock()
	fj.docs = map[string]map[string]any{} // the recipient issued nothing
	fj.mu.Unlock()
	var imp app.JiniusImportResult
	b.call("POST", "/api/jinius/import", nil, 200, &imp)
	if imp.Imported != 1 || !listed("payable", sent.Number) {
		t.Fatalf("recipient's import: %+v", imp)
	}
	// Who "we" are now comes from the bill's recipient: the bill is from the issuer to the recipient.
	var res app.JiniusSyncResult
	b.call("POST", "/api/jinius/sync", nil, 200, &res)
	var billID string
	_ = db.QueryRow(`SELECT id::text FROM invoices WHERE direction = 'payable' AND number = $1`, sent.Number).Scan(&billID)
	var form struct{ Seller, Buyer struct{ Name, VAT string } }
	b.call("GET", "/api/invoices/"+billID+"/form", nil, 200, &form)
	if form.Buyer.Name != "Kostas Hadjis Plumbing Ltd" || form.Seller.Name != "Kerdos Demo Ltd" {
		t.Fatalf("bill parties: from %q to %q (sync errors %v)", form.Seller.Name, form.Buyer.Name, res.Errors)
	}

	// Back to the issuer: their invoice is there again, the recipient's payable is not.
	connect("kerdos-account")
	if !listed("receivable", sent.Number) || listed("payable", sent.Number) {
		t.Fatal("switching back did not show the issuer's books")
	}
}
