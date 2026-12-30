package graphqlserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
)

// ExecuteJSON preserves query field order and the PHP error envelope order.
func (s *Schema) ExecuteJSON(ctx context.Context, r Request) json.RawMessage {
	order := map[string][]string{}
	return encodeResult(s.execute(ctx, r, order), order)
}

func encodeResult(result Object, order map[string][]string) json.RawMessage {
	var buf bytes.Buffer
	write := func(v any) bool {
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if enc.Encode(v) != nil {
			return false
		}
		buf.Truncate(buf.Len() - 1)
		return true
	}
	var emit func(any, []any, []string) bool
	emit = func(value any, path []any, keys []string) bool {
		switch v := value.(type) {
		case Object:
			if keys == nil {
				keys = order[fmt.Sprint(path)]
			}
			if len(keys) == 0 {
				return write(v)
			}
			buf.WriteByte('{')
			first := true
			for _, key := range keys {
				item, ok := v[key]
				if !ok {
					continue
				}
				if !first {
					buf.WriteByte(',')
				}
				first = false
				if !write(key) {
					return false
				}
				buf.WriteByte(':')
				next := append(path, key)
				if path == nil && key == "data" {
					next = []any{}
				}
				if !emit(item, next, nil) {
					return false
				}
			}
			buf.WriteByte('}')
		case []Object:
			if len(path) != 1 || path[0] != "errors" {
				return write(v)
			}
			buf.WriteByte('[')
			for i, item := range v {
				if i != 0 {
					buf.WriteByte(',')
				}
				if !emit(item, append(path, i), []string{"message", "locations", "path", "extensions"}) {
					return false
				}
			}
			buf.WriteByte(']')
		case []any:
			buf.WriteByte('[')
			for i, item := range v {
				if i != 0 {
					buf.WriteByte(',')
				}
				if !emit(item, append(path, i), nil) {
					return false
				}
			}
			buf.WriteByte(']')
		default:
			return write(v)
		}
		return true
	}
	if !emit(result, nil, []string{"errors", "data", "extensions"}) {
		return json.RawMessage(`{"errors":[{"message":"Internal server error"}]}`)
	}
	return buf.Bytes()
}
