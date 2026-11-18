package handlers

import (
	"net/http"
	"regexp"
	"strings"

	"mirador/internal/db"
)

var emailPattern = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

type settingsRequest struct {
	UserEmail *string `json:"user_email"`
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	email, err := s.store.GetSetting(db.SettingUserEmail)
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"user_email": email})
}

func (s *Server) updateSettings(w http.ResponseWriter, r *http.Request) {
	var request settingsRequest
	if err := decodeJSON(w, r, &request); err != nil {
		s.handleDBError(w, err)
		return
	}
	if request.UserEmail == nil {
		s.writeError(w, http.StatusBadRequest, "user_email is required")
		return
	}
	email := strings.TrimSpace(*request.UserEmail)
	if email != "" && !emailPattern.MatchString(email) {
		s.writeError(w, http.StatusBadRequest, "user_email must be a valid email address")
		return
	}
	if err := s.store.SetSetting(db.SettingUserEmail, email); err != nil {
		s.handleDBError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"user_email": email})
}
