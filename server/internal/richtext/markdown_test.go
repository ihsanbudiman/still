package richtext

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"

	"still/internal/api"
)

const (
	person = "10000000-0000-4000-8000-000000000001"
	issue  = "20000000-0000-4000-8000-000000000002"
	upload = "30000000-0000-4000-8000-000000000003"
)

func document(t *testing.T, content string) api.RichText {
	t.Helper()
	var body api.RichText
	if err := json.Unmarshal([]byte(`{"type":"doc","content":[`+content+`]}`), &body); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(body, 100000, true); err != nil {
		t.Fatalf("invalid fixture: %v\n%s", err, content)
	}
	return body
}

func sameDocument(t *testing.T, want, got api.RichText) {
	t.Helper()
	a, err := canonical(want)
	if err != nil {
		t.Fatal(err)
	}
	b, err := canonical(got)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		x, _ := json.Marshal(a)
		y, _ := json.Marshal(b)
		t.Fatalf("content changed\nwant %s\n got %s", x, y)
	}
}

func text(value string, marks ...string) string {
	data, _ := json.Marshal(value)
	out := `{"type":"text","text":` + string(data)
	if len(marks) > 0 {
		out += `,"marks":[{"type":"` + strings.Join(marks, `"},{"type":"`) + `"}]`
	}
	return out + `}`
}

func block(kind string, content ...string) string {
	if len(content) == 0 {
		return `{"type":"` + kind + `"}`
	}
	return `{"type":"` + kind + `","content":[` + strings.Join(content, ",") + `]}`
}

func atom(kind, id string) string {
	return `{"type":"` + kind + `","attrs":{"id":"` + id + `"}}`
}

func TestMarkdownIsReadableAndReversible(t *testing.T) {
	link := `{"type":"text","text":"site","marks":[{"type":"link","attrs":{"href":"https://example.test/a_(b)?x=1","target":"_blank","rel":"noopener noreferrer nofollow","class":null,"title":"A \"b\""}}]}`
	cell := func(kind, align, content string) string {
		return `{"type":"` + kind + `","attrs":{"colspan":1,"rowspan":1,"colwidth":null,"align":` + align + `},"content":[` + content + `]}`
	}
	for _, tt := range []struct{ name, content, markdown string }{
		{"references", block("paragraph", text("Ask "), atom("mention", person), text(" about "), atom("issueChip", issue), text(" "), atom("privateImage", upload), atom("privateFile", upload)),
			"Ask {{mention:" + person + "}} about {{issue:" + issue + "}} {{image:" + upload + "}}{{file:" + upload + "}}"},
		{"live list", block("paragraph", text("Work")) + "," + atom("issueChildren", issue), "Work\n\n{{children:" + issue + "}}"},
		{"marks", block("paragraph", text("a "), text("b", "bold"), text(" c", "italic"), text(" d ", "strike"), text("e", "underline"), text(" "), text("f`g", "code"), text(" "), text("h", "bold", "italic")),
			"a **b** *c* ~~d~~ <u>e</u> ``f`g`` ***h***"},
		{"link", block("paragraph", link), `[site](<https://example.test/a_(b)?x=1> "A \"b\"")`},
		{"literal", block("paragraph", text(`# *not* [a](b) <u>x</u> {{mention:y}} snake_case 2 < 3 a\b`)),
			`\# \*not\* \[a\](b) \<u>x\</u> \{\{mention:y}} snake_case 2 < 3 a\\b`},
		{"block text", block("paragraph", text("1. one")) + "," + block("paragraph", text("- two")) + "," + block("paragraph", text("> three")), "1\\. one\n\n\\- two\n\n\\> three"},
		{"spaces", block("paragraph", text(" kept ")) + "," + block("paragraph"), "&#32;kept&#32;\n\n<br>"},
		{"breaks", block("paragraph", text("a"), block("hardBreak"), text("- b"), block("hardBreak")), "a\\\n\\- b<br>"},
		{"heading", `{"type":"heading","attrs":{"level":2},"content":[` + text("C #") + `]}`, `## C \#`},
		{"code", `{"type":"codeBlock","attrs":{"language":"go"},"content":[` + text("a\n\n\tb ```") + `]}`, "````go\na\n\n\tb ```\n````"},
		{"lists", block("bulletList", block("listItem", block("paragraph", text("a")), block("bulletList", block("listItem", block("paragraph", text("b"))))), block("listItem", block("paragraph"))) +
			`,` + block("bulletList", block("listItem", block("paragraph", text("c")))) +
			`,{"type":"orderedList","attrs":{"start":9,"type":null},"content":[` + block("listItem", block("paragraph", text("d"))) + "," + block("listItem", block("paragraph", text("e")), block("codeBlock", text("f"))) + `]}`,
			"- a\n  - b\n- <br>\n\n<!-- -->\n\n- c\n\n<!-- -->\n\n9. d\n10. e\n\n    ```\n    f\n    ```"},
		{"tasks", block("taskList", `{"type":"taskItem","attrs":{"checked":true},"content":[`+block("paragraph", text("a"))+`]}`, `{"type":"taskItem","attrs":{"checked":false},"content":[`+block("paragraph")+`]}`), "- [x] a\n- [ ] <br>"},
		{"quote", block("blockquote", block("paragraph", text("a")), block("paragraph", text("b"))) + "," + block("horizontalRule"), "> a\n>\n> b\n\n---"},
		{"table", block("table", block("tableRow", cell("tableHeader", `"right"`, block("paragraph", text("a|b"))), cell("tableHeader", "null", block("paragraph"))), block("tableRow", cell("tableCell", `"right"`, block("paragraph", text("x"), block("hardBreak"), text("y"))), cell("tableCell", "null", block("paragraph", text("z", "bold"))))),
			"| a\\|b |  |\n| ---: | --- |\n| x<br>y | **z** |"},
		{"ambiguous emphasis", block("paragraph", text("a."), text("b.", "bold"), text("c")), "a.<b>b.</b>c"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			body := document(t, tt.content)
			got, err := ToMarkdown(body)
			if err != nil || got != tt.markdown {
				t.Fatalf("got %v\n%s\nwant\n%s", err, got, tt.markdown)
			}
			back, err := FromMarkdown(got, true)
			if err != nil {
				t.Fatal(err)
			}
			sameDocument(t, body, back)
		})
	}
}

