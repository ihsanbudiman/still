package tools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The approved plan, kept apart from the registry so that a changed risk or
// role has to be changed twice. r reads, w writes, h is high risk.
const approved = `
context get_context r viewer core
context get_project r viewer core
context get_project_settings r admin
context create_project w admin
context update_project_settings w admin
context set_project_access w admin
issues search r viewer core
issues query_issues r viewer core
issues get_issue r viewer core
issues get_issue_activity r viewer
issues get_issue_development r viewer
issues create_issue w member
issues update_issue w member
issues move_issue w member
issues restore_issues w member
issues manage_labels_releases w member
issues link_issues w member
issues bulk_update_issues h member
issues unlink_issues h member
issues delete_label h member
issues delete_issue h member
boards get_board r viewer
boards get_column_impact r admin
boards save_board w admin
boards save_column w admin
boards delete_board h admin
boards delete_column h admin
sprints get_burndown r viewer
sprints get_timeline r viewer
sprints save_sprint w member
sprints start_sprint h member
sprints complete_sprint h member
sprints delete_sprint h member
docs list_docs r viewer core
docs get_doc r viewer core
docs save_doc w member
docs delete_doc h member
collaboration get_inbox r viewer
collaboration update_inbox w viewer
collaboration save_comment w viewer
collaboration respond_to_comment w viewer
collaboration set_watching w viewer
collaboration save_worklog w member
collaboration delete_worklog h member
collaboration delete_comment h viewer
files list_attachments r viewer
files read_attachment r viewer
files export_csv r member
files preview_csv_import r admin
files upload_attachment w member
files delete_attachment h member
files apply_csv_import h admin
administration get_admin r admin
administration update_workspace h admin
administration change_member_role h admin
administration set_member_active h admin
administration revoke_access h admin`

func TestRegistryMatchesPlan(t *testing.T) {
	want := strings.Split(strings.TrimSpace(approved), "\n")
	if len(want) != 57 || len(registry) != 57 {
		t.Fatalf("expected 57 tools, got %d of %d", len(registry), len(want))
	}
	risks := map[Risk]string{RiskRead: "r", RiskWrite: "w", RiskHigh: "h"}
	for i, tool := range registry {
		line := fmt.Sprintf("%s %s %s %s", tool.Area, tool.Name, risks[tool.Risk], tool.Role)
		if tool.Core {
			line += " core"
		}
		if line != want[i] {
			t.Errorf("got %q, want %q", line, want[i])
		}
	}
}

func TestToolsAreComplete(t *testing.T) {
	names := map[string]bool{}
	for _, tool := range registry {
		names[tool.Name] = true
	}
	mention := regexp.MustCompile(`\b[a-z]+(?:_[a-z]+)+\b`)
	for _, tool := range registry {
		if !regexp.MustCompile(`^[a-z][a-z_]{2,39}$`).MatchString(tool.Name) || tool.Title == "" || tool.run == nil || len(tool.Operations) == 0 {
			t.Errorf("%s is incomplete", tool.Name)
		}
		wantScope := ScopeRead
		if tool.Admin() {
			wantScope = ScopeAdmin
		} else if tool.Writes() {
			wantScope = ScopeWrite
		}
		if tool.Scope != wantScope {
			t.Errorf("%s has scope %s, want %s", tool.Name, tool.Scope, wantScope)
		}
		if n := len(tool.Description); n < 150 || n > 1200 {
			t.Errorf("%s: description is %d bytes", tool.Name, n)
		}
		// Name the required role, a tool to use instead, and for a change
		// who hears about it and whether it can be taken back.
		role := map[string]string{"viewer": "Any role", "member": "Requires the Member role", "admin": "Requires the Admin role"}[tool.Role]
		if !strings.Contains(tool.Description, role) {
			t.Errorf("%s: description does not say %q", tool.Name, role)
		}
		others := 0
		for _, word := range mention.FindAllString(tool.Description, -1) {
			if names[word] && word != tool.Name {
				others++
			} else if !names[word] && !slices.Contains([]string{"read_all"}, word) {
				t.Errorf("%s mentions unknown %q", tool.Name, word)
			}
		}
		if others == 0 {
			t.Errorf("%s names no related tool", tool.Name)
		}
		if tool.Writes() {
			if !regexp.MustCompile(`(?i)notif|affects nobody else`).MatchString(tool.Description) {
				t.Errorf("%s does not say who is notified", tool.Name)
			}
			if !regexp.MustCompile(`(?i)undo|undone|revers|restore|never be changed|deleted later`).MatchString(tool.Description) {
				t.Errorf("%s does not say whether it can be undone", tool.Name)
			}
		}
		writes := false
		for _, id := range tool.Operations {
			op, ok := operations[id]
			if !ok {
				t.Errorf("%s uses unknown operation %s", tool.Name, id)
			}
			writes = writes || op.writes(id)
		}
		if writes != tool.Writes() {
			t.Errorf("%s: risk %s does not fit its operations", tool.Name, tool.Risk)
		}
		schemaIsStrict(t, tool.Name, tool.Input)
		var schema struct {
			Type                 string
			AdditionalProperties *bool
		}
		data, err := json.Marshal(tool.Input)
		if err == nil {
			err = json.Unmarshal(data, &schema)
		}
		if err != nil || schema.Type != "object" || schema.AdditionalProperties == nil || *schema.AdditionalProperties {
			t.Errorf("%s: input is not a closed object: %s", tool.Name, data)
		}
	}
}

