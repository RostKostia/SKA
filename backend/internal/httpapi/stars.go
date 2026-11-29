package httpapi

import (
	"net/http"

	"github.com/RostKostia/SKA/backend/internal/app"
)

func (s *Server) getStars(w http.ResponseWriter, r *http.Request, u app.User) error {
	st, err := s.App.UserStars(r.Context(), u.ID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, st)
	return nil
}

func (s *Server) redeemStars(w http.ResponseWriter, r *http.Request, u app.User) error {
	var in struct {
		Kind string `json:"kind"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	st, err := s.App.RedeemStars(r.Context(), u, in.Kind)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, st)
	return nil
}
