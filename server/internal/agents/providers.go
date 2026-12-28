package agents

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/change"
)

// A provider is any service that serves AI models over one of two protocols.
// Administrators set them up, so nothing here knows a company, a model or a
// price. The one exception is Claude Code, which only talks to Anthropic.

// anthropicHost is where Claude Code sends its requests.
const anthropicHost = "api.anthropic.com"

const (
	maxModels = 200
	maxPrice  = 10000 // Dollars for a million tokens.
	maxTokens = 100_000_000
)

// Endpoint is what a session needs to know about its provider. A delegation
// stores it inside Settings, so the JSON names are a stored format.
type Endpoint struct {
	Name       string            `json:"name"`
	Protocol   api.AgentProtocol `json:"protocol"`
	BaseURL    string            `json:"baseUrl"`
	BearerAuth bool              `json:"bearerAuth,omitempty"`
	// Model is nil when the provider does not list the agent's model.
	Model *api.AgentModel `json:"model,omitempty"`
}

// Host is the only site besides the package sites that a machine may reach.
func (e Endpoint) Host() string {
	u, err := url.Parse(e.BaseURL)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// endpointFor picks the model by its exact name. A tool that got a similar name
// could run another model, at another price.
func endpointFor(p api.AgentProvider, model string) *Endpoint {
	e := &Endpoint{Name: p.Name, Protocol: p.Protocol, BaseURL: p.BaseUrl, BearerAuth: p.BearerAuth}
	if i := slices.IndexFunc(p.Models, func(m api.AgentModel) bool { return m.Id == model }); i >= 0 {
		e.Model = &p.Models[i]
	}
	return e
}

// providerProblem explains why the tool cannot use this provider and model, or
// is empty.
func (s Settings) providerProblem() string {
	switch {
	case s.Endpoint == nil:
		return "This workspace has no AI provider " + strconv.Quote(s.Provider) + ". Choose one that is set up, or add it."
	case s.Tool == api.AgentToolClaudeCode:
		// Claude Code has its own prices and checks the model itself.
		if s.Endpoint.Protocol != api.AgentProtocolAnthropic || s.Endpoint.Host() != anthropicHost {
			return "Claude Code runs Claude models from Anthropic. Choose a provider at https://" + anthropicHost + ", or Pi for this one."
		}
	case s.Endpoint.Model == nil:
		return s.Endpoint.Name + " has no model " + strconv.Quote(s.Model) + ". Add it to the provider with its prices, which the cost limit needs."
	}
	return ""
}

const providerQuery = `SELECT id,name,protocol,base_url,bearer_auth,api_key_ciphertext IS NOT NULL,models,version,updated_at
	FROM agent_providers WHERE workspace_id=$1 AND ($2='' OR id=$2) ORDER BY lower(name),id`

func loadProviders(ctx context.Context, tx *change.Tx, id string) ([]api.AgentProvider, error) {
	rows, err := tx.DB().Query(ctx, providerQuery, tx.Actor.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.AgentProvider, error) {
		var p api.AgentProvider
		err := row.Scan(&p.Id, &p.Name, &p.Protocol, &p.BaseUrl, &p.BearerAuth, &p.HasApiKey, &p.Models, &p.Version, &p.UpdatedAt)
		return p, err
	})
}

// loadEndpoint returns nil if the workspace has no such provider.
func loadEndpoint(ctx context.Context, tx *change.Tx, provider, model string) (*Endpoint, error) {
	if provider == "" {
		return nil, nil
	}
	list, err := loadProviders(ctx, tx, provider)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return endpointFor(list[0], model), nil
}

func providerForEdit(ctx context.Context, tx *change.Tx, id string, version int64) (api.AgentProvider, error) {
	if version < 1 {
		return api.AgentProvider{}, change.Invalid("Provide the provider version.")
	}
	if !providerPattern.MatchString(id) {
		return api.AgentProvider{}, change.NotFound
	}
	list, err := loadProviders(ctx, tx, id)
	switch {
	case err != nil:
		return api.AgentProvider{}, err
	case len(list) == 0:
		return api.AgentProvider{}, change.NotFound
	case list[0].Version != version:
		return api.AgentProvider{}, change.Conflict("version_conflict", "This AI provider has changed. Refresh and try again.")
	}
	return list[0], nil
}

