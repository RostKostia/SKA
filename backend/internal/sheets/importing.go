package sheets

// The import side: Kerdos creates a template spreadsheet the owner types into, reads it back,
// and writes a result next to each row. Unlike export tabs, template tabs are never rewritten:
// only the header row is locked (warning only), and Kerdos writes nothing but its result column.

import (
	"context"
	"net/http"
	"net/url"
	"strings"
)

// HeaderNote marks the warning-only lock on a template's header row.
const HeaderNote = "Kerdos finds the columns by these names. Type your data from row 2 down."

const templateRows = 1000

// TemplateTab is a tab of the import template. Headers become row 1; Notes (optional, per
// header) show when hovering a header; Choices puts a dropdown on a column. A tab with Rows is
// read-only text (the "How to import" tab) and gets a lock on the whole tab instead.
type TemplateTab struct {
	Title    string
	Headers  []string
	Notes    []string
	Choices  map[int][]string
	TextCols []int // columns formatted as plain text
	Rows     [][]Cell
}

// Template makes sure the import spreadsheet exists with all its tabs. It creates the
// spreadsheet when id is empty or gone, and adds any tab that's missing. Tabs that exist are
// left exactly as they are, data included.
func (c *Client) Template(ctx context.Context, token, id, title, locale, timeZone string, tabs []TemplateTab) (Spreadsheet, error) {
	out := Spreadsheet{ID: id}
	var cur *existing
	if id != "" {
		var err error
		if cur, err = c.lookup(ctx, token, id); err != nil {
			return out, err
		}
	}
	fresh := map[string]bool{}
	if cur == nil {
		plain := make([]Tab, len(tabs))
		for i, t := range tabs {
			plain[i] = Tab{Title: t.Title}
			fresh[t.Title] = true
		}
		made, err := c.create(ctx, token, title, locale, timeZone, plain)
		if err != nil {
			return out, err
		}
		out = Spreadsheet{ID: made.id, URL: made.url, Created: true}
		cur = made.existing
	} else {
		out.URL = cur.url
	}

	var reqs []any
	nextID := int64(2000)
	for _, t := range tabs {
		info, ok := cur.sheets[t.Title]
		if ok && !fresh[t.Title] {
			continue // the owner's data lives here: leave it alone
		}
		rows := templateRows
		if len(t.Rows) > 0 {
			rows = len(t.Rows) + 1
		}
		grid := map[string]any{"rowCount": rows, "columnCount": len(t.Headers), "frozenRowCount": 1}
		if !ok {
			for cur.ids[nextID] {
				nextID++
			}
			info = sheetInfo{id: nextID}
			cur.ids[nextID] = true
			reqs = append(reqs, map[string]any{"addSheet": map[string]any{
				"properties": map[string]any{"sheetId": info.id, "title": t.Title, "gridProperties": grid}}})
		} else {
			reqs = append(reqs, map[string]any{"updateSheetProperties": map[string]any{
				"properties": map[string]any{"sheetId": info.id, "gridProperties": grid},
				"fields":     "gridProperties.rowCount,gridProperties.columnCount,gridProperties.frozenRowCount"}})
		}
		header := make([]any, len(t.Headers))
		for i, h := range t.Headers {
			cell := map[string]any{
				"userEnteredValue":  map[string]any{"stringValue": h},
				"userEnteredFormat": map[string]any{"textFormat": map[string]any{"bold": true}},
			}
			if i < len(t.Notes) && t.Notes[i] != "" {
				cell["note"] = t.Notes[i]
			}
			header[i] = cell
		}
		rowData := []any{map[string]any{"values": header}}
		for _, r := range t.Rows {
			vals := make([]any, len(t.Headers))
			for i := range vals {
				cell := Cell{}
				if i < len(r) {
					cell = r[i]
				}
				vals[i] = cellData(cell)
			}
			rowData = append(rowData, map[string]any{"values": vals})
		}
		reqs = append(reqs, map[string]any{"updateCells": map[string]any{
			"start":  map[string]any{"sheetId": info.id, "rowIndex": 0, "columnIndex": 0},
			"rows":   rowData,
			"fields": "userEnteredValue,userEnteredFormat,note"}})
		lock := map[string]any{"sheetId": info.id, "startRowIndex": 0, "endRowIndex": 1}
		note := HeaderNote
		if len(t.Rows) > 0 {
			lock, note = map[string]any{"sheetId": info.id}, LockNote
		}
		reqs = append(reqs, map[string]any{"addProtectedRange": map[string]any{
			"protectedRange": map[string]any{"range": lock, "description": note, "warningOnly": true}}})
		for col, choices := range t.Choices {
			values := make([]any, len(choices))
			for i, v := range choices {
				values[i] = map[string]any{"userEnteredValue": v}
			}
			reqs = append(reqs, map[string]any{"setDataValidation": map[string]any{
				"range": map[string]any{"sheetId": info.id, "startRowIndex": 1, "endRowIndex": rows,
					"startColumnIndex": col, "endColumnIndex": col + 1},
				"rule": map[string]any{"condition": map[string]any{"type": "ONE_OF_LIST", "values": values},
					"showCustomUi": true, "strict": false}}})
		}
		for _, col := range t.TextCols {
			reqs = append(reqs, map[string]any{"repeatCell": map[string]any{
				"range": map[string]any{"sheetId": info.id, "startRowIndex": 1, "endRowIndex": rows,
					"startColumnIndex": col, "endColumnIndex": col + 1},
				"cell":   map[string]any{"userEnteredFormat": map[string]any{"numberFormat": map[string]any{"type": "TEXT"}}},
				"fields": "userEnteredFormat.numberFormat"}})
		}
		reqs = append(reqs, map[string]any{"autoResizeDimensions": map[string]any{
			"dimensions": map[string]any{"sheetId": info.id, "dimension": "COLUMNS", "startIndex": 0, "endIndex": len(t.Headers)}}})
	}
	if len(reqs) == 0 {
		return out, nil
	}
	err := c.call(ctx, http.MethodPost, c.sheetsURL()+"/v4/spreadsheets/"+url.PathEscape(out.ID)+":batchUpdate", token,
		map[string]any{"requests": reqs}, nil)
	return out, err
}

