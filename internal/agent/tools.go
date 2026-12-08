package agent

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

const ToolTokenEnv = "GATEWAY_MCP_TOKEN"

type ToolServer struct {
	Name  string
	URL   string
	Token string
}

var toolNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

func ValidToolServer(t ToolServer) bool {
	if !toolNamePattern.MatchString(t.Name) || len(t.URL) > 2048 || t.Token == "" || len(t.Token) > 4096 {
		return false
	}
	if strings.IndexFunc(t.URL, func(r rune) bool { return r == '"' || r == '\\' || unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return false
	}
	if strings.IndexFunc(t.Token, func(r rune) bool { return r < 0x21 || r > 0x7e }) >= 0 {
		return false
	}
	u, err := url.Parse(t.URL)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && u.Fragment == ""
}

func (t *ToolServer) Env() []string {
	if t == nil {
		return nil
	}
	return []string{ToolTokenEnv + "=" + t.Token}
}

func claudeToolConfig(t ToolServer) string {
	config := map[string]any{"mcpServers": map[string]any{t.Name: map[string]any{
		"type": "http", "url": t.URL, "headers": map[string]string{"Authorization": "Bearer ${" + ToolTokenEnv + "}"},
	}}}
	data, _ := json.Marshal(config)
	return string(data)
}

func codexToolArgs(t ToolServer) []string {
	prefix := "mcp_servers." + t.Name + "."
	return []string{"-c", prefix + `url="` + t.URL + `"`, "-c", prefix + `bearer_token_env_var="` + ToolTokenEnv + `"`}
}
