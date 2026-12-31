package bridge

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/titanous/json5"
)

// Keep the splice editor for JSON and JSONC. Only profiles which explicitly
// allow JSON5 may use unquoted keys or single-quoted strings. The user's
// original bytes are backed up before writing the interoperable JSON form.
func normalizeNativeJSON5(data []byte) ([]byte, error) {
	if plain, err := maskChatComments(data); err == nil && json.Valid(plain) {
		return data, nil
	}
	d := json5.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var doc map[string]any
	if d.Decode(&doc) != nil || doc == nil || d.Decode(new(any)) != io.EOF {
		return nil, errNativeConfig
	}
	if _, err := standardJSONValue(doc, 0); err != nil {
		return nil, err
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil || len(out) > maxNativeSettings {
		return nil, errNativeConfig
	}
	return out, nil
}

// Encoding a json5.Number as a Go string would silently change settings.
// Never round a large integer through float64 when updating a profile.
func standardJSONValue(v any, depth int) (any, error) {
	if depth > 96 {
		return nil, errNativeConfig
	}
	var err error
	switch x := v.(type) {
	case json5.Number:
		if json.Valid([]byte(x)) {
			return json.Number(x), nil
		}
		if n, e := x.Int64(); e == nil {
			return n, nil
		}
		return nil, errNativeConfig
	case []any:
		for i := range x {
			x[i], err = standardJSONValue(x[i], depth+1)
			if err != nil {
				return nil, err
			}
		}
	case map[string]any:
		for k := range x {
			x[k], err = standardJSONValue(x[k], depth+1)
			if err != nil {
				return nil, err
			}
		}
	}
	return v, nil
}