// Content without a Markdown form stays exact instead of being simplified.
func TestMarkdownPreservesUnusualBlocks(t *testing.T) {
	for _, content := range []string{
		`{"type":"orderedList","attrs":{"start":1,"type":"a"},"content":[` + block("listItem", block("paragraph", text("x"))) + `]}`,
		block("table", block("tableRow", block("tableCell", block("paragraph", text("no header"))))),
		block("table", block("tableRow", block("tableHeader", block("bulletList", block("listItem", block("paragraph", atom("mention", person))))))),
		`{"type":"paragraph","content":[{"type":"text","text":"x","marks":[{"type":"link","attrs":{"href":"https://example.test","target":"_self","rel":"nofollow"}}]}]}`,
		block("paragraph", text("line\nfeed\ttab")),
		block("paragraph", text("\u00a0nbsp\r")),
		`{"type":"codeBlock","attrs":{"language":"still-json"},"content":[` + text("{}") + `]}`,
	} {
		body := document(t, block("paragraph", text("before"))+","+content)
		got, err := ToMarkdown(body)
		if err != nil || !strings.HasPrefix(got, "before\n\n") {
			t.Fatalf("%v: %s", err, got)
		}
		back, err := FromMarkdown(got, true)
		if err != nil {
			t.Fatalf("%v: %s", err, got)
		}
		sameDocument(t, body, back)
	}
}

