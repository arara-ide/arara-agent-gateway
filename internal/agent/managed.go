package agent

const ManagedName = "arara"

type ManagedProvider struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

func RunAdapter(name string) (Adapter, bool) {
	if name == ManagedName {
		return Claude{}, true
	}
	return Get(name)
}

func ValidProvider(name string, p *ManagedProvider) bool {
	if name != ManagedName {
		return p == nil
	}
	return p != nil && ValidToolServer(ToolServer{Name: name, URL: p.URL, Token: p.Token})
}

func (p ManagedProvider) Env() []string {
	return []string{
		"CLAUDE_CONFIG_DIR=/home/agent/.arara-cloud",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"ANTHROPIC_BASE_URL=" + p.URL,
		"ANTHROPIC_AUTH_TOKEN=" + p.Token,
		"ANTHROPIC_API_KEY=",
	}
}
