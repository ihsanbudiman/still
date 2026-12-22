package richtext

import (
	"encoding/json"
	"strings"
	"testing"

	"still/internal/api"
)

func TestPlainRoundTrip(t *testing.T) {
	for _, value := range []string{"", "One\n\nTwo 🌱\n", "文字 with <angle brackets> & spaces", "a\r\nb"} {
		got, err := Validate(Plain(value), 20000)
		if err != nil || got != strings.ReplaceAll(value, "\r\n", "\n") {
			t.Fatalf("projection=%q err=%v", got, err)
		}
	}
	if _, err := Validate(Plain("🍋"), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := Validate(Plain("é\n猫"), 2); err == nil {
		t.Fatal("accepted overlong projection")
	}
}

func TestPlainNodeBudget(t *testing.T) {
	for _, text := range []string{strings.Repeat("\n", 20000), strings.Repeat("🌱\n", 10000)} {
		got, err := Validate(Plain(text), 20000)
		if err != nil || got != text {
			t.Fatalf("maximum multiline description did not round-trip: %v", err)
		}
	}
	// The text fits, but the extra structural node exceeds the node budget.
	doc := Plain(strings.Repeat("\n", 20000))
	doc["content"] = []any{map[string]any{"type": "blockquote", "content": doc["content"]}}
	if _, err := Validate(doc, 20000); err != errLimit {
		t.Fatalf("node limit not enforced: %v", err)
	}
}

func readDoc(t *testing.T, raw string) api.RichText {
	t.Helper()
	var doc api.RichText
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestStructuredContent(t *testing.T) {
	doc := readDoc(t, `{"type":"doc","content":[
 {"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"Today"}]},
 {"type":"orderedList","attrs":{"start":1,"type":null},"content":[
   {"type":"listItem","content":[{"type":"paragraph","content":[
     {"type":"text","marks":[{"type":"bold"},{"type":"link","attrs":{"href":"https://still.test/notes","target":"_blank","rel":"noopener noreferrer nofollow","class":null,"title":null}}],"text":"Read"},
     {"type":"hardBreak"},{"type":"text","text":"Reply"}]}]}]},
 {"type":"blockquote","content":[{"type":"paragraph","content":[{"type":"text","marks":[{"type":"code"}],"text":"ok"}]}]},
 {"type":"codeBlock","attrs":{"language":"go"},"content":[{"type":"text","text":"return nil"}]}]}`)
	got, err := Validate(doc, 20000)
	if err != nil || got != "Today\nRead\nReply\nok\nreturn nil" {
		t.Fatalf("%q: %v", got, err)
	}
}

func TestRejectUnsupportedContent(t *testing.T) {
	for _, row := range []string{
		`{"type":"image","attrs":{"src":"data:bad"}}`,
		`{"type":"text","text":"orphan"}`,
		`{"type":"paragraph","extra":"attribute"}`,
		`{"type":"paragraph","attrs":{"html":"not allowed"}}`,
		`{"type":"paragraph","content":[{"type":"text","text":""}]}`,
		`{"type":"paragraph","content":[{"type":"text","text":"x","marks":[{"type":"unknown"}]}]}`,
		`{"type":"paragraph","content":[{"type":"text","text":"x","marks":[{"type":"bold","attrs":{"style":"color:red"}}]}]}`,
		`{"type":"paragraph","content":[{"type":"text","text":"x","marks":[{"type":"link","attrs":{"href":"javascript:alert(1)"}}]}]}`,
		`{"type":"paragraph","content":[{"type":"text","text":"x","marks":[{"type":"link","attrs":{"href":"https://example.test","onclick":"bad"}}]}]}`,
		`{"type":"codeBlock","content":[{"type":"hardBreak"}]}`,
		`{"type":"heading","attrs":{"level":1}}`,
		`{"type":"listItem","content":[{"type":"paragraph"}]}`,
		`{"type":"orderedList","content":[{"type":"paragraph"}]}`,
		`{"type":"blockquote","content":[]}`,
		`{"type":"paragraph","content":null}`,
		`{"type":"paragraph","content":[{"type":"text","text":"\u0000"}]}`,
	} {
		doc := readDoc(t, `{"type":"doc","content":[`+row+`]}`)
		if _, err := Validate(doc, 20000); err == nil {
			t.Errorf("accepted %s", row)
		}
	}
	var block any = map[string]any{"type": "paragraph"}
	for range 25 {
		block = map[string]any{"type": "blockquote", "content": []any{block}}
	}
	if _, err := Validate(api.RichText{"type": "doc", "content": []any{block}}, 20000); err == nil {
		t.Fatal("accepted deep document")
	}
	for _, link := range []string{"//still.test", "/relative", "data:text/html,example", "https://invalid.test\\foo", "https://x@y.test", "https://", "https://e.test\n"} {
		if validLink(map[string]any{"href": link}) {
			t.Errorf("unexpected link %q", link)
		}
	}
}
