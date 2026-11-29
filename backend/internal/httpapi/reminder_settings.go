package httpapi

import (
	"net/http"

	"github.com/RostKostia/SKA/backend/internal/app"
	"github.com/RostKostia/SKA/backend/internal/remind"
)

// A user's own reminder schedule and wording, one invoice's override, and the client's opt-out.

func (s *Server) myReminders(w http.ResponseWriter, r *http.Request, u app.User) error {
	settings, err := s.App.GetReminderSettings(r.Context(), u.ID)
	if err != nil {
		return err
	}
	templates, err := s.App.ListReminderTemplates(r.Context(), u.ID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": settings, "templates": templates, "placeholders": remind.Placeholders})
	return nil
}

func (s *Server) saveMyReminders(w http.ResponseWriter, r *http.Request, u app.User) error {
	var in app.ReminderSettings
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	saved, err := s.App.SaveReminderSettings(r.Context(), u.ID, in)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, saved)
	return nil
}

type wording struct {
	Kind    string `json:"kind"`
	Tone    string `json:"tone"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

func (s *Server) saveReminderTemplate(w http.ResponseWriter, r *http.Request, u app.User) error {
	var in wording
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if err := s.App.SaveReminderTemplate(r.Context(), u.ID, in.Kind, in.Tone, in.Subject, in.Body); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	return nil
}

func (s *Server) resetReminderTemplate(w http.ResponseWriter, r *http.Request, u app.User) error {
	if err := s.App.ResetReminderTemplate(r.Context(), u.ID, r.URL.Query().Get("kind"), r.URL.Query().Get("tone")); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	return nil
}

func (s *Server) previewReminder(w http.ResponseWriter, r *http.Request, _ app.User) error {
	var in wording
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	preview, err := s.App.PreviewReminder(r.Context(), in.Subject, in.Body)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, preview)
	return nil
}

func (s *Server) testReminder(w http.ResponseWriter, r *http.Request, u app.User) error {
	var in wording
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if err := s.App.SendTestReminder(r.Context(), u, in.Subject, in.Body); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]bool{"sent": true})
	return nil
}

func (s *Server) reminderSchedule(w http.ResponseWriter, r *http.Request, _ app.User) error {
	rows, err := s.App.ReminderSchedule(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"reminders": rows})
	return nil
}

func (s *Server) saveInvoiceReminder(w http.ResponseWriter, r *http.Request, u app.User) error {
	var in app.ReminderRuleInput
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if err := s.App.SaveInvoiceReminder(r.Context(), u, r.PathValue("id"), in); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	return nil
}

func (s *Server) resetInvoiceReminder(w http.ResponseWriter, r *http.Request, u app.User) error {
	if err := s.App.ResetInvoiceReminder(r.Context(), u, r.PathValue("id")); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	return nil
}

func (s *Server) applyReminders(w http.ResponseWriter, r *http.Request, u app.User) error {
	var in struct {
		InvoiceIDs []string              `json:"invoice_ids"`
		Rule       app.ReminderRuleInput `json:"rule"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	n, err := s.App.ApplyReminderRule(r.Context(), u, in.InvoiceIDs, in.Rule)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]int{"updated": n})
	return nil
}

func (s *Server) getUnsubscribe(w http.ResponseWriter, r *http.Request) error {
	u, err := s.App.UnsubscribeInfo(r.Context(), r.PathValue("token"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, u)
	return nil
}

func (s *Server) postUnsubscribe(w http.ResponseWriter, r *http.Request) error {
	u, err := s.App.OptOut(r.Context(), r.PathValue("token"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, u)
	return nil
}
