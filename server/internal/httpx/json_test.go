package httpx

import (
	"net/http/httptest"
	"strings"
	"testing"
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
		var input struct{ Value string }
		ok := Decode(w, r, &input)
		if ok != (tc.status == 200) || w.Code != tc.status || strings.Contains(w.Body.String(), "private") {
			t.Errorf("decode: got %d, want %d", w.Code, tc.status)
		}
	}
}

func TestDecodeNullable(t *testing.T) {
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/", strings.NewReader(`{"assigneeId": null}`))
	var input struct{ AssigneeID *string }
	if !Decode(w, r, &input, "assigneeId") || input.AssigneeID != nil {
		t.Fatal("nullable assignee rejected")
	}
}
