package httpapi

import (
	"net/http"
	"strconv"

	"github.com/RostKostia/SKA/backend/internal/app"
)

// invoicePDF serves the printable invoice. ?download=1 saves it instead of opening it.
func (s *Server) invoicePDF(w http.ResponseWriter, r *http.Request, _ app.User) error {
	pdf, name, err := s.App.InvoicePDF(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	disposition := "inline"
	if r.URL.Query().Get("download") == "1" {
		disposition = "attachment"
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", disposition+`; filename="`+name+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(pdf)))
	w.Header().Set("Cache-Control", "no-store")
	_, err = w.Write(pdf)
	return err
}

// invoiceForm is the invoice form's data (the same as the PDF), for the invoice page.
func (s *Server) invoiceForm(w http.ResponseWriter, r *http.Request, _ app.User) error {
	f, err := s.App.InvoiceForm(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, f)
	return nil
}

// syncJinius pushes unsent invoices to Jinius and pulls their status now.
func (s *Server) syncJinius(w http.ResponseWriter, r *http.Request, u app.User) error {
	res, err := s.App.SyncJinius(r.Context(), u)
	if err != nil {
		return err
	}
	s.App.Kick()
	writeJSON(w, http.StatusOK, res)
	return nil
}

// importJinius adds the invoices that are on Jinius but not in Kerdos. It only reads from Jinius.
func (s *Server) importJinius(w http.ResponseWriter, r *http.Request, u app.User) error {
	res, err := s.App.ImportFromJinius(r.Context(), u)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, res)
	return nil
}

func (s *Server) getCounterpartyTax(w http.ResponseWriter, r *http.Request, _ app.User) error {
	t, err := s.App.GetCounterpartyTax(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, t)
	return nil
}

func (s *Server) saveCounterpartyTax(w http.ResponseWriter, r *http.Request, u app.User) error {
	var in app.CounterpartyTax
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	t, err := s.App.SaveCounterpartyTax(r.Context(), u, r.PathValue("id"), in)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, t)
	return nil
}

// findJiniusEmail looks a client's email up on Jinius and saves it when found.
func (s *Server) findJiniusEmail(w http.ResponseWriter, r *http.Request, u app.User) error {
	out, err := s.App.FindEmailOnJinius(r.Context(), u, r.PathValue("id"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

// sendAllToJinius issues every open invoice that isn't on Jinius yet.
func (s *Server) sendAllToJinius(w http.ResponseWriter, r *http.Request, u app.User) error {
	res, err := s.App.SendAllToJinius(r.Context(), u)
	if err != nil {
		return err
	}
	s.App.Kick()
	writeJSON(w, http.StatusOK, res)
	return nil
}

// goLive removes the sample invoices and refuses mock invoices from now on (owner only).
func (s *Server) goLive(w http.ResponseWriter, r *http.Request, u app.User) error {
	res, err := s.App.GoLive(r.Context(), u)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, res)
	return nil
}

// payBill pays a supplier's invoice: Jinius is told and the money leaves our account.
func (s *Server) payBill(w http.ResponseWriter, r *http.Request, u app.User) error {
	res, err := s.App.PayBill(r.Context(), u, r.PathValue("id"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, res)
	return nil
}

// delayBill leaves a supplier's invoice open for later.
func (s *Server) delayBill(w http.ResponseWriter, r *http.Request, u app.User) error {
	inv, err := s.App.DelayBill(r.Context(), u, r.PathValue("id"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, inv)
	return nil
}
