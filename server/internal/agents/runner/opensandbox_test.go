package runner

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"still/internal/agents"
	"still/internal/api"
	"still/internal/instabox/instaboxtest"
	"still/internal/opensandbox"
	"still/internal/opensandbox/opensandboxtest"
)

const modelSecret = "sk-synthetic-model-key-0123456789"

// openSite is a site that has moved from InstaBox to OpenSandbox.
type openSite struct {
	*site
	server *opensandboxtest.Fake
}

func openInput(server *opensandboxtest.Fake, version int64) api.SaveAgentConnectionInput {
	return api.SaveAgentConnectionInput{Provider: api.SandboxOpenSandbox, ApiKey: opensandboxtest.Key, ExpectedVersion: version,
		Config: &api.AgentConnectionConfig{ServerUrl: server.URL(), Image: "example/agent:1", Vcpus: 2, MemoryMiB: 4096}}
}

func setupOpen(t *testing.T, tool string) *openSite {
	s := &openSite{site: setup(t, "exit 1\n")}
	s.server = opensandboxtest.New(t, tool)
	s.send("PUT", "/admin/agent-connection", openInput(s.server, 2), 200, nil)
	s.key("anthropic", 1, func(in *api.AgentProviderInput) { in.ApiKey = modelSecret })
	return s
}

// key changes one of the workspace's AI providers.
func (s *openSite) key(id string, version int64, change func(*api.AgentProviderInput)) {
	s.t.Helper()
	var all api.AgentDirectory
	s.send("GET", "/admin/agents", nil, 200, &all)
	i := slices.IndexFunc(all.Providers, func(p api.AgentProvider) bool { return p.Id == id })
	p := all.Providers[i]
	in := api.AgentProviderInput{Name: p.Name, Protocol: p.Protocol, BaseUrl: p.BaseUrl, BearerAuth: p.BearerAuth, Models: p.Models}
	change(&in)
	s.send("PUT", "/admin/agent-providers/"+id, api.UpdateAgentProviderInput{Provider: in, ExpectedVersion: version}, 200, nil)
}

func (s *openSite) running(id string) string {
	s.t.Helper()
	var machine string
	s.until("the agent runs", func() bool {
		for _, m := range s.server.Sandboxes() {
			if m.Request.Metadata[labelSession] == id && s.server.Read(m.ID, opensandboxtest.Dir+"/"+id+"/pid") != nil {
				machine = m.ID
				return true
			}
		}
		return false
	})
	return machine
}

func (s *openSite) release(machine, id string) {
	s.server.Put(machine, opensandboxtest.Dir+"/"+id+"/go", nil)
}

func (s *openSite) cleaned() {
	s.t.Helper()
	s.until("no machine is left", func() bool {
		return len(s.server.Sandboxes()) == 0 && s.value(`SELECT count(*)::text FROM agent_sessions WHERE machine_id IS NOT NULL AND machine_deleted_at IS NULL`) == "0"
	})
}

