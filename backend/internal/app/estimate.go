package app

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"

	"github.com/RostKostia/SKA/backend/internal/money"
)

// The estimate learns the owner's usual spending from 6 full months of bank history and shows a
// range for the balance. It is advice only: nothing else in Kerdos (headline, chat, offers)
// reads it. The rules live in the database (estimate_status, estimate_costs, estimate_band).

const (
	EstimateHorizonDays = 90
	estimateHardDays    = 30
	estimateMethod      = "Starts from the Forecast (bank balance, bills, unpaid invoices and known cash flows). Adds your usual spending per category, learned from your last %d full months of bank history, between the cheapest and the dearest month. Anything already covered by a known bill or cash flow is not counted twice. Money coming in is not estimated."
)

// EstimateWindows are the history lengths, in months, the owner can choose from. 6 is the default.
var EstimateWindows = []int{6, 12, 18, 24}

func validWindow(months int) bool {
	for _, w := range EstimateWindows {
		if w == months {
			return true
		}
	}
	return false
}

type EstimateBandPoint struct {
	Day       int64 `json:"day"`
	Date      Date  `json:"date"`
	LowCents  int64 `json:"low_cents"`
	HighCents int64 `json:"high_cents"`
}

type EstimateCost struct {
	Day         int64  `json:"day"`
	Date        Date   `json:"date"`
	Category    string `json:"category"`
	Rhythm      string `json:"rhythm"` // monthly, every_months or one_off
	EveryMonths *int64 `json:"every_months"`
	LowCents    int64  `json:"low_cents"`
	HighCents   int64  `json:"high_cents"`
	Late        bool   `json:"late"`
	Reason      string `json:"reason"`
}

type EstimateCovered struct {
	Date      Date   `json:"date"`
	Category  string `json:"category"`
	CoveredBy string `json:"covered_by"`
}

type EstimateLowest struct {
	Date      Date  `json:"date"`
	LowCents  int64 `json:"low_cents"`
	HighCents int64 `json:"high_cents"`
}

type Estimate struct {
	Status            string              `json:"status"`          // ready or collecting
	HistoryMonths     int                 `json:"history_months"`  // the window this estimate learned from
	HistoryOptions    []int               `json:"history_options"` // 6, 12, 18, 24
	MonthsHave        int64               `json:"months_have"`     // full months of bank history, at most 24
	MonthsNeeded      int64               `json:"months_needed"`
	Today             Date                `json:"today"`
	HorizonDays       int                 `json:"horizon_days"`
	StartBalanceCents int64               `json:"start_balance_cents"`
	HardPoints        []ForecastPoint     `json:"hard_points"`
	Events            []ForecastEvent     `json:"events"` // the Forecast's known money in and out over all 90 days, for filtering
	Band              []EstimateBandPoint `json:"band"`
	Costs             []EstimateCost      `json:"costs"`
	Covered           []EstimateCovered   `json:"covered"`
	Lowest            *EstimateLowest     `json:"lowest"`
	Method            string              `json:"method"`
}

// Estimate returns the spending estimate for the next 90 days learned from the last months
// (6, 12, 18 or 24) of bank history, or status "collecting" until there is that much history.
func (a *App) Estimate(ctx context.Context, months int) (Estimate, error) {
	if !validWindow(months) {
		return Estimate{}, &Error{http.StatusBadRequest, "bad_window", "months must be 6, 12, 18 or 24"}
	}
	e := Estimate{HorizonDays: EstimateHorizonDays, HistoryMonths: months, HistoryOptions: EstimateWindows,
		Events: []ForecastEvent{}, Band: []EstimateBandPoint{}, Costs: []EstimateCost{}, Covered: []EstimateCovered{}, Method: fmt.Sprintf(estimateMethod, months)}
	hard, err := a.Forecast(ctx, estimateHardDays)
	if err != nil {
		return e, err
	}
	e.Today, e.StartBalanceCents, e.HardPoints = hard.Today, hard.StartBalanceCents, hard.Points

	var ready bool
	if err := a.DB.QueryRowContext(ctx, `SELECT ready, months_have, months_needed FROM estimate_status($1)`, months).
		Scan(&ready, &e.MonthsHave, &e.MonthsNeeded); err != nil {
		return e, err
	}
	if !ready {
		e.Status = "collecting"
		return e, nil
	}
	e.Status = "ready"
	if e.Events, err = a.forecastEvents(ctx, EstimateHorizonDays); err != nil {
		return e, err
	}

	rows, err := a.DB.QueryContext(ctx, `SELECT day, on_date, low_cents, high_cents FROM estimate_band($1, $2)`, EstimateHorizonDays, months)
	if err != nil {
		return e, err
	}
	for rows.Next() {
		var p EstimateBandPoint
		if err := rows.Scan(&p.Day, &p.Date.Time, &p.LowCents, &p.HighCents); err != nil {
			rows.Close()
			return e, err
		}
		e.Band = append(e.Band, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return e, err
	}

	rows, err = a.DB.QueryContext(ctx, `SELECT day, on_date, category, rhythm, every_months, low_cents, high_cents, late, covered_by
		FROM estimate_costs($1, $2) ORDER BY on_date, category`, EstimateHorizonDays, months)
	if err != nil {
		return e, err
	}
	for rows.Next() {
		var c EstimateCost
		var every sql.NullInt64
		var covered sql.NullString
		if err := rows.Scan(&c.Day, &c.Date.Time, &c.Category, &c.Rhythm, &every, &c.LowCents, &c.HighCents, &c.Late, &covered); err != nil {
			rows.Close()
			return e, err
		}
		if every.Valid {
			c.EveryMonths = &every.Int64
		}
		if covered.Valid {
			e.Covered = append(e.Covered, EstimateCovered{Date: c.Date, Category: c.Category, CoveredBy: covered.String})
			continue
		}
		c.Reason = costReason(c)
		e.Costs = append(e.Costs, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return e, err
	}
	e.Lowest = lowestRange(e.Band)
	return e, nil
}

// lowestRange is the lowest the balance gets: its date and value on the low edge, and the
// lowest value on the high edge, so "between €X and €Y" covers both edges.
func lowestRange(band []EstimateBandPoint) *EstimateLowest {
	if len(band) == 0 {
		return nil
	}
	l := EstimateLowest{Date: band[0].Date, LowCents: band[0].LowCents, HighCents: band[0].HighCents}
	for _, p := range band[1:] {
		if p.LowCents < l.LowCents {
			l.Date, l.LowCents = p.Date, p.LowCents
		}
		if p.HighCents < l.HighCents {
			l.HighCents = p.HighCents
		}
	}
	return &l
}

func costReason(c EstimateCost) string {
	amount := "about " + money.Format(c.HighCents)
	if c.LowCents != c.HighCents {
		amount = money.Format(c.LowCents) + " to " + money.Format(c.HighCents)
	}
	switch c.Rhythm {
	case "monthly":
		return fmt.Sprintf("%s every month, %s", c.Category, amount)
	case "every_months":
		if c.EveryMonths != nil {
			return fmt.Sprintf("%s every %d months, %s", c.Category, *c.EveryMonths, amount)
		}
	}
	return fmt.Sprintf("%s with no steady rhythm: counted once, up to %s", c.Category, money.Format(c.HighCents))
}
