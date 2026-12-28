package agents

import (
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"still/internal/api"
	"still/internal/change"
)

// Sandbox is what Still has to know about a service that runs machines, apart
// from how to call it. A new service needs an entry in sandboxes, a driver in
// the runner package, and a form in the web app.
type Sandbox struct {
	// Label is the name that people see.
	Label string
	// OrgSecrets means that the service keeps the AI keys itself, and an agent
	// names one. Otherwise the key saved with the AI provider goes to the
	// service's own vault for each machine.
	OrgSecrets bool
	// needsKey means that the service has no use without an API key.
	needsKey bool
	// billed means that a machine Still cannot delete costs money.
	billed bool
	// config checks the settings that are not secret and fills in what is missing.
	config func(*api.AgentConnectionConfig) error
}

var sandboxes = map[api.AgentSandboxProvider]Sandbox{
	api.SandboxInstaBox:    {Label: "InstaBox", OrgSecrets: true, needsKey: true, billed: true, config: noConfig},
	api.SandboxOpenSandbox: {Label: "OpenSandbox", config: openSandboxConfig},
}

// SandboxFor describes a service. Its zero value has a label that fits a
// sentence.
func SandboxFor(provider api.AgentSandboxProvider) (Sandbox, bool) {
	s, ok := sandboxes[provider]
	if !ok {
		s.Label = "The sandbox service"
	}
	return s, ok
}

const (
	defaultImage  = "node:22-bookworm"
	defaultCPUs   = 4
	defaultMemory = 8192
)

func noConfig(c *api.AgentConnectionConfig) error {
	if *c != (api.AgentConnectionConfig{}) {
		return change.Invalid("InstaBox has no other settings than its API key.")
	}
	return nil
}

var imagePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,299}$`)

func openSandboxConfig(c *api.AgentConnectionConfig) error {
	var err error
	if c.ServerUrl, err = serverURL(c.ServerUrl); err != nil {
		return err
	}
	if c.Image = strings.TrimSpace(c.Image); c.Image == "" {
		c.Image = defaultImage
	}
	if c.Vcpus == 0 {
		c.Vcpus = defaultCPUs
	}
	if c.MemoryMiB == 0 {
		c.MemoryMiB = defaultMemory
	}
	switch {
	case !imagePattern.MatchString(c.Image):
		return change.Invalid("Enter the container image, such as " + defaultImage + ".")
	case c.Vcpus < 1 || c.Vcpus > 64:
		return change.Invalid("Choose 1–64 CPUs for a machine.")
	case c.MemoryMiB < 1024 || c.MemoryMiB > 262144:
		return change.Invalid("Choose 1,024–262,144 MiB of memory for a machine.")
	}
	return nil
}

// serverURL returns the normal form of a sandbox server's address. The API key
// and the code travel to it, so only a private network may do without TLS.
func serverURL(text string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(text))
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return "", change.Invalid("Enter the address of the OpenSandbox server, such as http://sandbox.internal:8080.")
	}
	if !pathPattern.MatchString(u.EscapedPath()) || strings.Contains(u.Path, "//") || slices.Contains(strings.Split(u.Path, "/"), "..") {
		return "", change.Invalid("The server address has a path that is not valid.")
	}
	host := strings.ToLower(u.Hostname())
	if ip, err := netip.ParseAddr(host); err == nil && (ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified()) {
		return "", change.Invalid("Enter the address of the OpenSandbox server, such as http://sandbox.internal:8080.")
	}
	if u.Scheme == "http" && !privateHost(host) {
		return "", change.Invalid("Use https:// for this server. Without it, the API key and your code could be read on the way. Plain http:// works only for a private address.")
	}
	// Still adds the version of the API itself.
	path := strings.TrimSuffix(strings.TrimRight(u.Path, "/"), "/v1")
	out := u.Scheme + "://" + strings.ToLower(u.Host) + path
	if len(out) > 500 {
		return "", change.Invalid("Keep the server address within 500 characters.")
	}
	return out, nil
}

// carrierNAT is what private networks such as Tailscale use.
var carrierNAT = netip.MustParsePrefix("100.64.0.0/10")

func privateHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		return ip.IsPrivate() || ip.IsLoopback() || carrierNAT.Contains(ip)
	}
	if !strings.Contains(host, ".") {
		return true // localhost, or a name in the same Docker network.
	}
	return slices.ContainsFunc([]string{".internal", ".local", ".lan", ".home.arpa", ".localhost", ".ts.net"},
		func(suffix string) bool { return strings.HasSuffix(host, suffix) })
}

// checkKey accepts anything that fits in one header.
func checkKey(key, what string) error {
	if len(key) > 2048 || !utf8.ValidString(key) || strings.ContainsFunc(key, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
		return change.Invalid("The " + what + " API key is not valid. Enter it without spaces.")
	}
	return nil
}
