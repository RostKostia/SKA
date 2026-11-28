package httpapi_test

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/RostKostia/SKA/backend/internal/ai"
	"github.com/RostKostia/SKA/backend/internal/app"
	"github.com/RostKostia/SKA/backend/internal/httpapi"
	"github.com/RostKostia/SKA/backend/internal/jinius"
)

// newDevServer starts the API with dev auth (every request is the owner) on a freshly reset demo
// database. It skips unless KERDOS_TEST_DATABASE_URL names a migrated database the test may reset.
func newDevServer(t *testing.T) (*browser, *app.App, *sql.DB) {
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
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	a := &app.App{DB: db, Log: quiet, Parser: ai.Rules{}, Deliverer: jinius.Mock{PublicURL: "http://front"}, Mailer: &switchMailer{},
		PublicURL: "http://front", Demo: true, SeedFile: "../../../db/seed/sample.sql", FeeBP: 150}
	srv := httptest.NewServer((&httpapi.Server{App: a, Log: quiet, AuthMode: "dev", PublicURL: "http://front"}).Handler())
	t.Cleanup(srv.Close)
	if err := a.ResetDemo(context.Background()); err != nil {
		t.Fatal(err)
	}
	return &browser{t: t, base: srv.URL, http: &http.Client{}}, a, db
}

// campaignChatPath opens the campaign of an open receivable and returns the path of its chat: chats
// belong to campaigns, so every conversation in these tests happens in one.
func campaignChatPath(t *testing.T, call func(method, path string, body any, want int, out any), db *sql.DB) string {
	t.Helper()
	var invoiceID string
	if err := db.QueryRow(`SELECT id::text FROM invoices WHERE direction = 'receivable' AND status = 'sent' ORDER BY due_date DESC LIMIT 1`).Scan(&invoiceID); err != nil {
		t.Fatal(err)
	}
	var out struct {
		Campaign struct {
			ID string `json:"id"`
		} `json:"campaign"`
	}
	call("POST", "/api/invoices/"+invoiceID+"/campaign", nil, 200, &out)
	return "/api/campaigns/" + out.Campaign.ID + "/chat"
}
