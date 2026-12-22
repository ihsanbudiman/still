package httpserver

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"golang.org/x/net/html"
)

// Hash the exact inline bootstraps in the trusted build, including SvelteKit's
// dynamic imports. Keep the same bytes in memory for all SPA navigations.
func contentSecurityPolicy(shell []byte) string {
	scripts := "script-src 'self'"
	tokens := html.NewTokenizer(bytes.NewReader(shell))
	for {
		kind := tokens.Next()
		if kind == html.ErrorToken {
			break
		}
		if kind != html.StartTagToken {
			continue
		}
		name, _ := tokens.TagName()
		if string(name) == "script" && tokens.Next() == html.TextToken {
			sum := sha256.Sum256(tokens.Text())
			scripts += " 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
		}
	}
	return "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'; " +
		"connect-src 'self'; img-src 'self' data:; font-src 'self'; style-src 'self' 'unsafe-inline'; " + scripts
}

func static(web *os.Root, shell []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name != "" && name != "200.html" {
			file, err := web.Open(name)
			if err == nil {
				defer file.Close()
				info, err := file.Stat()
				if err != nil || !info.Mode().IsRegular() {
					notFound(w, r)
					return
				}
				// The scratch image has no system MIME database.
				switch path.Ext(name) {
				case ".woff2":
					w.Header().Set("Content-Type", "font/woff2")
				case ".woff":
					w.Header().Set("Content-Type", "font/woff")
				}
				http.ServeContent(w, r, name, info.ModTime(), file)
				return
			}
			if !errors.Is(err, fs.ErrNotExist) || !navigation(r, name) {
				notFound(w, r)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeContent(w, r, "200.html", time.Time{}, bytes.NewReader(shell))
	}
}

func navigation(r *http.Request, name string) bool {
	first, _, _ := strings.Cut(name, "/")
	switch first {
	case "_app", "assets", "fonts", "images", "static":
		return false
	}
	if path.Ext(strings.TrimSuffix(name, "/")) != "" {
		return false
	}
	if mode := r.Header.Get("Sec-Fetch-Mode"); mode != "" {
		return mode == "navigate"
	}
	accept := r.Header.Get("Accept")
	return accept == "" || accept == "*/*" || strings.Contains(accept, "text/html")
}
