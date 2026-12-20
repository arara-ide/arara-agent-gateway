package api

import (
	"net/http"

	"github.com/arara-ide/arara-agent-gateway/internal/agent"
	"github.com/arara-ide/arara-agent-gateway/internal/instance"
	"github.com/arara-ide/arara-agent-gateway/internal/run"
	"github.com/arara-ide/arara-agent-gateway/internal/store"
)

func (s *Server) workspaceFiles(manifest bool) handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		w.Header().Set("Cache-Control", "no-store")
		in, err := s.instanceParam(r)
		if err != nil {
			return err
		}
		if in.State != store.StateRunning {
			return instance.ErrNotRunning
		}
		query := r.URL.Query()
		agentName := r.PathValue("agent")
		fullName := ""
		if owner := r.PathValue("owner"); owner != "" {
			fullName = owner + "/" + r.PathValue("name")
			agentName = query.Get("agent")
		}
		if _, ok := agent.RunAdapter(agentName); (fullName == "" || agentName != "") && !ok {
			return run.ErrUnknownAgent
		}
		dir := query.Get("dir")
		var result any
		switch {
		case manifest:
			result, err = s.Workspace.Manifest(r.Context(), in, fullName, agentName, dir)
		case fullName != "":
			result, err = s.Workspace.Export(r.Context(), in, fullName, agentName, dir)
		default:
			result, err = s.Workspace.ExportAgentWorkspace(r.Context(), in, agentName, dir)
		}
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, result)
		return nil
	}
}
