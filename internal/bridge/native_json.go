package bridge

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
)

// Keep existing comments, formatting and unrecognised values (including
// numbers too large for a float64). Decode only the path being edited.
var errNativeConfig = errors.New("无法安全更新助手配置，已保留原文件")

type nativeField struct {
	open, key, start, end int
	other                 bool
}

// Only an exact match against a previously managed provider permits dropping
// a whole object. A regular null in a recipe can only remove a scalar.
type dropOwnedObject struct{}

// Only catalogPatch can authorize replacing a complete, tracked object.
type ownedJSONObject map[string]any

func nativeJSONField(clean []byte, want string) (nativeField, error) {
	var field nativeField
	if !json.Valid(clean) {
		return field, errNativeConfig
	}
	d := json.NewDecoder(bytes.NewReader(clean))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return field, errNativeConfig
	}
	field.open = int(d.InputOffset())
	seen := make(map[string]bool)
	for d.More() {
		i := int(d.InputOffset())
		for i < len(clean) && clean[i] != '"' {
			i++
		}
		token, err := d.Token()
		name, ok := token.(string)
		if err != nil || !ok || seen[name] {
			return field, errNativeConfig
		}
		seen[name] = true
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return field, errNativeConfig
		}
		if name == want {
			field.key = i
			field.end = int(d.InputOffset())
			field.start = field.end - len(value)
		} else {
			field.other = true
		}
	}
	return field, nil
}

func spliceJSON(raw []byte, start, end int, add []byte) []byte {
	out := make([]byte, 0, len(raw)+len(add)-(end-start))
	out = append(out, raw[:start]...)
	out = append(out, add...)
	return append(out, raw[end:]...)
}

func dropNativeField(raw, clean []byte, f nativeField) []byte {
	// Drop exactly one delimiter, leaving comments around it intact.
	// A trailing JSONC comma is absent from the masked copy.
	withDelimiters, _ := maskJSONC(raw, false)
	next := f.end
	for next < len(withDelimiters) && withDelimiters[next] <= ' ' {
		next++
	}
	if next < len(withDelimiters) && withDelimiters[next] == ',' {
		raw = spliceJSON(raw, next, next+1, nil)
	} else if f.other {
		if prev := bytes.LastIndexByte(clean[:f.key], ','); prev >= f.open {
			raw = spliceJSON(raw, f.key, f.end, nil)
			return spliceJSON(raw, prev, prev+1, nil)
		}
	}
	return spliceJSON(raw, f.key, f.end, nil)
}

func patchNativeJSON(raw []byte, patch map[string]any) ([]byte, error) {
	if raw == nil {
		raw = []byte("{}")
	}
	updated, err := patchNativeObject(raw, patch, 0)
	if err != nil {
		return nil, err
	}
	check, err := maskChatComments(updated)
	if err != nil || !json.Valid(check) {
		return nil, errNativeConfig
	}
	return updated, nil
}

func patchNativeObject(raw []byte, patch map[string]any, depth int) ([]byte, error) {
	indent := strings.Repeat("  ", depth)
	eol := "\n"
	if bytes.Contains(raw, []byte("\r\n")) {
		eol = "\r\n"
	}
	for _, key := range slices.Sorted(maps.Keys(patch)) {
		value := patch[key]
		clean, err := maskChatComments(raw)
		if err != nil {
			return nil, errNativeConfig
		}
		f, err := nativeJSONField(clean, key)
		if err != nil {
			return nil, err
		}
		_, owned := value.(dropOwnedObject)
		if value == nil || owned {
			if f.start != 0 {
				if !owned && (clean[f.start] == '{' || clean[f.start] == '[') {
					return nil, errNativeConfig
				}
				raw = dropNativeField(raw, clean, f)
			}
			continue
		}
		var next []byte
		if sub, ok := value.(map[string]any); ok {
			child := []byte("{}")
			if f.start != 0 {
				if clean[f.start] != '{' {
					return nil, errNativeConfig
				}
				child = raw[f.start:f.end]
			}
			next, err = patchNativeObject(child, sub, depth+1)
			if err != nil {
				return nil, err
			}
			if f.start == 0 && bytes.Equal(next, child) {
				continue
			}
		} else {
			next, err = json.MarshalIndent(value, indent+"  ", "  ")
			if err != nil {
				return nil, errNativeConfig
			}
			if eol == "\r\n" {
				next = bytes.ReplaceAll(next, []byte("\n"), []byte(eol))
			}
			if f.start != 0 && clean[f.start] != next[0] &&
				!(bytes.IndexByte([]byte("tf"), clean[f.start]) >= 0 && bytes.IndexByte([]byte("tf"), next[0]) >= 0) &&
				!bytes.Equal(clean[f.start:f.end], []byte("null")) {
				return nil, errNativeConfig
			}
		}
		if f.start != 0 {
			if !bytes.Equal(raw[f.start:f.end], next) {
				raw = spliceJSON(raw, f.start, f.end, next)
			}
			continue
		}
		encoded, _ := json.Marshal(key)
		add := append([]byte(eol+indent+"  "+string(encoded)+": "), next...)
		if f.other {
			add = append(add, ',')
		} else {
			add = append(add, []byte(eol+indent)...)
		}
		raw = spliceJSON(raw, f.open, f.open, add)
	}
	return raw, nil
}
