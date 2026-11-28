// Package sheetstest is an in-memory Google Sheets and Drive for tests: just the calls package
// sheets makes, with Google's rules that matter here (grid limits, frozen rows, batchUpdate is
// all or nothing, a bad token gets 401).
package sheetstest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
)

type Sheet struct {
	ID       int64
	Title    string
	Rows     int
	Cols     int
	Frozen   int
	Locks    []string // protected range descriptions
	Warnings []bool   // warningOnly, per lock
	Cells    map[[2]int]map[string]any
}

type Spreadsheet struct {
	ID, URL, Title, Locale, TimeZone string
	Trashed                          bool
	Sheets                           []*Sheet
}

type Fake struct {
	mu     sync.Mutex
	Tokens map[string]bool // access tokens Google accepts
	Docs   map[string]*Spreadsheet
	Calls  []string // "METHOD path", in order
	n      int
}

func New() *Fake { return &Fake{Tokens: map[string]bool{}, Docs: map[string]*Spreadsheet{}} }

func (f *Fake) Allow(token string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Tokens[token] = true
}

func (f *Fake) Revoke(token string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.Tokens, token)
}

func writeErr(w http.ResponseWriter, code int, status, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": code, "status": status, "message": msg}})
}

func (f *Fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, r.Method+" "+r.URL.Path)
	if !f.Tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")] {
		writeErr(w, 401, "UNAUTHENTICATED", "Request had invalid authentication credentials.")
		return
	}
	path := r.URL.Path
	switch {
	case r.Method == "GET" && strings.HasPrefix(path, "/drive/v3/files/"):
		doc := f.Docs[strings.TrimPrefix(path, "/drive/v3/files/")]
		if doc == nil {
			writeErr(w, 404, "NOT_FOUND", "File not found.")
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"trashed": doc.Trashed})
	case r.Method == "POST" && path == "/v4/spreadsheets":
		f.create(w, r)
	case r.Method == "GET" && strings.HasPrefix(path, "/v4/spreadsheets/") && strings.HasSuffix(path, "/values:batchGet"):
		f.batchGet(w, r, strings.TrimSuffix(strings.TrimPrefix(path, "/v4/spreadsheets/"), "/values:batchGet"))
	case r.Method == "GET" && strings.HasPrefix(path, "/v4/spreadsheets/"):
		doc := f.Docs[strings.TrimPrefix(path, "/v4/spreadsheets/")]
		if doc == nil {
			writeErr(w, 404, "NOT_FOUND", "Requested entity was not found.")
			return
		}
		_ = json.NewEncoder(w).Encode(describe(doc))
	case r.Method == "POST" && strings.HasPrefix(path, "/v4/spreadsheets/") && strings.HasSuffix(path, ":batchUpdate"):
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/v4/spreadsheets/"), ":batchUpdate")
		f.batchUpdate(w, r, id)
	default:
		writeErr(w, 404, "NOT_FOUND", "no such fake endpoint")
	}
}

func describe(doc *Spreadsheet) map[string]any {
	sheets := []any{}
	for _, s := range doc.Sheets {
		locks := []any{}
		for _, d := range s.Locks {
			locks = append(locks, map[string]any{"description": d})
		}
		sheets = append(sheets, map[string]any{"properties": map[string]any{"sheetId": s.ID, "title": s.Title,
			"gridProperties": map[string]any{"rowCount": s.Rows, "columnCount": s.Cols}}, "protectedRanges": locks})
	}
	return map[string]any{"spreadsheetId": doc.ID, "spreadsheetUrl": doc.URL, "sheets": sheets}
}

