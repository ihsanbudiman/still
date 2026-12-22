package httpx

import (
	"net/http/httptest"
	"strings"
	"testing"

	"still/internal/api"
)

func TestDecode(t *testing.T) {
	for _, tc := range []struct {
		body, media string
		status      int
	}{
		{`{"value":"ok"}`, "application/json; charset=utf-8", 200},
		{`{"value":"ok"}`, "text/plain", 415},
		{`{"private":1}`, "application/json", 400},
		{`{"value":"private"} {}`, "application/json", 400},
		{`{"value": 123}`, "application/json", 400},
		{`{"value": null}`, "application/json", 400},
		{`{"value":"null"}`, "application/json", 200},
		{`null`, "application/json", 400},
		{`{"value":"` + strings.Repeat("x", 256<<10) + `"}`, "application/json", 400},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", tc.media)
		var input struct {
			Value string `json:"value"`
		}
		ok := Decode(w, r, &input)
		if ok != (tc.status == 200) || w.Code != tc.status || strings.Contains(w.Body.String(), "private") {
			t.Errorf("decode: got %d, want %d", w.Code, tc.status)
		}
	}
}

func TestDecodeNestedNulls(t *testing.T) {
	for _, tc := range []struct {
		body string
		ok   bool
	}{
		{`{"items":[{"value":null}]}`, true},
		{`{"items":[null]}`, false},
		{`{"items":[{"edit":null}]}`, false},
		{`{"items":[{"nested":{"value":null}}]}`, false},
		{`{"body":{"attrs":{"language":null}}}`, true},
		{`{"body":null}`, false},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/", strings.NewReader(tc.body))
		var input map[string]any
		if Decode(w, r, &input, "items.value", "body.*") != tc.ok {
			t.Errorf("unexpected null handling: %s", tc.body)
		}
	}
}

func TestDecodeNullable(t *testing.T) {
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/", strings.NewReader(`{"assigneeId": null}`))
	var input struct {
		AssigneeID *string `json:"assigneeId"`
	}
	if !Decode(w, r, &input, "assigneeId") || input.AssigneeID != nil {
		t.Fatal("nullable assignee rejected")
	}
}

func TestDecodeEndpointBudgets(t *testing.T) {
	for _, tc := range []struct {
		input any
		limit int
	}{
		{&api.EditIssueInput{}, 256 << 10},
		{&api.CreateIssueInput{}, 1 << 20},
		{&api.SaveBodyInput{}, 1 << 20},
		{&api.CreateCommentInput{}, 1 << 20},
		{&api.EditCommentInput{}, 1 << 20},
		{&api.BulkInput{}, 2 << 20},
	} {
		for _, extra := range []int{0, 1} {
			body := "{}" + strings.Repeat(" ", tc.limit-2+extra)
			w := httptest.NewRecorder()
			r := httptest.NewRequest("POST", "/", strings.NewReader(body))
			if Decode(w, r, tc.input) != (extra == 0) || (extra == 1 && w.Code != 400) {
				t.Errorf("unexpected size handling for %T at %d bytes", tc.input, len(body))
			}
		}
	}
}

func TestExplicitColumnAndLaneFields(t *testing.T) {
	for _, tc := range []struct {
		body string
		dst  any
		ok   bool
	}{
		{`{"name":"Review"}`, &api.CreateColumnInput{}, false},
		{`{"name":"Review","wipLimit":null}`, &api.CreateColumnInput{}, true},
		{`{"wipLimit":12}`, &api.UpdateColumnInput{}, true},
		{`{"category":"done"}`, &api.UpdateColumnInput{}, false},
		{`{"expectedWorkflowVersion":1}`, &api.DeleteColumnInput{}, false},
		{`{"expectedProjectRevision":0}`, &api.DeleteColumnInput{}, true},
		{`{"lane":{"field":"assigneeId","expected":null,"value":null}}`, &api.MoveIssueInput{}, true},
		{`{"lane":{"field":"assigneeId","value":null}}`, &api.MoveIssueInput{}, false},
		{`{"lane":{"field":"parentId","expected":null}}`, &api.MoveIssueInput{}, false},
		{`{"lane":null}`, &api.MoveIssueInput{}, false},
		{`{"columnId":"old","expectedPositionVersion":1}`, &api.MoveIssueInput{}, true},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/", strings.NewReader(tc.body))
		if Decode(w, r, tc.dst, "wipLimit", "lane.expected", "lane.value") != tc.ok {
			t.Errorf("unexpected field presence handling: %s", tc.body)
		}
	}
}

