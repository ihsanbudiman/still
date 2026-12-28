package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"still/db"
	"still/internal/agents"
	"still/internal/agents/runner"
	"still/internal/assistant"
	"still/internal/auth"
	"still/internal/cache"
	"still/internal/files"
	"still/internal/github"
	"still/internal/httpserver"
	"still/internal/httpx"
	"still/internal/llm"
)

// Override for release builds with -ldflags="-X main.version=...".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, args []string) error {
	addr := cmp.Or(os.Getenv("HTTP_ADDR"), ":8080")
	if len(args) == 1 && args[0] == "healthcheck" {
		return healthcheck(ctx, addr)
	}
	serve := len(args) == 1 && args[0] == "serve"
	migrate := len(args) > 0 && args[0] == "migrate" && (len(args) == 1 || len(args) == 2 && args[1] == "up")
	bootstrap := len(args) > 0 && args[0] == "bootstrap" && (len(args) == 1 || len(args) == 2 && args[1] == "--stdin")
	if !serve && !migrate && !bootstrap {
		return errors.New("usage: still serve | migrate [up] | bootstrap [--stdin] | healthcheck")
	}

	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return errors.New("DATABASE_URL is required")
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		// A parse error can contain the original connection string.
		return errors.New("invalid DATABASE_URL")
	}
	defer pool.Close()
	schema, err := db.NewSchema(pool)
	if err != nil {
		return fmt.Errorf("load embedded migrations: %w", err)
	}
	defer schema.Close()

	if migrate {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		if err := schema.Up(ctx); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) {
				return fmt.Errorf("migration failed (SQLSTATE %s)", pgErr.Code)
			}
			return errors.New("migration failed: check database connectivity and schema compatibility")
		}
		if err := auth.VerifyDeploymentKey(ctx, pool); err != nil {
			return err
		}
		if err := assistant.VerifyDeploymentKey(ctx, pool); err != nil {
			return err
		}
		if err := github.VerifyDeploymentKey(ctx, pool); err != nil {
			return err
		}
		if err := agents.VerifyDeploymentKey(ctx, pool); err != nil {
			return err
		}
		log.Print("database schema is up to date")
		return nil
	}

	if bootstrap {
		if err := schema.Ready(ctx); err != nil {
			return errors.New("bootstrap requires a migrated database")
		}
		return runBootstrap(ctx, pool, os.Stdin, os.Stderr, len(args) == 2)
	}

	// Operators may start an already migrated restore without running migrate.
	// Refuse to issue or replace factors until every existing seed is readable.
	preflight, cancel := context.WithTimeout(ctx, 30*time.Second)
	err = auth.VerifyDeploymentKey(preflight, pool)
	if err == nil {
		err = assistant.VerifyDeploymentKey(preflight, pool)
	}
	if err == nil {
		err = github.VerifyDeploymentKey(preflight, pool)
	}
	if err == nil {
		err = agents.VerifyDeploymentKey(preflight, pool)
	}
	cancel()
	if err != nil {
		return err
	}

	githubURL := strings.TrimSpace(os.Getenv("STILL_GITHUB_API_URL"))
	if githubURL != "" {
		if err := llm.ValidateBaseURL(githubURL); err != nil {
			return fmt.Errorf("invalid GitHub configuration: STILL_GITHUB_API_URL %w", err)
		}
	}
	githubService := github.NewService(pool, github.Options{BaseURL: githubURL})
	agentOptions, err := agents.OptionsFromEnv()
	if err != nil {
		return fmt.Errorf("invalid agent configuration: %w", err)
	}
	mcpOrigin, err := runner.ResolveMCPOrigin(os.Getenv("AGENT_MCP_ORIGIN"), os.Getenv("APP_ORIGIN"))
	if err != nil {
		return fmt.Errorf("invalid agent MCP configuration: %w", err)
	}
	if agentOptions.Runner == agents.RunnerFake {
		log.Print("agents use the fake test runner; no real work is done")
	}
	agentOptions.Ping = runner.Options{}.Ping
	agentService := agents.NewService(pool, agentOptions)

	aiConfig, err := llm.FromEnv()
	if err != nil {
		return fmt.Errorf("invalid AI configuration: %w", err)
	}
	var aiProvider llm.Provider
	if aiConfig != nil {
		aiProvider, err = llm.New(*aiConfig)
		if err != nil {
			return fmt.Errorf("invalid AI configuration: %w", err)
		}
	}
	web, err := os.OpenRoot(cmp.Or(os.Getenv("WEB_DIR"), "/app/web"))
	if err != nil {
		return fmt.Errorf("open WEB_DIR: %w", err)
	}
	defer web.Close()
	var shared cache.Store
	if client := cache.New(os.Getenv("VALKEY_ADDR")); client != nil {
		defer client.Close()
		shared = client
	}
	storage, err := files.FromEnv()
	if err != nil {
		return errors.New("invalid file storage configuration")
	}
	handler, err := httpserver.NewApplication(web, version, schema.Ready, pool, os.Getenv("APP_ORIGIN"), shared, storage,
		httpserver.ApplicationOptions{AI: aiConfig, Provider: aiProvider, GitHub: githubService, Agents: agentService})
	if err != nil {
		return fmt.Errorf("initialize server: %w", err)
	}
	if storage != nil {
		worker, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); files.RunCleanup(worker, pool, storage) }()
		defer func() { stop(); <-done }()
	}
	githubWorker, stopGithub := context.WithCancel(ctx)
	githubDone := make(chan struct{})
	go func() { defer close(githubDone); githubService.Run(githubWorker) }()
	defer func() { stopGithub(); <-githubDone }()
	if agentOptions.Runner == agents.RunnerAuto {
		worker, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			runner.New(agentService, githubService, runner.Options{MCPOrigin: mcpOrigin}).Run(worker)
		}()
		defer func() { stop(); <-done }()
	}
	return listen(ctx, addr, handler)
}

func listen(ctx context.Context, addr string, handler http.Handler) error {
	server := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       90 * time.Second,
		// Only streams watch for a stop. Other requests get time to finish.
		BaseContext: func(net.Listener) context.Context {
			return httpx.WithShutdown(context.Background(), ctx)
		},
	}
	done := make(chan error, 1)
	go func() {
		done <- server.ListenAndServe()
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			server.Close()
			return err
		}
		return nil
	}
}

// Probe only this container. Do not follow redirects to another host.
func healthcheck(ctx context.Context, addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	loopback := "127.0.0.1"
	if ip := net.ParseIP(host); ip != nil && ip.To4() == nil {
		loopback = "::1"
	}
	url := "http://" + net.JoinHostPort(loopback, port) + "/readyz"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	client := &http.Client{
		Timeout:       3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("readiness check: %s", response.Status)
	}
	return nil
}
