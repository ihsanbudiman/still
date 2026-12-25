package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"still/internal/richtext"
)

const someID = "11111111-1111-4111-8111-111111111111"

var allScopes = []Scope{ScopeRead, ScopeWrite, ScopeAdmin}

// recorder answers like the API without one, and keeps what it was sent.
type recorder struct {
	keys, paths, bodies []string
	answer              func(w http.ResponseWriter, r *http.Request)
}

func (a *recorder) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	a.keys = append(a.keys, r.Header.Get("Idempotency-Key"))
	a.paths = append(a.paths, r.Method+" "+r.RequestURI)
	a.bodies = append(a.bodies, string(body))
	if a.answer != nil {
		a.answer(w, r)
		return
	}
	_, _ = io.WriteString(w, `{"id":"`+someID+`"}`)
}

func (a *recorder) run(tool, arguments, key string, scopes ...Scope) Result {
	if scopes == nil {
		scopes = allScopes
	}
	return New(a).Run(context.Background(), Call{Tool: tool, Arguments: json.RawMessage(arguments), Key: key, Scopes: scopes})
}

func TestBadCallsNeverReachTheAPI(t *testing.T) {
	deep := strings.Repeat("[", 40) + strings.Repeat("]", 40)
	for _, test := range []struct {
		name, tool, arguments, key, code string
		scopes                           []Scope
	}{
		{"unknown tool", "drop_database", `{}`, "k", CodeUnknownTool, nil},
		{"unknown argument", "get_context", `{"admin":true}`, "", CodeArguments, nil},
		{"argument of another case", "get_project", `{"Project":"APP"}`, "", CodeArguments, nil},
		{"unknown nested argument", "save_board", `{"project":"APP","name":"B","kind":"flow","scope":{"kind":"all","sql":"x"}}`, "k", CodeArguments, nil},
		{"repeated argument", "get_project", `{"project":"APP","project":"HR"}`, "", CodeArguments, nil},
		{"missing argument", "get_project", `{}`, "", CodeArguments, nil},
		{"null", "get_project", `{"project":null}`, "", CodeArguments, nil},
		{"wrong type", "get_project", `{"project":7}`, "", CodeArguments, nil},
		{"text for a number", "list_docs", `{"project":"APP","page":"2"}`, "", CodeArguments, nil},
		{"fraction", "list_docs", `{"project":"APP","page":1.5}`, "", CodeArguments, nil},
		{"out of range", "list_docs", `{"project":"APP","limit":101}`, "", CodeArguments, nil},
		{"path in a key", "get_project", `{"project":"../admin"}`, "", CodeArguments, nil},
		{"line break after a key", "get_project", `{"project":"APP\n"}`, "", CodeArguments, nil},
		{"unknown choice", "get_admin", `{"view":"secrets"}`, "", CodeArguments, nil},
		{"repeated item", "search", `{"q":"x","type":["bug","bug"]}`, "", CodeArguments, nil},
		{"two objects", "get_context", `{}{}`, "", CodeArguments, nil},
		{"a list", "get_context", `[]`, "", CodeArguments, nil},
		{"broken JSON", "get_context", `{"a":`, "", CodeArguments, nil},
		{"deep nesting", "get_context", `{"a":` + deep + `}`, "", CodeArguments, nil},
		{"argument of another mode", "get_doc", `{"docId":"` + someID + `","view":"summary","page":2}`, "", CodeArguments, nil},
		{"missing for this mode", "save_doc", `{"action":"save","docId":"` + someID + `"}`, "k", CodeArguments, nil},
		{"both targets", "list_attachments", `{"issue":"APP-1","docId":"` + someID + `"}`, "", CodeArguments, nil},
		{"nothing to change", "update_issue", `{"issue":"APP-1"}`, "k", CodeArguments, nil},
		{"bad base64", "upload_attachment", `{"docId":"` + someID + `","name":"a.txt","base64":"***"}`, "k", CodeArguments, nil},
		{"unsupported Markdown", "save_comment", `{"target":"page","docId":"` + someID + `","text":"{{issue:nope}}"}`, "k", CodeArguments, nil},
		{"write without a key", "delete_issue", `{"issueId":"` + someID + `"}`, " ", CodeKey, nil},
		{"write with read access", "delete_issue", `{"issueId":"` + someID + `"}`, "k", CodeScope, []Scope{ScopeRead}},
		{"admin read with read access", "get_admin", `{"view":"people"}`, "", CodeScope, []Scope{ScopeRead, ScopeWrite}},
		{"admin write without write access", "delete_board", `{"project":"APP","boardId":"` + someID + `","expectedVersion":1}`, "k", CodeScope, []Scope{ScopeRead, ScopeAdmin}},
		{"no scopes", "get_context", `{}`, "", CodeScope, []Scope{}},
	} {
		api := &recorder{}
		result := api.run(test.tool, test.arguments, test.key, test.scopes...)
		if test.scopes != nil && len(test.scopes) == 0 {
			result = New(api).Run(context.Background(), Call{Tool: test.tool, Arguments: json.RawMessage(test.arguments)})
		}
		if result.Err == nil || result.Err.Code != test.code || result.Err.Message == "" || result.Partial || result.Content != nil {
			t.Errorf("%s: got %+v %s", test.name, result.Err, result.Content)
		}
		if len(api.paths) != 0 {
			t.Errorf("%s reached %v", test.name, api.paths)
		}
	}
}

