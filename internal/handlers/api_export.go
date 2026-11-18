package handlers

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"mirador/internal/export"
)

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	includeDeleted := !queryBool(r, "active_only")
	sections, err := export.ParseSections(r.URL.Query().Get("sections"))
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	data, err := export.ExportJSON(s.store, includeDeleted, sections)
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	filename := fmt.Sprintf("mirador-%s.json", time.Now().Format("20060102-150405"))
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(data); err != nil {
		s.logger.Error("write export response", "error", err)
	}
}

func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	conflict := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("conflict")))
	if conflict == "" {
		conflict = "duplicate"
	}
	sections, err := export.ParseSections(r.URL.Query().Get("sections"))
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if conflict != "override" && conflict != "duplicate" {
		s.writeError(w, http.StatusBadRequest, "conflict must be override or duplicate")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 20<<20)

	// JSON import: application/json body only.
	result, err := export.ImportJSON(s.store, r.Body, conflict, sections)
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, result)
}
