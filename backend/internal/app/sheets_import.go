package app

// Import from Google Sheets. Kerdos creates an import spreadsheet in the owner's Drive (so the
// drive.file access from the export is enough), the owner types clients and suppliers,
// payments and cash flows into it, and then:
//
//   preview: Kerdos reads the sheet, checks every row against the data, writes what it would do
//            into each row's "Kerdos result" cell and returns a token for that exact plan.
//   apply:   Kerdos reads and plans again inside one transaction. If the plan is not the one the
//            token stands for (the sheet or Kerdos changed), nothing happens; otherwise every
//            row goes in, or none does.
//
// Nothing is emailed: payments go straight into the payments table (the settle trigger marks
// invoices paid and cancels their queued reminders), never through the pay page.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/RostKostia/SKA/backend/internal/money"
	"github.com/RostKostia/SKA/backend/internal/sheets"
)

const (
	importHelpTab      = "How to import"
	importClientsTab   = "Clients & suppliers"
	importPaymentsTab  = "Payments"
	importCashflowsTab = "Cash flows"
	importResultHeader = "Kerdos result"
)

var importMu sync.Mutex

var (
	errNoImportSheet = conflict("no_import_sheet", "Create the import spreadsheet first (POST /api/imports/sheets/template), fill it in, then preview.")
	errImportGone    = conflict("no_import_sheet", "The import spreadsheet was deleted or moved to the trash. Create a new one (POST /api/imports/sheets/template).")
	errImportChanged = conflict("import_changed", "The sheet or the data in Kerdos changed since the preview, so nothing was imported. Preview again.")
	errImportErrors  = conflict("import_has_errors", "Some rows have errors, so nothing was imported. Fix the rows marked Error in the sheet, then preview again.")
	errNoToken       = badRequest("no_preview_token", "Send the preview_token from the preview: {\"preview_token\": \"…\"}.")
)

type importCol struct {
	header, note string
	required     bool
	choices      []string
	text         bool // formatted as plain text, so Sheets keeps leading zeros and doesn't turn it into a number or date
}

var importTabs = []struct {
	title string
	cols  []importCol
}{
	{importClientsTab, []importCol{
		{"Name", "Required. An existing client or supplier with this name is updated; otherwise a new one is added.", true, nil, false},
		{"Email", "Where invoices and reminders go.", false, nil, false},
		{"Phone", "", false, nil, true},
		{"Tax ID", "VAT or TIC number.", false, nil, true},
		{"Other names", "Other names the chat should recognise, separated by commas: Kostas, Κώστας.", false, nil, false},
		{"Language", "Language of emails to them: en, el or ru. Empty: the business's language.", false, []string{"en", "el", "ru"}, false},
	}},
	{importPaymentsTab, []importCol{
		{"Invoice", "Required. The number of an invoice already in Kerdos, such as KRD-2026-0004 or a supplier's number.", true, nil, true},
		{"Client or supplier", "Needed only when two invoices have the same number (supplier invoices).", false, nil, false},
		{"Date", "Required. When the money arrived or left, like 28/11/2026. Not after today.", true, nil, false},
		{"Amount", "Required. In euros. Not more than is still owed on the invoice.", true, nil, false},
		{"Method", "bank transfer (if empty), cash or other.", false, []string{"bank transfer", "cash", "other"}, false},
		{"Reference", "The bank reference, if any. Helps spot the same payment imported twice.", false, nil, true},
	}},
	{importCashflowsTab, []importCol{
		{"Label", "Required. What it is: Studio rent, Salaries, Maria's deposit.", true, nil, false},
		{"In or out", "Required. in for money coming in, out for money going out.", true, []string{"in", "out"}, false},
		{"Amount", "Required. In euros, each time it happens.", true, nil, false},
		{"Next date", "Required. The next time it happens: today or later.", true, nil, false},
		{"Repeats", "once (if empty), weekly, monthly or yearly.", false, []string{"once", "weekly", "monthly", "yearly"}, false},
		{"Until", "Optional last date for repeating ones.", false, nil, false},
		{"Category", "Optional: rent, salary, tax, insurance, supplier, loan or anything else.", false, nil, false},
	}},
}

var importHelp = []string{
	"1. Fill in Clients & suppliers, Payments and Cash flows from row 2. Leave a tab empty if there's nothing for it.",
	"2. Ask Kerdos for a preview. It writes what it would do in each row's Kerdos result cell: Will add, Will update, No change, Skipped or Error. Nothing changes in Kerdos yet.",
	"3. Fix any row marked Error, preview again, then apply. Apply imports every row or none.",
	"Clients & suppliers are matched by name. Filled-in cells update an existing one; empty cells leave it as it is.",
	"Payments are for invoices already in Kerdos, found by invoice number. A payment can't be more than is still owed, or dated after today. No email is sent to anyone.",
	"Cash flows are money in or out that isn't an invoice: rent, salaries, a deposit. Kerdos counts them in the cash forecast.",
	"Type dates like 28/11/2026 and amounts in euros, like 1500 or 1,500.00.",
	"Importing the same rows again is safe: rows already in Kerdos are skipped.",
}

