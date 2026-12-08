package agent

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

var sampleTools = ToolServer{Name: "arara", URL: "https://api.example.com/v1/cloud-agents/mcp", Token: "secret-token"}

func TestValidToolServer(t *testing.T) {
	if !ValidToolServer(sampleTools) {
		t.Fatal("expected valid tool server")
	}
	for name, mutate := range map[string]func(*ToolServer){
		"http":        func(s *ToolServer) { s.URL = "http://api.example.com/mcp" },
		"quote":       func(s *ToolServer) { s.URL = `https://api.example.com/"x` },
		"credentials": func(s *ToolServer) { s.URL = "https://user:pw@api.example.com/mcp" },
		"name":        func(s *ToolServer) { s.Name = "Arara.x" },
		"empty token": func(s *ToolServer) { s.Token = "" },
		"token space": func(s *ToolServer) { s.Token = "a b" },
		"long token":  func(s *ToolServer) { s.Token = strings.Repeat("a", 4097) },
	} {
		s := sampleTools
		mutate(&s)
		if ValidToolServer(s) {
			t.Errorf("%s: expected invalid", name)
		}
	}
}

func TestToolsReachCLIsWithoutTokenInArgs(t *testing.T) {
	tools := sampleTools
	claude := Claude{}.Run(RunInput{Prompt: "p", Tools: &tools})
	i := slices.Index(claude.Args, "--mcp-config")
	if i < 0 {
		t.Fatalf("claude args: %v", claude.Args)
	}
	var config struct {
		McpServers map[string]struct {
			Type    string            `json:"type"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(claude.Args[i+1]), &config); err != nil {
		t.Fatal(err)
	}
	server := config.McpServers["arara"]
	if server.Type != "http" || server.URL != tools.URL || server.Headers["Authorization"] != "Bearer ${GATEWAY_MCP_TOKEN}" {
		t.Fatalf("claude config: %+v", server)
	}
	codex := Codex{}.Run(RunInput{Prompt: "p", SessionID: "019a0000-0000-7000-8000-000000000000", Tools: &tools})
	want := []string{"-c", `mcp_servers.arara.url="` + tools.URL + `"`, "-c", `mcp_servers.arara.bearer_token_env_var="GATEWAY_MCP_TOKEN"`}
	if !slices.Contains(codex.Args, want[1]) || !slices.Contains(codex.Args, want[3]) || codex.Args[len(codex.Args)-2] != "019a0000-0000-7000-8000-000000000000" {
		t.Fatalf("codex args: %v", codex.Args)
	}
	for _, args := range [][]string{claude.Args, codex.Args} {
		if strings.Contains(strings.Join(args, " "), tools.Token) {
			t.Fatal("token leaked into args")
		}
	}
	if got := tools.Env(); len(got) != 1 || got[0] != "GATEWAY_MCP_TOKEN=secret-token" {
		t.Fatalf("env: %v", got)
	}
	if (*ToolServer)(nil).Env() != nil {
		t.Fatal("nil env")
	}
	if plain := (Claude{}).Run(RunInput{Prompt: "p"}); slices.Contains(plain.Args, "--mcp-config") {
		t.Fatal("unexpected config")
	}
}