func schemaIsStrict(t *testing.T, path string, s Schema) {
	t.Helper()
	for _, name := range s.Required {
		if _, ok := s.Properties[name]; !ok {
			t.Errorf("%s requires unknown %s", path, name)
		}
	}
	for name, child := range s.Properties {
		if child.Description == "" {
			t.Errorf("%s.%s has no description", path, name)
		}
		schemaIsStrict(t, path+"."+name, child)
	}
	if (s.Type == "array") != (s.Items != nil) {
		t.Errorf("%s: only arrays have items, and all of them", path)
	}
	if s.Items != nil {
		schemaIsStrict(t, path+"[]", *s.Items)
	}
	if s.Type == "string" && s.Max == 0 && s.Pattern == "" && s.Enum == nil || s.Type == "array" && s.Max == 0 {
		t.Errorf("%s has no limit", path)
	}
}

// Every operation is reachable through a tool or excluded on purpose, so a new
// endpoint cannot be forgotten.
func TestEveryOperationIsCovered(t *testing.T) {
	spec, err := os.ReadFile("../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	_, tail, ok := strings.Cut(string(spec), "\npaths:\n")
	paths, _, end := strings.Cut(tail, "\ncomponents:")
	if !ok || !end {
		t.Fatal("expected OpenAPI paths followed by components")
	}
	declared := map[string]bool{}
	for _, tool := range registry {
		for _, id := range tool.Operations {
			declared[id] = true
		}
	}
	seen := map[string]bool{}
	var path, method string
	for _, line := range strings.Split(paths, "\n") {
		field := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "      operationId:"):
			id := strings.TrimSpace(strings.TrimPrefix(field, "operationId:"))
			op, mapped := operations[id]
			reason, excluded := Excluded[id]
			switch {
			case mapped == excluded:
				t.Errorf("%s needs a tool or an entry in Excluded, and not both", id)
			case excluded && len(reason) < 15:
				t.Errorf("%s is excluded without a reason", id)
			case mapped && op != operation{method, path}:
				t.Errorf("%s is %s %s, not %s %s", id, method, path, op.method, op.path)
			case mapped && !declared[id]:
				t.Errorf("no tool uses %s", id)
			}
			seen[id] = true
		case strings.HasPrefix(line, "  /"):
			path = strings.TrimSuffix(field, ":")
		case strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "     ") && strings.HasSuffix(line, ":"):
			method = strings.ToUpper(strings.TrimSuffix(field, ":"))
		}
	}
	if len(seen) < 158 {
		t.Fatalf("found only %d operations", len(seen))
	}
	for id := range operations {
		if !seen[id] {
			t.Errorf("%s is not in the API", id)
		}
	}
	for id := range Excluded {
		if !seen[id] {
			t.Errorf("excluded %s is not in the API", id)
		}
	}
}

func TestVisible(t *testing.T) {
	count := func(role string, scopes ...Scope) int { return len(Visible(role, scopes...)) }
	for _, test := range []struct {
		got, want int
		name      string
	}{
		{count("viewer", ScopeRead), 15, "viewer reading"},
		{count("member", ScopeRead), 16, "member reading"},
		{count("admin", ScopeRead), 16, "an admin role does not add the admin scope"},
		{count("member", ScopeRead, ScopeWrite, ScopeAdmin), 41, "an admin scope does not add the admin role"},
		{count("admin", ScopeRead, ScopeAdmin), 20, "admin reading"},
		{count("admin", ScopeRead, ScopeWrite, ScopeAdmin), 57, "everything"},
		{count("admin"), 0, "no scopes"},
		{count("", ScopeRead, ScopeWrite, ScopeAdmin), 0, "no role"},
	} {
		if test.got != test.want {
			t.Errorf("%s: got %d tools, want %d", test.name, test.got, test.want)
		}
	}
	for _, tool := range Visible("admin", ScopeRead, ScopeAdmin) {
		if tool.Writes() {
			t.Errorf("%s is offered without the write scope", tool.Name)
		}
	}
}

// choices.json holds requests for checking how well a model picks tools.
// accept lists the reasonable first tools, avoid the tempting wrong ones. This
// test only keeps the file valid; it asks no model.
func TestToolChoicesStayValid(t *testing.T) {
	data, err := os.ReadFile("testdata/choices.json")
	if err != nil {
		t.Fatal(err)
	}
	var choices []struct {
		Request       string
		Accept, Avoid []string
		Ambiguous     bool
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&choices); err != nil {
		t.Fatal(err)
	}
	covered, requests, ambiguous := map[string]bool{}, map[string]bool{}, 0
	for _, choice := range choices {
		if choice.Request == "" || requests[choice.Request] || len(choice.Accept) == 0 || len(choice.Avoid) == 0 {
			t.Errorf("%q is incomplete or repeated", choice.Request)
		}
		requests[choice.Request] = true
		if choice.Ambiguous {
			ambiguous++
		}
		for _, name := range choice.Accept {
			tool, ok := Find(name)
			if !ok || slices.Contains(choice.Avoid, name) {
				t.Errorf("%q cannot accept %s", choice.Request, name)
			}
			if choice.Ambiguous && (tool.Admin() || tool.Risk == RiskHigh) {
				t.Errorf("%q is ambiguous and must not accept %s", choice.Request, name)
			}
			covered[name] = covered[name] || !choice.Ambiguous
		}
		for _, name := range choice.Avoid {
			if _, ok := Find(name); !ok {
				t.Errorf("%q avoids unknown %s", choice.Request, name)
			}
		}
	}
	if len(choices) < 60 || ambiguous < 6 {
		t.Errorf("only %d requests, %d of them ambiguous", len(choices), ambiguous)
	}
	for _, tool := range registry {
		if !covered[tool.Name] {
			t.Errorf("no request expects %s", tool.Name)
		}
	}
}
