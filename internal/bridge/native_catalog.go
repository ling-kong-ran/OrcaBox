package bridge

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"orcabox/internal/schema"
)

// A field is a replaceable unit (array, map, or scalar) inside a known
// configuration. Replacing a unit rather than deep-merging its entries is
// important: a model removed by the gateway must disappear on refresh.
type catalogField struct {
	Launch        bool
	MergeBy       string
	MergePrefix   string
	InsertBy      string
	Records       *recordLayout
	WhenSelected  bool
	SelectedRows  []any
	UpdatedAt     string
	Prepend       bool
	SelectedFirst bool
	Path          []string
	Value         any
	// Some provider definitions are required even on installations that
	// predate model discovery and have only a saved default.
	UseSelection   bool
	LegacyProvider bool
}

type nativeValues struct {
	replace         bool
	reference       map[string]any
	keyPrefix       string
	labelLimit      int
	useAlias        bool
	home, model, id string
	models          []string
	index           int
	now             string
	tokens          map[string]string
}

func serviceTokens(s *schema.State, key string) nativeValues {
	urls := GatewayURLs(s.Gateway)
	// Some provider settings accept !command and $VAR. Quote both
	// introducers using the literal syntax for these settings.
	literal := strings.ReplaceAll(key, "$", "$$")
	if strings.HasPrefix(literal, "!") {
		literal = "$" + literal
	}
	return nativeValues{
		model: s.Model, models: s.Models, now: time.Now().UTC().Format(time.RFC3339Nano),
		tokens: map[string]string{
			"$model": s.Model, "$qualified": nativeProviderPrefix + s.Model,
			"$key": key, "$literalKey": literal, "$openai": urls.OpenAI,
			"$completions": urls.OpenAI + "/chat/completions", "$anthropic": urls.Anthropic,
		},
	}
}

// A few configuration formats distinguish the local selector from the
// exact wire ID. Stable keys keep saved choices meaningful after reordering.
// They must never replace the ID in a request sent to the gateway.
func (v nativeValues) localKey(id string) string {
	if v.useAlias || v.labelLimit > 0 && textUnits(v.keyPrefix+id) > v.labelLimit {
		sum := sha256.Sum256([]byte(id))
		id = hex.EncodeToString(sum[:16])
	}
	return v.keyPrefix + id
}

func (v nativeValues) forRule(r nativeRule) nativeValues {
	v.keyPrefix, v.useAlias, v.labelLimit = r.KeyPrefix, r.UseAlias, r.LabelLimit
	return v
}

