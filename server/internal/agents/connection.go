package agents

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/change"
)

// Connection is the one sandbox service that a workspace uses now.
type Connection struct {
	WorkspaceID string
	Provider    api.AgentSandboxProvider
	Config      api.AgentConnectionConfig
	// Key is empty for a server that needs none.
	Key string
}

// credentials is what credentials_ciphertext holds, so its names are a stored
// format.
type credentials struct {
	APIKey string `json:"apiKey"`
}

func sealCredentials(workspace, key string) ([]byte, error) {
	if key == "" {
		return nil, nil
	}
	data, err := json.Marshal(credentials{key})
	if err != nil {
		return nil, err
	}
	return seal(workspace, credentialsUse, string(data))
}

// openCredentials also reads an InstaBox key as versions before 00019 saved it.
func openCredentials(workspace string, sealed []byte) (string, error) {
	if len(sealed) == 0 {
		return "", nil
	}
	if text, err := open(workspace, credentialsUse, sealed); err == nil {
		var c credentials
		if json.Unmarshal([]byte(text), &c) != nil || c.APIKey == "" {
			return "", ErrKeyUnavailable
		}
		return c.APIKey, nil
	}
	return open(workspace, legacyUse, sealed)
}

// loadConnection returns ErrNoConnection if the workspace has none, and
// ErrKeyUnavailable with everything but the key if that cannot be read.
func loadConnection(ctx context.Context, tx *change.Tx) (Connection, error) {
	c := Connection{WorkspaceID: tx.Actor.WorkspaceID}
	var sealed []byte
	err := tx.DB().QueryRow(ctx, `SELECT provider,config,credentials_ciphertext FROM agent_settings WHERE workspace_id=$1 AND provider IS NOT NULL`,
		c.WorkspaceID).Scan(&c.Provider, &c.Config, &sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNoConnection
	}
	if err != nil {
		return c, err
	}
	c.Key, err = openCredentials(c.WorkspaceID, sealed)
	return c, err
}

// activeSandbox is empty if no service is connected.
func activeSandbox(ctx context.Context, tx *change.Tx) (api.AgentSandboxProvider, error) {
	c, err := loadConnection(ctx, tx)
	if errors.Is(err, ErrNoConnection) || errors.Is(err, ErrKeyUnavailable) {
		err = nil
	}
	return c.Provider, err
}

