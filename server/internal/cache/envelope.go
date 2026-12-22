package cache

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"reflect"
)

// Values are a fixed-length checksum followed by a JSON envelope. The checksum
// catches damage even to fields that would still decode as valid JSON. Valkey
// is on the trusted internal network; this is not authentication.
const maxValue = 1 << 20

type envelope[T any] struct {
	Version int    `json:"version"`
	Key     string `json:"key"`
	Data    T      `json:"data"`
}

func encode(key string, value any) []byte {
	body, err := json.Marshal(envelope[any]{Version: 1, Key: key, Data: value})
	if err != nil || len(body)+sha256.Size > maxValue {
		return nil
	}
	sum := sha256.Sum256(body)
	return append(sum[:], body...)
}

func decode(key string, data []byte, dst any) bool {
	ptr := reflect.ValueOf(dst)
	if len(data) <= sha256.Size || len(data) > maxValue || ptr.Kind() != reflect.Pointer || ptr.IsNil() {
		return false
	}
	body := data[sha256.Size:]
	sum := sha256.Sum256(body)
	if !bytes.Equal(sum[:], data[:sha256.Size]) {
		return false
	}
	var entry envelope[json.RawMessage]
	if json.Unmarshal(body, &entry) != nil || entry.Version != 1 || entry.Key != key || bytes.Equal(entry.Data, []byte("null")) {
		return false
	}
	// Never partially populate the caller's fallback on a malformed hit.
	value := reflect.New(ptr.Elem().Type())
	if json.Unmarshal(entry.Data, value.Interface()) != nil {
		return false
	}
	ptr.Elem().Set(value.Elem())
	return true
}
