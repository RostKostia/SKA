// Package sheets writes tables into a Google spreadsheet over the Sheets REST API (v4), with
// the owner's OAuth access token (scope drive.file).
//
// An export owns a set of tabs, matched by title. Each export rewrites those tabs completely:
// it resizes the grid to the data, writes every cell, freezes the header and puts a
// warning-only lock on the tab. Tabs it doesn't own (the accountant's notes) are never touched,
// and an owned tab someone deleted is added again.
//
// Cells are written as typed values (numberValue, stringValue), never parsed as user input, so
// a client called "=HYPERLINK(…)" stays text and amounts and dates stay numbers and dates.
package sheets

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	DefaultSheetsURL = "https://sheets.googleapis.com"
	DefaultDriveURL  = "https://www.googleapis.com"

	// LockNote marks the warning-only lock Kerdos puts on its tabs.
	LockNote = "Kerdos rewrites this tab on every export. Add your own tabs for notes."
)

type Client struct {
	SheetsURL string // DefaultSheetsURL unless testing
	DriveURL  string // DefaultDriveURL unless testing
	HTTP      *http.Client
}

// ---------------------------------------------------------------- cells and tabs

type kind uint8

const (
	kBlank kind = iota
	kText
	kMoney
	kNumber
	kDate
	kDateTime
)

type Cell struct {
	k kind
	s string
	n float64
}

func Blank() Cell { return Cell{} }

// Text is always stored as text. An empty string is a blank cell.
func Text(s string) Cell {
	if s == "" {
		return Cell{}
	}
	return Cell{k: kText, s: s}
}

// Money is an amount in cents, shown in euros with two decimals.
func Money(cents int64) Cell { return Cell{k: kMoney, n: float64(cents) / 100} }

// Number is a plain number (a quantity, a count, a rate in percent).
func Number(f float64) Cell { return Cell{k: kNumber, n: f} }

func Int(n int64) Cell { return Cell{k: kNumber, n: float64(n)} }

// Date is a calendar date: only t's year, month and day are used.
func Date(t time.Time) Cell { return Cell{k: kDate, n: dateSerial(t)} }

// DateTime is an instant, shown as wall-clock time in loc.
func DateTime(t time.Time, loc *time.Location) Cell {
	w := t.In(loc)
	secs := w.Hour()*3600 + w.Minute()*60 + w.Second()
	return Cell{k: kDateTime, n: dateSerial(w) + float64(secs)/86400}
}

// dateSerial is the spreadsheet day number: days since 30 Dec 1899.
func dateSerial(t time.Time) float64 {
	d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	return float64(d.Sub(time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)) / (24 * time.Hour))
}

type Tab struct {
	Title   string
	Headers []string
	Rows    [][]Cell
}

// ---------------------------------------------------------------- errors

// APIError is a failure Google reported, with its message (which, for a disabled API, says
// where to turn it on).
type APIError struct {
	HTTPStatus int
	Status     string // e.g. PERMISSION_DENIED
	Message    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("google sheets: HTTP %d %s: %s", e.HTTPStatus, e.Status, e.Message)
}

// ErrUnauthorized means Google rejected the access token.
var ErrUnauthorized = errors.New("google sheets: the access token was rejected")

// ---------------------------------------------------------------- export

type Spreadsheet struct {
	ID      string
	URL     string
	Created bool // false: the existing spreadsheet was updated
}

type existing struct {
	url    string
	sheets map[string]sheetInfo // by title
	ids    map[int64]bool
}

type sheetInfo struct {
	id         int64
	locked     bool // already has the Kerdos lock
	rows, cols int  // grid size
}

