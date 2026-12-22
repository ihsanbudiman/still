// Package httpx contains the shared API encoding and error conventions.
package httpx

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"slices"
	"unicode/utf8"

	"still/internal/api"
)

func JSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func Error(w http.ResponseWriter, status int, code, message string) {
	JSON(w, status, api.APIError{Code: code, Message: message})
}

// Decode accepts one bounded JSON object. Only listed top-level fields
// can be explicitly null. Never echo a decoder error or input.
func Decode(w http.ResponseWriter, r *http.Request, dst any, nullable ...string) bool {
	if ct := r.Header.Get("Content-Type"); ct != "" {
		if typ, _, _ := mime.ParseMediaType(ct); typ != "application/json" {
			Error(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Expected application/json.")
			return false
		}
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 256<<10))
	body = bytes.TrimSpace(body)
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err != nil || len(body) == 0 || body[0] != '{' || !utf8.Valid(body) ||
		d.Decode(dst) != nil || d.Decode(new(any)) != io.EOF || !validNulls(body, nullable) {
		Error(w, http.StatusBadRequest, "invalid_request", "Expected a valid JSON object.")
		return false
	}
	return true
}

// encoding/json otherwise treats null as an omitted optional field.
func validNulls(body []byte, nullable []string) bool {
	if !bytes.Contains(body, []byte("null")) {
		return true
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil {
		return false
	}
	for key, raw := range fields {
		if string(raw) == "null" && !slices.Contains(nullable, key) {
			return false
		}
	}
	return true
}