func (f *Fake) create(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Properties struct{ Title, Locale, TimeZone string } `json:"properties"`
		Sheets     []struct {
			Properties struct {
				SheetID int64  `json:"sheetId"`
				Title   string `json:"title"`
			} `json:"properties"`
		} `json:"sheets"`
	}
	raw, _ := io.ReadAll(r.Body)
	if err := json.Unmarshal(raw, &in); err != nil {
		writeErr(w, 400, "INVALID_ARGUMENT", err.Error())
		return
	}
	f.n++
	id := fmt.Sprintf("sheet-%d", f.n)
	doc := &Spreadsheet{ID: id, URL: "https://docs.google.com/spreadsheets/d/" + id + "/edit", Title: in.Properties.Title,
		Locale: in.Properties.Locale, TimeZone: in.Properties.TimeZone}
	for _, s := range in.Sheets {
		doc.Sheets = append(doc.Sheets, &Sheet{ID: s.Properties.SheetID, Title: s.Properties.Title, Rows: 1000, Cols: 26, Cells: map[[2]int]map[string]any{}})
	}
	if len(doc.Sheets) == 0 {
		doc.Sheets = []*Sheet{{ID: 0, Title: "Sheet1", Rows: 1000, Cols: 26, Cells: map[[2]int]map[string]any{}}}
	}
	f.Docs[id] = doc
	_ = json.NewEncoder(w).Encode(describe(doc))
}

func (f *Fake) batchUpdate(w http.ResponseWriter, r *http.Request, id string) {
	doc := f.Docs[id]
	if doc == nil {
		writeErr(w, 404, "NOT_FOUND", "Requested entity was not found.")
		return
	}
	var in struct {
		Requests []map[string]json.RawMessage `json:"requests"`
	}
	raw, _ := io.ReadAll(r.Body)
	if err := json.Unmarshal(raw, &in); err != nil {
		writeErr(w, 400, "INVALID_ARGUMENT", err.Error())
		return
	}
	work := clone(doc)
	for i, req := range in.Requests {
		if err := apply(work, req); err != nil {
			writeErr(w, 400, "INVALID_ARGUMENT", fmt.Sprintf("Invalid requests[%d]: %v", i, err))
			return // all or nothing, like Google
		}
	}
	f.Docs[id] = work
	_ = json.NewEncoder(w).Encode(map[string]any{"spreadsheetId": id})
}

type gridProps struct {
	RowCount       *int `json:"rowCount"`
	ColumnCount    *int `json:"columnCount"`
	FrozenRowCount *int `json:"frozenRowCount"`
}

