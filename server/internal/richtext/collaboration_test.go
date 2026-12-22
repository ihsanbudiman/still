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
