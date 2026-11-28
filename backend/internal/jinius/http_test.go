package jinius

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func fakeJWT(claims map[string]any) string {
	raw, _ := json.Marshal(claims)
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"none"}`)) + "." + enc(raw) + ".sig"
}

type fake struct {
	t        *testing.T
	created  map[string]document // by documentNumber
	pdfs     map[string][]byte
	lastBody document
}

func newFake(t *testing.T) (*fake, *httptest.Server) {
	f := &fake{t: t, created: map[string]document{}, pdfs: map[string][]byte{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("client_secret") != "s3cret" {
			w.WriteHeader(401)
			_, _ = io.WriteString(w, `{"StatusCode":"Unauthenticated","Detail":"bad client"}`)
			return
		}
		tok := fakeJWT(map[string]any{"sub": "x", "vatNumber": "10101011C", "http://jinius/claims/taxIdNumber": "10101011C"})
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": tok, "expires_in": 3600})
	})
	mux.HandleFunc("GET /v3/legalEntities", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Query().Get("VatNumber") {
		case "10101011C":
			_, _ = io.WriteString(w, `{"legalEntities":[{"name":"Kerdos Demo Ltd","taxIdNumber":"10101011C","vatNumber":"10101011C",
				"companyRegistrationNumber":"CY10101011","businessUnits":[{"id":"bu1","name":"HQ","address":"1 Makariou Ave",
				"city":"Nicosia","postcode":"1065","countryCode":"CY"}]}]}`)
		default:
			w.WriteHeader(404)
		}
	})
	mux.HandleFunc("POST /v3/invoices", func(w http.ResponseWriter, r *http.Request) {
		var d document
		if err := json.NewDecoder(r.Body).Decode(&d); err != nil {
			t.Errorf("bad JSON: %v", err)
		}
		f.lastBody = d
		if _, ok := f.created[d.DocumentNumber]; ok {
			w.WriteHeader(409)
			_, _ = io.WriteString(w, `{"StatusCode":"AlreadyExists","Detail":"An Invoice with the provided Invoice Number already exists"}`)
			return
		}
		if d.RecipientVatNumber == "UNKNOWN" {
			w.WriteHeader(404)
			_, _ = io.WriteString(w, `{"StatusCode":"NotFound","Detail":"No Legal Entity found"}`)
			return
		}
		d.ID, d.Status = "jin-"+d.DocumentNumber, "WaitingApproval"
		f.created[d.DocumentNumber] = d
		w.WriteHeader(201)
		_ = json.NewEncoder(w).Encode(d)
	})
	mux.HandleFunc("GET /v3/invoices/receivable", func(w http.ResponseWriter, r *http.Request) {
		var out documentList
		for _, d := range f.created {
			if n := r.URL.Query().Get("documentNumber"); n == "" || n == d.DocumentNumber {
				out.Documents = append(out.Documents, d)
			}
		}
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("POST /v3/invoices/{id}/attachPdf", func(w http.ResponseWriter, r *http.Request) {
		file, hdr, err := r.FormFile("file")
		if err != nil {
			t.Errorf("no file part: %v", err)
			w.WriteHeader(400)
			return
		}
		b, _ := io.ReadAll(file)
		if hdr.Filename == "" {
			t.Error("no filename")
		}
		f.pdfs[r.PathValue("id")] = b
		_, _ = io.WriteString(w, `{"fileId":"f1"}`)
	})
	mux.HandleFunc("GET /v3/invoices/{id}", func(w http.ResponseWriter, r *http.Request) {
		for _, d := range f.created {
			if d.ID == r.PathValue("id") {
				d.Status = "Paid"
				_ = json.NewEncoder(w).Encode(d)
				return
			}
		}
		w.WriteHeader(404)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return f, srv
}

func sampleInvoice() Invoice {
	lines := []Line{
		{Description: "Plumbing work", QuantityMilli: 3000, Unit: UnitCode("hour"), UnitPriceCents: 4000, TaxCode: "NineteenPercent"},
		{Description: "Pipe fittings", QuantityMilli: 1500, Unit: UnitCode("item"), UnitPriceCents: 333, TaxCode: "FivePercent"},
		{Description: "Training (exempt)", QuantityMilli: 1000, UnitPriceCents: 5000, TaxCode: "Exempted"},
	}
	for i := range lines {
		lines[i].NetCents = (lines[i].QuantityMilli*lines[i].UnitPriceCents*2 + 1000) / 2000
		lines[i].VATCents = VATCents(lines[i].NetCents, lines[i].TaxCode)
	}
	return Invoice{ID: "1", Number: "KRD-2026-0007", PayToken: "tok", IssueDate: time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC),
		DueDate: time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC), Lines: lines,
		Recipient: Party{Name: "Kostas Plumbing", VATNumber: "10101010C", TaxID: "10101010C"},
		PDF:       []byte("%PDF-1.4 fake"), PDFName: "KRD-2026-0007.pdf"}
}

func TestDeliverIssuesInvoiceWithCorrectVAT(t *testing.T) {
	f, srv := newFake(t)
	c := &HTTP{Tokens: &TokenSource{BaseURL: srv.URL, ClientID: "id", ClientSecret: "s3cret"}, PublicURL: "http://app"}
	d, err := c.Deliver(context.Background(), sampleInvoice())
	if err != nil {
		t.Fatal(err)
	}
	if d.ExternalID != "jin-KRD-2026-0007" || d.Provider != "jinius" || d.PaymentLinkURL != "http://app/pay/tok" || len(d.Warnings) != 0 {
		t.Fatalf("delivery = %+v", d)
	}
	b := f.lastBody
	// 3 h × 40.00 = 120.00, VAT 19% 22.80; 1.5 × 3.33 = 4.995 → 5.00, VAT 5% 0.25; 50.00 exempt.
	if b.Net != "175.00" || b.VatAmount != "23.05" || b.TotalAmount != "198.05" || b.Initial != "175.00" || b.Discount != "0.00" {
		t.Fatalf("totals net=%s vat=%s total=%s initial=%s", b.Net, b.VatAmount, b.TotalAmount, b.Initial)
	}
	if b.LineItems[1].LineTotal != "5.25" || b.LineItems[1].Quantity != "1.5" || b.LineItems[1].Price != "3.33" || b.LineItems[0].Unit != "Hours" {
		t.Fatalf("line 2 = %+v", b.LineItems[1])
	}
	if len(b.VatExemptionReasons) != 1 || b.VatExemptionReasons[0].TaxPercentageCode != "Exempted" {
		t.Fatalf("exemptions = %+v", b.VatExemptionReasons)
	}
	// Issuer comes from the token claims + Legal Entity Search.
	if b.IssuerVatNumber != "10101011C" || b.IssuerCompanyRegistrationNumber != "CY10101011" || b.IssuerLegalEntityDetails == nil ||
		b.IssuerLegalEntityDetails.RegisteredAddressCity != "Nicosia" {
		t.Fatalf("issuer = %+v %+v", b, b.IssuerLegalEntityDetails)
	}
	if b.IssueDate != "2026-11-28T00:00:00Z" || b.DocumentNumber != "KRD-2026-0007" {
		t.Fatalf("dates/number: %s %s", b.IssueDate, b.DocumentNumber)
	}
	if string(f.pdfs["jin-KRD-2026-0007"]) != "%PDF-1.4 fake" {
		t.Fatal("PDF not attached")
	}
	// Same number again: 409, then the existing document is used.
	d2, err := c.Deliver(context.Background(), sampleInvoice())
	if err != nil || d2.ExternalID != d.ExternalID {
		t.Fatalf("redeliver: %+v %v", d2, err)
	}
	st, err := c.InvoiceStatus(context.Background(), d.ExternalID)
	if err != nil || st != StatusPaid {
		t.Fatalf("status %q %v", st, err)
	}
}

func TestDeliverRecipientNotOnJinius(t *testing.T) {
	_, srv := newFake(t)
	c := &HTTP{Tokens: &TokenSource{BaseURL: srv.URL, ClientID: "id", ClientSecret: "s3cret"}}
	inv := sampleInvoice()
	inv.Recipient = Party{Name: "Cash client", VATNumber: "only-one"}
	if _, err := c.Deliver(context.Background(), inv); !errors.Is(err, ErrRecipientNotOnJinius) {
		t.Fatalf("one id: %v", err)
	}
	inv.Recipient = Party{VATNumber: "UNKNOWN", TaxID: "X"}
	if _, err := c.Deliver(context.Background(), inv); !errors.Is(err, ErrRecipientNotOnJinius) {
		t.Fatalf("404: %v", err)
	}
}

func TestSelfFallsBackToEnv(t *testing.T) {
	_, srv := newFake(t)
	c := &HTTP{Tokens: &TokenSource{BaseURL: srv.URL, ClientID: "id", ClientSecret: "s3cret"},
		Issuer: Party{VATNumber: "10101011C", RegNumber: "CY10101011", Name: "Override Name"}}
	p, err := c.Self(context.Background())
	if err != nil || p.Name != "Override Name" || p.City != "Nicosia" || p.TaxID != "10101011C" {
		t.Fatalf("%+v %v", p, err)
	}
}

func TestClaimsParty(t *testing.T) {
	p := ClaimsParty(fakeJWT(map[string]any{"legal_entity": map[string]any{"vat_number": "V1", "tic": "T1", "company_registration_number": "R1", "legalEntityName": "Acme"}}))
	if p.VATNumber != "V1" || p.TaxID != "T1" || p.RegNumber != "R1" || p.Name != "Acme" {
		t.Fatalf("%+v", p)
	}
	if !strings.Contains(string(money(-5)), "-0.05") || money(12345) != "123.45" {
		t.Fatal("money")
	}
}

func TestVATRounding(t *testing.T) {
	cases := []struct {
		net  int64
		code string
		want int64
	}{{10000, "NineteenPercent", 1900}, {50, "NineteenPercent", 10}, {10, "FivePercent", 1}, {9, "FivePercent", 0}, {11111, "NinePercent", 1000}, {500, "Exempted", 0}, {-1000, "NineteenPercent", -190}}
	for _, c := range cases {
		if got := VATCents(c.net, c.code); got != c.want {
			t.Errorf("VATCents(%d,%s)=%d want %d", c.net, c.code, got, c.want)
		}
	}
	for in, want := range map[string]string{"19.00": "NineteenPercent", "9": "NinePercent", "5.0": "FivePercent", "0.00": "None", "3": "ThreePercent"} {
		if got, ok := TaxCodeForRate(in); !ok || got != want {
			t.Errorf("rate %s → %s", in, got)
		}
	}
	if _, ok := TaxCodeForRate("7"); ok {
		t.Error("7% is not a Cyprus rate")
	}
}

func TestDeliverWithoutKnownIssuer(t *testing.T) {
	f, srv := newFake(t)
	// A token without taxation claims: Self can't work, delivery still goes through.
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/token", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": fakeJWT(map[string]any{"sub": "x"}), "expires_in": 3600})
	})
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req, _ := http.NewRequest(r.Method, srv.URL+r.URL.String(), r.Body)
		req.Header = r.Header
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			w.WriteHeader(502)
			return
		}
		defer resp.Body.Close()
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	proxy := httptest.NewServer(mux)
	defer proxy.Close()
	c := &HTTP{Tokens: &TokenSource{BaseURL: proxy.URL, ClientID: "id", ClientSecret: "s3cret"}}
	d, err := c.Deliver(context.Background(), sampleInvoice())
	if err != nil || d.ExternalID == "" || len(d.Warnings) == 0 {
		t.Fatalf("%+v %v", d, err)
	}
	if f.lastBody.IssuerVatNumber != "" {
		t.Fatal("issuer should be left to Jinius")
	}
}
