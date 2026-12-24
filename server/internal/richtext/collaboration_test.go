package richtext

import (
	"encoding/json"
	"still/internal/api"
	"strings"
	"testing"
)

func TestCollaborationProjection(t *testing.T) {
	const id = "d23ee71b-da6a-4516-9080-b5da352daaff"
	parse := func(value string) api.RichText {
		var doc api.RichText
		if err := json.Unmarshal([]byte(strings.ReplaceAll(value, "$id", id)), &doc); err != nil {
			t.Fatal(err)
		}
		return doc
	}
	tree := parse(`{"type":"doc","content":[
 {"type":"heading","attrs":{"level":1},"content":[{"type":"text","text":"Café 🛒"}]},
 {"type":"paragraph","content":[{"type":"mention","attrs":{"id":"$id"}},{"type":"hardBreak"},{"type":"issueChip","attrs":{"id":"$id"}}]},
 {"type":"table","content":[{"type":"tableRow","content":[
   {"type":"tableHeader","attrs":{"colspan":1,"rowspan":1,"colwidth":null,"align":null},"content":[{"type":"paragraph"}]},
   {"type":"tableCell","content":[{"type":"paragraph","content":[{"type":"privateImage","attrs":{"id":"$id"}}]}]}
 ]}]},
 {"type":"taskList","content":[{"type":"taskItem","attrs":{"checked":true},"content":[{"type":"paragraph","content":[{"type":"text","text":"Ship it"}]}]}]}
 ]}`)
	c, err := Inspect(tree, 1000, true)
	if err != nil {
		t.Fatal(err)
	}
	if c.Text != "Café 🛒\n\uFFFC\n\uFFFC\n\n\uFFFC\nShip it" || len(c.Images) != 1 || len(c.Mentions) != 1 || len(c.Issues) != 1 || c.Issues[0] != id {
		t.Fatalf("unexpected selector projection: %+v", c)
	}
	if _, err := Inspect(tree, 1000, false); err == nil {
		t.Fatal("page-only nodes accepted in issue")
	}
	if _, err := Inspect(tree, len([]rune(c.Text))-1, true); err == nil {
		t.Fatal("character limit bypass")
	}
	for _, input := range []string{
		`{"type":"paragraph","content":[{"type":"privateImage","attrs":{"src":"data:image/png;base64,AAA"}}]}`,
		`{"type":"paragraph","content":[{"type":"privateImage","attrs":{"id":"$id","src":"https://example.com/"}}]}`,
		`{"type":"paragraph","content":[{"type":"mention","attrs":{"id":"$id","label":"Fake"}}]}`,
		`{"type":"paragraph","content":[{"type":"issueChip","attrs":{"id":"$id"},"content":[]}]}`,
		`{"type":"codeBlock","content":[{"type":"mention","attrs":{"id":"$id"}}]}`,
		`{"type":"taskList","content":[{"type":"taskItem","attrs":{"checked":1},"content":[{"type":"paragraph"}]}]}`,
		`{"type":"table","content":[{"type":"tableRow","content":[{"type":"tableCell","attrs":{"colspan":2},"content":[{"type":"paragraph"}]}]}]}`,
		`{"type":"table","content":[{"type":"tableRow","content":[{"type":"tableCell","content":[{"type":"paragraph"}]}]},{"type":"tableRow","content":[]}]}`,
	} {
		if _, err := Inspect(parse(`{"type":"doc","content":[`+input+`]}`), 1000, true); err == nil {
			t.Errorf("invalid content accepted: %s", input)
		}
	}
}

func TestIssueChildren(t *testing.T) {
	const id = "d23ee71b-da6a-4516-9080-b5da352daaff"
	atom := map[string]any{"type": "issueChildren", "attrs": map[string]any{"id": id}}
	line := func(text string) any {
		return map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": text}}}
	}
	doc := func(content ...any) api.RichText { return api.RichText{"type": "doc", "content": content} }
	page := doc(line("Goal"), atom, line("Notes"))
	c, err := Inspect(page, 1000, true)
	if err != nil || c.Text != "Goal\n\nNotes" || len(c.Issues) != 1 || c.Issues[0] != id {
		t.Fatalf("story block = %+v, err = %v", c, err)
	}
	if _, err := Inspect(page, 1000, false); err == nil {
		t.Error("page-only block accepted in an issue")
	}
	if _, err := Validate(page, 1000); err == nil {
		t.Error("reference accepted without its authorization check")
	}
	cell := map[string]any{"type": "tableCell", "content": []any{atom}}
	for name, node := range map[string]any{
		"quote":         map[string]any{"type": "blockquote", "content": []any{atom}},
		"list":          map[string]any{"type": "bulletList", "content": []any{map[string]any{"type": "listItem", "content": []any{line("One"), atom}}}},
		"cell":          map[string]any{"type": "table", "content": []any{map[string]any{"type": "tableRow", "content": []any{cell}}}},
		"paragraph":     map[string]any{"type": "paragraph", "content": []any{atom}},
		"no reference":  map[string]any{"type": "issueChildren"},
		"copied title":  map[string]any{"type": "issueChildren", "attrs": map[string]any{"id": id, "title": "Fake"}},
		"copied issues": map[string]any{"type": "issueChildren", "attrs": map[string]any{"id": id}, "content": []any{line("Fake")}},
	} {
		if _, err := Inspect(doc(node), 1000, true); err == nil {
			t.Errorf("accepted invalid story block: %s", name)
		}
	}
	many := make([]any, 257)
	for i := range many {
		many[i] = atom
	}
	if _, err := Inspect(doc(many...), 1000, true); err == nil {
		t.Error("reference limit bypass")
	}
}
