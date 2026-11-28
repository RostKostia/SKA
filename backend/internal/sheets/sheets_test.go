package sheets

import (
	"testing"
	"time"
)

func TestCells(t *testing.T) {
	nicosia, err := time.LoadLocation("Europe/Nicosia")
	if err != nil {
		t.Skip("no time zone database")
	}
	cases := []struct {
		name string
		got  Cell
		kind kind
		n    float64
	}{
		{"spreadsheet epoch", Date(time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)), kDate, 0},
		{"a date", Date(time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)), kDate, 46354},
		{"a date's time is ignored", Date(time.Date(2026, 11, 28, 23, 59, 0, 0, nicosia)), kDate, 46354},
		// 22:30 UTC on 27 Nov is 00:30 on 28 Nov in Nicosia (UTC+2 in winter).
		{"an instant in local time", DateTime(time.Date(2026, 11, 27, 22, 30, 0, 0, time.UTC), nicosia), kDateTime, 46354 + 30.0/1440},
		{"cents to euros", Money(-123456), kMoney, -1234.56},
		{"empty text is blank", Text(""), kBlank, 0},
	}
	for _, c := range cases {
		if c.got.k != c.kind || c.got.n != c.n {
			t.Errorf("%s: got kind %d, %v; want kind %d, %v", c.name, c.got.k, c.got.n, c.kind, c.n)
		}
	}
	formula := cellData(Text("=1+1"))
	if v := formula["userEnteredValue"].(map[string]any); v["stringValue"] != "=1+1" || len(v) != 1 {
		t.Errorf("text that looks like a formula: %v", formula)
	}
}

func TestRowDataPadsTheGrid(t *testing.T) {
	tab := Tab{Title: "T", Headers: []string{"A", "B"}, Rows: [][]Cell{{Text("only A")}}}
	rows := rowData(tab, 4)
	if len(rows) != 4 {
		t.Fatalf("rows: %d", len(rows))
	}
	for i, r := range rows {
		vals := r.(map[string]any)["values"].([]any)
		if len(vals) != 2 {
			t.Errorf("row %d has %d cells", i, len(vals))
		}
		for j, v := range vals {
			if v == nil {
				t.Errorf("row %d cell %d is nil", i, j)
			}
		}
	}
}
