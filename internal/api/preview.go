package api

import (
	"net/http"

	"github.com/arara-ide/arara-agent-gateway/internal/github"
	"github.com/arara-ide/arara-agent-gateway/internal/preview"
)

func (s *Server) previewParams(r *http.Request) (string, string, error) {
	scope, key := r.PathValue("scope"), r.PathValue("key")
	if !preview.ValidID(scope) || !preview.ValidID(key) {
		return "", "", errNotFound
	}
	if s.Previews == nil {
		return "", "", errPreviewUnavailable
	}
	return scope, key, nil
}

func (s *Server) startPreview(w http.ResponseWriter, r *http.Request) error {
	scope, key, err := s.previewParams(r)
	if err != nil {
		return err
	}
	if err := s.Previews.Start(r.Context(), scope, key, func() ([]github.ExportFile, error) {
		var input github.ExportResult
		if err := decode(r, &input); err != nil {
			return nil, err
		}
		return input.Files, nil
	}); err != nil {
		return err
	}
	w.WriteHeader(http.StatusAccepted)
	return nil
}

func (s *Server) readPreview(w http.ResponseWriter, r *http.Request) error {
	scope, key, err := s.previewParams(r)
	if err != nil {
		return err
	}
	path := r.URL.Query().Get("path")
	if path == "" {
		path = "/"
	}
	res, err := s.Previews.Read(r.Context(), scope, key, path)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, res)
	return nil
}

func (s *Server) stopPreview(w http.ResponseWriter, r *http.Request) error {
	scope, key, err := s.previewParams(r)
	if err != nil {
		return err
	}
	if err := s.Previews.Stop(r.Context(), scope, key); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
