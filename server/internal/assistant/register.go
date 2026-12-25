// Package assistant serves the in-app AI assistant.
package assistant

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/llm"
	"still/internal/tools"
)

// Deps are the shared dependencies of the assistant routes.
type Deps struct {
	Pool     *pgxpool.Pool
	Exec     *tools.Executor
	Config   *llm.Config
	Provider llm.Provider
	cache    *providerCache
}

// Register mounts the assistant routes. Provider and Config may be nil.
func Register(mux *http.ServeMux, d Deps) {
	if d.cache == nil {
		d.cache = newProviderCache()
	}
	registerChat(mux, d)
	registerSettings(mux, d)
}
