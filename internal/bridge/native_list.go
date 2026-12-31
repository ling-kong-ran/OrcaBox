package bridge

import (
	"bytes"
	"encoding/json"
	"io"
	"path/filepath"

	"go.yaml.in/yaml/v3"
)

// Sequence documents use a virtual "items" field for the same ownership,
// merge, and retirement rules as arrays embedded in a settings object.
func (f nativeFile) nativeList(data []byte) (*yaml.Node, []any, error) {
	var items []any
	if len(data) == 0 {
		data = []byte("[]")
	}
	switch filepath.Ext(f.Path) {
	case ".json":
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		if dec.Decode(&items) != nil || items == nil || dec.Decode(new(any)) != io.EOF {
			return nil, nil, errNativeConfig
		}
		return nil, items, nil
	case ".yml", ".yaml":
		dec := yaml.NewDecoder(bytes.NewReader(data))
		var doc yaml.Node
		if dec.Decode(&doc) != nil || dec.Decode(&yaml.Node{}) != io.EOF ||
			len(doc.Content) != 1 || doc.Content[0].Kind != yaml.SequenceNode ||
			!simpleYAML(doc.Content[0], 0) || doc.Decode(&items) != nil {
			return nil, nil, errNativeConfig
		}
		return &doc, items, nil
	}
	return nil, nil, errNativeConfig
}

func (f nativeFile) patchList(data []byte, patch map[string]any) ([]byte, error) {
	items, ok := patch["items"].([]any)
	if _, drop := patch["items"].(dropOwnedObject); drop {
		items, ok = []any{}, true
	}
	if len(patch) != 1 || !ok {
		return nil, errNativeConfig
	}
	node, before, err := f.nativeList(data)
	if err != nil {
		return nil, err
	}
	var encoded []byte
	if node == nil {
		encoded, err = json.MarshalIndent(items, "", "  ")
	} else {
		// Retain untouched rows as nodes so their comments and style survive.
		originals := map[string][]*yaml.Node{}
		root := node.Content[0]
		for i, row := range before {
			digest := providerHash(row)
			originals[digest] = append(originals[digest], root.Content[i])
		}
		root.Content = nil
		if len(items) > 0 && len(before) == 0 {
			root.Style &^= yaml.FlowStyle
		}
		for _, row := range items {
			digest := providerHash(row)
			child := new(yaml.Node)
			if matches := originals[digest]; len(matches) > 0 {
				child = matches[0]
				originals[digest] = matches[1:]
			} else if child.Encode(row) != nil {
				return nil, errNativeConfig
			}
			root.Content = append(root.Content, child)
		}
		var out bytes.Buffer
		e := yaml.NewEncoder(&out)
		e.SetIndent(2)
		if e.Encode(node) != nil || e.Close() != nil {
			return nil, errNativeConfig
		}
		encoded = out.Bytes()
	}
	if err != nil {
		return nil, errNativeConfig
	}
	if bytes.Contains(data, []byte("\r\n")) {
		encoded = bytes.ReplaceAll(encoded, []byte("\n"), []byte("\r\n"))
	}
	if _, check, err := f.nativeList(encoded); err != nil || providerHash(check) != providerHash(items) {
		return nil, errNativeConfig
	}
	return encoded, nil
}

// A dedicated metadata file can be a dictionary whose keys are local
// model names. Keep the receipt for the complete dictionary, so removing
// a model never leaves a stale key or treats its name as a patch path.
func patchNativeMap(_ []byte, patch map[string]any) ([]byte, error) {
	items, ok := patch["items"].(ownedJSONObject)
	if _, drop := patch["items"].(dropOwnedObject); drop {
		items, ok = ownedJSONObject{}, true
	}
	if len(patch) != 1 || !ok {
		return nil, errNativeConfig
	}
	return json.MarshalIndent(items, "", "  ")
}