// Interpret only the embedded recipe. Returned strings (including an
// opaque gateway ID with any number of slashes) are data, never templates.
// No command, filename or environment name comes from the model list.
func (v nativeValues) expand(src any) any {
	switch val := src.(type) {
	case string:
		switch val {
		case "$id":
			return v.id
		case "$local":
			return v.localKey(v.model)
		case "$localID":
			return v.localKey(v.id)
		case "$qualifiedLocal":
			return nativeProviderPrefix + v.localKey(v.model)
		case "$qualifiedID":
			return nativeProviderPrefix + v.id
		case "$reference":
			return v.reference
		case "$primary":
			if v.model == "" && len(v.models) > 0 {
				return v.models[0]
			}
			return v.model
		case "$priority":
			if v.id == v.model {
				return 0
			}
			return v.index + 1
		}
		if value, ok := v.tokens[val]; ok {
			return value
		}
	case map[string]any:
		if len(val) == 1 {
			if rel, ok := val["$homePath"].(string); ok {
				return filepath.Join(v.home, filepath.FromSlash(rel))
			}
			if separator, ok := val["$join"].(string); ok {
				return strings.Join(v.models, separator)
			}
			if item, ok := val["$each"]; ok {
				out := make([]any, len(v.models))
				for i, id := range v.models {
					v.index, v.id = i, id
					out[i] = v.expand(item)
				}
				return out
			}
			item, byKey := val["$byKey"]
			raw, byID := val["$byID"]
			if byID {
				item = raw
			}
			if byKey || byID {
				out := make(map[string]any, len(v.models))
				for i, id := range v.models {
					v.index, v.id = i, id
					name := id
					if byKey {
						name = v.localKey(id)
					}
					out[name] = v.expand(item)
				}
				return out
			}
		}
		out := make(map[string]any, len(val))
		for k, child := range val {
			out[k] = v.expand(child)
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, child := range val {
			out[i] = v.expand(child)
		}
		return out
	}
	return src
}

// A catalog may share a list with independent profiles, or a map with
// manually configured model aliases. Only the recipe's namespace is owned.
// Keep the other entries even if this is the first write on this machine.
func (field catalogField) split(current any) (owned, keep any) {
	if field.MergeBy == "" {
		items, ok := current.(map[string]any)
		if !ok || field.MergePrefix == "" {
			return current, nil
		}
		matched, rest := map[string]any{}, map[string]any{}
		for k, v := range items {
			if strings.HasPrefix(k, field.MergePrefix) {
				matched[k] = v
			} else {
				rest[k] = v
			}
		}
		if len(matched) > 0 {
			owned = matched
		}
		if len(rest) > 0 {
			keep = rest
		}
		return
	}
	items, ok := current.([]any)
	if !ok {
		return current, nil
	}
	match := map[string]bool{}
	definitions, _ := field.Value.([]any)
	if clause, ok := field.Value.(map[string]any); ok {
		definitions = []any{clause["$each"]}
	}
	key := func(entry any) string {
		m, _ := entry.(map[string]any)
		if field.InsertBy != "" {
			if nested, ok := m[field.InsertBy].([]any); ok && len(nested) == 1 {
				m, _ = nested[0].(map[string]any)
			}
		}
		k, _ := nativeValue(m, strings.Split(field.MergeBy, "/")).(string)
		return k
	}
	for _, entry := range definitions {
		if k := key(entry); k != "" && !strings.HasPrefix(k, "$") {
			match[k] = true
		}
	}
	var matched, rest []any
	for _, entry := range items {
		k := key(entry)
		if match[k] || field.MergePrefix != "" && strings.HasPrefix(k, field.MergePrefix) {
			matched = append(matched, entry)
		} else {
			rest = append(rest, entry)
		}
	}
	if len(matched) > 0 {
		owned = matched
	}
	if len(rest) > 0 {
		keep = rest
	}
	return
}

func (field catalogField) combine(desired, keep any) (any, error) {
	if keep == nil {
		return desired, nil
	}
	switch rest := keep.(type) {
	case []any:
		rows, ok := desired.([]any)
		if !ok {
			return nil, errNativeConfig
		}
		if field.Prepend {
			return append(rows, rest...), nil
		}
		return append(rest, rows...), nil
	case map[string]any:
		added, ok := desired.(map[string]any)
		if !ok {
			return nil, errNativeConfig
		}
		for k, v := range added {
			if !strings.HasPrefix(k, field.MergePrefix) {
				return nil, errNativeConfig
			}
			rest[k] = v
		}
		return rest, nil
	}
	return nil, errNativeConfig
}

// Keep one receipt per managed field so changes to sibling settings remain
// harmless. An unrelated or manually modified list must never be commandeered
// or silently removed on credential rotation.
func (file nativeFile) catalogPatch(data []byte, values nativeValues, prior schema.NativeSelection, next *schema.NativeSelection) (map[string]any, error) {
	if len(file.Catalog) == 0 {
		return nil, nil
	}
	doc, err := nativeDocument(file, data)
	if err != nil {
		return nil, err
	}
	patch := map[string]any{}
	for _, field := range file.Catalog {
		if len(field.Path) == 0 {
			return nil, errNativeConfig
		}
		key := file.Path + "#" + strings.Join(field.Path, "/")
		owned := prior.CatalogHashes[key]
		if owned == "" && field.LegacyProvider {
			owned = prior.ProviderHash
		}
		full := nativeValue(doc, field.Path)
		matcher := field
		if len(field.SelectedRows) > 0 && (values.model != "" || prior.Model != "") {
			// Some patch files mix a provider declaration with records for
			// the selected default. Remove a retired selection, but don't
			// claim personal defaults on a first discovery without a choice.
			rows, ok := field.Value.([]any)
			if !ok || field.MergeBy == "" {
				return nil, errNativeConfig
			}
			matcher.Value = slices.Concat(rows, field.SelectedRows)
			if values.model != "" {
				field.Value = matcher.Value
			}
		}
		current, preserved := matcher.split(full)
		hash := providerHash(current)
		v := values
		if field.WhenSelected && v.model == "" {
			v.models = nil
		}
		if field.UseSelection && len(v.models) == 0 && v.model != "" {
			v.models = []string{v.model}
		}
		// Some tools use the first item as the active model. Reorder only
		// their private copy, never the gateway response or another profile.
		if field.SelectedFirst && v.model != "" {
			if i := slices.Index(v.models, v.model); i > 0 {
				v.models = slices.Clone(v.models)
				copy(v.models[1:i+1], v.models[:i])
				v.models[0] = v.model
			}
		}
		var replacement any
		if len(v.models) == 0 {
			if owned == "" || current == nil {
				continue
			}
			if hash != owned {
				return nil, errNativeConfig
			}
			replacement = dropOwnedObject{}
			if preserved != nil {
				replacement = preserved
			}
		} else {
			if field.Value == "$reference" && len(v.reference) == 0 {
				return nil, errNativeConfig
			}
			desired := v.expand(field.Value)
			if field.Records != nil {
				if err := field.Records.bind(v, current, desired); err != nil {
					return nil, err
				}
			}
			// Preserve the update timestamp on a no-op save. Timestamps in
			// the user's file are data, never interpreted as a template.
			if field.UpdatedAt != "" {
				m, ok := desired.(map[string]any)
				if !ok {
					return nil, errNativeConfig
				}
				old, _ := current.(map[string]any)
				saved, _ := old[field.UpdatedAt].(string)
				m[field.UpdatedAt] = saved
				if _, e := time.Parse(time.RFC3339Nano, saved); e != nil || providerHash(m) != hash {
					m[field.UpdatedAt] = values.now
				}
			}
			digest := providerHash(desired)
			if digest == "" || !values.replace && current != nil && hash != digest && (owned == "" || hash != owned) {
				return nil, errNativeConfig
			}
			if next.CatalogHashes == nil {
				next.CatalogHashes = make(map[string]string)
			}
			next.CatalogHashes[key] = digest
			if digest == hash && (!field.Prepend || preserved == nil) {
				continue
			}
			replacement, err = field.combine(desired, preserved)
			if err != nil {
				return nil, err
			}
			// A CLI can promote a personal row above our unchanged rows.
			// Only first-row selectors care about the order across groups.
			if digest == hash && providerHash(replacement) == providerHash(full) {
				continue
			}
		}
		if _, drop := replacement.(dropOwnedObject); !drop {
			if filepath.Ext(file.Path) == ".toml" {
				replacement = ownedTOMLValue{replacement}
			} else if obj, ok := replacement.(map[string]any); ok {
				replacement = ownedJSONObject(obj)
			}
		}
		if err := setNativeField(patch, field.Path, replacement); err != nil {
			return nil, err
		}
	}
	return patch, nil
}
