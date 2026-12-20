package api

import (
	"net/http"

	"github.com/arara-ide/arara-agent-gateway/internal/agent"
	"github.com/arara-ide/arara-agent-gateway/internal/instance"
	"github.com/arara-ide/arara-agent-gateway/internal/run"
	"github.com/arara-ide/arara-agent-gateway/internal/store"
)

func (s *Server) exportRepo(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	in, err := s.instanceParam(r)
	if err != nil {
		return err
	}
	if in.State != store.StateRunning {
		return instance.ErrNotRunning
	}
	query := r.URL.Query()
	agentName := query.Get("agent")
	if _, ok := agent.RunAdapter(agentName); agentName != "" && !ok {
		return run.ErrUnknownAgent
	}
	result, err := s.Workspace.Export(r.Context(), in, r.PathValue("owner")+"/"+r.PathValue("name"), agentName, query.Get("dir"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, result)
	return nil
}

func (s *Server) exportAgentWorkspace(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	in, err := s.instanceParam(r)
	if err != nil {
		return err
	}
	if in.State != store.StateRunning {
		return instance.ErrNotRunning
	}
	agentName := r.PathValue("agent")
	if _, ok := agent.RunAdapter(agentName); !ok {
		return run.ErrUnknownAgent
	}
	result, err := s.Workspace.ExportAgentWorkspace(r.Context(), in, agentName, r.URL.Query().Get("dir"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, result)
	return nil
}
