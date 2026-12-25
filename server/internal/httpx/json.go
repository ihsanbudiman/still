// Package httpx contains the shared API encoding and error conventions.
package httpx

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"reflect"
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
	case *api.CsvImportInput, *api.CsvApplyInput:
		// Allow a 5 MiB file including JSON escaping and field mappings.
		limit = 12 << 20
	case *api.CreateIssueInput, *api.SaveBodyInput, *api.CreateCommentInput, *api.EditCommentInput:
		// Short paragraphs can expand a valid 20k description or 10k
		// comment into hundreds of KiB of Tiptap nodes.
		limit = 1 << 20
	case *api.InlineCommentInput:
		limit = 1 << 20
	case *api.CreateDocInput, *api.SaveDocInput:
		limit = 4 << 20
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
		d.Decode(dst) != nil || d.Decode(new(any)) != io.EOF || !validProperties(body, dst, nullable) || !requiredFields(body, dst) {
		Error(w, http.StatusBadRequest, "invalid_request", "Expected a valid JSON object.")
		return false
	}
	return true
}

// encoding/json accepts repeated keys and case-insensitive matches, and
// decoding to a map would already have lost repeated keys. Check the
// original tokens before computing a retry identity or applying any write.
func validProperties(body []byte, dst any, nullable []string) bool {
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	return validValue(d, reflect.TypeOf(dst), nullable, false)
}

// Request structs use explicit JSON tags. Maps and raw document values
// have their own schemas, but their object keys must still be unique.
func propertyType(t reflect.Type, key string) (reflect.Type, bool) {
	if t == nil || t.Kind() != reflect.Struct {
		return nil, true
	}
	for field := range t.Fields() {
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "" {
			name = field.Name
		}
		if field.IsExported() && name != "-" && name == key {
			return field.Type, true
		}
	}
	return nil, false
}

func validValue(d *json.Decoder, t reflect.Type, nullable []string, allowNull bool) bool {
	token, err := d.Token()
	if err != nil || token == nil {
		return err == nil && allowNull
	}
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch token {
	case json.Delim('{'):
		seen := make(map[string]bool)
		for d.More() {
			next, err := d.Token()
			key, ok := next.(string)
			if err != nil || !ok || seen[key] {
				return false
			}
			seen[key] = true
			child, ok := propertyType(t, key)
			if !ok {
				return false
			}
			var nested []string
			if slices.Contains(nullable, "*") {
				nested = nullable
			} else {
				for _, path := range nullable {
					if field, rest, ok := strings.Cut(path, "."); ok && field == key {
						nested = append(nested, rest)
					}
				}
			}
			if !validValue(d, child, nested, slices.Contains(nullable, "*") || slices.Contains(nullable, key)) {
				return false
			}
		}
	case json.Delim('['):
		var elem reflect.Type
		if t != nil && (t.Kind() == reflect.Slice || t.Kind() == reflect.Array) {
			elem = t.Elem()
		}
		for d.More() {
			if !validValue(d, elem, nullable, slices.Contains(nullable, "*")) {
				return false
			}
		}
	default:
		return true
	}
	_, err = d.Token()
	return err == nil
}

// A typed nil cannot distinguish a missing property from an explicit clear.
// Check the ambiguous required properties before idempotency is resolved.
func requiredFields(body []byte, dst any) bool {
	has := func(names ...string) bool {
		var fields map[string]json.RawMessage
		if json.Unmarshal(body, &fields) != nil {
			return false
		}
		for _, key := range names {
			if fields[key] == nil {
				return false
			}
		}
		return true
	}
	switch in := dst.(type) {
	case *api.CsvImportInput:
		return in.Csv != "" && in.Fields != nil && in.Statuses != nil
	case *api.CsvApplyInput:
		return in.File.Csv != "" && in.File.Fields != nil && in.File.Statuses != nil &&
			in.PreviewId != "" && has("expectedRevision")
	case *api.CsvExportInput:
		return in.Selection.Scope != "" && in.PreviewId != "" && has("expectedRevision")
	case *api.UpdateMemberInput:
		return has("expectedVersion", "active", "role")
	case *api.UpdateAiSettingsInput:
		return has("enabled", "model", "dailyMessagesPerUser", "monthlyTokens", "tokenMaxDays", "expectedVersion")
	case *api.SignInPolicyInput:
		return has("expectedVersion", "requireTotp", "joinDomain", "passwordEnabled")
	case *api.ProjectAccessInput:
		return has("expectedRevision", "userId", "granted")
	case *api.HandoffInput:
		return has("kind", "email", "role", "tokenDigest")
	case *api.CreateDocInput:
		return has("parentId", "title", "body")
	case *api.SaveDocInput:
		return has("expectedVersion", "title", "body")
	case *api.MoveDocInput:
		return has("expectedParentId", "parentId")
	case *api.InlineCommentInput:
		return has("sourceVersion", "start", "end", "quote", "prefix", "suffix", "body")
	case *api.ResolutionInput:
		return has("expected", "resolved")
	case *api.EstimateInput:
		return has("expected", "minutes")
	case *api.WatchInput:
		return has("watching")
	case *api.LinkDocInput:
		return has("docId", "linked")
	case *api.ReactionInput:
		return has("emoji", "active")
	case *api.CreateWorklogInput, *api.EditWorklogInput:
		return has("minutes", "workedOn", "note")
	case *api.InboxReadAll:
		return has("through")
	case *api.SprintFields, *api.SprintUpdate, *api.SprintStart:
		return has("startDate", "endDate", "goal", "nonWorkingDays")
	case *api.SprintComplete:
		return has("carryToSprintId")
	case *api.PlanIssueInput:
		return has("expectedSprintId", "sprintId")
	case *api.CreateColumnInput, *api.UpdateColumnInput:
		return has("wipLimit")
	case *api.DeleteColumnInput:
		return has("expectedProjectRevision")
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