const fullUpdate = `{"issue":"` + someID + `","changes":[{"field":"title","expected":"A","value":"B"}],
	"description":"New **text**","expectedBodyVersion":3,"estimateMinutes":60,"expectedEstimateMinutes":null}`

func TestEachStepHasItsOwnStableKey(t *testing.T) {
	first, again, other := &recorder{}, &recorder{}, &recorder{}
	result := first.run("update_issue", fullUpdate, "call-1")
	if result.Err != nil || !slices.Equal(result.Completed, []string{"editIssue", "saveBody", "setEstimate"}) {
		t.Fatalf("unexpected result: %+v", result)
	}
	again.run("update_issue", fullUpdate, "call-1")
	other.run("update_issue", fullUpdate, "call-2")
	if !slices.Equal(first.keys, again.keys) || !slices.Equal(first.bodies, again.bodies) || !slices.Equal(first.paths, again.paths) {
		t.Error("a retry must repeat the same requests")
	}
	seen := map[string]bool{}
	for _, key := range slices.Concat(first.keys, other.keys) {
		if key == "" || len(key) > 128 || seen[key] {
			t.Errorf("key %q is empty, long or reused", key)
		}
		seen[key] = true
	}
	inbox := &recorder{}
	inbox.run("update_inbox", `{"action":"read","ids":["4","5"]}`, "call-1")
	if len(inbox.keys) != 2 || inbox.keys[0] == inbox.keys[1] {
		t.Errorf("repeated operations share a key: %v", inbox.keys)
	}
	reading := &recorder{}
	reading.run("preview_csv_import", `{"project":"APP","csv":"a"}`, "")
	if len(reading.keys) != 1 || reading.keys[0] != "" {
		t.Errorf("a preview sent keys %q", reading.keys)
	}
}