func TestMarkdownRoundTripsGeneratedDocuments(t *testing.T) {
	r := rand.New(rand.NewPCG(10, 20))
	pieces := []string{"a", "word", " ", "  ", "*", "**", "_", "__", "`", "``", "~~", "[x](y)", "]", "(", "<u>", "</u>", "<b", "<br>", "{{", "}}", "{{image:", "\\", "|", "#", "- ", "1. ", "2) ", ">", "=", "---", "&#32;", "!", ".", "é", "漢", "🚀", "https://example.test", "\n", "\t"}
	marks := []string{"bold", "italic", "strike", "underline", "code", "link"}
	inline := func() []string {
		var out []string
		for range r.IntN(6) {
			switch r.IntN(8) {
			case 0:
				out = append(out, block("hardBreak"))
			case 1:
				out = append(out, atom([]string{"mention", "issueChip", "privateImage", "privateFile"}[r.IntN(4)], person))
			default:
				var value string
				for range 1 + r.IntN(4) {
					value += pieces[r.IntN(len(pieces))]
				}
				var set []string
				seen := map[string]bool{}
				for range r.IntN(4) {
					mark := marks[r.IntN(len(marks))]
					if seen[mark] || seen["code"] || mark == "code" && len(set) > 0 {
						continue
					}
					seen[mark] = true
					if mark == "link" {
						set = append(set, `{"type":"link","attrs":{"href":"https://example.test/`+fmt.Sprint(r.IntN(2))+`"}}`)
					} else {
						set = append(set, `{"type":"`+mark+`"}`)
					}
				}
				data, _ := json.Marshal(value)
				out = append(out, `{"type":"text","text":`+string(data)+`,"marks":[`+strings.Join(set, ",")+`]}`)
			}
		}
		return out
	}
	var blocks func(depth int, item bool) []string
	blocks = func(depth int, item bool) []string {
		var out []string
		if item {
			out = append(out, block("paragraph", inline()...))
		}
		for range 1 + r.IntN(3) {
			switch kind := r.IntN(10); {
			case kind == 0:
				out = append(out, fmt.Sprintf(`{"type":"heading","attrs":{"level":%d},"content":[%s]}`, 1+r.IntN(3), strings.Join(inline(), ",")))
			case kind == 1:
				out = append(out, `{"type":"codeBlock","attrs":{"language":null},"content":[`+text(pieces[r.IntN(len(pieces))]+"\n"+pieces[r.IntN(len(pieces))])+`]}`)
			case kind == 2:
				out = append(out, block("horizontalRule"))
			case kind == 3 && depth < 3:
				out = append(out, block("blockquote", blocks(depth+1, false)...))
			case kind == 4 && depth < 3:
				out = append(out, block("bulletList", block("listItem", blocks(depth+1, true)...), block("listItem", block("paragraph", inline()...))))
			case kind == 5 && depth < 3:
				out = append(out, fmt.Sprintf(`{"type":"orderedList","attrs":{"start":%d},"content":[%s]}`, 1+r.IntN(12), block("listItem", blocks(depth+1, true)...)))
			case kind == 6 && depth < 3:
				out = append(out, block("taskList", `{"type":"taskItem","attrs":{"checked":true},"content":[`+strings.Join(blocks(depth+1, true), ",")+`]}`))
			case kind == 7 && depth == 0:
				out = append(out, block("table", block("tableRow", block("tableHeader", block("paragraph", inline()...))), block("tableRow", block("tableCell", block("paragraph", inline()...)))))
			default:
				out = append(out, block("paragraph", inline()...))
			}
		}
		return out
	}
	exact := 0
	for range 3000 {
		body := document(t, strings.Join(blocks(0, false), ","))
		got, err := ToMarkdown(body)
		if err != nil {
			t.Fatal(err)
		}
		exact += strings.Count(got, jsonFence)
		back, err := FromMarkdown(got, true)
		if err != nil {
			t.Fatalf("%v\n%s", err, got)
		}
		sameDocument(t, body, back)
	}
	t.Logf("%d exact blocks", exact)
}

