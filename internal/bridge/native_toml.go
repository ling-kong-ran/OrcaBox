package bridge

import (
	"bytes"
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

// Values that own a complete table or array are checked by catalogPatch.
type ownedTOMLValue struct{ value any }

// Validate the whole document, but splice only the requested leaves. In
// particular a round trip through map[string]any would rewrite unrelated
// comments, number spellings, timestamps and arrays of tables.
func patchNativeTOML(raw []byte, patch map[string]any) ([]byte, error) {
	const bom = "\xef\xbb\xbf"
	body := bytes.TrimPrefix(raw, []byte(bom))
	var doc map[string]any
	if !utf8.Valid(body) || toml.Unmarshal(body, &doc) != nil {
		return nil, errNativeConfig
	}
	edit := tomlDocument{raw: bytes.Clone(body), newline: "\n"}
	if bytes.Contains(body, []byte("\r\n")) {
		edit.newline = "\r\n"
	}
	if err := edit.merge(nil, doc, patch, map[uintptr]bool{}); err != nil {
		return nil, errNativeConfig
	}
	if len(body) > 0 && len(edit.raw) == 0 {
		// A settings file must remain nonempty after removing its last key.
		edit.raw = []byte(edit.newline)
	}
	// No decoder diagnostic is returned: it can include source values.
	var check map[string]any
	if toml.Unmarshal(edit.raw, &check) != nil || !tomlPatchApplied(check, patch) {
		return nil, errNativeConfig
	}
	if len(raw) != len(body) {
		return append([]byte(bom), edit.raw...), nil
	}
	return edit.raw, nil
}

// A valid document can still assign a key to the wrong table. Check the
// decoded destination of each edit before the caller can publish any bytes.
func tomlPatchApplied(table, patch map[string]any) bool {
	for k, want := range patch {
		got, exists := table[k]
		switch v := want.(type) {
		case map[string]any:
			child, ok := got.(map[string]any)
			if exists && !ok || !tomlPatchApplied(child, v) {
				return false
			}
		case ownedTOMLValue:
			hash := providerHash(v.value)
			if !exists || hash != providerHash(got) {
				return false
			}
			if hash == "" {
				// A retained user row can contain TOML infinities or NaNs,
				// which have no JSON fingerprint. Verify the typed values.
				a, err := tomlValue(v.value)
				b, err2 := tomlValue(got)
				if err != nil || err2 != nil || !bytes.Equal(a, b) {
					return false
				}
			}
		case nil, dropOwnedObject:
			if exists {
				return false
			}
		default:
			if got != want {
				return false
			}
		}
	}
	return true
}

type tomlDocument struct {
	raw     []byte
	newline string
}

func (d *tomlDocument) merge(parent []string, table, patch map[string]any, visiting map[uintptr]bool) error {
	id := reflect.ValueOf(patch).Pointer()
	if visiting[id] {
		return errNativeConfig
	}
	visiting[id] = true
	defer delete(visiting, id)
	for _, key := range slices.Sorted(maps.Keys(patch)) {
		if !utf8.ValidString(key) {
			return errNativeConfig
		}
		old, exists := table[key]
		v := patch[key]
		path := append(parent, key)
		owned := false
		switch val := v.(type) {
		case ownedTOMLValue:
			owned = true
			v = val.value
		case dropOwnedObject:
			if !exists {
				continue
			}
			owned = true
			v = nil
		case map[string]any:
			child, ok := old.(map[string]any)
			if exists && !ok {
				return errNativeConfig
			}
			if err := d.merge(path, child, val, visiting); err != nil {
				return err
			}
			continue
		case string:
			if !utf8.ValidString(val) {
				return errNativeConfig
			}
		case bool:
		case nil:
			if !exists {
				continue
			}
			switch old.(type) {
			case map[string]any, []any:
				return errNativeConfig
			}
		default:
			return errNativeConfig
		}
		if v != nil {
			if exists && reflect.TypeOf(old) != reflect.TypeOf(v) {
				return errNativeConfig
			}
			if reflect.DeepEqual(old, v) {
				continue
			}
		}
		if owned && exists {
			handled, err := d.editSections(path, old, v)
			if err != nil {
				return err
			}
			if handled {
				continue
			}
		}
		var value []byte
		if v != nil {
			var err error
			value, err = tomlValue(v)
			if err != nil {
				return err
			}
		}
		if err := d.field(path, value, table == nil, owned); err != nil {
			return err
		}
	}
	return nil
}

func tomlValue(v any) ([]byte, error) {
	var body bytes.Buffer
	if toml.NewEncoder(&body).SetTablesInline(true).Encode(map[string]any{"v": v}) != nil {
		return nil, errNativeConfig
	}
	_, rhs, ok := bytes.Cut(body.Bytes(), []byte("="))
	if !ok {
		return nil, errNativeConfig
	}
	return bytes.TrimSpace(rhs), nil
}

// Let the TOML encoder quote literal key segments, including dots, quotes
// and equal signs. The dummy boolean cannot itself contain a separator.
func tomlKey(path []string) (string, error) {
	parts := make([]string, len(path))
	for i, key := range path {
		line, err := toml.Marshal(map[string]bool{key: true})
		eq := bytes.LastIndexByte(line, '=')
		if err != nil || eq < 1 {
			return "", errNativeConfig
		}
		parts[i] = string(bytes.TrimSpace(line[:eq]))
	}
	return strings.Join(parts, "."), nil
}

func tomlNodeKey(node *unstable.Node) []string {
	var parts []string
	it := node.Key()
	for it.Next() {
		parts = append(parts, string(it.Node().Data))
	}
	return parts
}

func tomlPrefix(path, prefix []string) bool {
	return len(path) >= len(prefix) && slices.Equal(path[:len(prefix)], prefix)
}

func (d *tomlDocument) lineEnd(offset int) int {
	if i := bytes.IndexByte(d.raw[offset:], '\n'); i >= 0 {
		return offset + i + 1
	}
	return len(d.raw)
}

// Table headers have no Raw span in the parser. Only the brackets after
// the last parsed key segment close the header; quoted keys may contain
// brackets and comment markers themselves.
func (d *tomlDocument) expressionBounds(n *unstable.Node) (start, end int) {
	start = int(n.Raw.Offset)
	end = start + int(n.Raw.Length)
	if n.Kind != unstable.KeyValue {
		start = int(n.Child().Raw.Offset)
		for key := n.Child(); key != nil; key = key.Next() {
			end = int(key.Raw.Offset + key.Raw.Length)
		}
		for d.raw[end] == ' ' || d.raw[end] == '\t' {
			end++
		}
		end++
		if n.Kind == unstable.ArrayTable {
			end++
		}
	}
	start = bytes.LastIndexByte(d.raw[:start], '\n') + 1
	// Keep trailing comments, but don't accumulate empty lines on refresh.
	if next := d.lineEnd(end); len(bytes.TrimSpace(d.raw[end:next])) == 0 {
		end = next
	}
	return start, end
}

// Records in the merged array retain their relative order, but new records
// can precede or follow them. Index the destination once rather than walking
// a large model catalog for every source row. A hash is never proof of a
// match: timestamps, strings and numbers can have the same JSON encoding.
func retainedTOMLRows(old, next []any) []int {
	positions := make(map[string][]int, len(next))
	for i, v := range next {
		hash := providerHash(v)
		positions[hash] = append(positions[hash], i)
	}
	kept := make([]int, len(old))
	from := 0
	for i, v := range old {
		indices := positions[providerHash(v)]
		j, _ := slices.BinarySearch(indices, from)
		if j < len(indices) && reflect.DeepEqual(v, next[indices[j]]) {
			from = indices[j] + 1
			kept[i] = from // one-based position; zero means remove
		}
	}
	return kept
}

func (d *tomlDocument) writeTable(out *bytes.Buffer, header string, fields map[string]any) error {
	var encoded bytes.Buffer
	if toml.NewEncoder(&encoded).SetTablesInline(true).Encode(fields) != nil {
		return errNativeConfig
	}
	if out.Len() != 0 && out.Bytes()[out.Len()-1] != '\n' {
		out.WriteString(d.newline)
	}
	if header != "" {
		out.WriteString(header + d.newline)
	}
	out.WriteString(strings.ReplaceAll(encoded.String(), "\n", d.newline))
	return nil
}

// An owned object can be spread over many noncontiguous declarations.
// Match absolute key segments from the parser, never the text of a header.
// Copy unchanged rows and their child tables verbatim, even across other
// sections. Inline values are handled separately by assignment.
func (d *tomlDocument) editSections(path []string, old, want any) (bool, error) {
	rows, list := old.([]any)
	before, object := old.(map[string]any)
	if !object && !list {
		return false, nil
	}
	name, err := tomlKey(path)
	if err != nil {
		return false, err
	}
	next, _ := want.([]any)
	var kept []int
	after, _ := want.(map[string]any)
	changed := maps.Clone(after)
	unchanged := make(map[string]bool)
	for k, v := range after {
		if reflect.DeepEqual(before[k], v) {
			delete(changed, k)
			unchanged[k] = true
		}
	}
	var p unstable.Parser
	p.Reset(d.raw)
	var out bytes.Buffer
	var section []string
	cursor, row, written := 0, 0, 0
	writeRows := func(until int) error {
		for ; written < until; written++ {
			table, ok := next[written].(map[string]any)
			if !ok || d.writeTable(&out, "[["+name+"]]", table) != nil {
				return errNativeConfig
			}
		}
		return nil
	}
	keep, found := false, false
	for p.NextExpression() {
		n := p.Expression()
		key := tomlNodeKey(n)
		if n.Kind == unstable.KeyValue {
			key = append(section, key...)
			if len(key) <= len(path) {
				continue
			}
		} else {
			section = key
		}
		if !tomlPrefix(key, path) {
			continue
		}
		found = true
		start, end := d.expressionBounds(n)
		if n.Kind == unstable.ArrayTable && len(key) == len(path) {
			if row >= len(rows) {
				return false, errNativeConfig
			}
			if kept == nil {
				kept = retainedTOMLRows(rows, next)
			}
			keep = kept[row] != 0
			if keep {
				out.Write(d.raw[cursor:start])
				cursor = start
				if err := writeRows(kept[row] - 1); err != nil {
					return false, err
				}
				written++
			}
			row++
		}
		if keep {
			continue
		}
		if after != nil {
			if len(key) == len(path) {
				// Use the original header, including its spelling and comment.
				cursorEnd := d.lineEnd(int(n.Child().Raw.Offset))
				out.Write(d.raw[cursor:cursorEnd])
				cursor = cursorEnd
				if err := d.writeTable(&out, "", changed); err != nil {
					return false, err
				}
				changed = nil
				continue
			}
			if len(changed) > 0 && n.Kind == unstable.KeyValue && len(section) < len(path) {
				// An ancestor's dotted assignments already define the table.
				// Additional keys must use that same scope, not a new header.
				out.Write(d.raw[cursor:start])
				cursor = start
				for _, k := range slices.Sorted(maps.Keys(changed)) {
					label, err := tomlKey(append(path[len(section):], k))
					if err != nil {
						return false, err
					}
					value, err := tomlValue(changed[k])
					if err != nil {
						return false, err
					}
					out.WriteString(label + " = " + string(value) + d.newline)
				}
				changed = nil
			}
			if unchanged[key[len(path)]] {
				continue
			}
		}
		out.Write(d.raw[cursor:start])
		cursor = end
	}
	if p.Error() != nil {
		return false, errNativeConfig
	}
	if !found {
		return false, nil
	}
	if row != len(rows) {
		return false, errNativeConfig
	}
	out.Write(d.raw[cursor:])
	if list && want != nil && len(next) == 0 {
		// An empty array has no [[table]] spelling.
		d.raw = out.Bytes()
		return true, d.field(path, []byte("[]"), false, true)
	}
	if err := writeRows(len(next)); err != nil {
		return false, err
	}
	if changed != nil && (len(changed) > 0 || len(after) == 0) {
		if err := d.writeTable(&out, "["+name+"]", changed); err != nil {
			return false, err
		}
	}
	d.raw = out.Bytes()
	return true, nil
}

// Locate an assignment in the correct table. Existing dotted keys can
// implicitly define a table, in which case a second header is illegal.
// Add their siblings using the nearest explicit parent and a dotted key.
func (d *tomlDocument) field(path []string, value []byte, missingTable, owned bool) error {
	parent := path[:len(path)-1]
	var p unstable.Parser
	p.Reset(d.raw)
	var section []string
	at, depth := 0, 0
	inScope := true
	for p.NextExpression() {
		node := p.Expression()
		switch node.Kind {
		case unstable.Table, unstable.ArrayTable:
			section = tomlNodeKey(node)
			inScope = node.Kind == unstable.Table && tomlPrefix(parent, section)
			if inScope && len(section) > depth {
				depth = len(section)
				at = d.lineEnd(int(node.Child().Raw.Offset))
			}
		case unstable.KeyValue:
			if !inScope {
				continue
			}
			if len(section) == depth {
				at = d.lineEnd(int(node.Raw.Offset + node.Raw.Length))
			}
			key := tomlNodeKey(node)
			if tomlPrefix(path[len(section):], key) {
				return d.assignment(node, path[len(section)+len(key):], value, 0, 0, owned)
			}
		}
	}
	if p.Error() != nil || value == nil {
		return errNativeConfig
	}
	var add string
	if missingTable && depth < len(parent) {
		at = len(d.raw)
		table, err := tomlKey(parent)
		if err != nil {
			return err
		}
		add = "[" + table + "]" + d.newline
		depth = len(parent)
	}
	if at > 0 && d.raw[at-1] != '\n' {
		add = d.newline + add
	}
	key, err := tomlKey(path[depth:])
	if err != nil {
		return err
	}
	add += key + " = " + string(value) + d.newline
	d.raw = slices.Insert(d.raw, at, []byte(add)...)
	return nil
}

func (d *tomlDocument) assignment(node *unstable.Node, remaining []string, value []byte, prevEnd, nextStart int, owned bool) error {
	start, end := int(node.Raw.Offset), int(node.Raw.Offset+node.Raw.Length)
	val := node.Value()
	if len(remaining) == 0 {
		if !owned && (val.Kind == unstable.InlineTable || val.Kind == unstable.Array) {
			return errNativeConfig
		}
		if value != nil {
			offset := int(val.Raw.Offset)
			// Arrays can have an empty Raw range in the syntax tree. The
			// first bracket after the final key begins the assigned value.
			if val.Kind == unstable.Array {
				keys := node.Key()
				for keys.Next() {
					key := keys.Node().Raw
					offset = int(key.Offset + key.Length)
				}
				i := bytes.IndexByte(d.raw[offset:end], '[')
				if i < 0 {
					return errNativeConfig
				}
				offset += i
			}
			if offset < start || offset >= end {
				return errNativeConfig
			}
			d.raw = slices.Replace(d.raw, offset, end, value...)
			return nil
		}
		if nextStart > 0 {
			// Inline tables need one separator removed. Preserve comments
			// on both sides of a deleted key, including multiline tables.
			if i := d.inlineComma(end, nextStart); i >= 0 {
				d.raw = slices.Delete(d.raw, i, i+1)
			} else if i := d.inlineComma(prevEnd, start); i >= 0 {
				d.raw = slices.Delete(d.raw, i, i+1)
				start--
				end--
			}
		}
		d.raw = slices.Delete(d.raw, start, end)
		return nil
	}
	if val.Kind != unstable.InlineTable {
		return errNativeConfig
	}
	at := int(val.Raw.Offset) + 1
	previous := at
	for item := val.Child(); item != nil; item = item.Next() {
		key := tomlNodeKey(item)
		if tomlPrefix(remaining, key) {
			next := end - 1
			if sibling := item.Next(); sibling != nil {
				next = int(sibling.Raw.Offset)
			}
			return d.assignment(item, remaining[len(key):], value, previous, next, owned)
		}
		if owned && tomlPrefix(key, remaining) {
			return d.inlineGroup(val, remaining, value, end-1)
		}
		previous = int(item.Raw.Offset + item.Raw.Length)
	}
	if value == nil {
		return errNativeConfig
	}
	key, err := tomlKey(remaining)
	if err != nil {
		return err
	}
	add := " " + key + " = " + string(value)
	if val.Child() != nil {
		add += ", "
	} else {
		add += " "
	}
	d.raw = slices.Insert(d.raw, at, []byte(add)...)
	return nil
}

// Several inline dotted keys may implicitly define the same owned object.
// Collapse only that group into a single value. A removed field takes its
// preceding comma, or the following comma if no earlier fields survived.
func (d *tomlDocument) inlineGroup(table *unstable.Node, path []string, value []byte, end int) error {
	var out bytes.Buffer
	cursor, previous := 0, int(table.Raw.Offset)+1
	kept := false
	for item := table.Child(); item != nil; item = item.Next() {
		start := int(item.Raw.Offset)
		stop := start + int(item.Raw.Length)
		if !tomlPrefix(tomlNodeKey(item), path) {
			kept = true
		} else if value != nil {
			key, err := tomlKey(path)
			if err != nil {
				return err
			}
			out.Write(d.raw[cursor:start])
			out.WriteString(key + " = ")
			out.Write(value)
			value, kept, cursor = nil, true, stop
		} else {
			if kept {
				comma := d.inlineComma(previous, start)
				if comma < cursor {
					return errNativeConfig
				}
				out.Write(d.raw[cursor:comma])
				cursor = comma + 1
			}
			out.Write(d.raw[cursor:start])
			cursor = stop
			if !kept {
				next := end
				if sibling := item.Next(); sibling != nil {
					next = int(sibling.Raw.Offset)
				}
				if comma := d.inlineComma(stop, next); comma >= 0 {
					out.Write(d.raw[stop:comma])
					cursor = comma + 1
				}
			}
		}
		previous = stop
	}
	out.Write(d.raw[cursor:])
	d.raw = out.Bytes()
	return nil
}

// Between two parser-delimited assignments only trivia and a comma can
// occur. A comma inside a comment is not a separator.
func (d *tomlDocument) inlineComma(start, end int) int {
	for i := start; i < end; i++ {
		switch d.raw[i] {
		case ',':
			return i
		case '#':
			n := bytes.IndexByte(d.raw[i:end], '\n')
			if n < 0 {
				return -1
			}
			i += n
		}
	}
	return -1
}