func TestPartialCompletionIsReported(t *testing.T) {
	api := &recorder{answer: func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/body") {
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"code":"stale_body","message":"Someone else saved."}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"`+someID+`","title":"B"}`)
	}}
	result := api.run("update_issue", fullUpdate, "k")
	if !result.Partial || result.Err == nil || result.Err.Code != "stale_body" || result.Err.Status != 409 ||
		!slices.Equal(result.Completed, []string{"editIssue"}) || !slices.Equal(result.NotRun, []string{"setEstimate"}) {
		t.Fatalf("unexpected result: %+v %+v", result, result.Err)
	}
	for _, want := range []string{"Someone else saved.", "Already saved: editIssue.", "Not attempted: setEstimate."} {
		if !strings.Contains(result.Err.Message, want) {
			t.Errorf("message lacks %q: %s", want, result.Err.Message)
		}
	}
	if !strings.Contains(string(result.Content), `"title":"B"`) {
		t.Errorf("the saved part is missing: %s", result.Content)
	}
	// Nothing was saved, so this is a plain failure.
	alone := api.run("update_issue", `{"issue":"`+someID+`","description":"x","expectedBodyVersion":3}`, "k")
	if alone.Partial || alone.Err == nil || strings.Contains(alone.Err.Message, "Already") || alone.Content != nil {
		t.Errorf("unexpected result: %+v %+v", alone, alone.Err)
	}
}

func TestUncertainWritesAreNotCalledFailures(t *testing.T) {
	for name, answer := range map[string]func(http.ResponseWriter, *http.Request){
		"panic": func(http.ResponseWriter, *http.Request) { panic("boom") },
		"internal": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(500)
			_, _ = io.WriteString(w, `{"code":"internal_error","message":"Request failed."}`)
		},
		"garbage": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(502) },
	} {
		api := &recorder{answer: answer}
		if result := api.run("delete_issue", `{"issueId":"`+someID+`"}`, "k"); result.Err == nil || result.Err.Code != CodeUnknownOutcome {
			t.Errorf("%s: write reported %+v", name, result.Err)
		}
		if result := api.run("get_context", ``, ""); result.Err == nil || result.Err.Code != "internal_error" || strings.Contains(result.Err.Message, "boom") {
			t.Errorf("%s: read reported %+v", name, result.Err)
		}
	}
}

func TestLargeResults(t *testing.T) {
	big := `{"id":"` + someID + `","title":"` + strings.Repeat("x", 2<<20) + `"}`
	api := &recorder{answer: func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, big) }}
	if result := api.run("get_project", `{"project":"APP"}`, ""); result.Err == nil || result.Err.Code != CodeResultTooLarge || result.Content != nil {
		t.Errorf("a read must fail as a whole: %+v", result.Err)
	}
	result := api.run("delete_issue", `{"issueId":"`+someID+`"}`, "k")
	if result.Err != nil || !strings.Contains(string(result.Content), `"saved":true`) {
		t.Errorf("a saved change must not look failed: %+v", result)
	}
	huge := &recorder{answer: func(w http.ResponseWriter, _ *http.Request) {
		for range 40 {
			if _, err := w.Write(bytes.Repeat([]byte(" "), 1<<20)); err != nil {
				return
			}
		}
	}}
	if result := huge.run("get_project", `{"project":"APP"}`, ""); result.Err == nil || result.Err.Code != CodeResultTooLarge {
		t.Errorf("unbounded response: %+v", result.Err)
	}
}

func TestResultsShowRichTextAsMarkdown(t *testing.T) {
	body, err := richtext.FromMarkdown("Ask {{mention:"+someID+"}} & **wait**", true)
	if err != nil {
		t.Fatal(err)
	}
	answer, _ := json.Marshal(map[string]any{"id": someID, "version": 9007199254740993, "body": body, "plainText": "Ask"})
	api := &recorder{answer: func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(answer) }}
	result := api.run("get_doc", `{"docId":"`+someID+`"}`, "")
	want := `{"body":"Ask {{mention:` + someID + `}} & **wait**","id":"` + someID + `","version":9007199254740993}`
	if result.Err != nil || string(result.Content) != want {
		t.Errorf("got %s %+v", result.Content, result.Err)
	}
}

func TestQuotedPassage(t *testing.T) {
	page := `{"id":"` + someID + `","plainText":"é one, one"}`
	api := &recorder{answer: func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, page) }}
	ask := func(extra string) Result {
		return api.run("save_comment", `{"target":"passage","docId":"`+someID+`","sourceVersion":4,"text":"Really?",`+extra+`}`, "k")
	}
	for _, extra := range []string{`"quote":"two"`, `"quote":"one"`, `"quote":"one","occurrence":3`} {
		if result := ask(extra); result.Err == nil || result.Err.Code != CodeArguments || len(result.Completed) != 0 {
			t.Errorf("%s: %+v", extra, result.Err)
		}
	}
	if result := ask(`"quote":"one","occurrence":2`); result.Err != nil {
		t.Fatal(result.Err)
	}
	var sent struct{ Start, End int }
	if err := json.Unmarshal([]byte(api.bodies[len(api.bodies)-1]), &sent); err != nil || sent.Start != 7 || sent.End != 10 {
		t.Errorf("offsets %+v", sent)
	}
}