func TestTicketBecomesDraftPullOnOpenSandbox(t *testing.T) {
	s := setupOpen(t, thinking+`printf '%s' "$ANTHROPIC_API_KEY" > "$STILL_DIR/key"
env > "$STILL_DIR/env.tmp" && mv "$STILL_DIR/env.tmp" "$STILL_DIR/env"
`+fix+hold+success)
	// With this sandbox, an agent needs no key name.
	s.exec(`UPDATE agent_profiles SET key_name=''`)
	s.server.StartSlowly(5)
	id := s.delegate()
	s.start()
	machine := s.running(id)

	box := s.server.Sandboxes()[0]
	r := box.Request
	if r.Image.URI != "example/agent:1" || r.Timeout != 7200 || r.ResourceLimits["cpu"] != "2" || r.ResourceLimits["memory"] != "4096Mi" ||
		r.Metadata[labelSession] != id || r.Metadata[labelAttempt] != "1" || r.Metadata[labelWorkspace] != s.ws {
		t.Fatalf("wrong machine: %+v", r)
	}
	// Nothing goes out but to the provider and the package sites.
	hosts := []string{}
	for _, rule := range r.NetworkPolicy.Egress {
		if rule.Action != "allow" {
			t.Fatalf("%+v", rule)
		}
		hosts = append(hosts, rule.Target)
	}
	if r.NetworkPolicy.DefaultAction != "deny" || !r.CredentialProxy.Enabled || !slices.Equal(hosts, append([]string{"api.anthropic.com"}, packageDomains...)) {
		t.Fatalf("wrong network: %+v", r.NetworkPolicy)
	}
	// The key is in the vault, for the provider's host alone.
	if v := box.Vault; v == nil || len(v.Credentials) != 1 || v.Credentials[0].Source.Value != modelSecret || len(v.Bindings) != 1 ||
		!slices.Equal(v.Bindings[0].Match.Hosts, []string{"api.anthropic.com"}) || !slices.Equal(v.Bindings[0].Match.Schemes, []string{"https"}) ||
		!slices.Equal(v.Bindings[0].Auth.Headers, []opensandbox.Header{{Name: "x-api-key", Credential: "ai-key"}}) {
		t.Fatalf("wrong vault: %+v", box.Vault)
	}
	dir := opensandboxtest.Dir + "/" + id
	s.until("the tool has written its environment", func() bool { return s.server.Read(machine, dir+"/env") != nil })
	if key := string(s.server.Read(machine, dir+"/key")); key != keyPlaceholder || r.Env["STILL_AI_KEY"] != keyPlaceholder {
		t.Fatalf("wrong placeholder: %q", key)
	}
	if env := string(s.server.Read(machine, dir+"/env")); strings.Contains(env, modelSecret) || !strings.Contains(env, "IS_SANDBOX=1") {
		t.Fatal("wrong environment")
	}

	s.release(machine, id)
	if done := s.reaches(id, api.AgentSessionDone); done.PullUrl == nil || done.Usage.CostCents != 13 {
		t.Fatalf("wrong result: %+v", done)
	}
	files, _ := s.hub.Commit(repoName, s.hub.PullsFor(repoName)[0].HeadBranch)
	if string(files["src/calc.mjs"].Content) != "export const add = (a, b) => a + b\n" {
		t.Fatalf("wrong change: %+v", files)
	}
	s.cleaned()
	if s.value(`SELECT sandbox_provider||(create_requested_at IS NULL)::text FROM agent_sessions`) != "opensandboxtrue" || len(s.box.Machines()) != 0 {
		t.Fatal("wrong service on record")
	}
	for _, table := range []string{"agent_sessions", "agent_activities", "audit_log", "agent_providers", "agent_settings", "idempotency_keys"} {
		for _, secret := range []string{modelSecret, opensandboxtest.Key} {
			if s.value(`SELECT count(*)::text FROM `+table+` x WHERE position($1 IN x::text)>0 OR position(encode(convert_to($1,'UTF8'),'hex') IN x::text)>0`, secret) != "0" {
				t.Fatalf("%s has a key in plain text", table)
			}
		}
	}
	if strings.Contains(logged.about(id), modelSecret) {
		t.Fatal("the key is in the log")
	}
}

func TestPiOnOpenSandboxUsesABearerKey(t *testing.T) {
	s := setupOpen(t, piWorks+`cp "$PI_CODING_AGENT_DIR/models.json" "$STILL_DIR/models"
`+fix+hold+piDone)
	s.key("fireworks", 1, func(in *api.AgentProviderInput) { in.ApiKey = modelSecret })
	id := s.delegateTo(s.agent("Huang", api.AgentToolPi, "fireworks", "").Id)
	s.start()
	machine := s.running(id)
	s.until("Pi has its models", func() bool { return s.server.Read(machine, opensandboxtest.Dir+"/"+id+"/models") != nil })
	if models := string(s.server.Read(machine, opensandboxtest.Dir+"/"+id+"/models")); !strings.Contains(models, `"apiKey":"$STILL_AI_KEY"`) {
		t.Fatal(models)
	}
	v := s.server.Sandboxes()[0].Vault
	if v.Credentials[0].Source.Value != "Bearer "+modelSecret || !slices.Equal(v.Bindings[0].Auth.Headers, []opensandbox.Header{{Name: "Authorization", Credential: "ai-bearer"}}) {
		t.Fatalf("%+v", v)
	}
	s.release(machine, id)
	s.reaches(id, api.AgentSessionDone)
	s.cleaned()
}