func importTemplateTabs() []sheets.TemplateTab {
	help := sheets.TemplateTab{Title: importHelpTab, Headers: []string{"How to import into Kerdos"}}
	for _, line := range importHelp {
		help.Rows = append(help.Rows, []sheets.Cell{sheets.Text(line)})
	}
	tabs := []sheets.TemplateTab{help}
	for _, t := range importTabs {
		tt := sheets.TemplateTab{Title: t.title, Choices: map[int][]string{}}
		for i, c := range t.cols {
			tt.Headers = append(tt.Headers, c.header)
			tt.Notes = append(tt.Notes, c.note)
			if c.choices != nil {
				tt.Choices[i] = c.choices
			}
			if c.text {
				tt.TextCols = append(tt.TextCols, i)
			}
		}
		tt.Headers = append(tt.Headers, importResultHeader)
		tt.Notes = append(tt.Notes, "Kerdos writes here after each preview and import.")
		tabs = append(tabs, tt)
	}
	return tabs
}

// ---------------------------------------------------------------- status and template

type ImportStatus struct {
	Available      bool       `json:"available"`
	Problem        string     `json:"problem,omitempty"`
	Connected      bool       `json:"connected"` // Google Drive connected (the same connection as the export)
	TemplateURL    string     `json:"template_url,omitempty"`
	LastImportedAt *time.Time `json:"last_imported_at,omitempty"`
}

func (a *App) ImportStatus(ctx context.Context, u User) (ImportStatus, error) {
	st, err := a.SheetsStatus(ctx, u)
	if err != nil {
		return ImportStatus{}, err
	}
	out := ImportStatus{Available: st.Available, Problem: st.Problem, Connected: st.Connected}
	var url sql.NullString
	var last sql.NullTime
	err = a.DB.QueryRowContext(ctx, `SELECT spreadsheet_url, last_imported_at FROM sheet_imports WHERE user_id = $1`, u.ID).Scan(&url, &last)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	out.TemplateURL, out.LastImportedAt = url.String, timePtr(last)
	return out, nil
}

type ImportTemplate struct {
	URL     string `json:"url"`
	Created bool   `json:"created"` // false: the existing one, with any missing tab added back
}

// ImportTemplateSheet creates the owner's import spreadsheet, or returns the existing one with
// any deleted tab added back. Data already typed in is never touched.
func (a *App) ImportTemplateSheet(ctx context.Context, u User) (ImportTemplate, error) {
	if err := a.sheetsReady(); err != nil {
		return ImportTemplate{}, err
	}
	if !importMu.TryLock() {
		return ImportTemplate{}, errImportRunning
	}
	defer importMu.Unlock()
	token, _, err := a.driveToken(ctx, u.ID)
	if err != nil {
		return ImportTemplate{}, err
	}
	var name, tz, prevID string
	if err := a.DB.QueryRowContext(ctx, `SELECT name, timezone FROM company`).Scan(&name, &tz); err != nil {
		return ImportTemplate{}, err
	}
	err = a.DB.QueryRowContext(ctx, `SELECT spreadsheet_id FROM sheet_imports WHERE user_id = $1`, u.ID).Scan(&prevID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return ImportTemplate{}, err
	}
	doc, err := a.Sheets.Template(ctx, token, prevID, "Kerdos · "+name+" · import", "en_GB", tz, importTemplateTabs())
	if doc.ID != "" && (err == nil || doc.Created) {
		if _, dbErr := a.DB.ExecContext(ctx, `INSERT INTO sheet_imports (user_id, spreadsheet_id, spreadsheet_url) VALUES ($1, $2, $3)
			ON CONFLICT (user_id) DO UPDATE SET spreadsheet_id = EXCLUDED.spreadsheet_id, spreadsheet_url = EXCLUDED.spreadsheet_url,
				created_at = CASE WHEN sheet_imports.spreadsheet_id = EXCLUDED.spreadsheet_id THEN sheet_imports.created_at ELSE now() END`,
			u.ID, doc.ID, doc.URL); dbErr != nil && err == nil {
			return ImportTemplate{}, dbErr
		}
	}
	if err != nil {
		return ImportTemplate{}, a.sheetsCallError(ctx, u, err)
	}
	if doc.Created {
		a.audit(ctx, a.DB, u.ID, "sheets.import_template_created", "spreadsheet", doc.ID, nil)
	}
	return ImportTemplate{URL: doc.URL, Created: doc.Created}, nil
}

