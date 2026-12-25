package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"still/internal/auth"
	"still/internal/tools"
)

const previewSomeID = "11111111-1111-4111-8111-111111111111"

func genSchemaValue(s tools.Schema, full bool) any {
	switch s.Type {
	case "object":
		out := map[string]any{}
		keys := make([]string, 0, len(s.Properties))
		for key := range s.Properties {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		include := map[string]bool{}
		for _, req := range s.Required {
			include[req] = true
		}
		if full {
			for _, key := range keys {
				include[key] = true
			}
		}
		for _, key := range keys {
			if include[key] {
				out[key] = genSchemaValue(s.Properties[key], full)
			}
		}
		return out
	case "array":
		item := genSchemaValue(*s.Items, full)
		return []any{item}
	case "integer":
		n := s.Min
		if n <= 0 {
			n = 1
		}
		if s.Max > 0 && n > s.Max {
			n = s.Max
		}
		return json.Number(strconv.FormatInt(n, 10))
	case "boolean":
		return true
	case "string":
		value := "text"
		if len(s.Enum) > 0 {
			value = s.Enum[0]
		}
		if s.Pattern != "" {
			switch {
			case strings.Contains(s.Pattern, "[0-9a-fA-F]{8}-"):
				value = previewSomeID
			case strings.Contains(s.Pattern, "-[1-9][0-9]{0,9}"):
				value = "APP-1"
			case strings.Contains(s.Pattern, "A-Za-z][A-Za-z0-9]{1,9}"):
				value = "APP"
			case strings.Contains(s.Pattern, "[0-9]{4}-[0-9]{2}-[0-9]{2}"):
				value = "2026-01-02"
			case strings.Contains(s.Pattern, "#[0-9a-fA-F]{6}"):
				value = "#123456"
			case strings.Contains(s.Pattern, "[1-9][0-9]"):
				value = "1"
			}
		}
		runes := []rune(value)
		if int64(len(runes)) < s.Min {
			runes = append(runes, []rune(strings.Repeat("x", int(s.Min)-len(runes)))...)
		}
		if s.Max > 0 && int64(len(runes)) > s.Max {
			runes = runes[:s.Max]
		}
		return string(runes)
	default:
		return "value"
	}
}

func cardText(p chatPreview) string {
	var b strings.Builder
	b.WriteString(p.Summary)
	b.WriteString("\n")
	for _, ch := range p.Changes {
		b.WriteString(ch.Label)
		b.WriteString("\n")
		if ch.Before != nil {
			b.WriteString(*ch.Before)
			b.WriteString("\n")
		}
		if ch.After != nil {
			b.WriteString(*ch.After)
			b.WriteString("\n")
		}
	}
	return b.String()
}

func checkArgsVisible(t *testing.T, path string, value any, card string) {
	t.Helper()
	switch v := value.(type) {
	case map[string]any:
		for key, child := range v {
			if !strings.Contains(card, key) && !strings.Contains(card, chatFieldLabel(key)) {
				t.Errorf("%s: argument key %q missing from card:\n%s", path, key, card)
			}
			checkArgsVisible(t, path+"."+key, child, card)
		}
	case []any:
		for i, child := range v {
			checkArgsVisible(t, fmt.Sprintf("%s[%d]", path, i), child, card)
		}
	case string:
		if v != "" && !strings.Contains(card, v) {
			t.Errorf("%s: value %q missing from card:\n%s", path, v, card)
		}
	case json.Number:
		if !strings.Contains(card, v.String()) {
			t.Errorf("%s: number %s missing from card", path, v.String())
		}
	case bool:
		if !strings.Contains(card, strconv.FormatBool(v)) {
			t.Errorf("%s: bool missing from card", path)
		}
	}
}

func TestPreviewShowsEveryArgumentForEveryWriteTool(t *testing.T) {
	for _, tool := range tools.All() {
		if !tool.Writes() {
			continue
		}
		for _, full := range []bool{false, true} {
			args, ok := genSchemaValue(tool.Input, full).(map[string]any)
			if !ok {
				t.Fatalf("%s: generated args are not an object", tool.Name)
			}
			raw, err := json.Marshal(args)
			if err != nil {
				t.Fatal(err)
			}
			preview, err := chatBuildPreview(context.Background(), nil, auth.Principal{}, nil, tool, raw)
			if err != nil {
				t.Fatalf("%s full=%v: %v", tool.Name, full, err)
			}
			card := cardText(preview)
			checkArgsVisible(t, tool.Name, args, card)
			if preview.Summary == "" || preview.Changes == nil {
				t.Fatalf("%s: empty preview", tool.Name)
			}
		}
	}
}

func TestPreviewSpecializedUpdateAndSave(t *testing.T) {
	update, _ := tools.Find("update_issue")
	raw := json.RawMessage(`{"issue":"APP-1","changes":[{"field":"title","expected":"Old","value":"New"}],"description":"New body","expectedBodyVersion":2}`)
	preview, err := chatBuildPreview(context.Background(), nil, auth.Principal{}, nil, update, raw)
	if err != nil {
		t.Fatal(err)
	}
	card := cardText(preview)
	for _, want := range []string{"Title", "New", "Old", "Description", "New body", "Expected body version", "2"} {
		if !strings.Contains(card, want) {
			t.Errorf("update preview lacks %q:\n%s", want, card)
		}
	}
	// Without a readable current issue, before values are omitted, not invented.
	for _, ch := range preview.Changes {
		if ch.Label == "Title" && ch.Before != nil {
			t.Fatal("before shown without reading current data")
		}
	}

	saveDoc, _ := tools.Find("save_doc")
	raw = json.RawMessage(`{"action":"save","docId":"` + previewSomeID + `","title":"New title","text":"New text","expectedVersion":3}`)
	preview, err = chatBuildPreview(context.Background(), nil, auth.Principal{}, nil, saveDoc, raw)
	if err != nil {
		t.Fatal(err)
	}
	card = cardText(preview)
	for _, want := range []string{"Title", "New title", "Text", "New text", "Expected version", "3"} {
		if !strings.Contains(card, want) {
			t.Errorf("doc preview lacks %q:\n%s", want, card)
		}
	}
}

func TestPreviewRefusesTooLargeAndSanitizes(t *testing.T) {
	create, _ := tools.Find("create_issue")
	raw, _ := json.Marshal(map[string]any{
		"project": "APP", "title": "t", "columnId": previewSomeID,
		"description": strings.Repeat("x", chatMaxPreviewText+1),
	})
	if _, err := chatBuildPreview(context.Background(), nil, auth.Principal{}, nil, create, raw); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Fatalf("expected too-large error, got %v", err)
	}
	raw, _ = json.Marshal(map[string]any{
		"project": "APP", "title": "a\u202eb\x00c", "columnId": previewSomeID,
	})
	preview, err := chatBuildPreview(context.Background(), nil, auth.Principal{}, nil, create, raw)
	if err != nil {
		t.Fatal(err)
	}
	card := cardText(preview)
	if strings.ContainsRune(card, '\u202e') || strings.ContainsRune(card, '\x00') {
		t.Fatalf("invisible character in card: %q", card)
	}
	if !strings.Contains(card, `\u202e`) || !strings.Contains(card, `\u0000`) {
		t.Fatalf("control characters not made visible: %q", card)
	}
}