func TestVaultSendsWhatTheProviderReads(t *testing.T) {
	for name, c := range map[string]struct {
		protocol api.AgentProtocol
		bearer   bool
		want     map[string]string
	}{
		"Anthropic":            {api.AgentProtocolAnthropic, false, map[string]string{"x-api-key": "secret"}},
		"Anthropic and bearer": {api.AgentProtocolAnthropic, true, map[string]string{"x-api-key": "secret", "Authorization": "Bearer secret"}},
		"OpenAI":               {api.AgentProtocolOpenAI, false, map[string]string{"Authorization": "Bearer secret"}},
		"OpenAI and bearer":    {api.AgentProtocolOpenAI, true, map[string]string{"Authorization": "Bearer secret"}},
	} {
		r := machineRequest(&agents.Job{Sandbox: api.SandboxOpenSandbox, Settings: agents.Settings{KeyName: "LEFT_OVER", MaxMinutes: 10,
			Endpoint: &agents.Endpoint{Protocol: c.protocol, BearerAuth: c.bearer, BaseURL: "https://ai.example.com/v1"}}}, "secret")
		v := vault(r.Key)
		got, values := map[string]string{}, map[string]string{}
		for _, credential := range v.Credentials {
			values[credential.Name] = credential.Source.Value
		}
		for _, h := range v.Bindings[0].Auth.Headers {
			got[h.Name] = values[h.Credential]
		}
		if fmt.Sprint(got) != fmt.Sprint(c.want) || r.Key.Name != "STILL_AI_KEY" || !slices.Equal(v.Bindings[0].Match.Hosts, []string{"ai.example.com"}) {
			t.Errorf("%s: %v %+v", name, got, r.Key)
		}
	}
}

// Without its whole protection, no agent starts and no machine stays.
func TestOpenSandboxThatCannotStart(t *testing.T) {
	const strict = `mode = "dns+nft"`
	for name, c := range map[string]struct {
		spoil func(*openSite)
		want  string
	}{
		"no egress":     {func(s *openSite) { s.server.Egress("") }, strict},
		"DNS only":      {func(s *openSite) { s.server.Egress("dns") }, strict},
		"not enforced":  {func(s *openSite) { s.server.Enforced("dns") }, strict},
		"no vault":      {func(s *openSite) { s.server.Fail("vault", 1, 404, "", "404 page not found") }, strict},
		"vault refused": {func(s *openSite) { s.server.Fail("vault", 1, 400, "", "bad vault") }, strict},
		"no policy":     {func(s *openSite) { s.server.Fail("policy", 1, 501, "SANDBOX::API_NOT_SUPPORTED", "x") }, strict},
		"old programs":  {func(s *openSite) { s.server.Fail("exec", 1, 502, "BACKEND_RESPONSE_FAILED", "x") }, ""},
		"stops at once": {func(s *openSite) {
			s.server.Fail("ready", 1, 502, "X", "x")
			s.server.Hook("ready", func() { s.server.SetState("sbx-1", "Terminated") })
		}, "stopped right after its start"},
		"image":     {func(s *openSite) { s.server.Fail("create", 1, 500, "DOCKER::SANDBOX_IMAGE_PULL_FAILED", "upstream") }, "container image example/agent:1"},
		"resources": {func(s *openSite) { s.server.Fail("create", 1, 400, "SANDBOX::INVALID_PARAMETER", "upstream") }, "CPUs and memory"},
		"time": {func(s *openSite) {
			s.server.Fail("create", 1, 400, "SANDBOX::INVALID_PARAMETER", "Sandbox timeout 7200s exceeds configured maximum of 60s")
		}, "max_sandbox_timeout_seconds"},
		"wrong key":      {func(s *openSite) { s.server.Fail("list", 9, 401, "INVALID_API_KEY", "upstream") }, "OpenSandbox refused the API key"},
		"no model key":   {func(s *openSite) { s.key("anthropic", 2, func(in *api.AgentProviderInput) { in.ClearApiKey = true }) }, "Anthropic has no saved API key"},
		"unreadable key": {func(s *openSite) { s.exec(`UPDATE agent_providers SET api_key_ciphertext='\x00'`) }, "cannot read the saved API key of Anthropic"},
	} {
		t.Run(name, func(t *testing.T) {
			s := setupOpen(t, success)
			c.spoil(s)
			id := s.delegate()
			s.start()
			if c.want == "" { // It passes with another try.
				s.until("it tries again", func() bool { return s.server.Calls("create") > 1 })
				s.exec(`UPDATE agent_sessions SET state='stopped',finished_at=now() WHERE finished_at IS NULL`)
			} else {
				s.reaches(id, api.AgentSessionFailed)
				if text := s.last(id).Text; !strings.Contains(text, c.want) || strings.Contains(text, "upstream") {
					t.Fatal(text)
				}
				if s.value(`SELECT (create_requested_at IS NULL)::text FROM agent_sessions`) != "true" {
					t.Fatal("a refused machine is still on record")
				}
			}
			s.cleaned()
		})
	}
}

