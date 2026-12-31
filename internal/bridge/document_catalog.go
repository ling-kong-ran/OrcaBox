package bridge

import (
	"encoding/json"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/pelletier/go-toml/v2"
	"go.yaml.in/yaml/v3"
	"orcabox/internal/localfs"
	"orcabox/internal/schema"
	"orcabox/recipes"
)

// Only the executable's embedded catalog can select a relative path, a
// serializer or a header field. The transferred documents are plain data.
type documentTarget struct {
	Path, Format, Prefix, Override string
	Paths                          map[string]string
	fallback                       bool
}

type documentFormat struct {
	Encoding, Arguments string
	Fields              map[string]string
}

type documentSpec struct {
	SharedSkills string
	Fallbacks    map[string]documentTarget
	Formats      map[string]documentFormat
}

var documentCatalog = sync.OnceValue(func() documentSpec {
	var spec documentSpec
	if json.Unmarshal(recipes.ExtensionTargets, &spec) != nil {
		return documentSpec{}
	}
	return spec
})

func (a catalogAgent) targetFor(kind, platform string) (documentTarget, bool) {
	t, ok := a.Documents[kind]
	if !ok {
		t, ok = documentCatalog().Fallbacks[kind]
		if !ok || a.Skills == "" {
			return documentTarget{}, false
		}
		t.Path = a.Skills + "/" + t.Prefix + "{name}/SKILL.md"
		t.fallback = true
	}
	if override, ok := t.Paths[platform]; ok {
		t.Path = override
	}
	t.Paths = nil
	return t, true
}

// Deduplicate variants and shared roots before expanding names. Reject a
// conflicting declaration even on a case-sensitive build host.
func documentTargets(kind string, agents []catalogAgent) ([]documentTarget, error) {
	paths := map[string]documentTarget{}
	reserved := map[string]bool{}
	for _, a := range agents {
		t, ok := a.targetFor(kind, runtime.GOOS)
		if !ok {
			continue
		}
		_, known := documentCatalog().Formats[t.Format]
		if !known || strings.Contains(t.Path, "{name}") != (kind != "rule") ||
			t.Override != "" && kind != "rule" {
			return nil, errNativeConfig
		}
		if prev, exists := paths[t.Path]; exists {
			if prev.Format != t.Format || prev.Prefix != t.Prefix || prev.Override != t.Override || prev.fallback != t.fallback {
				return nil, errNativeConfig
			}
			continue
		}
		for _, rel := range []string{t.Path, t.Override} {
			if rel == "" && t.Path != "" {
				continue
			}
			key := strings.ToLower(rel)
			if reserved[key] || !localfs.SafePath(strings.ReplaceAll(rel, "{name}", "example")) {
				return nil, errNativeConfig
			}
			reserved[key] = true
		}
		paths[t.Path] = t
	}
	if len(paths) == 0 {
		return nil, errNativeConfig
	}
	targets := make([]documentTarget, 0, len(paths))
	for _, rel := range slices.Sorted(maps.Keys(paths)) {
		targets = append(targets, paths[rel])
	}
	return targets, nil
}

func (t documentTarget) render(e schema.Extra, body string) ([]byte, error) {
	f := documentCatalog().Formats[t.Format]
	label := strings.Join(strings.Fields(e.Description), " ")
	if label == "" {
		label = e.Name
	}
	if size := []rune(label); len(size) > 512 {
		label = string(size[:512])
	}
	if f.Arguments != "" {
		body = strings.ReplaceAll(body, "$ARGUMENTS", f.Arguments)
	}
	// Exact typed slots only. A placeholder inside the text, description,
	// or a generated field cannot be evaluated as another slot or as YAML.
	values := map[string]string{"$name": t.Prefix + e.Alias, "$description": label, "$body": body}
	fields := make(map[string]string, len(f.Fields))
	for key, source := range f.Fields {
		if value, ok := values[source]; ok {
			fields[key] = value
		} else if strings.HasPrefix(source, "$") {
			return nil, errNativeConfig
		} else {
			fields[key] = source
		}
	}
	switch f.Encoding {
	case "text":
		return []byte(body), nil
	case "toml":
		return toml.Marshal(fields)
	case "json":
		return json.MarshalIndent(fields, "", "  ")
	case "markdown":
		header, err := yaml.Marshal(fields)
		if err != nil {
			return nil, err
		}
		var b strings.Builder
		b.WriteString("---\n")
		b.Write(header)
		b.WriteString("---\n\n")
		b.WriteString(body)
		if !strings.HasSuffix(body, "\n") {
			b.WriteByte('\n')
		}
		return []byte(b.String()), nil
	}
	return nil, errNativeConfig
}
