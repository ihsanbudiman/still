package httpserver

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/admin"
	"still/internal/api"
	"still/internal/auth"
	"still/internal/cache"
	"still/internal/docs"
	"still/internal/files"
	"still/internal/httpx"
	"still/internal/inbox"
	"still/internal/issues"
	"still/internal/metrics"
	"still/internal/projects"
)

func New(web *os.Root, version string, ready func(context.Context) error, pool *pgxpool.Pool, origin string) (http.Handler, error) {
	return NewWithCache(web, version, ready, pool, origin, nil)
}

func NewWithCache(web *os.Root, version string, ready func(context.Context) error, pool *pgxpool.Pool, origin string, c cache.Store) (http.Handler, error) {
	return NewApplication(web, version, ready, pool, origin, c, nil)
}

func NewApplication(web *os.Root, version string, ready func(context.Context) error, pool *pgxpool.Pool, origin string, c cache.Store, storage files.Store) (http.Handler, error) {
	configured, err := parseOrigin(origin)
	if err != nil {
		return nil, err
	}
	secure := configured.Scheme == "https"
	shell, err := web.ReadFile("200.html")
	if err != nil {
		return nil, err
	}
	policy := contentSecurityPolicy(shell)

	mux := http.NewServeMux()
	monitor := metrics.New()
	registerOperations(mux, pool, monitor, c, storage != nil)
	auth.Register(mux, pool, secure)
	admin.Register(mux, pool, origin)
	projects.Register(mux, pool)
	issues.RegisterWithCache(mux, pool, c)
	issues.RegisterCSV(mux, pool)
	docs.Register(mux, pool)
	files.Register(mux, pool, storage)
	inbox.Register(mux, pool)
	mux.HandleFunc("/healthz", get(func(w http.ResponseWriter, r *http.Request) {
		httpx.JSON(w, http.StatusOK, api.Health{Status: "ok"})
	}))
	mux.HandleFunc("/readyz", get(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := ready(ctx); err != nil {
			httpx.Error(w, http.StatusServiceUnavailable, "not_ready", "Service is not ready.")
			return
		}
		httpx.JSON(w, http.StatusOK, api.Health{Status: "ok"})
	}))
	mux.HandleFunc("/api/v1/version", get(func(w http.ResponseWriter, r *http.Request) {
		httpx.JSON(w, http.StatusOK, api.Version{Name: "Still", Version: version, ApiVersion: "v1"})
	}))
	mux.HandleFunc("/api", notFound)
	mux.HandleFunc("/api/", notFound)
	mux.HandleFunc("/", get(static(web, shell)))

	return monitor.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", policy)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			values := r.Header.Values("Origin")
			if len(values) != 1 || values[0] != origin || (!secure && r.Host != configured.Host) {
				httpx.Error(w, http.StatusForbidden, "invalid_origin", "Origin not allowed.")
				return
			}
		}
		// Reject ambiguous paths before ServeMux redirects or matches escaped segments.
		if strings.Contains(r.URL.Path, "/.") || strings.Contains(r.URL.Path, "//") ||
			strings.Contains(r.URL.Path, "\\") || strings.Contains(strings.ToLower(r.URL.EscapedPath()), "%2f") {
			notFound(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})), nil
}

func get(handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			httpx.Error(w, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.")
			return
		}
		handler(w, r)
	}
}

func notFound(w http.ResponseWriter, r *http.Request) {
	httpx.Error(w, http.StatusNotFound, "not_found", "Not found.")
}

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
var numericLabel = regexp.MustCompile(`^([0-9]+|0x[0-9a-f]*)$`)

// Only explicit local development origins may use cookies without Secure.
// Never infer the origin or transport from forwarded request headers.
func parseOrigin(raw string) (*url.URL, error) {
	invalid := errors.New("APP_ORIGIN must be an exact HTTPS origin or a loopback HTTP origin")
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Hostname() == "" || raw != u.Scheme+"://"+u.Host ||
		strings.HasSuffix(raw, ":") || strings.Contains(u.Host, "%") {
		return nil, invalid
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port ||
			(u.Scheme == "https" && n == 443) || (u.Scheme == "http" && n == 80) {
			return nil, invalid
		}
	}
	host := u.Hostname()
	ip, err := netip.ParseAddr(host)
	if err != nil {
		// Browsers treat hosts ending in a number as IPv4 addresses.
		if len(host) > 253 || strings.HasPrefix(u.Host, "[") || numericLabel.MatchString(host[strings.LastIndexByte(host, '.')+1:]) {
			return nil, invalid
		}
		for _, label := range strings.Split(host, ".") {
			if !dnsLabel.MatchString(label) {
				return nil, invalid
			}
		}
	} else if ip.Is6() != strings.HasPrefix(u.Host, "[") || host != ip.String() || ip.Is4In6() {
		return nil, invalid
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && (host == "localhost" || ip.IsLoopback())) {
		return nil, invalid
	}
	return u, nil
}