var errImportRunning = conflict("import_running", "An import is already running. Try again in a moment.")

// sheetsCallError maps a failed Sheets call; a rejected token means the Drive access is gone.
func (a *App) sheetsCallError(ctx context.Context, u User, err error) error {
	if errors.Is(err, sheets.ErrUnauthorized) {
		_, _ = a.DB.ExecContext(ctx, `UPDATE google_tokens SET revoked_at = now(), access_token_enc = NULL WHERE user_id = $1`, u.ID)
		return errDriveExpired
	}
	a.Log.Error("sheets import", "err", err)
	return googleError(err)
}

// ---------------------------------------------------------------- the plan

// importOp is what Kerdos will do with one row. The exported fields are hashed into the token,
// so apply runs only the plan the owner saw.
type importOp struct {
	Tab     string    `json:"tab"`
	Row     int       `json:"row"`    // the row number as the sheet shows it (header is row 1)
	Action  string    `json:"action"` // add, update, unchanged, skip, error; blank rows are left out
	Message string    `json:"message,omitempty"`
	Client  *clientOp `json:"client,omitempty"`
	Payment *payOp    `json:"payment,omitempty"`
	Cash    *cashOp   `json:"cash,omitempty"`
}

type clientOp struct {
	ID                              string   `json:"id,omitempty"` // set when updating
	Name, Email, Phone, TaxID, Lang string   `json:",omitempty"`
	Aliases                         []string `json:",omitempty"`
	Changed                         []string `json:",omitempty"`
}

type payOp struct {
	InvoiceID, Number, Date, Method, Ref string
	Cents                                int64
}

type cashOp struct {
	Label, Dir, Category, Next, Until, Repeats string
	Cents                                      int64
}

type importTab struct {
	title     string
	tab       sheets.ReadTab
	resultCol int
	rows      int // data rows to write results for
	missing   bool
}

// plan checks every row against the database (through q, so apply can plan inside its
// transaction) and decides what to do with it.
func (a *App) plan(ctx context.Context, q querier, book sheets.Book) ([]importOp, []importTab, error) {
	var today time.Time
	if err := q.QueryRowContext(ctx, `SELECT kerdos_today()`).Scan(&today); err != nil {
		return nil, nil, err
	}
	var ops []importOp
	var tabs []importTab
	for _, def := range importTabs {
		rt, ok := book.Tabs[def.title]
		it := importTab{title: def.title, tab: rt, missing: !ok}
		if !ok {
			tabs = append(tabs, it)
			continue
		}
		var header []any
		if len(rt.Values) > 0 {
			header = rt.Values[0]
		}
		cols := map[string]int{}
		it.resultCol = -1
		for i, h := range header {
			name := strings.ToLower(strings.TrimSpace(cellText(h)))
			if name == strings.ToLower(importResultHeader) {
				it.resultCol = i
			} else if _, dup := cols[name]; name != "" && !dup {
				cols[name] = i
			}
		}
		if it.resultCol < 0 {
			it.resultCol = max(len(header), len(def.cols))
		}
		var missing []string
		for _, c := range def.cols {
			if _, ok := cols[strings.ToLower(c.header)]; !ok && c.required {
				missing = append(missing, c.header)
			}
		}
		if len(missing) > 0 {
			ops = append(ops, importOp{Tab: def.title, Row: 1, Action: "error",
				Message: "Row 1 is missing the column " + strings.Join(missing, ", ") + ". Put the header back, or create the template again."})
			tabs = append(tabs, it)
			continue
		}
		if len(rt.Values) > 1 {
			it.rows = len(rt.Values) - 1
		}
		get := func(row []any, header string) any {
			if i, ok := cols[strings.ToLower(header)]; ok && i < len(row) {
				return row[i]
			}
			return ""
		}
		var err error
		switch def.title {
		case importClientsTab:
			ops, err = a.planClients(ctx, q, rt.Values, it.resultCol, get, ops)
		case importPaymentsTab:
			ops, err = a.planPayments(ctx, q, rt.Values, it.resultCol, get, today, ops)
		case importCashflowsTab:
			ops, err = a.planCashflows(ctx, q, rt.Values, it.resultCol, get, today, ops)
		}
		if err != nil {
			return nil, nil, err
		}
		tabs = append(tabs, it)
	}
	return ops, tabs, nil
}

func blankRow(row []any, resultCol int) bool {
	for i, v := range row {
		if i != resultCol && strings.TrimSpace(cellText(v)) != "" {
			return false
		}
	}
	return true
}