// Export writes tabs into the spreadsheet id, or into a new spreadsheet called title when id is
// empty or that spreadsheet is gone (deleted, in the trash, or not reachable with this grant).
// The whole update is one batchUpdate, which Google applies all or nothing.
func (c *Client) Export(ctx context.Context, token, id, title, locale, timeZone string, tabs []Tab) (Spreadsheet, error) {
	out := Spreadsheet{ID: id}
	var cur *existing
	if id != "" {
		var err error
		if cur, err = c.lookup(ctx, token, id); err != nil {
			return out, err
		}
	}
	if cur == nil {
		created, err := c.create(ctx, token, title, locale, timeZone, tabs)
		if err != nil {
			return out, err
		}
		out = Spreadsheet{ID: created.id, URL: created.url, Created: true}
		cur = created.existing
	} else {
		out.URL = cur.url
	}

	var reqs []any
	nextID := int64(1000)
	for _, t := range tabs {
		cols := len(t.Headers)
		rows := len(t.Rows) + 1
		if rows < 2 {
			rows = 2 // Sheets won't freeze every row of a tab
		}
		grid := map[string]any{"rowCount": rows, "columnCount": cols, "frozenRowCount": 1}
		info, ok := cur.sheets[t.Title]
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
		reqs = append(reqs, map[string]any{"updateCells": map[string]any{
			"start":  map[string]any{"sheetId": info.id, "rowIndex": 0, "columnIndex": 0},
			"rows":   rowData(t, rows),
			"fields": "userEnteredValue,userEnteredFormat"}})
		if !info.locked {
			reqs = append(reqs, map[string]any{"addProtectedRange": map[string]any{
				"protectedRange": map[string]any{"range": map[string]any{"sheetId": info.id}, "description": LockNote, "warningOnly": true}}})
		}
		reqs = append(reqs, map[string]any{"autoResizeDimensions": map[string]any{
			"dimensions": map[string]any{"sheetId": info.id, "dimension": "COLUMNS", "startIndex": 0, "endIndex": cols}}})
	}
	err := c.call(ctx, http.MethodPost, c.sheetsURL()+"/v4/spreadsheets/"+url.PathEscape(out.ID)+":batchUpdate", token,
		map[string]any{"requests": reqs}, nil)
	return out, err
}

func rowData(t Tab, rows int) []any {
	out := make([]any, 0, rows)
	header := make([]any, len(t.Headers))
	for i, h := range t.Headers {
		header[i] = map[string]any{
			"userEnteredValue":  map[string]any{"stringValue": h},
			"userEnteredFormat": map[string]any{"textFormat": map[string]any{"bold": true}, "wrapStrategy": "WRAP"},
		}
	}
	out = append(out, map[string]any{"values": header})
	for _, r := range t.Rows {
		vals := make([]any, len(t.Headers))
		for i := range vals {
			c := Cell{}
			if i < len(r) {
				c = r[i]
			}
			vals[i] = cellData(c)
		}
		out = append(out, map[string]any{"values": vals})
	}
	// Pad to the grid, so rows left from a longer earlier export come out blank.
	for len(out) < rows {
		out = append(out, map[string]any{"values": make([]any, len(t.Headers))})
	}
	for _, r := range out {
		vals := r.(map[string]any)["values"].([]any)
		for i, v := range vals {
			if v == nil {
				vals[i] = map[string]any{}
			}
		}
	}
	return out
}

func cellData(c Cell) map[string]any {
	format := func(typ, pattern string) map[string]any {
		return map[string]any{"numberFormat": map[string]any{"type": typ, "pattern": pattern}}
	}
	switch c.k {
	case kText:
		return map[string]any{"userEnteredValue": map[string]any{"stringValue": c.s}}
	case kMoney:
		return map[string]any{"userEnteredValue": map[string]any{"numberValue": c.n}, "userEnteredFormat": format("CURRENCY", "[$€]#,##0.00")}
	case kNumber:
		return map[string]any{"userEnteredValue": map[string]any{"numberValue": c.n}}
	case kDate:
		return map[string]any{"userEnteredValue": map[string]any{"numberValue": c.n}, "userEnteredFormat": format("DATE", "dd/mm/yyyy")}
	case kDateTime:
		return map[string]any{"userEnteredValue": map[string]any{"numberValue": c.n}, "userEnteredFormat": format("DATE_TIME", "dd/mm/yyyy hh:mm")}
	}
	return map[string]any{}
}