func TestFromMarkdown(t *testing.T) {
	for _, tt := range []struct{ name, markdown, content string }{
		{"wrapped lines", "one\ntwo  \nthree", block("paragraph", text("one two"), block("hardBreak"), text("three"))},
		{"loose nesting", "1. a\n  - b\n2. c\n\ntext", block("orderedList", block("listItem", block("paragraph", text("a")), block("bulletList", block("listItem", block("paragraph", text("b"))))), block("listItem", block("paragraph", text("c")))) + "," + block("paragraph", text("text"))},
		{"mixed tasks", "* [ ] a\n* b", block("taskList", `{"type":"taskItem","attrs":{"checked":false},"content":[`+block("paragraph", text("a"))+`]}`) + "," + block("bulletList", block("listItem", block("paragraph", text("b"))))},
		{"setext", "Title\n===", `{"type":"heading","attrs":{"level":1},"content":[` + text("Title") + `]}`},
		{"unknown html stays", "List<String> <!-- note -->", block("paragraph", text("List<String> <!-- note -->"))},
		{"unclosed fence", "```sh\nls", `{"type":"codeBlock","attrs":{"language":"sh"},"content":[` + text("ls") + `]}`},
		{"short table row", "a | b\n--- | ---\nc", block("table", block("tableRow", block("tableHeader", block("paragraph", text("a"))), block("tableHeader", block("paragraph", text("b")))), block("tableRow", block("tableCell", block("paragraph", text("c"))), block("tableCell", block("paragraph"))))},
		{"intraword", "a_b_c 2*3*4 **x**y", block("paragraph", text("a_b_c 2"), text("3", "italic"), text("4 "), text("x", "bold"), text("y"))},
		{"year", "2026. A good year", `{"type":"orderedList","attrs":{"start":2026},"content":[` + block("listItem", block("paragraph", text("A good year"))) + `]}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := FromMarkdown(tt.markdown, true)
			if err != nil {
				t.Fatal(err)
			}
			sameDocument(t, document(t, tt.content), got)
		})
	}
}

func TestFromMarkdownRejectsWhatItCannotKeep(t *testing.T) {
	for _, tt := range []struct {
		markdown string
		page     bool
		message  string
	}{
		{"![chart](https://example.test/a.png)", true, "upload_attachment"},
		{"{{mention:Ada}}", true, "UUID"},
		{"see {{children:" + issue + "}}", true, "alone"},
		{"{{children:" + issue + "}}", false, "docs"},
		{"[a](mailto:a@example.test)", true, "http"},
		{"[a](/relative)", true, "http"},
		{"# Title", false, "docs"},
		{"#### Deep", true, "level 3"},
		{"| a |\n| --- |", false, "docs"},
		{"| a |\n| --- |\n| b | c |", true, "cells"},
		{"```js title=x\n```", true, "language"},
		{"```still-json\n{\n```", true, "still-json"},
		{"```still-json\n{\"type\":\"script\"}\n```", true, "unsupported"},
		{strings.Repeat("> ", 30) + "a", true, "nesting"},
		{strings.Repeat("<u>", 30) + "a" + strings.Repeat("</u>", 30), true, "nesting"},
	} {
		if _, err := FromMarkdown(tt.markdown, tt.page); err == nil || !strings.Contains(err.Error(), tt.message) {
			t.Errorf("%q: got %v, want %q", tt.markdown, err, tt.message)
		}
	}
	if got, err := FromMarkdown("- [ ] a", false); err != nil {
		t.Fatal(err)
	} else {
		sameDocument(t, document(t, block("bulletList", block("listItem", block("paragraph", text("[ ] a"))))), got)
	}
	for _, blank := range []string{"", " \n"} {
		if got, err := FromMarkdown(blank, false); err != nil || !reflect.DeepEqual(got, Plain("")) {
			t.Fatal(got, err)
		}
	}
	if got, err := ToMarkdown(Plain("")); got != "" || err != nil {
		t.Fatal(got, err)
	}
	if _, err := ToMarkdown(api.RichText{"type": "paragraph"}); err == nil {
		t.Fatal("converted something that is not a document")
	}
}

// Input comes from a model, so repeated openers must not become quadratic.
func TestMarkdownStaysLinear(t *testing.T) {
	for _, s := range []string{"*a ", "a* ", "[", "`` ` ", "<u>", "**a _b ", "> ", "{{", "- "} {
		if _, err := FromMarkdown(strings.Repeat(s, 200_000/len(s)), true); err != nil && err != errLimit {
			t.Fatalf("%q: %v", s, err)
		}
	}
}