// The key belongs to the provider's host. After a move it must not go to the
// host that a waiting session still has.
func TestModelKeyDoesNotFollowAnOldSession(t *testing.T) {
	s := setupOpen(t, success)
	s.key("coralbricks", 1, func(in *api.AgentProviderInput) { in.ApiKey = modelSecret })
	id := s.delegateTo(s.agent("Ada", api.AgentToolPi, "coralbricks", "").Id)
	s.key("coralbricks", 2, func(in *api.AgentProviderInput) {
		in.BaseUrl, in.ApiKey = "https://other.example.com/v1", modelSecret+"-other"
	})
	s.start()
	s.reaches(id, api.AgentSessionFailed)
	if text := s.last(id).Text; !strings.Contains(text, "has another address now") || s.server.Calls("create") != 0 {
		t.Fatal(text)
	}
}

// A crash between the two steps of a start leaves a machine without its key.
func TestUnfinishedOpenSandboxMachineIsReplaced(t *testing.T) {
	s := setupOpen(t, fix+success)
	id := s.delegate()
	half := s.server.Add(map[string]string{labelSession: id, labelAttempt: "1", labelWorkspace: s.ws})
	other := s.server.Add(map[string]string{"owner": "somebody else"})
	s.start()
	s.reaches(id, api.AgentSessionDone)
	s.until("only the other machine is left", func() bool { list := s.server.Sandboxes(); return len(list) == 1 && list[0].ID == other })
	if s.value(`SELECT machine_id FROM agent_sessions`) == half {
		t.Fatal("used a machine that has no key")
	}
}

func TestOpenSandboxTroubleOnTheWay(t *testing.T) {
	s := setupOpen(t, thinking+hold+fix+success)
	s.server.Fail("create", 2, 409, "KUBERNETES::QUOTA_EXCEEDED", "upstream")
	id := s.delegate()
	s.start()
	first := s.running(id)
	if n := s.value(`SELECT count(*)::text FROM agent_activities WHERE body LIKE 'OpenSandbox cannot start another machine yet%'`); n != "1" {
		t.Fatal(n)
	}
	// Somebody paused it on the server.
	s.server.SetState(first, "Paused")
	s.until("it is awake", func() bool { return s.server.Sandboxes()[0].State == "Running" })
	s.server.Lose(first)
	s.until("a second attempt starts", func() bool { return s.value(`SELECT attempt::text FROM agent_sessions`) == "2" })
	s.server.Fail("exec", 2, 502, "BACKEND_RESPONSE_FAILED", "upstream")
	s.release(s.running(id), id)
	s.reaches(id, api.AgentSessionDone)
	s.cleaned()
}