var (
	hostPattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$`)
	pathPattern = regexp.MustCompile(`^[A-Za-z0-9._~/-]*$`)
)

// Anyone can store files on these sites. An agent that read a malicious ticket
// could send the code there, so no machine may reach them.
var refusedHosts = []string{"github.com", "githubusercontent.com", "storage.googleapis.com"}

// baseURL returns the normal form of a provider's address. A machine may only
// reach sites by their public name, and none of the network that Still is in.
func baseURL(text string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(text))
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return "", change.Invalid("Enter the base URL of the API, such as https://api.example.com/v1.")
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case u.Port() != "" && u.Port() != "443":
		return "", change.Invalid("The base URL must use the normal HTTPS port.")
	case !hostPattern.MatchString(host) || len(host) > 253:
		return "", change.Invalid("Agents run in a sandbox that only reaches public sites, so the base URL needs a public host name, such as api.example.com.")
	case !pathPattern.MatchString(u.EscapedPath()) || strings.Contains(u.Path, "//") || slices.Contains(strings.Split(u.Path, "/"), ".."):
		return "", change.Invalid("The base URL has a path that is not valid.")
	}
	for _, refused := range refusedHosts {
		if host == refused || strings.HasSuffix(host, "."+refused) {
			return "", change.Invalid("Agents may not reach " + refused + ", because code could leave through it.")
		}
	}
	out := "https://" + host + strings.TrimRight(u.Path, "/")
	if len(out) > 500 {
		return "", change.Invalid("Keep the base URL within 500 characters.")
	}
	return out, nil
}

func normalizeProvider(in *api.AgentProviderInput) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 100 || strings.ContainsFunc(in.Name, unicode.IsControl) {
		return change.Invalid("Enter a provider name of 1–100 characters.")
	}
	if !in.Protocol.Valid() {
		return change.Invalid("Choose the OpenAI or the Anthropic protocol.")
	}
	var err error
	if in.BaseUrl, err = baseURL(in.BaseUrl); err != nil {
		return err
	}
	in.ApiKey = strings.TrimSpace(in.ApiKey)
	if in.ApiKey != "" && in.ClearApiKey {
		return change.Invalid("Cannot set and remove the API key at the same time.")
	}
	if err := checkKey(in.ApiKey, "provider's"); err != nil {
		return err
	}
	if len(in.Models) > maxModels {
		return change.Invalid(fmt.Sprintf("Add at most %d models to a provider.", maxModels))
	}
	models := make([]api.AgentModel, 0, len(in.Models)) // Never null in the database.
	seen := map[string]bool{}
	for _, m := range in.Models {
		m.Id = strings.TrimSpace(m.Id)
		if !modelPattern.MatchString(m.Id) {
			return change.Invalid("Enter each model's name as the provider writes it, without spaces.")
		}
		if seen[m.Id] {
			return change.Invalid("The model " + m.Id + " is listed twice.")
		}
		seen[m.Id] = true
		for _, price := range []float64{m.InputPrice, m.OutputPrice} {
			if !(price > 0 && price <= maxPrice) {
				return change.Invalid("Enter the input and output price of " + m.Id + ". Both must be more than $0, or the cost limit would never be reached.")
			}
		}
		for _, price := range []*float64{m.CacheReadPrice, m.CacheWritePrice} {
			if price != nil && !(*price >= 0 && *price <= maxPrice) {
				return change.Invalid("The cache prices of " + m.Id + " are not valid.")
			}
		}
		for _, n := range []*int{m.ContextWindow, m.MaxTokens} {
			if n != nil && (*n < 1 || *n > maxTokens) {
				return change.Invalid("The token limits of " + m.Id + " are not valid.")
			}
		}
		models = append(models, m)
	}
	in.Models = models
	return nil
}

// providerID turns a name into an ID that no other provider has.
func providerID(name string, taken []api.AgentProvider) string {
	base := strings.Trim(regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(strings.ToLower(name), "-"), "-")
	if base == "" {
		base = "provider"
	}
	base = strings.TrimRight(base[:min(len(base), 35)], "-") // Leaves room for a number.
	id := base
	for n := 2; slices.ContainsFunc(taken, func(p api.AgentProvider) bool { return p.Id == id }); n++ {
		id = base + "-" + strconv.Itoa(n)
	}
	return id
}

func checkProviderName(all []api.AgentProvider, name, except string) error {
	if slices.ContainsFunc(all, func(p api.AgentProvider) bool { return p.Id != except && strings.EqualFold(p.Name, name) }) {
		return change.Conflict("provider_name_taken", "Another AI provider already has this name.")
	}
	return nil
}

func providerDetail(in api.AgentProviderInput) string {
	detail := fmt.Sprintf("%s; models: %d", in.BaseUrl, len(in.Models))
	switch {
	case in.ApiKey != "":
		detail += "; API key saved"
	case in.ClearApiKey:
		detail += "; API key removed"
	}
	return detail
}

// saveProviderKey stores or removes the key, if this change asks for that. The
// key only goes to the provider's own host, so it does not move to another one
// without being entered again.
func saveProviderKey(ctx context.Context, tx *change.Tx, id string, in api.AgentProviderInput, before api.AgentProvider) error {
	if in.ApiKey == "" && !in.ClearApiKey {
		if before.HasApiKey && (Endpoint{BaseURL: before.BaseUrl}).Host() != (Endpoint{BaseURL: in.BaseUrl}).Host() {
			return change.Invalid("Enter the API key again or remove it, because the base URL names another host.")
		}
		return nil
	}
	var sealed []byte
	if in.ApiKey != "" {
		var err error
		if sealed, err = seal(tx.Actor.WorkspaceID, providerKeyUse(id), in.ApiKey); err != nil {
			return change.Conflict("encryption_key_required", "Configure STILL_TOTP_KEY on the server before saving an API key.")
		}
	}
	_, err := tx.DB().Exec(ctx, `UPDATE agent_providers SET api_key_ciphertext=$3 WHERE workspace_id=$1 AND id=$2`, tx.Actor.WorkspaceID, id, sealed)
	return err
}

func (s *Service) createProvider(ctx context.Context, tx *change.Tx, in api.AgentProviderInput, _ string) (any, error) {
	if err := normalizeProvider(&in); err != nil {
		return nil, err
	}
	all, err := loadProviders(ctx, tx, "")
	if err != nil {
		return nil, err
	}
	if err := checkProviderName(all, in.Name, ""); err != nil {
		return nil, err
	}
	if len(all) >= 100 {
		return nil, change.Invalid("A workspace can have at most 100 AI providers.")
	}
	id := providerID(in.Name, all)
	if _, err := tx.DB().Exec(ctx, `INSERT INTO agent_providers(workspace_id,id,name,protocol,base_url,bearer_auth,models) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		tx.Actor.WorkspaceID, id, in.Name, in.Protocol, in.BaseUrl, in.BearerAuth, in.Models); err != nil {
		return nil, err
	}
	if err := saveProviderKey(ctx, tx, id, in, api.AgentProvider{}); err != nil {
		return nil, err
	}
	if err := record(ctx, tx, "agent.provider.created", in.Name, providerDetail(in)); err != nil {
		return nil, err
	}
	return providerForEdit(ctx, tx, id, 1)
}

