package tools

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Schema is the small part of JSON Schema that tool inputs use. The same value
// is shown to clients and enforced by the executor, so the two cannot differ.
type Schema struct {
	Type        string // Empty accepts any string, number, boolean or null.
	Nullable    bool
	Description string
	Properties  map[string]Schema // Objects reject any other property.
	Required    []string
	Items       *Schema
	Enum        []string
	Pattern     string
	Min, Max    int64 // Value, length or item count. Zero Max means no limit.
	Unique      bool
}

func (s Schema) MarshalJSON() ([]byte, error) {
	out := map[string]any{}
	types := []string{s.Type}
	if s.Type == "" {
		types = []string{"string", "number", "boolean"}
	}
	if s.Nullable || s.Type == "" {
		types = append(types, "null")
	}
	if len(types) == 1 {
		out["type"] = types[0]
	} else {
		out["type"] = types
	}
	if s.Description != "" {
		out["description"] = s.Description
	}
	if s.Pattern != "" {
		out["pattern"] = s.Pattern
	}
	if s.Enum != nil {
		enum := make([]any, 0, len(s.Enum)+1)
		for _, value := range s.Enum {
			enum = append(enum, value)
		}
		if s.Nullable {
			enum = append(enum, nil)
		}
		out["enum"] = enum
	}
	least, most := "", ""
	switch s.Type {
	case "object":
		out["properties"] = s.Properties
		if s.Properties == nil {
			out["properties"] = map[string]any{}
		}
		out["additionalProperties"] = false
		if len(s.Required) > 0 {
			out["required"] = s.Required
		}
	case "array":
		out["items"] = s.Items
		if s.Unique {
			out["uniqueItems"] = true
		}
		least, most = "minItems", "maxItems"
	case "string":
		least, most = "minLength", "maxLength"
	case "integer":
		least, most = "minimum", "maximum"
	}
	if least != "" && s.Min != 0 {
		out[least] = s.Min
	}
	if most != "" && s.Max != 0 {
		out[most] = s.Max
	}
	return json.Marshal(out)
}

// props names an object's properties. A trailing ! marks a required one.
type props map[string]Schema

func object(p props) Schema {
	s := Schema{Type: "object", Properties: map[string]Schema{}}
	for _, name := range slices.Sorted(maps.Keys(p)) {
		plain, required := strings.CutSuffix(name, "!")
		s.Properties[plain] = p[name]
		if required {
			s.Required = append(s.Required, plain)
		}
	}
	return s
}

func text(max int64, description string) Schema {
	return Schema{Type: "string", Max: max, Description: description}
}

func name(max int64, description string) Schema {
	return Schema{Type: "string", Min: 1, Max: max, Description: description}
}

func number(min, max int64, description string) Schema {
	return Schema{Type: "integer", Min: min, Max: max, Description: description}
}

func flag(description string) Schema { return Schema{Type: "boolean", Description: description} }

func choice(description string, values ...string) Schema {
	return Schema{Type: "string", Enum: values, Description: description}
}

func list(min, max int64, item Schema, description string) Schema {
	return Schema{Type: "array", Items: &item, Min: min, Max: max, Unique: item.Type == "string", Description: description}
}

func null(s Schema) Schema {
	s.Nullable = true
	return s
}

const uuidPattern = `[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`
const keyPattern = `[A-Za-z][A-Za-z0-9]{1,9}`

func id(description string) Schema {
	return Schema{Type: "string", Pattern: "^" + uuidPattern + "$", Description: description}
}

func date(description string) Schema {
	return Schema{Type: "string", Pattern: `^[0-9]{4}-[0-9]{2}-[0-9]{2}$`, Description: description + " YYYY-MM-DD."}
}

func version(description string) Schema {
	return Schema{Type: "integer", Min: 1, Description: description}
}

// problems found before anything runs. The message is for the model to act on.
type inputError struct{ message string }

func (e inputError) Error() string { return e.message }

func badInput(format string, args ...any) error { return inputError{fmt.Sprintf(format, args...)} }

const maxDepth = 32

// DecodeArguments reads tool arguments exactly as the executor does.
func DecodeArguments(data []byte) (map[string]any, error) { return decode(data) }

// CheckArguments applies the executor's input rules without running the tool.
func (t Tool) CheckArguments(data []byte) error {
	args, err := decode(data)
	if err != nil {
		return err
	}
	return t.Input.check("", args)
}

