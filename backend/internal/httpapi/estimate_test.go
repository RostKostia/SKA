package httpapi_test

import (
	"database/sql"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/RostKostia/SKA/backend/internal/ai"
	"github.com/RostKostia/SKA/backend/internal/app"
	"github.com/RostKostia/SKA/backend/internal/httpapi"
	"github.com/RostKostia/SKA/backend/internal/jinius"
)

// TestEstimate checks GET /api/estimate on the sample data. It needs a migrated database that
// it may reset: KERDOS_TEST_DATABASE_URL, as for TestDemoStory.
func TestEstimate(t *testing.T) {
	dsn := os.Getenv("KERDOS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set KERDOS_TEST_DATABASE_URL to a migrated database this test may reset")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	a := &app.App{DB: db, Log: quiet, Parser: ai.Rules{}, Deliverer: jinius.Mock{PublicURL: "http://front"}, Mailer: &captureMailer{},
		PublicURL: "http://front", Demo: true, SeedFile: "../../../db/seed/sample.sql", FeeBP: 150}
	srv := httptest.NewServer((&httpapi.Server{App: a, Log: quiet, AuthMode: "dev", PublicURL: "http://front"}).Handler())
	defer srv.Close()
	c := api{t, srv.URL}
	c.do("POST", "/api/demo/reset", nil, 200, nil)

	var e app.Estimate
	c.do("GET", "/api/estimate", nil, 200, &e)
	if e.Status != "ready" || e.HistoryMonths != 6 || e.MonthsHave != 24 || e.MonthsNeeded != 0 || e.HorizonDays != 90 {
		t.Fatalf("status: %+v", e)
	}
	if len(e.HardPoints) != 31 || len(e.Band) != 91 || e.Lowest == nil {
		t.Fatalf("hard %d points, band %d points, lowest %v", len(e.HardPoints), len(e.Band), e.Lowest)
	}
	if e.Band[0].LowCents != e.StartBalanceCents || e.Band[0].HighCents != e.StartBalanceCents {
		t.Errorf("band starts at %+v, balance %d", e.Band[0], e.StartBalanceCents)
	}
	for _, p := range e.Band {
		if p.LowCents > p.HighCents {
			t.Fatalf("low edge above high edge: %+v", p)
		}
	}
	// Known money in and out comes with categories, for the page's filter.
	cats := map[string]bool{}
	for _, ev := range e.Events {
		cats[ev.Category] = true
	}
	if !cats["Income"] || !cats["Rent"] || !cats["Insurance"] {
		t.Errorf("event categories: %v", cats)
	}

	// The seed's open rent and insurance bills stand in for the predicted ones.
	covered := map[string]bool{}
	for _, cv := range e.Covered {
		covered[cv.Category] = true
	}
	if !covered["Rent"] || !covered["Insurance"] {
		t.Errorf("covered: %+v", e.Covered)
	}
	for _, cost := range e.Costs {
		if cost.Reason == "" || !strings.Contains(cost.Reason, cost.Category) {
			t.Errorf("cost without a reason: %+v", cost)
		}
		if cost.Category == "Income" {
			t.Errorf("income predicted: %+v", cost)
		}
	}

	// A longer window sees the yearly tax; an unknown window is refused.
	var e24 app.Estimate
	c.do("GET", "/api/estimate?months=24", nil, 200, &e24)
	foundTax := false
	for _, cost := range e24.Costs {
		if cost.Category == "Tax" && cost.Rhythm == "every_months" && cost.EveryMonths != nil && *cost.EveryMonths == 12 {
			foundTax = true
		}
	}
	if e24.HistoryMonths != 24 || !foundTax {
		t.Errorf("24-month estimate: window %d, tax found %v", e24.HistoryMonths, foundTax)
	}
	c.do("GET", "/api/estimate?months=9", nil, 400, nil)

	// The hard forecast is untouched by the estimate.
	var f app.Forecast
	c.do("GET", "/api/forecast", nil, 200, &f)
	if f.Shortfall == nil || f.Shortfall.LowestDay != 12 || f.Shortfall.ShortfallCents != 80000 {
		t.Errorf("hard forecast changed: %+v", f.Shortfall)
	}
}