func (a *App) planClients(ctx context.Context, q querier, values [][]any, resultCol int, get func([]any, string) any, ops []importOp) ([]importOp, error) {
	seen := map[string]int{}
	for i := 1; i < len(values); i++ {
		row := values[i]
		if blankRow(row, resultCol) {
			continue
		}
		op := importOp{Tab: importClientsTab, Row: i + 1}
		in := clientOp{Name: strings.TrimSpace(cellText(get(row, "Name"))), Email: strings.TrimSpace(cellText(get(row, "Email"))),
			Phone: strings.TrimSpace(cellText(get(row, "Phone"))), TaxID: strings.TrimSpace(cellText(get(row, "Tax ID")))}
		var problems []string
		lang := strings.ToLower(strings.TrimSpace(cellText(get(row, "Language"))))
		switch lang {
		case "", "en", "el", "ru":
		case "english":
			lang = "en"
		case "greek", "ελληνικά":
			lang = "el"
		case "russian", "русский":
			lang = "ru"
		default:
			problems = append(problems, "Language must be en, el or ru")
		}
		in.Lang = lang
		for _, alias := range strings.FieldsFunc(cellText(get(row, "Other names")), func(r rune) bool { return r == ',' || r == ';' }) {
			if alias = strings.TrimSpace(alias); alias != "" && !strings.EqualFold(alias, in.Name) {
				in.Aliases = append(in.Aliases, alias)
			}
		}
		if in.Name == "" {
			problems = append(problems, "Name is missing")
		}
		if in.Email != "" && (!strings.Contains(in.Email, "@") || strings.ContainsAny(in.Email, " ,;")) {
			problems = append(problems, "Email doesn't look like an address")
		}
		if first, dup := seen[strings.ToLower(in.Name)]; dup && in.Name != "" {
			problems = append(problems, fmt.Sprintf("Same name as row %d", first))
		}
		if in.Name != "" {
			seen[strings.ToLower(in.Name)] = i + 1
		}
		if len(problems) > 0 {
			op.Action, op.Message = "error", strings.Join(problems, "; ")
			ops = append(ops, op)
			continue
		}
		var cur clientOp
		var aliasJSON string
		err := q.QueryRowContext(ctx, `SELECT id::text, name, coalesce(email, ''), coalesce(phone, ''), coalesce(tax_id, ''), coalesce(language, ''),
			array_to_json(aliases)::text FROM counterparties WHERE lower(name) = lower($1)`, in.Name).
			Scan(&cur.ID, &cur.Name, &cur.Email, &cur.Phone, &cur.TaxID, &cur.Lang, &aliasJSON)
		if errors.Is(err, sql.ErrNoRows) {
			op.Action, op.Client = "add", &in
			ops = append(ops, op)
			continue
		}
		if err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(aliasJSON), &cur.Aliases)
		upd := clientOp{ID: cur.ID, Name: cur.Name}
		if in.Email != "" && !strings.EqualFold(in.Email, cur.Email) {
			upd.Email, upd.Changed = in.Email, append(upd.Changed, "email")
		}
		if in.Phone != "" && in.Phone != cur.Phone {
			upd.Phone, upd.Changed = in.Phone, append(upd.Changed, "phone")
		}
		if in.TaxID != "" && in.TaxID != cur.TaxID {
			upd.TaxID, upd.Changed = in.TaxID, append(upd.Changed, "tax ID")
		}
		if in.Lang != "" && in.Lang != cur.Lang {
			upd.Lang, upd.Changed = in.Lang, append(upd.Changed, "language")
		}
		for _, alias := range in.Aliases {
			known := strings.EqualFold(alias, cur.Name)
			for _, have := range append(cur.Aliases, upd.Aliases...) {
				known = known || strings.EqualFold(alias, have)
			}
			if !known {
				upd.Aliases = append(upd.Aliases, alias)
			}
		}
		if len(upd.Aliases) > 0 {
			upd.Changed = append(upd.Changed, "other names")
		}
		if len(upd.Changed) == 0 {
			op.Action = "unchanged"
		} else {
			op.Action, op.Client, op.Message = "update", &upd, strings.Join(upd.Changed, ", ")
		}
		ops = append(ops, op)
	}
	return ops, nil
}