func TestSandboxStaysWhileItHasMachines(t *testing.T) {
	s := setupOpen(t, hold+fix+success)
	id := s.delegate()
	s.start()
	machine := s.running(id)
	since := s.value(`SELECT connected_at::text FROM agent_settings`)
	insta := api.SaveAgentConnectionInput{Provider: api.SandboxInstaBox, ApiKey: instaboxtest.Key, ExpectedVersion: 3}
	moved := openInput(s.server, 3)
	moved.Config.ServerUrl = "http://127.0.0.1:1"
	for name, body := range map[string]any{"another service": insta, "another server": moved, "another key": openInput(s.server, 3)} {
		if code := s.refuse("PUT", "/admin/agent-connection", body, 409); code != "agent_machines_active" {
			t.Fatal(name, code)
		}
	}
	if code := s.refuse("DELETE", "/admin/agent-connection", api.ExpectedVersion{ExpectedVersion: 3}, 409); code != "agent_machines_active" {
		t.Fatal(code)
	}
	// Another image is for the next machine and takes nothing away from this one.
	image := openInput(s.server, 3)
	image.ApiKey, image.Config.Image = "", "example/agent:2"
	var saved api.AgentConnection
	s.send("PUT", "/admin/agent-connection", image, 200, &saved)
	if saved.Config.Image != "example/agent:2" || !saved.HasCredentials || s.value(`SELECT connected_at::text FROM agent_settings`) != since {
		t.Fatalf("%+v", saved)
	}
	s.release(machine, id)
	s.reaches(id, api.AgentSessionDone)
	s.cleaned()
	insta.ExpectedVersion = 4
	s.send("PUT", "/admin/agent-connection", insta, 200, nil)
	if got := s.value(`SELECT detail FROM audit_log WHERE action='agent.connection.saved' ORDER BY created_at DESC LIMIT 1`); got != "Switched from OpenSandbox to InstaBox" {
		t.Fatal(got)
	}
}

// A machine in one service must never be looked up, or taken for deleted, in
// another one.
func TestMachineOfAnotherServiceIsLeftAlone(t *testing.T) {
	s := setupOpen(t, success)
	s.delegate()
	s.exec(`UPDATE agent_sessions SET machine_id='m_1',sandbox_provider='instabox',attempt_started_at=now(),state='done',finished_at=now(),due_at=now()`)
	w := s.worker()
	w.deleteLeftovers(t.Context())
	if s.server.Calls("delete")+s.server.Calls("get")+s.box.Calls("delete") != 0 || s.value(`SELECT (machine_deleted_at IS NULL)::text FROM agent_sessions`) != "true" {
		t.Fatal("asked the wrong service")
	}
}

func TestAdminTestOnOpenSandbox(t *testing.T) {
	s := setupOpen(t, success)
	check := func(ok bool, want string) {
		t.Helper()
		var out api.AgentTestResult
		s.send("POST", "/admin/agents/"+s.agentID+"/test", api.ExpectedVersion{ExpectedVersion: 1}, 200, &out)
		if out.Ok != ok || !strings.Contains(out.Message, want) || strings.Contains(out.Message, "upstream") {
			t.Fatalf("%+v", out)
		}
	}
	check(true, "Calvin is set up. The first session checks the saved key of Anthropic")
	s.server.Fail("list", 1, 401, "INVALID_API_KEY", "upstream")
	check(false, "OpenSandbox refused the API key")
	s.key("anthropic", 2, func(in *api.AgentProviderInput) { in.ClearApiKey = true })
	check(false, "Save an API key with the AI provider Anthropic first")
	s.key("anthropic", 3, func(in *api.AgentProviderInput) { in.ApiKey = modelSecret })
	s.exec(`DELETE FROM github_project_repositories`)
	check(false, "linked GitHub repository")
	if s.server.Calls("create") != 0 || len(s.box.Machines()) != 0 {
		t.Fatal("the test started a machine")
	}
}

