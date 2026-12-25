// Command fakeai serves the scripted fake model provider for the isolated
// browser test stack. It is never part of the production image.
package main

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	"still/internal/llm"
	"still/internal/llm/llmtest"
)

type scriptTurn struct {
	Text     []string       `json:"text"`
	Calls    []llm.ToolCall `json:"calls"`
	Stop     string         `json:"stop"`
	Status   int            `json:"status"`
	DelayMs  int            `json:"delayMs"`
	Truncate bool           `json:"truncate"`
	Usage    llm.Usage      `json:"usage"`
}

type control struct {
	mu sync.Mutex
	h  *llmtest.Handler
}

func newControl() *control { return &control{h: llmtest.NewHandler()} }

func (c *control) handler() *llmtest.Handler {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.h
}

func (c *control) replace(turns []scriptTurn) {
	h := llmtest.NewHandler()
	for _, turn := range turns {
		h.Push(toTurn(turn))
	}
	c.mu.Lock()
	c.h = h
	c.mu.Unlock()
}

func (c *control) push(turns []scriptTurn) {
	h := c.handler()
	for _, turn := range turns {
		h.Push(toTurn(turn))
	}
}

func toTurn(t scriptTurn) llmtest.Turn {
	return llmtest.Turn{
		Text:     t.Text,
		Calls:    t.Calls,
		Stop:     t.Stop,
		Status:   t.Status,
		Delay:    time.Duration(t.DelayMs) * time.Millisecond,
		Truncate: t.Truncate,
		Usage:    t.Usage,
	}
}

type requestView struct {
	Method  string         `json:"method"`
	Path    string         `json:"path"`
	Body    map[string]any `json:"body"`
	RawBody string         `json:"rawBody"`
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "healthcheck" {
		response, err := http.Get("http://127.0.0.1:8081/healthz")
		if err != nil {
			os.Exit(1)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		return
	}
	state := newControl()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /control/reset", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Turns []scriptTurn `json:"turns"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid body"})
			return
		}
		state.replace(body.Turns)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /control/push", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Turns []scriptTurn `json:"turns"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid body"})
			return
		}
		state.push(body.Turns)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	mux.HandleFunc("GET /control/requests", func(w http.ResponseWriter, r *http.Request) {
		requests := state.handler().Requests()
		out := make([]requestView, 0, len(requests))
		for _, request := range requests {
			out = append(out, requestView{
				Method:  request.Method,
				Path:    request.Path,
				Body:    request.Body,
				RawBody: string(request.RawBody),
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"requests": out})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		state.handler().ServeHTTP(w, r)
	})
	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = ":8081"
	}
	log.Printf("fake AI provider listening on %s", addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatal(err)
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