func (a *App) planPayments(ctx context.Context, q querier, values [][]any, resultCol int, get func([]any, string) any, today time.Time, ops []importOp) ([]importOp, error) {
	owed := map[string]int64{} // running outstanding per invoice, as earlier rows pay it
	for i := 1; i < len(values); i++ {
		row := values[i]
		if blankRow(row, resultCol) {
			continue
		}
		op := importOp{Tab: importPaymentsTab, Row: i + 1}
		number := strings.TrimSpace(cellText(get(row, "Invoice")))
		party := strings.TrimSpace(cellText(get(row, "Client or supplier")))
		ref := strings.TrimSpace(cellText(get(row, "Reference")))
		var problems []string
		day, okDate := cellDate(get(row, "Date"))
		switch {
		case !okDate:
			problems = append(problems, "Date is missing or not a date (type it like 28/11/2026)")
		case day.After(today):
			problems = append(problems, "Date is after today")
		}
		cents, okAmount := cellCents(get(row, "Amount"))
		if !okAmount {
			problems = append(problems, "Amount is missing or not an amount in euros")
		}
		method := "bank_transfer"
		switch m := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(cellText(get(row, "Method")), "_", " "))); m {
		case "", "bank transfer", "transfer", "bank":
		case "cash":
			method = "cash"
		case "other", "card", "cheque", "check":
			method = "other"
		default:
			problems = append(problems, "Method must be bank transfer, cash or other")
		}
		var inv struct {
			id, number, status, party string
			outstanding               int64
			issued                    time.Time
		}
		if number == "" {
			problems = append(problems, "Invoice is missing")
		} else {
			rows, err := q.QueryContext(ctx, `SELECT o.id::text, o.number, o.status, o.outstanding_cents, o.counterparty_name, o.issue_date
				FROM invoice_overview o WHERE lower(o.number) = lower($1) AND ($2 = '' OR lower(o.counterparty_name) = lower($2))
				ORDER BY o.direction DESC`, number, party)
			if err != nil {
				return nil, err
			}
			n := 0
			for rows.Next() {
				n++
				if err := rows.Scan(&inv.id, &inv.number, &inv.status, &inv.outstanding, &inv.party, &inv.issued); err != nil {
					rows.Close()
					return nil, err
				}
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return nil, err
			}
			switch {
			case n == 0 && party != "":
				problems = append(problems, fmt.Sprintf("No invoice %s from or to %s in Kerdos", number, party))
			case n == 0:
				problems = append(problems, fmt.Sprintf("No invoice %s in Kerdos", number))
			case n > 1:
				problems = append(problems, fmt.Sprintf("Several invoices are numbered %s: fill in Client or supplier", number))
			case inv.status == "draft":
				problems = append(problems, inv.number+" hasn't been sent yet")
			case inv.status == "cancelled":
				problems = append(problems, inv.number+" is cancelled")
			case okDate && day.Before(inv.issued):
				problems = append(problems, "Date is before "+inv.number+" was issued ("+inv.issued.Format("02/01/2006")+")")
			}
		}
		if len(problems) > 0 {
			op.Action, op.Message = "error", strings.Join(problems, "; ")
			ops = append(ops, op)
			continue
		}
		p := payOp{InvoiceID: inv.id, Number: inv.number, Date: day.Format(time.DateOnly), Method: method, Ref: ref, Cents: cents}
		var exists bool
		if err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM payments WHERE invoice_id = $1 AND received_on = $2
			AND amount_cents = $3 AND coalesce(external_id, '') = $4)`, p.InvoiceID, p.Date, p.Cents, p.Ref).Scan(&exists); err != nil {
			return nil, err
		}
		if exists {
			op.Action, op.Message = "skip", "already in Kerdos"
			ops = append(ops, op)
			continue
		}
		left, seen := owed[inv.id]
		if !seen {
			left = inv.outstanding
		}
		if cents > left {
			op.Action = "error"
			if left == 0 {
				op.Message = inv.number + " is already paid in full"
			} else {
				op.Message = fmt.Sprintf("More than the %s still owed on %s", money.Format(left), inv.number)
			}
			ops = append(ops, op)
			continue
		}
		owed[inv.id] = left - cents
		op.Action, op.Payment, op.Message = "add", &p, fmt.Sprintf("%s on %s", money.Format(cents), inv.number)
		ops = append(ops, op)
	}
	return ops, nil
}

func (a *App) planCashflows(ctx context.Context, q querier, values [][]any, resultCol int, get func([]any, string) any, today time.Time, ops []importOp) ([]importOp, error) {
	seen := map[string]int{}
	for i := 1; i < len(values); i++ {
		row := values[i]
		if blankRow(row, resultCol) {
			continue
		}
		op := importOp{Tab: importCashflowsTab, Row: i + 1}
		c := cashOp{Label: strings.TrimSpace(cellText(get(row, "Label"))), Category: strings.ToLower(strings.TrimSpace(cellText(get(row, "Category"))))}
		var problems []string
		if c.Label == "" {
			problems = append(problems, "Label is missing")
		}
		switch d := strings.ToLower(strings.TrimSpace(cellText(get(row, "In or out")))); d {
		case "in", "money in", "+":
			c.Dir = "in"
		case "out", "money out", "-", "−":
			c.Dir = "out"
		default:
			problems = append(problems, "In or out must be in or out")
		}
		cents, ok := cellCents(get(row, "Amount"))
		if !ok {
			problems = append(problems, "Amount is missing or not an amount in euros")
		}
		c.Cents = cents
		next, okNext := cellDate(get(row, "Next date"))
		switch {
		case !okNext:
			problems = append(problems, "Next date is missing or not a date (type it like 28/11/2026)")
		case next.Before(today):
			problems = append(problems, "Next date is in the past: put the next time it happens")
		}
		c.Next = next.Format(time.DateOnly)
		switch r := strings.ToLower(strings.TrimSpace(cellText(get(row, "Repeats")))); r {
		case "", "once", "no":
			c.Repeats = "once"
		case "weekly", "monthly", "yearly":
			c.Repeats = r
		default:
			problems = append(problems, "Repeats must be once, weekly, monthly or yearly")
		}
		if raw := get(row, "Until"); strings.TrimSpace(cellText(raw)) != "" {
			until, okUntil := cellDate(raw)
			switch {
			case !okUntil:
				problems = append(problems, "Until is not a date")
			case okNext && until.Before(next):
				problems = append(problems, "Until is before Next date")
			default:
				c.Until = until.Format(time.DateOnly)
			}
		}
		key := strings.ToLower(c.Label) + "|" + c.Dir + "|" + strconv.FormatInt(c.Cents, 10) + "|" + c.Next + "|" + c.Repeats
		if len(problems) == 0 {
			if first, dup := seen[key]; dup {
				op.Action, op.Message = "skip", fmt.Sprintf("same as row %d", first)
				ops = append(ops, op)
				continue
			}
		}
		seen[key] = i + 1
		if len(problems) > 0 {
			op.Action, op.Message = "error", strings.Join(problems, "; ")
			ops = append(ops, op)
			continue
		}
		var exists bool
		if err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM cashflows WHERE lower(label) = lower($1) AND direction = $2
			AND amount_cents = $3 AND next_date = $4 AND recurrence = $5)`, c.Label, c.Dir, c.Cents, c.Next, c.Repeats).Scan(&exists); err != nil {
			return nil, err
		}
		if exists {
			op.Action, op.Message = "skip", "already in Kerdos"
		} else {
			op.Action, op.Cash = "add", &c
		}
		ops = append(ops, op)
	}
	return ops, nil
}