func TestConnectionTestAsksTheService(t *testing.T) {
	s := setupOpen(t, success)
	test := func(in api.TestAgentConnectionInput, ok bool, want string) {
		t.Helper()
		var out api.AgentTestResult
		s.send("POST", "/admin/agent-connection/test", in, 200, &out)
		if out.Ok != ok || !strings.Contains(out.Message, want) || strings.Contains(out.Message, "upstream") {
			t.Fatalf("%+v", out)
		}
	}
	open, insta := api.SandboxOpenSandbox, api.SandboxInstaBox
	config := openInput(s.server, 0).Config
	test(api.TestAgentConnectionInput{}, true, "OpenSandbox answered")
	test(api.TestAgentConnectionInput{Provider: &open, Config: config}, true, "OpenSandbox answered") // With the saved key.
	test(api.TestAgentConnectionInput{Provider: &open, Config: config, ApiKey: "wrong"}, false, "refused the API key")
	test(api.TestAgentConnectionInput{Provider: &open, Config: config, ClearApiKey: true}, false, "needs an API key")
	test(api.TestAgentConnectionInput{Provider: &insta, ApiKey: "wrong"}, false, "InstaBox refused the request")
	test(api.TestAgentConnectionInput{Provider: &insta, ApiKey: instaboxtest.Key}, true, "InstaBox answered")
	html := httptest.NewServer(http.NotFoundHandler())
	defer html.Close()
	test(api.TestAgentConnectionInput{Provider: &open, ApiKey: "k", Config: &api.AgentConnectionConfig{ServerUrl: html.URL}}, false, "Another service answered")
	moved := httptest.NewServer(http.RedirectHandler(s.server.URL(), http.StatusFound))
	defer moved.Close()
	test(api.TestAgentConnectionInput{Provider: &open, ApiKey: "k", Config: &api.AgentConnectionConfig{ServerUrl: moved.URL}}, false, "leads to another one")
	test(api.TestAgentConnectionInput{Provider: &open, ApiKey: "k", Config: &api.AgentConnectionConfig{ServerUrl: "http://127.0.0.1:1"}}, false, "did not answer")
	s.server.Fail("list", 1, 500, "SANDBOX::INTERNAL_ERROR", "upstream")
	test(api.TestAgentConnectionInput{}, false, "internal_error")
	// The saved key never goes to an address that was only typed in.
	calls := s.server.Calls("list")
	if code := s.refuse("POST", "/admin/agent-connection/test", api.TestAgentConnectionInput{Provider: &open, Config: &api.AgentConnectionConfig{ServerUrl: moved.URL}}, 400); code != "invalid_request" || s.server.Calls("list") != calls {
		t.Fatal(code)
	}
	if n := s.value(`SELECT version::text FROM agent_settings`); n != "3" || s.server.Calls("create") != 0 {
		t.Fatal("a test changed something", n)
	}
}

// Every driver has a description, and the other way round.
func TestEverySandboxHasADriver(t *testing.T) {
	for provider := range drivers {
		if _, ok := agents.SandboxFor(provider); !ok {
			t.Errorf("no description of %s", provider)
		}
		box, err := open(agents.Connection{Provider: provider, Key: "k", Config: api.AgentConnectionConfig{ServerUrl: "https://sandbox.example.com"}}, Options{})
		if err != nil || box.Kind() != provider || !strings.HasPrefix(box.WorkDir(), "/") {
			t.Errorf("%s: %v", provider, err)
		}
	}
	for _, provider := range []api.AgentSandboxProvider{api.SandboxInstaBox, api.SandboxOpenSandbox} {
		if drivers[provider] == nil {
			t.Errorf("no driver for %s", provider)
		}
	}
	if _, err := open(agents.Connection{Provider: "boat-dev"}, Options{}); err == nil {
		t.Error("opened an unknown service")
	}
}
