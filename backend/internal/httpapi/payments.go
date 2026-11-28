package httpapi

import (
	"net/http"

	"github.com/RostKostia/SKA/backend/internal/app"
)

// The routes of getting paid. None of them marks an invoice paid by itself: the payer pays through
// Jinius OneBank (postPay), or declares a payment the issuer then accepts or declines.

func (s *Server) listPaymentDeclarations(w http.ResponseWriter, r *http.Request, _ app.User) error {
	list, err := s.App.ListPaymentDeclarations(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"declarations": list})
	return nil
}

func (s *Server) decidePaymentDeclaration(accept bool) handler {
	return func(w http.ResponseWriter, r *http.Request, u app.User) error {
		d, err := s.App.DecidePaymentDeclaration(r.Context(), u, r.PathValue("id"), accept)
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, d)
		return nil
	}
}

func (s *Server) listPaymentSuggestions(w http.ResponseWriter, r *http.Request, _ app.User) error {
	list, err := s.App.ListPaymentSuggestions(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"suggestions": list})
	return nil
}

// postDeclare is the pay page's "I already paid".
func (s *Server) postDeclare(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Note string `json:"note"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	p, err := s.App.DeclarePayment(r.Context(), r.PathValue("token"), in.Note)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, p)
	return nil
}