// ---------------------------------------------------------------- cells

// cellText is a cell as text: numbers without a trailing .0 (phone numbers, tax IDs).
func cellText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case nil:
		return ""
	}
	return fmt.Sprint(v)
}

var dateLayouts = []string{"02/01/2006", "2/1/2006", "02.01.2006", "2.1.2006", "02-01-2006", "2006-01-02"}

// cellDate reads a date the way Sheets returns it (a day serial) or as typed text.
func cellDate(v any) (time.Time, bool) {
	switch x := v.(type) {
	case float64:
		if x < 1 || x > 2958465 {
			return time.Time{}, false
		}
		return time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC).AddDate(0, 0, int(math.Floor(x))), true
	case string:
		s := strings.TrimSpace(x)
		for _, layout := range dateLayouts {
			if t, err := time.Parse(layout, s); err == nil {
				return t, true
			}
		}
	}
	return time.Time{}, false
}

// cellCents reads an amount in euros: a number, or text like "€1,500.00".
func cellCents(v any) (int64, bool) {
	switch x := v.(type) {
	case float64:
		c := int64(math.Round(x * 100))
		return c, c > 0
	case string:
		if strings.Contains(x, "-") {
			return 0, false
		}
		return money.ParseCents(x)
	}
	return 0, false
}

// ---------------------------------------------------------------- preview and apply

type ImportRow struct {
	Tab     string `json:"tab"`
	Row     int    `json:"row"`
	Action  string `json:"action"` // add, update, unchanged, skip, error
	Message string `json:"message,omitempty"`
}

type ImportTabSummary struct {
	Tab       string `json:"tab"`
	Missing   bool   `json:"missing,omitempty"` // the tab was deleted: create the template again to add it back
	Add       int    `json:"add"`
	Update    int    `json:"update"`
	Unchanged int    `json:"unchanged"`
	Skip      int    `json:"skip"`
	Errors    int    `json:"errors"`
}

type ImportResult struct {
	URL            string             `json:"url"`
	Token          string             `json:"preview_token,omitempty"` // preview only: send it to apply
	Ready          bool               `json:"ready"`                   // preview: no errors and something to import
	Applied        bool               `json:"applied"`
	ResultsWritten bool               `json:"results_written"` // the Kerdos result column was updated in the sheet
	Tabs           []ImportTabSummary `json:"tabs"`
	Rows           []ImportRow        `json:"rows"`
}

func planToken(sheetID string, ops []importOp) string {
	raw, _ := json.Marshal(struct {
		Sheet string     `json:"sheet"`
		Ops   []importOp `json:"ops"`
	}{sheetID, ops})
	sum := sha256.Sum256(raw)
	return base64.RawURLEncoding.EncodeToString(sum[:18])
}

