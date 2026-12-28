package agents_test

import (
	"encoding/json"
	"strings"
	"testing"

	"still/internal/agents"
	"still/internal/api"
)

func TestSettingsThatCanRun(t *testing.T) {
	model := &api.AgentModel{Id: "m", InputPrice: 1, OutputPrice: 1}
	claude := &agents.Endpoint{Name: "Claude", Protocol: api.AgentProtocolAnthropic, BaseURL: "https://api.anthropic.com"}
	gateway := &agents.Endpoint{Name: "Gateway", Protocol: api.AgentProtocolAnthropic, BaseURL: "https://ai.example.com", Model: model}
	for name, c := range map[string]struct {
		settings agents.Settings
		sandbox  api.AgentSandboxProvider
		want     string // Empty means that it can run.
	}{
		"Claude Code":             {agents.Settings{Tool: api.AgentToolClaudeCode, Model: "any", KeyName: "K", Endpoint: claude}, api.SandboxInstaBox, ""},
		"Claude Code and gateway": {agents.Settings{Tool: api.AgentToolClaudeCode, Model: "m", KeyName: "K", Endpoint: gateway}, api.SandboxInstaBox, "Claude models from Anthropic"},
		"Pi":                      {agents.Settings{Tool: api.AgentToolPi, Model: "m", KeyName: "K", Endpoint: gateway}, api.SandboxInstaBox, ""},
		"Pi without a price":      {agents.Settings{Tool: api.AgentToolPi, Model: "other", KeyName: "K", Endpoint: claude}, api.SandboxInstaBox, `Claude has no model "other"`},
		"no provider":             {agents.Settings{Tool: api.AgentToolPi, Provider: "gone", Model: "m", KeyName: "K"}, api.SandboxInstaBox, `no AI provider "gone"`},
		"other tool":              {agents.Settings{Tool: api.AgentToolOpenCode, Model: "m", KeyName: "K", Endpoint: gateway}, api.SandboxOpenSandbox, "Claude Code and Pi"},
		"key name":                {agents.Settings{Tool: api.AgentToolPi, Model: "m", KeyName: "a-b", Endpoint: gateway}, api.SandboxInstaBox, "underscores"},
		"no key name":             {agents.Settings{Tool: api.AgentToolPi, Model: "m", Endpoint: gateway}, api.SandboxInstaBox, "no InstaBox key name"},
		"no name needed":          {agents.Settings{Tool: api.AgentToolPi, Model: "m", Endpoint: gateway}, api.SandboxOpenSandbox, ""},
		"leftover name":           {agents.Settings{Tool: api.AgentToolPi, Model: "m", KeyName: "a-b", Endpoint: gateway}, api.SandboxOpenSandbox, ""},
	} {
		sandbox, _ := agents.SandboxFor(c.sandbox)
		if got := c.settings.Problem(sandbox); (got == "") != (c.want == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func provider(name string) api.AgentProviderInput {
	return api.AgentProviderInput{Name: name, Protocol: api.AgentProtocolOpenAI, BaseUrl: "https://llm.example.com/v1",
		Models: []api.AgentModel{{Id: "@cf/qwen:free", InputPrice: 0.1, OutputPrice: 0.4}, {Id: "big", InputPrice: 1, OutputPrice: 4}}}
}

func (s *site) providers() map[string]api.AgentProvider {
	s.t.Helper()
	out := map[string]api.AgentProvider{}
	for _, p := range decode[api.AgentDirectory](s, s.get(s.owner, "/admin/agents"), 200).Providers {
		out[p.Id] = p
	}
	return out
}

func TestProviderLifecycle(t *testing.T) {
	s := setup(t)
	const path = "/admin/agent-providers"
	seeded := s.providers()
	if len(seeded) != 3 || seeded["coralbricks"].BaseUrl != "https://inference.coralbricks.ai/v1" || seeded["coralbricks"].Models[0].Id != "deepseek-v4.1-flash-abliterated-value" ||
		seeded["anthropic"].Protocol != api.AgentProtocolAnthropic || len(seeded["fireworks"].Models) != 73 {
		t.Fatalf("wrong first providers: %+v", seeded)
	}

	s.refuse(s.send(s.member, "POST", path, provider("Mine")), 403, "forbidden")
	in := provider("  Our Gateway! ")
	in.BaseUrl = " https://LLM.example.com:443/v1/ "
	first := s.sendKey(s.owner, "POST", path, "create", in)
	gateway := decode[api.AgentProvider](s, first, 201)
	if gateway.Id != "our-gateway" || gateway.Name != "Our Gateway!" || gateway.BaseUrl != "https://llm.example.com/v1" || gateway.Version != 1 || len(gateway.Models) != 2 {
		t.Fatalf("wrong provider: %+v", gateway)
	}
	if again := s.sendKey(s.owner, "POST", path, "create", in); again != first {
		t.Fatal("a retry created another provider")
	}
	s.refuse(s.send(s.owner, "POST", path, provider("our gateway!")), 409, "provider_name_taken")
	if p := decode[api.AgentProvider](s, s.send(s.owner, "POST", path, provider("Our-Gateway")), 201); p.Id != "our-gateway-2" {
		t.Fatal(p.Id)
	}
	if p := decode[api.AgentProvider](s, s.send(s.owner, "POST", path, api.AgentProviderInput{Name: "模型", Protocol: api.AgentProtocolAnthropic, BaseUrl: "https://ai.example.com", Models: []api.AgentModel{}}), 201); p.Id != "provider" || p.Models == nil {
		t.Fatalf("%+v", p)
	}

	// An agent can use any of them, and a session keeps what it started with.
	project := s.project("WR", api.Workspace)
	agent := input("Huang", project)
	agent.Tool, agent.Provider, agent.Model = api.AgentToolPi, gateway.Id, "@cf/qwen:free"
	huang := decode[api.AgentProfile](s, s.send(s.owner, "POST", "/admin/agents", agent), 201)
	session := s.delegate(s.member, s.issue(project, "Refund bug"), huang)
	var frozen agents.Settings
	if err := json.Unmarshal([]byte(s.value(`SELECT settings::text FROM agent_sessions WHERE id=$1`, session.Id)), &frozen); err != nil || frozen.Endpoint == nil ||
		frozen.Endpoint.BaseURL != "https://llm.example.com/v1" || frozen.Endpoint.Model == nil || frozen.Endpoint.Model.OutputPrice != 0.4 {
		t.Fatalf("%+v %v", frozen.Endpoint, err)
	}

	change := provider("Renamed")
	s.refuse(s.send(s.owner, "PUT", path+"/our-gateway", api.UpdateAgentProviderInput{Provider: change, ExpectedVersion: 4}), 409, "version_conflict")
	change.Models = change.Models[1:]
	s.refuse(s.send(s.owner, "PUT", path+"/our-gateway", api.UpdateAgentProviderInput{Provider: change, ExpectedVersion: 1}), 409, "provider_in_use")
	s.refuse(s.send(s.owner, "DELETE", path+"/our-gateway", api.ExpectedVersion{ExpectedVersion: 1}), 409, "provider_in_use")
	change = provider("Renamed")
	change.Models = change.Models[:1]
	renamed := decode[api.AgentProvider](s, s.send(s.owner, "PUT", path+"/our-gateway", api.UpdateAgentProviderInput{Provider: change, ExpectedVersion: 1}), 200)
	if renamed.Id != "our-gateway" || renamed.Name != "Renamed" || renamed.Version != 2 || len(renamed.Models) != 1 {
		t.Fatalf("%+v", renamed)
	}
	// An agent that cannot run already does not stand in the way of a change.
	s.exec(`UPDATE agent_profiles SET model='unknown' WHERE id=$1`, huang.Id)
	change.Models = []api.AgentModel{}
	decode[api.AgentProvider](s, s.send(s.owner, "PUT", path+"/our-gateway", api.UpdateAgentProviderInput{Provider: change, ExpectedVersion: 2}), 200)

	decode[api.BatchResult](s, s.send(s.owner, "DELETE", "/admin/agents/"+huang.Id, api.ExpectedVersion{ExpectedVersion: 1}), 200)
	decode[api.BatchResult](s, s.send(s.owner, "DELETE", path+"/our-gateway", api.ExpectedVersion{ExpectedVersion: 3}), 200)
	for _, id := range []string{"our-gateway", "No Such", "11111111-1111-4111-8111-111111111111"} {
		s.refuse(s.send(s.owner, "DELETE", path+"/"+strings.ReplaceAll(id, " ", "%20"), api.ExpectedVersion{ExpectedVersion: 1}), 404, "not_found")
	}
	// Nothing depends on the first three either.
	for id, p := range seeded {
		decode[api.BatchResult](s, s.send(s.owner, "DELETE", path+"/"+id, api.ExpectedVersion{ExpectedVersion: p.Version}), 200)
	}
	if n := s.value(`SELECT count(*)::text FROM audit_log WHERE action LIKE 'agent.provider.%' AND category='workspace'`); n != "9" {
		t.Fatal(n)
	}
}

func TestProvidersThatCannotWork(t *testing.T) {
	s := setup(t)
	minus, nothing := -1.0, 0
	for name, spoil := range map[string]func(*api.AgentProviderInput){
		"name":            func(in *api.AgentProviderInput) { in.Name = " " },
		"protocol":        func(in *api.AgentProviderInput) { in.Protocol = "soap" },
		"no URL":          func(in *api.AgentProviderInput) { in.BaseUrl = "" },
		"plain HTTP":      func(in *api.AgentProviderInput) { in.BaseUrl = "http://llm.example.com" },
		"credentials":     func(in *api.AgentProviderInput) { in.BaseUrl = "https://user:pass@llm.example.com" },
		"query":           func(in *api.AgentProviderInput) { in.BaseUrl = "https://llm.example.com/v1?key=x" },
		"port":            func(in *api.AgentProviderInput) { in.BaseUrl = "https://llm.example.com:8443/v1" },
		"IPv4":            func(in *api.AgentProviderInput) { in.BaseUrl = "https://10.0.0.1/v1" },
		"IPv6":            func(in *api.AgentProviderInput) { in.BaseUrl = "https://[::1]/v1" },
		"localhost":       func(in *api.AgentProviderInput) { in.BaseUrl = "https://localhost/v1" },
		"wildcard":        func(in *api.AgentProviderInput) { in.BaseUrl = "https://*.example.com" },
		"path":            func(in *api.AgentProviderInput) { in.BaseUrl = "https://llm.example.com/$KEY" },
		"dots":            func(in *api.AgentProviderInput) { in.BaseUrl = "https://llm.example.com/a/../b" },
		"GitHub":          func(in *api.AgentProviderInput) { in.BaseUrl = "https://github.com" },
		"GitHub API":      func(in *api.AgentProviderInput) { in.BaseUrl = "https://api.GitHub.com/v1" },
		"storage":         func(in *api.AgentProviderInput) { in.BaseUrl = "https://storage.googleapis.com/bucket" },
		"model flag":      func(in *api.AgentProviderInput) { in.Models[0].Id = "--api-key" },
		"model space":     func(in *api.AgentProviderInput) { in.Models[0].Id = "a b" },
		"model twice":     func(in *api.AgentProviderInput) { in.Models[0].Id = "big" },
		"free input":      func(in *api.AgentProviderInput) { in.Models[0].InputPrice = 0 },
		"free output":     func(in *api.AgentProviderInput) { in.Models[0].OutputPrice = 0 },
		"high price":      func(in *api.AgentProviderInput) { in.Models[0].OutputPrice = 10001 },
		"cache price":     func(in *api.AgentProviderInput) { in.Models[0].CacheReadPrice = &minus },
		"context":         func(in *api.AgentProviderInput) { in.Models[0].ContextWindow = &nothing },
		"too many models": func(in *api.AgentProviderInput) { in.Models = make([]api.AgentModel, 201) },
	} {
		in := provider("Broken")
		spoil(&in)
		if r := s.send(s.owner, "POST", "/admin/agent-providers", in); r.status != 400 {
			t.Errorf("%s: got %d %s", name, r.status, r.body)
		}
	}
	s.check(`SELECT count(*)=3 FROM agent_providers`)
}
