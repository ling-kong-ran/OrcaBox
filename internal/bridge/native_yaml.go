package bridge

import (
	"bytes"
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Edit only a single, unambiguous settings document. Aliases, merge keys
// and custom tags can make a change to one provider affect another.
func yamlSettings(raw []byte) (*yaml.Node, map[string]any, error) {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	d := yaml.NewDecoder(bytes.NewReader(raw))
	var node yaml.Node
	if d.Decode(&node) != nil || len(node.Content) != 1 || node.Content[0].Kind != yaml.MappingNode ||
		d.Decode(&yaml.Node{}) != io.EOF || !simpleYAML(node.Content[0], 0) {
		return nil, nil, errNativeConfig
	}
	doc := map[string]any{}
	if node.Decode(&doc) != nil {
		return nil, nil, errNativeConfig
	}
	return &node, doc, nil
}

func simpleYAML(node *yaml.Node, depth int) bool {
	if depth > 64 || node.Anchor != "" || node.Kind == yaml.AliasNode ||
		!strings.HasPrefix(node.ShortTag(), "!!") || node.ShortTag() == "!!merge" {
		return false
	}
	for i, n := range node.Content {
		if node.Kind == yaml.MappingNode && i%2 == 0 && n.ShortTag() != "!!str" || !simpleYAML(n, depth+1) {
			return false
		}
	}
	return true
}

// Keep comments, ordering and the original style of unrelated nodes. Skip
// encoding on no-op saves to avoid reformatting or backing up a user's file.
func patchNativeYAML(raw []byte, patch map[string]any) ([]byte, error) {
	node, doc, err := yamlSettings(raw)
	if err != nil {
		return nil, err
	}
	changed, err := mergeYAML(node.Content[0], doc, patch)
	if err != nil {
		return nil, err
	}
	if !changed {
		return raw, nil
	}
	var buf bytes.Buffer
	e := yaml.NewEncoder(&buf)
	e.SetIndent(2)
	if e.Encode(node) != nil || e.Close() != nil {
		return nil, errNativeConfig
	}
	body := buf.Bytes()
	if bytes.Contains(raw, []byte("\r\n")) {
		body = bytes.ReplaceAll(body, []byte("\n"), []byte("\r\n"))
	}
	_, check, err := yamlSettings(body)
	if err != nil || providerHash(doc) == "" || providerHash(doc) != providerHash(check) {
		return nil, errNativeConfig
	}
	return body, nil
}

func mergeYAML(root *yaml.Node, doc, patch map[string]any) (bool, error) {
	changed := false
	for _, key := range slices.Sorted(maps.Keys(patch)) {
		before, exists := doc[key]
		at := 0
		for at < len(root.Content) && root.Content[at].Value != key {
			at += 2
		}
		if exists != (at < len(root.Content)) {
			return false, errNativeConfig
		}
		child := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		if exists {
			child = root.Content[at+1]
		}
		value := patch[key]
		switch v := value.(type) {
		case nil, dropOwnedObject:
			if !exists {
				continue
			}
			if value == nil && child.Kind != yaml.ScalarNode {
				return false, errNativeConfig
			}
			root.Content = slices.Delete(root.Content, at, at+2)
			delete(doc, key)
			changed = true
			continue
		case map[string]any:
			nested, ok := before.(map[string]any)
			if !exists {
				nested = map[string]any{}
			} else if !ok {
				return false, errNativeConfig
			}
			altered, err := mergeYAML(child, nested, v)
			if err != nil {
				return false, err
			}
			if !altered {
				continue
			}
			doc[key] = nested
		default:
			if obj, ok := value.(ownedJSONObject); ok {
				value = map[string]any(obj)
			}
			if exists && reflect.DeepEqual(before, value) {
				continue
			}
			if exists && reflect.TypeOf(before) != reflect.TypeOf(value) {
				return false, errNativeConfig
			}
			n := &yaml.Node{}
			if n.Encode(value) != nil {
				return false, errNativeConfig
			}
			n.HeadComment, n.LineComment, n.FootComment = child.HeadComment, child.LineComment, child.FootComment
			child = n
			doc[key] = value
		}
		if !exists {
			if len(root.Content) == 0 {
				root.Style &^= yaml.FlowStyle
			}
			root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, child)
		} else {
			root.Content[at+1] = child
		}
		changed = true
	}
	return changed, nil
}