func summarize(ops []importOp, tabs []importTab) ([]ImportTabSummary, []ImportRow, bool) {
	var out []ImportTabSummary
	rows := []ImportRow{}
	errs, work := 0, 0
	for _, t := range tabs {
		s := ImportTabSummary{Tab: t.title, Missing: t.missing}
		for _, op := range ops {
			if op.Tab != t.title {
				continue
			}
			switch op.Action {
			case "add":
				s.Add++
			case "update":
				s.Update++
			case "unchanged":
				s.Unchanged++
			case "skip":
				s.Skip++
			case "error":
				s.Errors++
			}
		}
		errs += s.Errors
		work += s.Add + s.Update
		out = append(out, s)
	}
	for _, op := range ops {
		rows = append(rows, ImportRow{Tab: op.Tab, Row: op.Row, Action: op.Action, Message: op.Message})
	}
	return out, rows, errs == 0 && work > 0
}

// readImport loads the owner's import spreadsheet.
func (a *App) readImport(ctx context.Context, u User) (token, sheetID string, book sheets.Book, err error) {
	if err = a.sheetsReady(); err != nil {
		return
	}
	if token, _, err = a.driveToken(ctx, u.ID); err != nil {
		return
	}
	err = a.DB.QueryRowContext(ctx, `SELECT spreadsheet_id FROM sheet_imports WHERE user_id = $1`, u.ID).Scan(&sheetID)
	if errors.Is(err, sql.ErrNoRows) {
		err = errNoImportSheet
		return
	}
	if err != nil {
		return
	}
	titles := make([]string, len(importTabs))
	for i, t := range importTabs {
		titles[i] = t.title
	}
	book, err = a.Sheets.Read(ctx, token, sheetID, titles)
	if err != nil {
		err = a.sheetsCallError(ctx, u, err)
		return
	}
	if !book.Found {
		err = errImportGone
	}
	return
}

// writeResults fills each tab's Kerdos result column; rows not in ops are cleared.
func (a *App) writeResults(ctx context.Context, token, sheetID string, ops []importOp, tabs []importTab, applied bool, loc *time.Location) bool {
	var writes []sheets.ColumnWrite
	stamp := time.Now().In(loc).Format("02/01/2006 15:04")
	for _, t := range tabs {
		if t.missing {
			continue
		}
		vals := make([]string, t.rows)
		for _, op := range ops {
			if op.Tab != t.title || op.Row < 2 || op.Row-2 >= len(vals) {
				continue
			}
			var text string
			switch op.Action {
			case "add":
				text = "Will add"
				if applied {
					text = "Added " + stamp
				}
			case "update":
				text = "Will update: " + op.Message
				if applied {
					text = "Updated " + stamp + ": " + op.Message
				}
			case "unchanged":
				text = "No change"
			case "skip":
				text = "Skipped: " + op.Message
			case "error":
				text = "Error: " + op.Message
			}
			vals[op.Row-2] = text
		}
		writes = append(writes, sheets.ColumnWrite{Tab: t.tab, Col: t.resultCol, Header: importResultHeader, Values: vals})
	}
	if err := a.Sheets.WriteColumns(ctx, token, sheetID, writes); err != nil {
		a.Log.Warn("sheets import: writing results", "err", err)
		return false
	}
	return true
}

func (a *App) companyLocation(ctx context.Context) *time.Location {
	var tz string
	_ = a.DB.QueryRowContext(ctx, `SELECT timezone FROM company`).Scan(&tz)
	if loc, err := time.LoadLocation(tz); err == nil {
		return loc
	}
	return time.UTC
}

// PreviewImport reads the import spreadsheet, writes what would happen into it, and returns a
// token for exactly that plan.
func (a *App) PreviewImport(ctx context.Context, u User) (ImportResult, error) {
	if !importMu.TryLock() {
		return ImportResult{}, errImportRunning
	}
	defer importMu.Unlock()
	token, sheetID, book, err := a.readImport(ctx, u)
	if err != nil {
		return ImportResult{}, err
	}
	ops, tabs, err := a.plan(ctx, a.DB, book)
	if err != nil {
		return ImportResult{}, err
	}
	res := ImportResult{URL: book.URL}
	res.Tabs, res.Rows, res.Ready = summarize(ops, tabs)
	if res.Ready {
		res.Token = planToken(sheetID, ops)
	}
	res.ResultsWritten = a.writeResults(ctx, token, sheetID, ops, tabs, false, a.companyLocation(ctx))
	return res, nil
}

