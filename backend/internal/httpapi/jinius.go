package httpapi

import (
	"net/http"

	"github.com/RostKostia/SKA/backend/internal/app"
)

// The signed-in user's Jinius account. None of these ever returns the client secret.

func (s *Server) getJinius(w http.ResponseWriter, r *http.Request, u app.User) error {
	st, err := s.App.JiniusConnection(r.Context(), u.ID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, st)
	return nil
}

func (s *Server) connectJinius(w http.ResponseWriter, r *http.Request, u app.User) error {
	var in struct {
		Environment  string `json:"environment"`
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	st, err := s.App.ConnectJinius(r.Context(), u, in.Environment, in.ClientID, in.ClientSecret)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, st)
	return nil
}

func (s *Server) disconnectJinius(w http.ResponseWriter, r *http.Request, u app.User) error {
	if err := s.App.DisconnectJinius(r.Context(), u); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	return nil
}