// connectionView reports whether a key is saved, never the key itself.
func connectionView(ctx context.Context, tx *change.Tx) (api.AgentConnection, error) {
	out := api.AgentConnection{Version: 1}
	var id, name *string
	err := tx.DB().QueryRow(ctx, `SELECT s.version,s.provider IS NOT NULL,s.provider,s.config,s.credentials_ciphertext IS NOT NULL,u.id,u.name,s.connected_at
		FROM agent_settings s LEFT JOIN users u ON u.id=s.connected_by WHERE s.workspace_id=$1`, tx.Actor.WorkspaceID).
		Scan(&out.Version, &out.Connected, &out.Provider, &out.Config, &out.HasCredentials, &id, &name, &out.ConnectedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if id != nil && name != nil {
		out.ConnectedBy = &api.Person{Id: *id, Name: *name}
	}
	return out, err
}

func (s *Service) connection(ctx context.Context, tx *change.Tx, _ *http.Request) (any, error) {
	if err := tx.Check(ctx, "", workspaceAdmin); err != nil {
		return nil, err
	}
	return connectionView(ctx, tx)
}

// draft is a connection as an administrator entered it. saved is what the
// workspace has now, with the error from reading its key.
func draft(provider *api.AgentSandboxProvider, config *api.AgentConnectionConfig, key string, clear bool, saved Connection, unreadable error) (Connection, error) {
	c := Connection{WorkspaceID: saved.WorkspaceID, Key: strings.TrimSpace(key)}
	if provider != nil {
		c.Provider = *provider
	}
	sandbox, ok := SandboxFor(c.Provider)
	if !ok {
		return c, change.Invalid("Choose InstaBox or OpenSandbox.")
	}
	if config != nil {
		c.Config = *config
	}
	if err := sandbox.config(&c.Config); err != nil {
		return c, err
	}
	if err := checkKey(c.Key, sandbox.Label); err != nil {
		return c, err
	}
	switch {
	case c.Key != "" && clear:
		return c, change.Invalid("Cannot set and remove the API key at the same time.")
	case c.Key != "" || clear || saved.Provider != c.Provider:
	case unreadable != nil:
		return c, change.Conflict("credentials_unreadable", "Still cannot read the saved "+sandbox.Label+" key. Enter it again.")
	case saved.Key != "" && saved.Config.ServerUrl != c.Config.ServerUrl:
		// The new address may belong to somebody else.
		return c, change.Invalid("Enter the API key again, because the server address is a different one.")
	default:
		c.Key = saved.Key
	}
	if c.Key == "" && sandbox.needsKey {
		return c, change.Invalid("Enter the " + sandbox.Label + " API key.")
	}
	return c, nil
}

func (s *Service) saveConnection(ctx context.Context, tx *change.Tx, in api.SaveAgentConnectionInput, _ string) (any, error) {
	before, err := connectionForEdit(ctx, tx, in.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	saved, unreadable := loadConnection(ctx, tx)
	if errors.Is(unreadable, ErrNoConnection) {
		unreadable = nil
	}
	if unreadable != nil && !errors.Is(unreadable, ErrKeyUnavailable) {
		return nil, unreadable
	}
	next, err := draft(&in.Provider, in.Config, in.ApiKey, in.ClearApiKey, saved, unreadable)
	if err != nil {
		return nil, err
	}
	sandbox, _ := SandboxFor(next.Provider)
	old, _ := SandboxFor(saved.Provider)
	moved := saved.Provider != next.Provider || saved.Config.ServerUrl != next.Config.ServerUrl
	// A key that was entered counts as a new one, even if it is the same.
	rekeyed := in.ApiKey != "" || in.ClearApiKey && before.HasCredentials
	if before.Connected && (moved || rekeyed) {
		if err := s.machinesGone(ctx, tx, !moved); err != nil {
			return nil, err
		}
	}
	sealed, err := sealCredentials(tx.Actor.WorkspaceID, next.Key)
	if err != nil {
		return nil, change.Conflict("encryption_key_required", "Configure STILL_TOTP_KEY on the server before saving "+sandbox.Label+" credentials.")
	}
	// connected_at says since when machines are made with this service and key.
	if _, err := tx.DB().Exec(ctx, `INSERT INTO agent_settings(workspace_id,provider,config,credentials_ciphertext,connected_by,connected_at,version)
		VALUES ($1,$2,$3,$4,$5,statement_timestamp(),2)
		ON CONFLICT (workspace_id) DO UPDATE SET provider=EXCLUDED.provider,config=EXCLUDED.config,credentials_ciphertext=EXCLUDED.credentials_ciphertext,
			connected_by=CASE WHEN $6 THEN EXCLUDED.connected_by ELSE agent_settings.connected_by END,
			connected_at=CASE WHEN $6 THEN EXCLUDED.connected_at ELSE agent_settings.connected_at END,
			version=agent_settings.version+1,updated_at=statement_timestamp()`,
		tx.Actor.WorkspaceID, next.Provider, next.Config, sealed, tx.Actor.UserID, moved || rekeyed); err != nil {
		return nil, err
	}
	detail := "Connected " + sandbox.Label
	switch {
	case !before.Connected:
	case saved.Provider != next.Provider:
		detail = "Switched from " + old.Label + " to " + sandbox.Label
	case moved:
		detail = "Changed the " + sandbox.Label + " server"
	case in.ClearApiKey:
		detail = "Removed the " + sandbox.Label + " key"
	case rekeyed:
		detail = "Replaced the " + sandbox.Label + " key"
	default:
		detail = "Changed the " + sandbox.Label + " settings"
	}
	if err := record(ctx, tx, "agent.connection.saved", sandbox.Label+" connection", detail); err != nil {
		return nil, err
	}
	return connectionView(ctx, tx)
}

// The row outlives a disconnect, so an old form cannot overwrite a newer key.
func (s *Service) deleteConnection(ctx context.Context, tx *change.Tx, in api.ExpectedVersion, _ string) (any, error) {
	before, err := connectionForEdit(ctx, tx, in.ExpectedVersion)
	if err != nil || !before.Connected {
		return before, err
	}
	if err := s.machinesGone(ctx, tx, false); err != nil {
		return nil, err
	}
	if _, err := tx.DB().Exec(ctx, `UPDATE agent_settings SET provider=NULL,config='{}',credentials_ciphertext=NULL,connected_by=NULL,connected_at=NULL,
		version=version+1,updated_at=statement_timestamp() WHERE workspace_id=$1`, tx.Actor.WorkspaceID); err != nil {
		return nil, err
	}
	sandbox, _ := SandboxFor(*before.Provider)
	if err := record(ctx, tx, "agent.connection.deleted", sandbox.Label+" connection", "Disconnected "+sandbox.Label); err != nil {
		return nil, err
	}
	return connectionView(ctx, tx)
}

// heldMachine selects sessions s whose machine the sandbox service may still
// have. $2 is machineGone.
const heldMachine = `s.machine_id IS NOT NULL AND s.machine_deleted_at IS NULL AND s.attempt_started_at>statement_timestamp()-$2::interval`

// createTime is how long after the request a machine may still turn up in the
// service's list. The worker itself gives up after six minutes.
const createTime = 10 * time.Minute

// unsavedMachine selects sessions s that may have a machine without a saved ID:
// a worker may be about to ask for one, somebody asked and Still does not know
// how that ended, or a lost machine could not be deleted. The runner's sweep settles that within minutes, if its
// key can list machines. $3 allows a new key once the sweep had that chance.
// $2 is machineGone and $5 is createTime.
const unsavedMachine = `s.state='queued' AND s.leased_until>statement_timestamp()
	OR s.create_requested_at>statement_timestamp()-$2::interval
		AND (NOT $3 OR s.finished_at IS NULL OR s.finished_at>statement_timestamp()-$5::interval)`

// machinesGone refuses to give up the saved connection while machines depend on
// it: without it nothing can delete them, and they may cost money for up to a
// day. A new key is the only way out when the saved one cannot delete or list
// them, so replacing is allowed after several failed deletions, or once an
// ended session's machine should have been found. The same is enough to leave a
// server that nobody bills for: it may simply not exist any more.
func (s *Service) machinesGone(ctx context.Context, tx *change.Tx, replace bool) error {
	if s.options.Runner != RunnerAuto {
		return nil
	}
	// Claims wait for this change. The next one reads the new key.
	if _, err := tx.DB().Exec(ctx, lockClaims); err != nil {
		return err
	}
	saved, err := loadConnection(ctx, tx)
	if errors.Is(err, ErrKeyUnavailable) || errors.Is(err, ErrNoConnection) {
		return nil // Still cannot use this connection to delete anything.
	}
	if err != nil {
		return err
	}
	sandbox, _ := SandboxFor(saved.Provider)
	var held bool
	err = tx.DB().QueryRow(ctx, `SELECT EXISTS(SELECT FROM agent_sessions s WHERE s.workspace_id=$1 AND (
			`+unsavedMachine+` OR `+heldMachine+` AND NOT ($3 AND s.finished_at IS NOT NULL AND s.failures>=$4)))`,
		tx.Actor.WorkspaceID, machineGone, replace || !sandbox.billed, manyTries, createTime).Scan(&held)
	if err != nil || !held {
		return err
	}
	return change.Conflict("agent_machines_active", "Agents still have machines in "+sandbox.Label+", and Still needs the saved connection to delete them. Stop their sessions or let them finish, then try again in a few minutes.")
}

func connectionForEdit(ctx context.Context, tx *change.Tx, version int64) (api.AgentConnection, error) {
	if version < 1 {
		return api.AgentConnection{}, change.Invalid("Provide the connection version.")
	}
	current, err := connectionView(ctx, tx)
	if err == nil && current.Version != version {
		err = change.Conflict("version_conflict", "The sandbox connection has changed. Refresh and try again.")
	}
	return current, err
}

// pingTime leaves the server time to answer within its own limit.
const pingTime = 12 * time.Second

// ping asks a service whether it accepts the connection. It returns a problem
// for people to read, or nothing. Never call it inside a transaction.
func (s *Service) ping(ctx context.Context, c Connection) string {
	if s.options.Runner == RunnerFake {
		return fakePing(c)
	}
	if s.options.Ping == nil {
		return "This server cannot test a sandbox connection."
	}
	ctx, cancel := context.WithTimeout(ctx, pingTime)
	defer cancel()
	return s.options.Ping(ctx, c)
}

// testConnection tests what the form has now, or what is saved. It changes
// nothing, so it leaves no receipt and no audit entry.
func (s *Service) testConnection(w http.ResponseWriter, r *http.Request, in api.TestAgentConnectionInput) {
	value, err := change.ReadValue(r.Context(), s.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
		if err := tx.Check(ctx, "", workspaceAdmin); err != nil {
			return nil, err
		}
		if !s.available() {
			return nil, unavailable()
		}
		saved, err := loadConnection(ctx, tx)
		if err != nil && !errors.Is(err, ErrNoConnection) && !errors.Is(err, ErrKeyUnavailable) {
			return nil, err
		}
		if in.Provider != nil {
			if errors.Is(err, ErrNoConnection) {
				err = nil
			}
			return draft(in.Provider, in.Config, in.ApiKey, in.ClearApiKey, saved, err)
		}
		switch {
		case in.ApiKey != "" || in.ClearApiKey || in.Config != nil:
			return nil, change.Invalid("Choose the sandbox to test.")
		case errors.Is(err, ErrNoConnection):
			return nil, change.Conflict("not_connected", "No sandbox is connected yet.")
		case err != nil:
			sandbox, _ := SandboxFor(saved.Provider)
			return nil, change.Conflict("credentials_unreadable", "Still cannot read the saved "+sandbox.Label+" key. Enter it again.")
		}
		return saved, nil
	})
	if err != nil {
		change.Respond(w, 0, nil, err)
		return
	}
	c := value.(Connection)
	sandbox, _ := SandboxFor(c.Provider)
	out := api.AgentTestResult{Message: s.ping(r.Context(), c)}
	if out.Message == "" {
		out = api.AgentTestResult{Ok: true, Message: sandbox.Label + " answered and accepted the connection."}
		if !sandbox.OrgSecrets {
			out.Message += " The first session checks its strict mode, because that needs a machine."
		}
	}
	change.Respond(w, http.StatusOK, out, nil)
}
