package llm

import (
	"bytes"
	"encoding/json"
)

var defaultObjectSchema = json.RawMessage(`{"type":"object","properties":{}}`)

// normalizeArguments keeps object arguments as received and turns empty
// arguments into an empty object. Anything else is malformed.
func normalizeArguments(raw json.RawMessage) (json.RawMessage, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return json.RawMessage(`{}`), true
	}
	if trimmed[0] != '{' {
		return nil, false
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil || obj == nil {
		return nil, false
	}
	return json.RawMessage(trimmed), true
}

func normalizeSchema(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return defaultObjectSchema
	}
	return json.RawMessage(trimmed)
}