// decode rejects repeated keys, which encoding/json would silently resolve in
// favour of the last one, and keeps integers exact.
func decode(data []byte) (map[string]any, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]any{}, nil
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	value, err := decodeValue(d, 0)
	var input inputError
	switch {
	case errors.As(err, &input):
		return nil, err
	case err != nil || !utf8.Valid(data):
		return nil, badInput("Arguments must be one valid JSON object.")
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, badInput("Arguments must be one JSON object.")
	}
	args, ok := value.(map[string]any)
	if !ok {
		return nil, badInput("Arguments must be a JSON object.")
	}
	return args, nil
}

func decodeValue(d *json.Decoder, depth int) (any, error) {
	if depth > maxDepth {
		return nil, badInput("Arguments are nested too deeply.")
	}
	token, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch token {
	case json.Delim('{'):
		out := map[string]any{}
		for d.More() {
			token, err := d.Token()
			if err != nil {
				return nil, err
			}
			key, _ := token.(string)
			if _, repeated := out[key]; repeated {
				return nil, badInput("%s is given more than once.", key)
			}
			if out[key], err = decodeValue(d, depth+1); err != nil {
				return nil, err
			}
		}
		_, err = d.Token()
		return out, err
	case json.Delim('['):
		out := []any{}
		for d.More() {
			value, err := decodeValue(d, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, value)
		}
		_, err = d.Token()
		return out, err
	}
	return token, nil
}

// check returns the first mismatch, naming the argument by its path.
func (s Schema) check(path string, value any) error {
	at := path
	if at == "" {
		at = "The input"
	}
	if value == nil {
		if s.Nullable || s.Type == "" {
			return nil
		}
		return badInput("%s cannot be null.", at)
	}
	within := func(n int64, what string) error {
		if n < s.Min || s.Max != 0 && n > s.Max {
			if s.Max == 0 {
				return badInput("%s needs at least %d%s.", at, s.Min, what)
			}
			return badInput("%s must be between %d and %d%s.", at, s.Min, s.Max, what)
		}
		return nil
	}
	switch v := value.(type) {
	case map[string]any:
		if s.Type != "object" {
			break
		}
		for _, key := range slices.Sorted(maps.Keys(v)) {
			child, ok := s.Properties[key]
			if !ok {
				return badInput("%s is not an argument here. Use: %s.", join(path, key), strings.Join(slices.Sorted(maps.Keys(s.Properties)), ", "))
			}
			if err := child.check(join(path, key), v[key]); err != nil {
				return err
			}
		}
		for _, key := range s.Required {
			if _, ok := v[key]; !ok {
				return badInput("%s is required.", join(path, key))
			}
		}
		return nil
	case []any:
		if s.Type != "array" {
			break
		}
		if err := within(int64(len(v)), " items"); err != nil {
			return err
		}
		seen := map[string]bool{}
		for i, item := range v {
			if err := s.Items.check(fmt.Sprintf("%s[%d]", path, i), item); err != nil {
				return err
			}
			if text, ok := item.(string); ok && s.Unique {
				if seen[text] {
					return badInput("%s lists %q twice.", at, text)
				}
				seen[text] = true
			}
		}
		return nil
	case string:
		if s.Type != "string" && s.Type != "" {
			break
		}
		if s.Enum != nil && !slices.Contains(s.Enum, v) {
			return badInput("%s must be one of: %s.", at, strings.Join(s.Enum, ", "))
		}
		if s.Pattern != "" && !compiled(s.Pattern).MatchString(v) {
			return badInput("%s has the wrong format. %s", at, s.Description)
		}
		return within(int64(utf8.RuneCountInString(v)), " characters")
	case bool:
		if s.Type != "boolean" && s.Type != "" {
			break
		}
		return nil
	case json.Number:
		if s.Type == "" {
			return nil
		}
		n, err := v.Int64()
		if s.Type != "integer" || err != nil {
			break
		}
		return within(n, "")
	}
	want := s.Type
	if want == "" {
		want = "string, number, boolean or null"
	}
	return badInput("%s must be a JSON %s.", at, want)
}

func join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

// Schemas use a handful of patterns, all known at startup.
var patterns = map[string]*regexp.Regexp{}

func compiled(pattern string) *regexp.Regexp { return patterns[pattern] }

func compile(s Schema) {
	if s.Pattern != "" && patterns[s.Pattern] == nil {
		patterns[s.Pattern] = regexp.MustCompile(s.Pattern)
	}
	for _, child := range s.Properties {
		compile(child)
	}
	if s.Items != nil {
		compile(*s.Items)
	}
}

func init() {
	for _, t := range registry {
		compile(t.Input)
	}
}
