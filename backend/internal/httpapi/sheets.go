package httpapi

// Export to Google Sheets. The flow for a frontend:
//  1. POST /api/exports/sheets. A 409 google_drive_not_connected means step 2 first.
//  2. POST /api/exports/sheets/connect {return_to} gives {url}: send the browser there. Google
//     comes back to return_to with ?google=drive_connected (or ?auth_error=…&auth_message=…).
//  3. POST /api/exports/sheets again: {url} is the spreadsheet.

import (
	"net/http"

	"github.com/RostKostia/SKA/backend/internal/app"
)

func (s *Server) sheetsStatus(w http.ResponseWriter, r *http.Request, u app.User) error {
	st, err := s.App.SheetsStatus(r.Context(), u)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, st)
	return nil
}

func (s *Server) exportSheets(w http.ResponseWriter, r *http.Request, u app.User) error {
	res, err := s.App.ExportSheets(r.Context(), u)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, res)
	return nil
}

func (s *Server) connectDrive(w http.ResponseWriter, r *http.Request, u app.User) error {
	var in struct {
		ReturnTo string `json:"return_to"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	target, err := s.App.ConnectDrive(r.Context(), u, in.ReturnTo)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]string{"url": target})
	return nil
}

func (s *Server) disconnectDrive(w http.ResponseWriter, r *http.Request, u app.User) error {
	if err := s.App.DisconnectDrive(r.Context(), u); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// Import from Google Sheets:
//  1. POST /api/imports/sheets/template gives {url}: the owner fills that spreadsheet in.
//  2. POST /api/imports/sheets/preview checks every row, writes the outcome into the sheet's
//     "Kerdos result" column and returns {ready, preview_token, tabs, rows}.
//  3. POST /api/imports/sheets/apply {preview_token} imports exactly what the preview showed, or nothing.

func (s *Server) importStatus(w http.ResponseWriter, r *http.Request, u app.User) error {
	st, err := s.App.ImportStatus(r.Context(), u)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, st)
	return nil
}

func (s *Server) importTemplate(w http.ResponseWriter, r *http.Request, u app.User) error {
	res, err := s.App.ImportTemplateSheet(r.Context(), u)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, res)
	return nil
}

func (s *Server) importPreview(w http.ResponseWriter, r *http.Request, u app.User) error {
	res, err := s.App.PreviewImport(r.Context(), u)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, res)
	return nil
}

func (s *Server) importApply(w http.ResponseWriter, r *http.Request, u app.User) error {
	var in struct {
		Token string `json:"preview_token"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	res, err := s.App.ApplyImport(r.Context(), u, in.Token)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, res)
	return nil
}

// Import from a CSV file (no Google needed): the same checks, preview first.
//   POST /api/imports/csv/preview {content}                → {ready, preview_token, tabs, rows}
//   POST /api/imports/csv/apply   {content, preview_token} → the same, with applied: true
//   GET  /api/imports/csv/template?kind=clients|payments|cashflows → the header row as a CSV file

func (s *Server) csvPreview(w http.ResponseWriter, r *http.Request, u app.User) error {
	var in struct {
		Content string `json:"content"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	res, err := s.App.PreviewCSV(r.Context(), u, in.Content)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, res)
	return nil
}

func (s *Server) csvApply(w http.ResponseWriter, r *http.Request, u app.User) error {
	var in struct {
		Content string `json:"content"`
		Token   string `json:"preview_token"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	res, err := s.App.ApplyCSV(r.Context(), u, in.Content, in.Token)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, res)
	return nil
}

func (s *Server) csvTemplate(w http.ResponseWriter, r *http.Request, _ app.User) error {
	name, body, err := app.CSVTemplate(r.URL.Query().Get("kind"))
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	_, err = w.Write(body)
	return err
}
