// Package httpx contains the shared API encoding and error conventions.
package httpx

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"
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

// Decode accepts one bounded JSON object. Nullable paths name fields across
// objects and arrays (items.edit.value); .* delegates document contents to
// their own validator. Array elements themselves cannot be null.
// Never echo a decoder error or input.
func Decode(w http.ResponseWriter, r *http.Request, dst any, nullable ...string) bool {
	if ct := r.Header.Get("Content-Type"); ct != "" {
		if typ, _, _ := mime.ParseMediaType(ct); typ != "application/json" {
			Error(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Expected application/json.")
			return false
		}
	}
	limit := int64(256 << 10)
	switch dst.(type) {
	case *api.CreateIssueInput, *api.SaveBodyInput, *api.CreateCommentInput, *api.EditCommentInput:
		// Short paragraphs can expand a valid 20k description or 10k
		// comment into hundreds of KiB of Tiptap nodes.
		limit = 1 << 20
	case *api.BulkInput:
		// Each of up to 200 items carries expected and replacement values.
		// Allow multibyte text and escaped characters alongside label IDs.
		limit = 2 << 20
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	body = bytes.TrimSpace(body)
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err != nil || len(body) == 0 || body[0] != '{' || !utf8.Valid(body) ||
		d.Decode(dst) != nil || d.Decode(new(any)) != io.EOF || !validNulls(body, nullable) || !requiredFields(body, dst) {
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
	var fields map[string]any
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	return d.Decode(&fields) == nil && validFields(fields, nullable)
}

func validFields(value any, nullable []string) bool {
	switch v := value.(type) {
	case map[string]any:
		for key, child := range v {
			if child == nil {
				if !slices.Contains(nullable, key) {
					return false
				}
				continue
			}
			var nested []string
			for _, path := range nullable {
				if field, rest, ok := strings.Cut(path, "."); ok && field == key {
					nested = append(nested, rest)
				}
			}
			if !slices.Contains(nested, "*") && !validFields(child, nested) {
				return false
			}
		}
	case []any:
		for _, child := range v {
			if child == nil || !validFields(child, nullable) {
				return false
			}
		}
	}
	return true
}

// A typed nil cannot distinguish a missing property from an explicit clear.
// Check the ambiguous required properties before idempotency is resolved.
func requiredFields(body []byte, dst any) bool {
	var fields map[string]json.RawMessage
	switch in := dst.(type) {
	case *api.CreateColumnInput, *api.UpdateColumnInput:
		return json.Unmarshal(body, &fields) == nil && fields["wipLimit"] != nil
	case *api.DeleteColumnInput:
		return json.Unmarshal(body, &fields) == nil && fields["expectedProjectRevision"] != nil
	case *api.MoveIssueInput:
		if in.Lane != nil {
			var envelope struct {
				Lane map[string]json.RawMessage `json:"lane"`
			}
			return json.Unmarshal(body, &envelope) == nil && envelope.Lane["expected"] != nil && envelope.Lane["value"] != nil
		}
	}
	return true
}