func TestCanonicalJSONNames(t *testing.T) {
	for _, tc := range []struct {
		dst    any
		body   string
		accept bool
	}{
		{&api.CsvImportInput{}, `{"csv":"x","fields":[],"statuses":[]}`, true},
		{&api.CsvImportInput{}, `{"csv":"x","fields":[]}`, false},
		{&api.CsvApplyInput{}, `{"file":{"csv":"x","fields":[],"statuses":[]},"expectedRevision":0,"previewId":"q"}`, true},
		{&api.CsvApplyInput{}, `{"file":{"csv":"x","fields":[],"statuses":[]},"previewId":"q"}`, false},
		{&api.CsvApplyInput{}, `{"file":{"csv":"x","statuses":[]},"expectedRevision":0,"previewId":"q"}`, false},
		{&api.CsvExportInput{}, `{"selection":{"scope":"all"},"previewId":"q"}`, false},
		{&api.ProjectAccessInput{}, `{"userId":"user","expectedRevision":1}`, false},
		{&api.ProjectAccessInput{}, `{"userId":"user","expectedRevision":1,"granted":false}`, true},
		{&api.UpdateMemberInput{}, `{"role":"member","expectedVersion":1}`, false},
		{&api.SignInPolicyInput{}, `{"expectedVersion":1,"passwordEnabled":true,"requireTotp":false}`, false},
		{&api.SignInPolicyInput{}, `{"expectedVersion":1,"passwordEnabled":true,"requireTotp":false,"joinDomain":""}`, true},
		{&api.HandoffInput{}, `{"kind":"reset","email":"x","tokenDigest":"digest"}`, false},
		{&api.DeleteBoardInput{}, `{"expectedVersion":2}`, true},
		{&api.DeleteBoardInput{}, `{"ExpectedVersion":2}`, false},
		{&api.DeleteBoardInput{}, `{"expectedVersion":1,"expectedVersion":2}`, false},
		{&api.DeleteBoardInput{}, `{"expectedVersion":1,"expected\u0056ersion":2}`, false},
		{&api.MoveIssueInput{}, `{"lane":{"expected":null,"value":null,"Value":"x"}}`, false},
		{&api.BulkInput{}, `{"items":[{"edit":{"changes":[{"Field":"title","value":"ok"}]}}]}`, false},
		{&api.BulkInput{}, `{"items":[{"id":"a"},{"id":"b"}]}`, true},
		{&api.CreateIssueInput{}, `{"body":{"content":[{"type":"one","type":"two"}]}}`, false},
		{&api.CreateIssueInput{}, `{"body":{"content":[{"attrs":{"language":null}},{"attrs":{}}]}}`, true},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/", strings.NewReader(tc.body))
		if Decode(rec, req, tc.dst, "lane.expected", "lane.value", "body.*") != tc.accept || (!tc.accept && rec.Code != 400) {
			t.Errorf("unexpected property check for %s", tc.body)
		}
	}
}

func TestExplicitSprintReferences(t *testing.T) {
	for _, tc := range []struct {
		input  string
		dst    any
		accept bool
	}{
		{`{"expectedSprintId":null,"sprintId":null,"expectedPositionVersion":1}`, &api.PlanIssueInput{}, true},
		{`{"sprintId":null,"expectedPositionVersion":1}`, &api.PlanIssueInput{}, false},
		{`{"expectedSprintId":null,"expectedPositionVersion":1}`, &api.PlanIssueInput{}, false},
		{`{"expectedSprintId":null,"sprintId":"other","SprintId":null,"expectedPositionVersion":1}`, &api.PlanIssueInput{}, false},
		{`{"expectedVersion":1,"expectedProjectRevision":2,"carryToSprintId":null}`, &api.SprintComplete{}, true},
		{`{"expectedVersion":1,"expectedProjectRevision":2}`, &api.SprintComplete{}, false},
		{`{"name":"One","goal":"","startDate":null,"endDate":null,"nonWorkingDays":[],"timezone":"UTC"}`, &api.SprintFields{}, true},
		{`{"name":"One","goal":"","startDate":null,"nonWorkingDays":[],"timezone":"UTC"}`, &api.SprintFields{}, false},
		{`{"name":"One","goal":"","endDate":null,"nonWorkingDays":[],"timezone":"UTC","expectedVersion":1}`, &api.SprintUpdate{}, false},
		{`{"name":"One","goal":"","startDate":"2026-01-01","endDate":"2026-01-02","timezone":"UTC","expectedVersion":1,"expectedProjectRevision":2}`, &api.SprintStart{}, false},
		{`{"name":"One","startDate":null,"endDate":null,"nonWorkingDays":[],"timezone":"UTC"}`, &api.SprintFields{}, false},
		{`{"name":"One","goal":"","startDate":null,"endDate":null,"nonWorkingDays":[null],"timezone":"UTC"}`, &api.SprintFields{}, false},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/", strings.NewReader(tc.input))
		if Decode(w, r, tc.dst, "expectedSprintId", "sprintId", "carryToSprintId", "startDate", "endDate") != tc.accept {
			t.Errorf("unexpected acceptance of %T: %s", tc.dst, tc.input)
		}
	}
}