// ReadTab is one tab as Google returns it: rows of values, numbers as float64 (dates as day
// serials), text as string, trailing blanks trimmed.
type ReadTab struct {
	SheetID int64
	Cols    int
	Values  [][]any
}

// Book is what Read found. Found is false when the spreadsheet is gone.
type Book struct {
	Found bool
	URL   string
	Tabs  map[string]ReadTab // only the tabs that exist
}

// Read returns the values of the named tabs (missing tabs are left out of Book.Tabs).
func (c *Client) Read(ctx context.Context, token, id string, titles []string) (Book, error) {
	cur, err := c.lookup(ctx, token, id)
	if err != nil || cur == nil {
		return Book{}, err
	}
	b := Book{Found: true, URL: cur.url, Tabs: map[string]ReadTab{}}
	q := url.Values{"valueRenderOption": {"UNFORMATTED_VALUE"}, "dateTimeRenderOption": {"SERIAL_NUMBER"}, "majorDimension": {"ROWS"}}
	var found []string
	for _, t := range titles {
		if _, ok := cur.sheets[t]; ok {
			q.Add("ranges", "'"+strings.ReplaceAll(t, "'", "''")+"'")
			found = append(found, t)
		}
	}
	if len(found) == 0 {
		return b, nil
	}
	var res struct {
		ValueRanges []struct {
			Values [][]any `json:"values"`
		} `json:"valueRanges"`
	}
	if err := c.call(ctx, http.MethodGet, c.sheetsURL()+"/v4/spreadsheets/"+url.PathEscape(id)+"/values:batchGet?"+q.Encode(), token, nil, &res); err != nil {
		return b, err
	}
	for i, t := range found {
		info := cur.sheets[t]
		rt := ReadTab{SheetID: info.id, Cols: info.cols}
		if i < len(res.ValueRanges) {
			rt.Values = res.ValueRanges[i].Values
		}
		b.Tabs[t] = rt
	}
	return b, nil
}

// ColumnWrite puts a header and one value per data row into a column of a tab, adding columns
// to the grid if the tab is too narrow.
type ColumnWrite struct {
	Tab    ReadTab
	Col    int
	Header string
	Values []string // row 2 onwards
}

func (c *Client) WriteColumns(ctx context.Context, token, id string, writes []ColumnWrite) error {
	var reqs []any
	for _, w := range writes {
		if w.Col >= w.Tab.Cols {
			reqs = append(reqs, map[string]any{"appendDimension": map[string]any{
				"sheetId": w.Tab.SheetID, "dimension": "COLUMNS", "length": w.Col + 1 - w.Tab.Cols}})
		}
		rows := []any{map[string]any{"values": []any{map[string]any{
			"userEnteredValue":  map[string]any{"stringValue": w.Header},
			"userEnteredFormat": map[string]any{"textFormat": map[string]any{"bold": true}}}}}}
		for _, v := range w.Values {
			rows = append(rows, map[string]any{"values": []any{cellData(Text(v))}})
		}
		reqs = append(reqs, map[string]any{"updateCells": map[string]any{
			"start":  map[string]any{"sheetId": w.Tab.SheetID, "rowIndex": 0, "columnIndex": w.Col},
			"rows":   rows,
			"fields": "userEnteredValue,userEnteredFormat"}})
	}
	if len(reqs) == 0 {
		return nil
	}
	return c.call(ctx, http.MethodPost, c.sheetsURL()+"/v4/spreadsheets/"+url.PathEscape(id)+":batchUpdate", token,
		map[string]any{"requests": reqs}, nil)
}
