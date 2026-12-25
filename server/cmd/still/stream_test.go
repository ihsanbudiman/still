package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"still/internal/httpx"
)

func TestShutdownEndsOpenStream(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	ctx, cancel := context.WithCancel(t.Context())
	handlerDone := make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(handlerDone)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, ": ping\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		stream, stop := httpx.StreamContext(r.Context())
		defer stop()
		<-stream.Done()
		if r.Context().Err() != nil {
			t.Error("shutdown cancelled the request itself, which would also abort saves")
		}
	})
	done := make(chan error, 1)
	go func() { done <- listen(ctx, addr, handler) }()
	var resp *http.Response
	deadline := time.Now().Add(3 * time.Second)
	for {
		resp, err = http.Get("http://" + addr + "/stream")
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	defer resp.Body.Close()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server shutdown blocked by an open stream")
	}
	select {
	case <-handlerDone:
	case <-time.After(3 * time.Second):
		t.Fatal("open stream handler did not end on shutdown")
	}
}
