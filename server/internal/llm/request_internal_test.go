package llm

import (
	"encoding/json"
	"testing"
)

func TestOpenAIMaxTokensFieldByHost(t *testing.T) {
	req := Request{
		Model:     "gpt-test",
		MaxTokens: 128,
		Messages:  []Message{{Role: RoleUser, Text: "hi"}},
	}
	cases := []struct {
		baseURL string
		want    string
		absent  string
	}{
		{"https://api.openai.com/v1", "max_completion_tokens", "max_tokens"},
		{"http://localhost:11434/v1", "max_tokens", "max_completion_tokens"},
		{"https://gateway.example/v1", "max_tokens", "max_completion_tokens"},
	}
	for _, tc := range cases {
		t.Run(tc.baseURL, func(t *testing.T) {
			p := &openAIProvider{baseURL: tc.baseURL}
			data, err := p.requestBody(req)
			if err != nil {
				t.Fatalf("requestBody: %v", err)
			}
			var body map[string]any
			if err := json.Unmarshal(data, &body); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if body[tc.want] != float64(128) {
				t.Fatalf("%s=%v", tc.want, body[tc.want])
			}
			if _, ok := body[tc.absent]; ok {
				t.Fatalf("unexpected %s", tc.absent)
			}
		})
	}
}
