package app

// Import from a CSV file: the same three kinds of data and the same checks as the Google Sheets
// import, without Google. The file's first row says which kind it is (its column names match one
// tab of the import template). Preview and apply both get the file's content; apply imports only
// if the content still gives exactly the plan the preview showed.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/csv"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/RostKostia/SKA/backend/internal/sheets"
)

const maxCSVBytes = 700 << 10

var (
	errCSVEmpty    = badRequest("csv_empty", "The file is empty.")
	errCSVTooBig   = badRequest("csv_too_big", "The file is too big: import at most a few thousand rows at a time.")
	errCSVNotText  = badRequest("csv_not_text", "This doesn't look like a CSV file. Save it as CSV (UTF-8) and try again.")
	errCSVUnknown  = badRequest("csv_unknown", "Kerdos couldn't tell what this file holds. Its first row needs the column names of clients and suppliers (Name, Email…), payments (Invoice, Date, Amount…) or cash flows (Label, In or out, Amount, Next date…). Download a template to start from.")
	errCSVBadKind  = badRequest("csv_kind", "kind must be clients, payments or cashflows.")
	csvKinds       = map[string]string{"clients": importClientsTab, "payments": importPaymentsTab, "cashflows": importCashflowsTab}
	csvRequiredFor = map[string][]string{} // tab → required headers, lower case
)

func init() {
	for _, t := range importTabs {
		for _, c := range t.cols {
			if c.required {
				csvRequiredFor[t.title] = append(csvRequiredFor[t.title], strings.ToLower(c.header))
			}
		}
	}
}

// parseCSV reads the file into rows of strings. It takes a comma or a semicolon (Excel's
// separator in many European locales) and drops a UTF-8 byte order mark.
func parseCSV(content string) ([][]any, error) {
	if strings.TrimSpace(content) == "" {
		return nil, errCSVEmpty
	}
	if len(content) > maxCSVBytes {
		return nil, errCSVTooBig
	}
	content = strings.TrimPrefix(content, "\ufeff")
	if !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return nil, errCSVNotText
	}
	first, _, _ := strings.Cut(content, "\n")
	r := csv.NewReader(strings.NewReader(content))
	if strings.Count(first, ";") > strings.Count(first, ",") {
		r.Comma = ';'
	}
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	r.TrimLeadingSpace = true
	var rows [][]any
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, badRequest("csv_broken", "The file isn't valid CSV: "+err.Error())
		}
		row := make([]any, len(rec))
		for i, v := range rec {
			row[i] = v
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return nil, errCSVEmpty
	}
	return rows, nil
}

// csvTab says which import tab a file's header row belongs to: the one whose required columns
// are all there (payments and cash flows are checked first, as clients only need Name).
func csvTab(header []any) (string, bool) {
	have := map[string]bool{}
	for _, h := range header {
		have[strings.ToLower(strings.TrimSpace(cellText(h)))] = true
	}
	for _, title := range []string{importPaymentsTab, importCashflowsTab, importClientsTab} {
		ok := true
		for _, need := range csvRequiredFor[title] {
			ok = ok && have[need]
		}
		if ok {
			return title, true
		}
	}
	return "", false
}

func csvBook(content string) (sheets.Book, string, error) {
	rows, err := parseCSV(content)
	if err != nil {
		return sheets.Book{}, "", err
	}
	title, ok := csvTab(rows[0])
	if !ok {
		return sheets.Book{}, "", errCSVUnknown
	}
	sum := sha256.Sum256([]byte(content))
	key := "csv:" + base64.RawURLEncoding.EncodeToString(sum[:12])
	return sheets.Book{Found: true, Tabs: map[string]sheets.ReadTab{title: {Values: rows}}}, key, nil
}

// onlyPresent drops the tabs a CSV doesn't have from the summary.
func onlyPresent(res ImportResult) ImportResult {
	tabs := res.Tabs[:0]
	for _, t := range res.Tabs {
		if !t.Missing {
			tabs = append(tabs, t)
		}
	}
	res.Tabs = tabs
	return res
}

// PreviewCSV checks every row of the file and says what importing it would do.
func (a *App) PreviewCSV(ctx context.Context, u User, content string) (ImportResult, error) {
	book, key, err := csvBook(content)
	if err != nil {
		return ImportResult{}, err
	}
	ops, tabs, err := a.plan(ctx, a.DB, book)
	if err != nil {
		return ImportResult{}, err
	}
	res := ImportResult{}
	res.Tabs, res.Rows, res.Ready = summarize(ops, tabs)
	if res.Ready {
		res.Token = planToken(key, ops)
	}
	return onlyPresent(res), nil
}

// ApplyCSV imports the file, all or nothing, if it still gives the preview's plan.
func (a *App) ApplyCSV(ctx context.Context, u User, content, planTok string) (ImportResult, error) {
	if strings.TrimSpace(planTok) == "" {
		return ImportResult{}, errNoToken
	}
	book, key, err := csvBook(content)
	if err != nil {
		return ImportResult{}, err
	}
	if !importMu.TryLock() {
		return ImportResult{}, errImportRunning
	}
	defer importMu.Unlock()
	res, _, _, err := a.applyBook(ctx, u, book, key, planTok, "csv.imported", nil)
	return onlyPresent(res), err
}

// CSVTemplate is the header row (and nothing else) of one kind of import file.
func CSVTemplate(kind string) (filename string, body []byte, err error) {
	title, ok := csvKinds[kind]
	if !ok {
		return "", nil, errCSVBadKind
	}
	var buf bytes.Buffer
	buf.WriteString("\ufeff") // so Excel reads it as UTF-8
	w := csv.NewWriter(&buf)
	for _, t := range importTabs {
		if t.title == title {
			headers := make([]string, len(t.cols))
			for i, c := range t.cols {
				headers[i] = c.header
			}
			_ = w.Write(headers)
		}
	}
	w.Flush()
	return "kerdos-import-" + kind + ".csv", buf.Bytes(), w.Error()
}
