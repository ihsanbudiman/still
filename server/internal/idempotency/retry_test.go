package idempotency

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRequestFingerprint(t *testing.T) {
	makeRequest := func(method, path string, body any) Request {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("Idempotency-Key", "retry")
		req, err := New(r, body)
		if err != nil {
			t.Fatal(err)
		}
		return req
	}
	const path = "/api/v1/projects/AA/issues"
	input := map[string]string{"title": "New", "columnId": "one"}
	original := makeRequest("POST", path, input)
	if original != makeRequest("POST", path, map[string]string{"columnId": "one", "title": "New"}) {
		t.Fatal("object key order changed fingerprint")
	}
	for _, other := range []Request{
		makeRequest("PUT", path, input),
		makeRequest("POST", "/api/v1/projects/BB/issues", input),
		makeRequest("POST", path, map[string]string{"title": "New", "columnId": "two"}),
	} {
		if other == original {
			t.Fatal("method, target and payload must all contribute to fingerprint")
		}
	}
}

func TestRetryKey(t *testing.T) {
	for _, values := range [][]string{nil, {""}, {" "}, {"a", "b"}, {strings.Repeat("x", 129)}, {"a\x00b"}} {
		r := httptest.NewRequest("POST", "/", nil)
		for _, v := range values {
			r.Header.Add("Idempotency-Key", v)
		}
		if _, err := New(r, nil); !errors.Is(err, ErrKey) {
			t.Fatalf("invalid key accepted: %q", values)
		}
	}
}
