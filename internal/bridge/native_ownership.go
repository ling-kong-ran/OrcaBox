package bridge

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"
	"orcabox/internal/schema"
)

func nativeDocument(file nativeFile, data []byte) (map[string]any, error) {
	doc := map[string]any{}
	if len(data) == 0 {
		return doc, nil
	}
	if file.RootList {
		_, items, err := file.nativeList(data)
		return map[string]any{"items": items}, err
	}
	switch filepath.Ext(file.Path) {
	case ".env":
		return dotenvSettings(data)
	case ".yaml", ".yml":
		_, doc, err := yamlSettings(data)
		return doc, err
	case ".toml":
		if toml.Unmarshal(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), &doc) != nil {
			return nil, errNativeConfig
		}
	default:
		plain, err := maskChatComments(data)
		if err != nil || !json.Valid(plain) {
			return nil, errNativeConfig
		}
		d := json.NewDecoder(bytes.NewReader(plain))
		d.UseNumber()
		if d.Decode(&doc) != nil || doc == nil {
			return nil, errNativeConfig
		}
	}
	if file.RootMap && len(doc) > 0 {
		return map[string]any{"items": doc}, nil
	}
	return doc, nil
}

// Fill required schema fields without renaming an existing configuration
// or replacing the user's version, account metadata or other providers.
func missingNativeFields(doc, defaults map[string]any) map[string]any {
	out := map[string]any{}
	for k, value := range defaults {
		got, exists := doc[k]
		if !exists {
			if m, ok := value.(map[string]any); ok && len(m) == 0 {
				value = ownedJSONObject(m)
			}
			out[k] = value
		} else if children, ok := value.(map[string]any); ok {
			current, ok := got.(map[string]any)
			if ok {
				if missing := missingNativeFields(current, children); len(missing) > 0 {
					out[k] = missing
				}
			}
		}
	}
	return out
}

func nativeValue(doc map[string]any, path []string) any {
	var current any = doc
	for _, part := range path {
		object, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current = object[part]
	}
	return current
}

// Fingerprints identify just the fields we installed, not an entire
// configuration file. An unrelated edit must not invalidate ownership.
func providerHash(object any) string {
	if object == nil {
		return ""
	}
	data, err := json.Marshal(object)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Reset only defaults which still have the managed value. A change of
// provider also means its model selection is now the user's own.
func resetMatching(reset, original, doc map[string]any) map[string]any {
	matched := map[string]any{}
	for name, v := range reset {
		if nested, ok := v.(map[string]any); ok {
			old, _ := original[name].(map[string]any)
			current, _ := doc[name].(map[string]any)
			if sub := resetMatching(nested, old, current); len(sub) > 0 {
				matched[name] = sub
			}
		} else if want, ok := original[name].(string); ok && doc[name] == want {
			matched[name] = nil
		}
	}
	return matched
}

func setNativeField(patch map[string]any, path []string, value any) error {
	if len(path) == 0 {
		return errNativeConfig
	}
	for _, part := range path[:len(path)-1] {
		if patch[part] == nil {
			patch[part] = map[string]any{}
		}
		inner, ok := patch[part].(map[string]any)
		if !ok {
			return errNativeConfig
		}
		patch = inner
	}
	patch[path[len(path)-1]] = value
	return nil
}

func (file nativeFile) selectionPatch(data []byte, values nativeValues, prior schema.NativeSelection) (map[string]any, error) {
	doc, err := nativeDocument(file, data)
	if err != nil {
		return nil, err
	}
	// A field can have both a scalar shorthand and an object form. Keep
	// the existing representation (including sibling fallback settings).
	if path := file.ScalarSelection; len(path) > 1 {
		parent := path[:len(path)-1]
		if _, scalar := nativeValue(doc, parent).(string); scalar {
			leaf, ok := nativeValue(file.Selection, path).(string)
			if !ok {
				return nil, errNativeConfig
			}
			file.Selection, file.Reset = map[string]any{}, map[string]any{}
			if setNativeField(file.Selection, parent, leaf) != nil || setNativeField(file.Reset, parent, nil) != nil {
				return nil, errNativeConfig
			}
		}
	}
	selection := values.expand(file.Selection).(map[string]any)
	if values.model == "" {
		selection = nil
	}
	for _, conflict := range file.Conflicts {
		if nativeValue(doc, conflict) != nil {
			if !values.replace {
				return nil, errNativeConfig
			}
			if selection == nil {
				selection = map[string]any{}
			}
			if err := setNativeField(selection, conflict, dropOwnedObject{}); err != nil {
				return nil, err
			}
		}
	}
	if values.model != "" {
		return selection, nil
	}
	if prior.Model == "" || len(file.Reset) == 0 {
		return selection, nil
	}
	previous := serviceTokens(&schema.State{Model: prior.Model}, "")
	previous.keyPrefix, previous.useAlias, previous.labelLimit = values.keyPrefix, values.useAlias, values.labelLimit
	old := previous.expand(file.Selection).(map[string]any)
	reset := resetMatching(file.Reset, old, doc)
	if file.PairedReset && len(reset) != len(file.Reset) {
		return selection, nil
	}
	maps.Copy(reset, selection)
	return reset, nil
}
