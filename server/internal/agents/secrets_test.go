package agents

import (
	"errors"
	"strings"
	"testing"
)

func TestSecretBelongsToOneWorkspace(t *testing.T) {
	t.Setenv("STILL_TOTP_KEY", strings.Repeat("ab", 32))
	sealed, err := seal("ws-1", legacyUse, "synthetic-key")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := open("ws-1", legacyUse, sealed); err != nil || got != "synthetic-key" {
		t.Fatal(got, err)
	}
	if _, err := open("ws-2", legacyUse, sealed); !errors.Is(err, ErrKeyUnavailable) {
		t.Fatal("another workspace opened the key", err)
	}
	if _, err := open("ws-1", credentialsUse, sealed); !errors.Is(err, ErrKeyUnavailable) {
		t.Fatal("another use opened the key", err)
	}
	if again, err := seal("ws-1", legacyUse, "synthetic-key"); err != nil || string(again) == string(sealed) {
		t.Fatal("sealing is not randomized", err)
	}
}

func TestCredentialsKeepReadingAnOldInstaBoxKey(t *testing.T) {
	t.Setenv("STILL_TOTP_KEY", strings.Repeat("ab", 32))
	old, err := seal("ws", legacyUse, "ibk_old")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := sealCredentials("ws", "ibk_new")
	if err != nil {
		t.Fatal(err)
	}
	provider, err := seal("ws", providerKeyUse("anthropic"), "sk-other")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		sealed []byte
		want   string
		err    error
	}{{old, "ibk_old", nil}, {saved, "ibk_new", nil}, {nil, "", nil}, {provider, "", ErrKeyUnavailable}, {[]byte{0}, "", ErrKeyUnavailable}} {
		if got, err := openCredentials("ws", c.sealed); got != c.want || !errors.Is(err, c.err) {
			t.Errorf("%q %v, want %q %v", got, err, c.want, c.err)
		}
	}
	if none, err := sealCredentials("ws", ""); none != nil || err != nil {
		t.Fatal("sealed an empty key", err)
	}
}

func TestRunnerFromEnv(t *testing.T) {
	for value, want := range map[string]Runner{"": RunnerAuto, "auto": RunnerAuto, "instabox": RunnerAuto, " fake ": RunnerFake, "off": RunnerOff, "none": RunnerOff, "docker": ""} {
		t.Setenv("STILL_AGENT_RUNNER", value)
		if got, err := OptionsFromEnv(); got.Runner != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q %v", value, got.Runner, err)
		}
	}
	// Forgetting to choose must not start anything.
	if NewService(nil, Options{}).available() || NewService(nil, Options{Runner: RunnerOff}).available() {
		t.Fatal("agents are available without a runner")
	}
}

func TestServerURL(t *testing.T) {
	for text, want := range map[string]string{
		" https://Sandbox.Example.com/ ":          "https://sandbox.example.com",
		"https://sandbox.example.com:8443/os/v1/": "https://sandbox.example.com:8443/os",
		"http://127.0.0.1:8090":                   "http://127.0.0.1:8090",
		"http://[::1]:8090/v1":                    "http://[::1]:8090",
		"http://10.1.2.3:8090":                    "http://10.1.2.3:8090",
		"http://100.100.1.2:8090":                 "http://100.100.1.2:8090",
		"http://host.docker.internal:8090":        "http://host.docker.internal:8090",
		"http://opensandbox:8090":                 "http://opensandbox:8090",
		"http://box.tail1234.ts.net":              "http://box.tail1234.ts.net",
		// The key would travel in the open.
		"http://sandbox.example.com:8090": "",
		"http://8.8.8.8":                  "",
		// Addresses that give away a cloud server's own access.
		"http://169.254.169.254": "", "https://169.254.169.254": "", "http://0.0.0.0:80": "",
		"": "", "sandbox.example.com": "", "ftp://10.0.0.1": "", "https://user:pass@sandbox.example.com": "",
		"https://sandbox.example.com/?key=1": "", "https://sandbox.example.com/#a": "", "https://sandbox.example.com/a/../b": "",
	} {
		if got, err := serverURL(text); got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q %v, want %q", text, got, err, want)
		}
	}
}
