package agents_test

import (
	"strings"
	"testing"

	"still/internal/agents"
	"still/internal/api"
)

const connectionPath = "/admin/agent-connection"

func openSandbox(version int64, change func(*api.SaveAgentConnectionInput)) api.SaveAgentConnectionInput {
	in := api.SaveAgentConnectionInput{Provider: api.SandboxOpenSandbox, ApiKey: "synthetic-open-key", ExpectedVersion: version,
		Config: &api.AgentConnectionConfig{ServerUrl: "https://sandbox.example.com"}}
	if change != nil {
		change(&in)
	}
	return in
}

func (s *site) connect(in api.SaveAgentConnectionInput) api.AgentConnection {
	s.t.Helper()
	return decode[api.AgentConnection](s, s.send(s.owner, "PUT", connectionPath, in), 200)
}

func TestSwitchingTheSandbox(t *testing.T) {
	s := setup(t)
	s.connect(api.SaveAgentConnectionInput{Provider: api.SandboxInstaBox, ApiKey: "synthetic-instabox-key", ExpectedVersion: 1})
	// The InstaBox key is not one for another service.
	c := s.connect(openSandbox(2, func(in *api.SaveAgentConnectionInput) {
		in.ApiKey, in.Config.ServerUrl = "", " HTTPS://Sandbox.example.com/v1/ "
	}))
	if c.Provider == nil || *c.Provider != api.SandboxOpenSandbox || c.HasCredentials || !c.Connected || c.Version != 3 ||
		c.Config != (api.AgentConnectionConfig{ServerUrl: "https://sandbox.example.com", Image: "node:22-bookworm", Vcpus: 4, MemoryMiB: 8192}) {
		t.Fatalf("%+v", c)
	}
	if c = s.connect(openSandbox(3, nil)); !c.HasCredentials {
		t.Fatalf("%+v", c)
	}
	keep := func(in *api.SaveAgentConnectionInput) { in.ApiKey, in.Config.Vcpus = "", 2 }
	if c = s.connect(openSandbox(4, keep)); !c.HasCredentials || c.Config.Vcpus != 2 {
		t.Fatalf("lost the key: %+v", c)
	}
	for name, change := range map[string]func(*api.SaveAgentConnectionInput){
		"the key at another address": func(in *api.SaveAgentConnectionInput) {
			in.ApiKey, in.Config.ServerUrl = "", "https://other.example.com"
		},
		"set and removed": func(in *api.SaveAgentConnectionInput) { in.ClearApiKey = true },
		"unknown service": func(in *api.SaveAgentConnectionInput) { in.Provider = "boat-dev" },
		"no address":      func(in *api.SaveAgentConnectionInput) { in.Config = nil },
		"open HTTP":       func(in *api.SaveAgentConnectionInput) { in.Config.ServerUrl = "http://sandbox.example.com" },
		"image":           func(in *api.SaveAgentConnectionInput) { in.Config.Image = "--privileged" },
		"CPUs":            func(in *api.SaveAgentConnectionInput) { in.Config.Vcpus = 1000 },
		"memory":          func(in *api.SaveAgentConnectionInput) { in.Config.MemoryMiB = 5 },
		"InstaBox no key": func(in *api.SaveAgentConnectionInput) {
			*in = api.SaveAgentConnectionInput{Provider: api.SandboxInstaBox, ExpectedVersion: 5}
		},
		"InstaBox address": func(in *api.SaveAgentConnectionInput) { in.Provider = api.SandboxInstaBox },
	} {
		if r := s.send(s.owner, "PUT", connectionPath, openSandbox(5, change)); r.status != 400 {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
	if c = s.connect(openSandbox(5, func(in *api.SaveAgentConnectionInput) { in.ApiKey, in.ClearApiKey = "", true })); c.HasCredentials || !c.Connected {
		t.Fatalf("%+v", c)
	}
	s.connect(api.SaveAgentConnectionInput{Provider: api.SandboxInstaBox, ApiKey: "synthetic-instabox-key", ExpectedVersion: 6})
	if got := s.value(`SELECT string_agg(detail,'; ' ORDER BY created_at) FROM audit_log WHERE action='agent.connection.saved'`); got !=
		"Connected InstaBox; Switched from InstaBox to OpenSandbox; Replaced the OpenSandbox key; Changed the OpenSandbox settings; Removed the OpenSandbox key; Switched from OpenSandbox to InstaBox" {
		t.Fatal(got)
	}
}

func TestTestingAConnection(t *testing.T) {
	s := setup(t)
	const path = connectionPath + "/test"
	open := api.SandboxOpenSandbox
	form := api.TestAgentConnectionInput{Provider: &open, Config: &api.AgentConnectionConfig{ServerUrl: "https://sandbox.example.com"}}
	s.refuse(s.send(s.member, "POST", path, form), 403, "forbidden")
	s.refuse(s.send(s.owner, "POST", path, api.TestAgentConnectionInput{}), 409, "not_connected")
	ask := func(in api.TestAgentConnectionInput) api.AgentTestResult {
		t.Helper()
		return decode[api.AgentTestResult](s, s.send(s.owner, "POST", path, in), 200)
	}
	if out := ask(form); !out.Ok || !strings.Contains(out.Message, "strict mode") {
		t.Fatalf("%+v", out)
	}
	refused := form
	refused.ApiKey = agents.FakeRefusedKey
	if out := ask(refused); out.Ok || out.Message != "OpenSandbox refused the API key." {
		t.Fatalf("%+v", out)
	}
	s.check(`SELECT NOT EXISTS(SELECT FROM agent_settings WHERE provider IS NOT NULL) AND NOT EXISTS(SELECT FROM audit_log WHERE action LIKE 'agent.connection%')
		AND NOT EXISTS(SELECT FROM idempotency_keys)`)
	s.connect(openSandbox(1, func(in *api.SaveAgentConnectionInput) { in.ApiKey = agents.FakeRefusedKey }))
	if out := ask(form); out.Ok { // An empty key means the saved one.
		t.Fatal("did not use the saved key")
	}
	if out := ask(api.TestAgentConnectionInput{}); out.Ok {
		t.Fatal("did not use the saved connection")
	}
	t.Setenv("STILL_TOTP_KEY", strings.Repeat("cd", 32))
	s.refuse(s.send(s.owner, "POST", path, api.TestAgentConnectionInput{}), 409, "credentials_unreadable")
	off := setupRunner(t, agents.RunnerOff)
	off.refuse(off.send(off.owner, "POST", path, form), 409, "agents_unavailable")
}

func TestProviderKeyStaysSecret(t *testing.T) {
	s := setup(t)
	const path, secret = "/admin/agent-providers", "sk-synthetic-provider-key"
	in := provider("Gateway")
	in.ApiKey = secret
	first := s.sendKey(s.owner, "POST", path, "create", in)
	if p := decode[api.AgentProvider](s, first, 201); !p.HasApiKey {
		t.Fatalf("%+v", p)
	}
	if s.sendKey(s.owner, "POST", path, "create", in) != first {
		t.Fatal("a retry gave another answer")
	}
	if strings.Contains(first.body+s.get(s.owner, "/admin/agents").body, secret) {
		t.Fatal("the key was returned")
	}
	for _, table := range []string{"agent_providers", "audit_log", "idempotency_keys"} {
		s.check(`SELECT NOT EXISTS(SELECT FROM `+table+` x WHERE position($1 IN x::text)>0 OR position(encode(convert_to($1,'UTF8'),'hex') IN x::text)>0)`, secret)
	}
	save := func(version int64, change func(*api.AgentProviderInput)) response {
		in := provider("Gateway")
		change(&in)
		return s.send(s.owner, "PUT", path+"/gateway", api.UpdateAgentProviderInput{Provider: in, ExpectedVersion: version})
	}
	sealed := s.value(`SELECT encode(api_key_ciphertext,'hex') FROM agent_providers WHERE id='gateway'`)
	if p := decode[api.AgentProvider](s, save(1, func(in *api.AgentProviderInput) { in.BaseUrl += "/other" }), 200); !p.HasApiKey ||
		s.value(`SELECT encode(api_key_ciphertext,'hex') FROM agent_providers WHERE id='gateway'`) != sealed {
		t.Fatal("lost the key")
	}
	s.refuse(save(2, func(in *api.AgentProviderInput) { in.BaseUrl = "https://elsewhere.example.com" }), 400, "invalid_request")
	s.refuse(save(2, func(in *api.AgentProviderInput) { in.ApiKey, in.ClearApiKey = "x", true }), 400, "invalid_request")
	s.refuse(save(2, func(in *api.AgentProviderInput) { in.ApiKey = "two words" }), 400, "invalid_request")
	if p := decode[api.AgentProvider](s, save(2, func(in *api.AgentProviderInput) {
		in.BaseUrl, in.ApiKey = "https://elsewhere.example.com", secret
	}), 200); !p.HasApiKey {
		t.Fatalf("%+v", p)
	}
	if err := agents.VerifyDeploymentKey(t.Context(), s.db); err != nil {
		t.Fatal(err)
	}
	if p := decode[api.AgentProvider](s, save(3, func(in *api.AgentProviderInput) {
		in.BaseUrl, in.ClearApiKey = "https://third.example.com", true
	}), 200); p.HasApiKey {
		t.Fatalf("%+v", p)
	}
	t.Setenv("STILL_TOTP_KEY", "")
	s.refuse(save(4, func(in *api.AgentProviderInput) { in.ApiKey = secret }), 409, "encryption_key_required")
}

// Only InstaBox knows keys by a name.
func TestKeyNameBelongsToInstaBox(t *testing.T) {
	s := setup(t)
	create := func(name string) response {
		in := input(name)
		in.KeyName = ""
		return s.send(s.owner, "POST", "/admin/agents", in)
	}
	decode[api.AgentProfile](s, create("Before"), 201)
	s.connect(api.SaveAgentConnectionInput{Provider: api.SandboxInstaBox, ApiKey: "synthetic-instabox-key", ExpectedVersion: 1})
	s.refuse(create("Calvin"), 400, "invalid_request")
	s.connect(openSandbox(2, nil))
	calvin := decode[api.AgentProfile](s, create("Calvin"), 201)
	test := func() api.AgentTestResult {
		t.Helper()
		return decode[api.AgentTestResult](s, s.send(s.owner, "POST", "/admin/agents/"+calvin.Id+"/test", api.ExpectedVersion{ExpectedVersion: 1}), 200)
	}
	if out := test(); out.Ok || !strings.Contains(out.Message, "API key") {
		t.Fatalf("%+v", out)
	}
	p := s.providers()["anthropic"]
	decode[api.AgentProvider](s, s.send(s.owner, "PUT", "/admin/agent-providers/anthropic", api.UpdateAgentProviderInput{ExpectedVersion: p.Version,
		Provider: api.AgentProviderInput{Name: p.Name, Protocol: p.Protocol, BaseUrl: p.BaseUrl, Models: p.Models, ApiKey: "sk-synthetic"}}), 200)
	if out := test(); !out.Ok {
		t.Fatalf("%+v", out)
	}
}