// lookup returns nil (and no error) when the spreadsheet is gone: deleted, in the trash, or
// not one this grant can open (drive.file only reaches files it created).
func (c *Client) lookup(ctx context.Context, token, id string) (*existing, error) {
	var file struct {
		Trashed bool `json:"trashed"`
	}
	err := c.call(ctx, http.MethodGet, c.driveURL()+"/drive/v3/files/"+url.PathEscape(id)+"?fields=trashed", token, nil, &file)
	if gone(err) || (err == nil && file.Trashed) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var doc spreadsheetDoc
	err = c.call(ctx, http.MethodGet, c.sheetsURL()+"/v4/spreadsheets/"+url.PathEscape(id)+
		"?fields="+url.QueryEscape("spreadsheetId,spreadsheetUrl,sheets(properties(sheetId,title,gridProperties(rowCount,columnCount)),protectedRanges(description))"), token, nil, &doc)
	if gone(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return doc.existing(), nil
}

func gone(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && (apiErr.HTTPStatus == http.StatusNotFound)
}

type spreadsheetDoc struct {
	SpreadsheetID  string `json:"spreadsheetId"`
	SpreadsheetURL string `json:"spreadsheetUrl"`
	Sheets         []struct {
		Properties struct {
			SheetID int64  `json:"sheetId"`
			Title   string `json:"title"`
			Grid    struct {
				RowCount    int `json:"rowCount"`
				ColumnCount int `json:"columnCount"`
			} `json:"gridProperties"`
		} `json:"properties"`
		ProtectedRanges []struct {
			Description string `json:"description"`
		} `json:"protectedRanges"`
	} `json:"sheets"`
}

func (d spreadsheetDoc) existing() *existing {
	e := &existing{url: d.SpreadsheetURL, sheets: map[string]sheetInfo{}, ids: map[int64]bool{}}
	for _, s := range d.Sheets {
		info := sheetInfo{id: s.Properties.SheetID, rows: s.Properties.Grid.RowCount, cols: s.Properties.Grid.ColumnCount}
		for _, p := range s.ProtectedRanges {
			if p.Description == LockNote {
				info.locked = true
			}
		}
		e.sheets[s.Properties.Title] = info
		e.ids[s.Properties.SheetID] = true
	}
	return e
}

type created struct {
	id, url string
	*existing
}

func (c *Client) create(ctx context.Context, token, title, locale, timeZone string, tabs []Tab) (created, error) {
	sheets := make([]any, len(tabs))
	for i, t := range tabs {
		sheets[i] = map[string]any{"properties": map[string]any{"sheetId": 1000 + i, "title": t.Title}}
	}
	body := map[string]any{
		"properties": map[string]any{"title": title, "locale": locale, "timeZone": timeZone},
		"sheets":     sheets,
	}
	var doc spreadsheetDoc
	if err := c.call(ctx, http.MethodPost, c.sheetsURL()+"/v4/spreadsheets", token, body, &doc); err != nil {
		return created{}, err
	}
	if doc.SpreadsheetID == "" {
		return created{}, errors.New("google sheets: create returned no spreadsheet id")
	}
	return created{id: doc.SpreadsheetID, url: doc.SpreadsheetURL, existing: doc.existing()}, nil
}

// ---------------------------------------------------------------- HTTP

func (c *Client) call(ctx context.Context, method, u, token string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	httpc := c.HTTP
	if httpc == nil {
		httpc = &http.Client{Timeout: 30 * time.Second}
	}
	res, err := httpc.Do(req)
	if err != nil {
		return fmt.Errorf("google sheets: %w", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if res.StatusCode == http.StatusUnauthorized {
		return ErrUnauthorized
	}
	if res.StatusCode/100 != 2 {
		var e struct {
			Error struct {
				Message string `json:"message"`
				Status  string `json:"status"`
			} `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		msg := strings.TrimSpace(e.Error.Message)
		if msg == "" {
			msg = http.StatusText(res.StatusCode)
		}
		return &APIError{HTTPStatus: res.StatusCode, Status: e.Error.Status, Message: msg}
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("google sheets: bad response: %w", err)
		}
	}
	return nil
}

func (c *Client) sheetsURL() string {
	if c.SheetsURL != "" {
		return strings.TrimRight(c.SheetsURL, "/")
	}
	return DefaultSheetsURL
}

func (c *Client) driveURL() string {
	if c.DriveURL != "" {
		return strings.TrimRight(c.DriveURL, "/")
	}
	return DefaultDriveURL
}