func apply(doc *Spreadsheet, req map[string]json.RawMessage) error {
	for name, body := range req {
		switch name {
		case "addSheet":
			var in struct {
				Properties struct {
					SheetID *int64    `json:"sheetId"`
					Title   string    `json:"title"`
					Grid    gridProps `json:"gridProperties"`
				} `json:"properties"`
			}
			if err := json.Unmarshal(body, &in); err != nil {
				return err
			}
			for _, s := range doc.Sheets {
				if s.Title == in.Properties.Title {
					return fmt.Errorf("a sheet with the name %q already exists", s.Title)
				}
				if in.Properties.SheetID != nil && s.ID == *in.Properties.SheetID {
					return fmt.Errorf("sheet id %d already exists", s.ID)
				}
			}
			s := &Sheet{Title: in.Properties.Title, Rows: 1000, Cols: 26, Cells: map[[2]int]map[string]any{}}
			if in.Properties.SheetID != nil {
				s.ID = *in.Properties.SheetID
			}
			if err := setGrid(s, in.Properties.Grid); err != nil {
				return err
			}
			doc.Sheets = append(doc.Sheets, s)
		case "updateSheetProperties":
			var in struct {
				Properties struct {
					SheetID int64     `json:"sheetId"`
					Grid    gridProps `json:"gridProperties"`
				} `json:"properties"`
				Fields string `json:"fields"`
			}
			if err := json.Unmarshal(body, &in); err != nil {
				return err
			}
			s := doc.sheet(in.Properties.SheetID)
			if s == nil {
				return fmt.Errorf("no grid with id: %d", in.Properties.SheetID)
			}
			for _, f := range strings.Split(in.Fields, ",") { // Google's update masks are dotted paths
				if f != "*" && !strings.HasPrefix(f, "gridProperties.") && f != "title" {
					return fmt.Errorf("bad field mask %q", in.Fields)
				}
			}
			if err := setGrid(s, in.Properties.Grid); err != nil {
				return err
			}
		case "updateCells":
			var in struct {
				Start struct {
					SheetID     int64 `json:"sheetId"`
					RowIndex    int   `json:"rowIndex"`
					ColumnIndex int   `json:"columnIndex"`
				} `json:"start"`
				Rows []struct {
					Values []map[string]any `json:"values"`
				} `json:"rows"`
				Fields string `json:"fields"`
			}
			if err := json.Unmarshal(body, &in); err != nil {
				return err
			}
			s := doc.sheet(in.Start.SheetID)
			if s == nil {
				return fmt.Errorf("no grid with id: %d", in.Start.SheetID)
			}
			for i, row := range in.Rows {
				for j, v := range row.Values {
					r, c := in.Start.RowIndex+i, in.Start.ColumnIndex+j
					if r >= s.Rows || c >= s.Cols {
						return fmt.Errorf("range (%d,%d) exceeds grid limits (%d rows, %d columns)", r, c, s.Rows, s.Cols)
					}
					if uev, ok := v["userEnteredValue"].(map[string]any); ok {
						if _, formula := uev["formulaValue"]; formula {
							return fmt.Errorf("unexpected formula in (%d,%d)", r, c)
						}
					}
					if len(v) == 0 {
						delete(s.Cells, [2]int{r, c})
					} else {
						s.Cells[[2]int{r, c}] = v
					}
				}
			}
		case "addProtectedRange":
			var in struct {
				ProtectedRange struct {
					Range struct {
						SheetID int64 `json:"sheetId"`
					} `json:"range"`
					Description string `json:"description"`
					WarningOnly bool   `json:"warningOnly"`
				} `json:"protectedRange"`
			}
			if err := json.Unmarshal(body, &in); err != nil {
				return err
			}
			s := doc.sheet(in.ProtectedRange.Range.SheetID)
			if s == nil {
				return fmt.Errorf("no grid with id: %d", in.ProtectedRange.Range.SheetID)
			}
			s.Locks = append(s.Locks, in.ProtectedRange.Description)
			s.Warnings = append(s.Warnings, in.ProtectedRange.WarningOnly)
		case "setDataValidation":
			var in struct {
				Range struct {
					SheetID int64 `json:"sheetId"`
				} `json:"range"`
				Rule struct {
					Condition struct {
						Type string `json:"type"`
					} `json:"condition"`
				} `json:"rule"`
			}
			if err := json.Unmarshal(body, &in); err != nil {
				return err
			}
			if doc.sheet(in.Range.SheetID) == nil || in.Rule.Condition.Type == "" {
				return fmt.Errorf("bad data validation")
			}
		case "repeatCell":
			var in struct {
				Range struct {
					SheetID int64 `json:"sheetId"`
				} `json:"range"`
				Fields string `json:"fields"`
			}
			if err := json.Unmarshal(body, &in); err != nil {
				return err
			}
			if doc.sheet(in.Range.SheetID) == nil || in.Fields == "" {
				return fmt.Errorf("bad repeatCell")
			}
		case "appendDimension":
			var in struct {
				SheetID   int64  `json:"sheetId"`
				Dimension string `json:"dimension"`
				Length    int    `json:"length"`
			}
			if err := json.Unmarshal(body, &in); err != nil {
				return err
			}
			sh := doc.sheet(in.SheetID)
			if sh == nil || in.Length < 1 {
				return fmt.Errorf("bad appendDimension")
			}
			if in.Dimension == "COLUMNS" {
				sh.Cols += in.Length
			} else {
				sh.Rows += in.Length
			}
		case "autoResizeDimensions":
			var in struct {
				Dimensions struct {
					SheetID int64 `json:"sheetId"`
				} `json:"dimensions"`
			}
			if err := json.Unmarshal(body, &in); err != nil {
				return err
			}
			if doc.sheet(in.Dimensions.SheetID) == nil {
				return fmt.Errorf("no grid with id: %d", in.Dimensions.SheetID)
			}
		default:
			return fmt.Errorf("the fake doesn't support %s", name)
		}
	}
	return nil
}