// ApplyImport imports the plan the preview's token stands for, all or nothing.
func (a *App) ApplyImport(ctx context.Context, u User, planTok string) (ImportResult, error) {
	if strings.TrimSpace(planTok) == "" {
		return ImportResult{}, errNoToken
	}
	if !importMu.TryLock() {
		return ImportResult{}, errImportRunning
	}
	defer importMu.Unlock()
	token, sheetID, book, err := a.readImport(ctx, u)
	if err != nil {
		return ImportResult{}, err
	}
	res, ops, tabs, err := a.applyBook(ctx, u, book, sheetID, planTok, "sheets.imported", func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE sheet_imports SET last_imported_at = now() WHERE user_id = $1`, u.ID)
		return err
	})
	if err != nil {
		return res, err
	}
	res.ResultsWritten = a.writeResults(ctx, token, sheetID, ops, tabs, true, a.companyLocation(ctx))
	return res, nil
}

// applyBook plans book again inside one transaction and applies it, if the plan is the one
// planTok stands for and has no errors. key identifies the source (the spreadsheet, or the CSV's
// content) in the token. after runs inside the transaction, before the commit.
func (a *App) applyBook(ctx context.Context, u User, book sheets.Book, key, planTok, auditAction string, after func(*sql.Tx) error) (ImportResult, []importOp, []importTab, error) {
	tx, err := a.DB.BeginTx(ctx, nil)
	if err != nil {
		return ImportResult{}, nil, nil, err
	}
	defer tx.Rollback()
	// Rows that change the same data wait for each other; the plan below sees the locked state.
	if _, err := tx.ExecContext(ctx, `LOCK TABLE counterparties, payments, cashflows IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return ImportResult{}, nil, nil, err
	}
	ops, tabs, err := a.plan(ctx, tx, book)
	if err != nil {
		return ImportResult{}, nil, nil, err
	}
	res := ImportResult{URL: book.URL}
	res.Tabs, res.Rows, res.Ready = summarize(ops, tabs)
	if planToken(key, ops) != planTok {
		return res, nil, nil, errImportChanged
	}
	if !res.Ready {
		return res, nil, nil, errImportErrors
	}
	counts := map[string]int{}
	for _, op := range ops {
		if err := a.applyOp(ctx, tx, op); err != nil {
			return res, nil, nil, fmt.Errorf("import %s row %d: %w", op.Tab, op.Row, err)
		}
		if op.Action == "add" || op.Action == "update" {
			counts[op.Tab+" "+op.Action]++
		}
	}
	if after != nil {
		if err := after(tx); err != nil {
			return res, nil, nil, err
		}
	}
	a.audit(ctx, tx, u.ID, auditAction, "import", key, counts)
	if err := tx.Commit(); err != nil {
		return res, nil, nil, err
	}
	res.Applied = true
	return res, ops, tabs, nil
}

func (a *App) applyOp(ctx context.Context, tx *sql.Tx, op importOp) error {
	if op.Action != "add" && op.Action != "update" {
		return nil
	}
	switch {
	case op.Client != nil && op.Action == "add":
		c := op.Client
		aliases := c.Aliases
		if aliases == nil {
			aliases = []string{}
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO counterparties (name, email, phone, tax_id, language, aliases)
			VALUES ($1, $2, $3, $4, $5, ARRAY(SELECT jsonb_array_elements_text($6::jsonb)))`,
			c.Name, nullable(c.Email), nullable(c.Phone), nullable(c.TaxID), nullable(c.Lang), jsonArg(aliases))
		return err
	case op.Client != nil:
		c := op.Client
		aliases := c.Aliases
		if aliases == nil {
			aliases = []string{}
		}
		_, err := tx.ExecContext(ctx, `UPDATE counterparties SET email = coalesce($2, email), phone = coalesce($3, phone),
			tax_id = coalesce($4, tax_id), language = coalesce($5, language),
			aliases = aliases || ARRAY(SELECT jsonb_array_elements_text($6::jsonb)), updated_at = now() WHERE id = $1`,
			c.ID, nullable(c.Email), nullable(c.Phone), nullable(c.TaxID), nullable(c.Lang), jsonArg(aliases))
		return err
	case op.Payment != nil:
		p := op.Payment
		_, err := tx.ExecContext(ctx, `INSERT INTO payments (invoice_id, amount_cents, received_on, method, external_id) VALUES ($1, $2, $3, $4, $5)`,
			p.InvoiceID, p.Cents, p.Date, p.Method, nullable(p.Ref))
		return err
	case op.Cash != nil:
		c := op.Cash
		_, err := tx.ExecContext(ctx, `INSERT INTO cashflows (direction, label, category, amount_cents, next_date, recurrence, end_date, source)
			VALUES ($1, $2, $3, $4, $5, $6, $7, 'import')`, c.Dir, c.Label, nullable(c.Category), c.Cents, c.Next, c.Repeats, nullable(c.Until))
		return err
	}
	return errors.New("nothing to do")
}