func (s *Service) updateProvider(ctx context.Context, tx *change.Tx, input api.UpdateAgentProviderInput, id string) (any, error) {
	in := input.Provider
	if err := normalizeProvider(&in); err != nil {
		return nil, err
	}
	before, err := providerForEdit(ctx, tx, id, input.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	all, err := loadProviders(ctx, tx, "")
	if err != nil {
		return nil, err
	}
	if err := checkProviderName(all, in.Name, id); err != nil {
		return nil, err
	}
	after := before
	after.Name, after.Protocol, after.BaseUrl, after.BearerAuth, after.Models = in.Name, in.Protocol, in.BaseUrl, in.BearerAuth, in.Models
	users, err := providerUsers(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	for _, u := range users {
		works := func(p api.AgentProvider) bool {
			return Settings{Tool: u.Tool, Provider: id, Model: u.Model, Endpoint: endpointFor(p, u.Model)}.providerProblem() == ""
		}
		// An agent that could not run before does not stand in the way.
		if works(before) && !works(after) {
			return nil, change.Conflict("provider_in_use", u.Name+" uses "+u.Model+" from this provider and could no longer run. Change that agent first.")
		}
	}
	if _, err := tx.DB().Exec(ctx, `UPDATE agent_providers SET name=$3,protocol=$4,base_url=$5,bearer_auth=$6,models=$7,
		version=version+1,updated_at=statement_timestamp() WHERE workspace_id=$1 AND id=$2`,
		tx.Actor.WorkspaceID, id, in.Name, in.Protocol, in.BaseUrl, in.BearerAuth, in.Models); err != nil {
		return nil, err
	}
	if err := saveProviderKey(ctx, tx, id, in, before); err != nil {
		return nil, err
	}
	if err := record(ctx, tx, "agent.provider.updated", in.Name, providerDetail(in)); err != nil {
		return nil, err
	}
	return providerForEdit(ctx, tx, id, before.Version+1)
}

func (s *Service) deleteProvider(ctx context.Context, tx *change.Tx, in api.ExpectedVersion, id string) (any, error) {
	before, err := providerForEdit(ctx, tx, id, in.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	users, err := providerUsers(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if len(users) > 0 {
		return nil, change.Conflict("provider_in_use", users[0].Name+" uses this provider. Choose another one for that agent first.")
	}
	if _, err := tx.DB().Exec(ctx, `DELETE FROM agent_providers WHERE workspace_id=$1 AND id=$2`, tx.Actor.WorkspaceID, id); err != nil {
		return nil, err
	}
	if err := record(ctx, tx, "agent.provider.deleted", before.Name, before.BaseUrl); err != nil {
		return nil, err
	}
	return api.BatchResult{AffectedCount: 1}, nil
}

type providerUser struct {
	Name  string
	Tool  api.AgentTool
	Model string
}

func providerUsers(ctx context.Context, tx *change.Tx, id string) ([]providerUser, error) {
	rows, err := tx.DB().Query(ctx, `SELECT u.name,a.tool,a.model FROM agent_profiles a JOIN users u ON u.id=a.id
		WHERE a.workspace_id=$1 AND a.provider=$2 AND a.deleted_at IS NULL ORDER BY lower(u.name),a.id`, tx.Actor.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[providerUser])
}