func setGrid(s *Sheet, g gridProps) error {
	if g.RowCount != nil {
		s.Rows = *g.RowCount
	}
	if g.ColumnCount != nil {
		s.Cols = *g.ColumnCount
	}
	if g.FrozenRowCount != nil {
		s.Frozen = *g.FrozenRowCount
	}
	if s.Rows < 1 || s.Cols < 1 {
		return fmt.Errorf("a sheet needs at least one row and one column")
	}
	if s.Frozen >= s.Rows {
		return fmt.Errorf("you can't freeze all visible rows on the sheet")
	}
	for k := range s.Cells {
		if k[0] >= s.Rows || k[1] >= s.Cols {
			delete(s.Cells, k)
		}
	}
	return nil
}

func (d *Spreadsheet) sheet(id int64) *Sheet {
	for _, s := range d.Sheets {
		if s.ID == id {
			return s
		}
	}
	return nil
}

func clone(d *Spreadsheet) *Spreadsheet {
	c := *d
	c.Sheets = nil
	for _, s := range d.Sheets {
		cs := *s
		cs.Locks = append([]string{}, s.Locks...)
		cs.Warnings = append([]bool{}, s.Warnings...)
		cs.Cells = map[[2]int]map[string]any{}
		for k, v := range s.Cells {
			cs.Cells[k] = v
		}
		c.Sheets = append(c.Sheets, &cs)
	}
	return &c
}

// batchGet returns cell values like Google's UNFORMATTED_VALUE: numbers as numbers, text as
// text, trailing empty cells and rows left out.
func (f *Fake) batchGet(w http.ResponseWriter, r *http.Request, id string) {
	doc := f.Docs[id]
	if doc == nil {
		writeErr(w, 404, "NOT_FOUND", "Requested entity was not found.")
		return
	}
	var ranges []any
	for _, rg := range r.URL.Query()["ranges"] {
		title := strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(rg, "'"), "'"), "''", "'")
		s := doc.Tab(title)
		if s == nil {
			writeErr(w, 400, "INVALID_ARGUMENT", "Unable to parse range: "+rg)
			return
		}
		var values [][]any
		for row := 0; row < s.Rows; row++ {
			var vals []any
			for col := 0; col < s.Cols; col++ {
				v, _ := s.Cells[[2]int{row, col}]["userEnteredValue"].(map[string]any)
				var cell any = ""
				if str, ok := v["stringValue"].(string); ok {
					cell = str
				} else if n, ok := v["numberValue"].(float64); ok {
					cell = n
				}
				vals = append(vals, cell)
			}
			for len(vals) > 0 && vals[len(vals)-1] == "" {
				vals = vals[:len(vals)-1]
			}
			values = append(values, vals)
		}
		for len(values) > 0 && len(values[len(values)-1]) == 0 {
			values = values[:len(values)-1]
		}
		out := map[string]any{"range": rg, "majorDimension": "ROWS"}
		if len(values) > 0 {
			out["values"] = values
		}
		ranges = append(ranges, out)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"spreadsheetId": id, "valueRanges": ranges})
}

// ---------------------------------------------------------------- helpers for tests

// Type fills a row as a person typing would: strings stay text, float64 are numbers (dates
// are day serials, as Sheets stores a typed date).
func (f *Fake) Type(id, tab string, row int, values ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.Docs[id].Tab(tab)
	for col, v := range values {
		switch x := v.(type) {
		case string:
			if x == "" {
				delete(s.Cells, [2]int{row, col})
			} else {
				s.Cells[[2]int{row, col}] = map[string]any{"userEnteredValue": map[string]any{"stringValue": x}}
			}
		case float64:
			s.Cells[[2]int{row, col}] = map[string]any{"userEnteredValue": map[string]any{"numberValue": x}}
		}
	}
}

func (f *Fake) Doc(id string) *Spreadsheet {
	f.mu.Lock()
	defer f.mu.Unlock()
	if d := f.Docs[id]; d != nil {
		return clone(d)
	}
	return nil
}

func (d *Spreadsheet) Titles() []string {
	var out []string
	for _, s := range d.Sheets {
		out = append(out, s.Title)
	}
	return out
}

func (d *Spreadsheet) Tab(title string) *Sheet {
	for _, s := range d.Sheets {
		if s.Title == title {
			return s
		}
	}
	return nil
}

// Value is a cell as text: the string, or the number as Go formats it, or "" when blank.
func (s *Sheet) Value(row, col int) string {
	v, ok := s.Cells[[2]int{row, col}]["userEnteredValue"].(map[string]any)
	if !ok {
		return ""
	}
	if str, ok := v["stringValue"].(string); ok {
		return str
	}
	if n, ok := v["numberValue"].(float64); ok {
		return fmt.Sprint(n)
	}
	return fmt.Sprint(v)
}

// Format is the cell's number format type (CURRENCY, DATE…), or "".
func (s *Sheet) Format(row, col int) string {
	f, _ := s.Cells[[2]int{row, col}]["userEnteredFormat"].(map[string]any)
	nf, _ := f["numberFormat"].(map[string]any)
	t, _ := nf["type"].(string)
	return t
}

// Table is the tab as text, row by row, up to the last non-empty row.
func (s *Sheet) Table() [][]string {
	last := -1
	for k := range s.Cells {
		if k[0] > last {
			last = k[0]
		}
	}
	out := make([][]string, last+1)
	for r := range out {
		out[r] = make([]string, s.Cols)
		for c := range out[r] {
			out[r][c] = s.Value(r, c)
		}
	}
	return out
}

// Column finds a header in row 0 and returns its index, or -1.
func (s *Sheet) Column(header string) int {
	for c := 0; c < s.Cols; c++ {
		if s.Value(0, c) == header {
			return c
		}
	}
	return -1
}

// Find returns the first row whose cell in the header's column equals value, or -1.
func (s *Sheet) Find(header, value string) int {
	c := s.Column(header)
	if c < 0 {
		return -1
	}
	rows := make([]int, 0)
	for k := range s.Cells {
		if k[1] == c && k[0] > 0 && s.Value(k[0], c) == value {
			rows = append(rows, k[0])
		}
	}
	if len(rows) == 0 {
		return -1
	}
	sort.Ints(rows)
	return rows[0]
}

// Edit changes one cell, as a person typing would.
func (f *Fake) Edit(id, tab string, row, col int, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s := f.Docs[id].Tab(tab); s != nil {
		s.Cells[[2]int{row, col}] = map[string]any{"userEnteredValue": map[string]any{"stringValue": text}}
	}
}

// AddTab adds a person's own tab with one cell.
func (f *Fake) AddTab(id, title, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d := f.Docs[id]
	var max int64
	for _, s := range d.Sheets {
		if s.ID > max {
			max = s.ID
		}
	}
	d.Sheets = append(d.Sheets, &Sheet{ID: max + 1, Title: title, Rows: 1000, Cols: 26,
		Cells: map[[2]int]map[string]any{{0, 0}: {"userEnteredValue": map[string]any{"stringValue": text}}}})
}

func (f *Fake) DeleteTab(id, title string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d := f.Docs[id]
	for i, s := range d.Sheets {
		if s.Title == title {
			d.Sheets = append(d.Sheets[:i], d.Sheets[i+1:]...)
			return
		}
	}
}

func (f *Fake) Trash(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Docs[id].Trashed = true
}

// CallCount counts calls whose "METHOD path" starts with prefix.
func (f *Fake) CallCount(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.Calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}
