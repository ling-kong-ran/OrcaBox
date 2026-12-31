package bridge

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"orcabox/internal/schema"
)

func TestNativeTOMLCatalogLifecycle(t *testing.T) {
	provider := func(key string) map[string]any {
		return map[string]any{"name": "office", "api_key": key, "limits": map[string]any{"enabled": true}}
	}
	catalog := func(key, id string) map[string]any {
		return map[string]any{
			"providers": ownedTOMLValue{[]any{provider(key)}},
			"models":    ownedTOMLValue{[]any{map[string]any{"provider": "office", "id": id}}},
		}
	}
	original := "# preferences\nmode = 'dark'\n[local]\nsize = 0x1_000\n"
	raw, _ := nativeTOMLResult(t, []byte(original), catalog("stale-placeholder", "group/old"))
	refreshed, _ := nativeTOMLResult(t, []byte(raw), catalog("next-placeholder", "group/new"))
	if strings.Contains(refreshed, "stale-placeholder") || strings.Contains(refreshed, "group/old") {
		t.Fatal("refresh retained obsolete settings")
	}
	removed, after := nativeTOMLResult(t, []byte(refreshed), map[string]any{"providers": dropOwnedObject{}, "models": dropOwnedObject{}})
	if len(after) != 2 || !strings.Contains(removed, "size = 0x1_000") || strings.Contains(removed, "placeholder") {
		t.Fatal("removal changed unrelated settings or retained credentials")
	}
}

func TestNativeTOMLCatalogArrayTables(t *testing.T) {
	personal := `[[providers]] # personal
name = 'local'
timeout = 0x1_FF
description = """[[providers]]
secret = 'looks like a key'
[providers.auth]"""
[providers.tls]
created = 2025-12-01T12:10:02.122Z
[[providers.targets]]
url = 'https://local.invalid/'
`
	second := `[[providers]]
name = "other-local"
[providers.tls]
priority = +1_000`
	outside := `[preferences]
name = 'other' # unaffected
[[preferences.providers]]
name = 'subtable'
`
	src := personal + `[[providers]] # keep header note
name = 'office'
token = 'obsolete-value' # keep token note
[[providers.targets]]
url = 'obsolete-endpoint'
` + outside + `[providers.tls]
old = "obsolete-extra"
` + second + "\n" + `[[models]]
id = 'old'
[models.params]
entry = "obsolete-extra"
[models.params."more.keys"]
active = false
[[models]]
id = 'old2'
[end]
rate = 1.5_0e+3`
	crlf := func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }
	var original map[string]any
	if err := toml.Unmarshal([]byte(crlf(src)), &original); err != nil {
		t.Fatal(err)
	}
	old := original["providers"].([]any)
	keep := []any{old[0], old[2]}
	want := append(keep, map[string]any{"name": "office", "token": "test-only", "tls": map[string]any{"active": true}})
	models := []any{map[string]any{"id": "a/b"}, map[string]any{"id": "c.d/模型", "opts": []any{map[string]any{"on": true}}}}
	raw, after := nativeTOMLResult(t, []byte("\xef\xbb\xbf"+crlf(src)), map[string]any{
		"providers": ownedTOMLValue{want},
		"models":    ownedTOMLValue{models},
	})
	if !reflect.DeepEqual(after["providers"], want) || !reflect.DeepEqual(after["models"], models) {
		t.Fatal("wrong rows or nesting after refresh")
	}
	reverted, after := nativeTOMLResult(t, []byte(raw), map[string]any{
		"providers": ownedTOMLValue{keep}, "models": dropOwnedObject{},
	})
	if !reflect.DeepEqual(after["providers"], keep) || after["models"] != nil || strings.Contains(reverted, "test-only") {
		t.Fatal("removal left managed values")
	}
	for _, content := range []string{raw, reverted} {
		if !strings.HasPrefix(content, "\xef\xbb\xbf") || strings.Contains(strings.ReplaceAll(content, "\r\n", ""), "\n") || strings.Contains(content, "obsolete-") {
			t.Fatal("bad newlines or stale settings")
		}
		for _, unchanged := range []string{personal, second, outside, "# keep header note", "# keep token note", "rate = 1.5_0e+3"} {
			if !strings.Contains(content, crlf(unchanged)) {
				t.Fatalf("personal row, metadata or comment was rewritten: %q", unchanged)
			}
		}
	}
}

func TestNativeTOMLCatalogExplicitTables(t *testing.T) {
	for name, input := range map[string]string{
		"explicit": `[providers."office.dev"] # note
key = 'obsolete'
[providers."office.dev".headers]
"extra" = "obsolete"
[[providers."office.dev".models]]
id = "obsolete"`,
		"implicit": `[providers."office.dev".headers] # note
value = 'obsolete'
[[providers."office.dev".models]]
id = 'obsolete'`,
		"dotted": `providers."office.dev".key = 'obsolete' # note
providers."office.dev".headers.mode = 'obsolete'`,
		"parent": `[providers]
"office.dev".key = 'obsolete' # note
"office.dev".headers.mode = 'obsolete'`,
		"inline dotted": `providers = { "office.dev".key = 'obsolete', # note
  "office.dev".headers.mode = 'obsolete', personal = 0x2A }`,
	} {
		t.Run(name, func(t *testing.T) {
			other := `[providers.office.dev] # different path
key = 'personal'
[providers."office.dev-more"]
value = 1_024
[[jobs]]
providers."office.dev".key = "still mine"`
			if name == "inline dotted" {
				other = "[jobs]\nflag = true"
			}
			original := input + "\n" + other
			patch := func(v any) map[string]any {
				return map[string]any{"providers": map[string]any{"office.dev": v}}
			}
			want := map[string]any{"models": []any{map[string]any{"id": "team/name"}}, "token": "test-only"}
			refresh, got := nativeTOMLResult(t, []byte(original), patch(ownedTOMLValue{want}))
			if !reflect.DeepEqual(nativeValue(got, []string{"providers", "office.dev"}), want) {
				t.Fatal("wrong managed table")
			}
			dropped, _ := nativeTOMLResult(t, []byte(original), patch(dropOwnedObject{}))
			cleared, _ := nativeTOMLResult(t, []byte(refresh), patch(dropOwnedObject{}))
			for _, result := range []string{refresh, dropped, cleared} {
				if !strings.Contains(result, other) || !strings.Contains(result, "# note") || strings.Contains(result, "obsolete") ||
					(name == "inline dotted" && !strings.Contains(result, "personal = 0x2A")) {
					t.Fatal("other section or comment changed, or stale value survived")
				}
			}
		})
	}
}

func TestNativeTOMLCatalogRejectsAmbiguousEdits(t *testing.T) {
	for _, tc := range []struct {
		src   string
		value any
	}{
		{"[[providers]]\ntoken = 'test-only'", nil},
		{"[providers]\ntoken = 'test-only'", ownedTOMLValue{[]any{}}},
		{"[[providers]]\ntoken = 'test-only'", ownedTOMLValue{map[string]any{}}},
		{"[[providers]]\ntoken = 'test-only'\ntoken = 'invalid'", dropOwnedObject{}},
	} {
		src := []byte(tc.src)
		got, err := patchNativeTOML(src, map[string]any{"providers": tc.value})
		if got != nil || !errors.Is(err, errNativeConfig) || strings.Contains(err.Error(), "test-only") || !bytes.Equal(src, []byte(tc.src)) {
			t.Fatal("unsafe edit or detailed diagnostic")
		}
	}
}

func TestNativeTOMLCatalogPrependAndEmpty(t *testing.T) {
	const src = `[user]
count = 9
[[user.rows]] # my row
name = "local"
[[user.rows.children]]
priority = +1_000
[[user.rows]]
name = "old"
[theme]
size = 0o700`
	var decoded map[string]any
	if err := toml.Unmarshal([]byte(src), &decoded); err != nil {
		t.Fatal(err)
	}
	personal := nativeValue(decoded, []string{"user", "rows"}).([]any)[0]
	patch := func(rows []any) map[string]any {
		return map[string]any{"user": map[string]any{"rows": ownedTOMLValue{rows}}}
	}
	rows := []any{map[string]any{"name": "front"}, personal, map[string]any{"name": "back"}}
	raw, got := nativeTOMLResult(t, []byte(src), patch(rows))
	if !reflect.DeepEqual(nativeValue(got, []string{"user", "rows"}), rows) ||
		!strings.Contains(raw, "[[user.rows.children]]\npriority = +1_000") || !strings.Contains(raw, "size = 0o700") {
		t.Fatal("mixed array order or an unrelated row changed")
	}
	empty, got := nativeTOMLResult(t, []byte(raw), patch([]any{}))
	if !reflect.DeepEqual(nativeValue(got, []string{"user", "rows"}), []any{}) ||
		strings.Contains(empty, "[[user.rows") || !strings.Contains(empty, "# my row") {
		t.Fatal("empty array did not replace all rows")
	}
	for _, src := range []string{"[[entries]]", "entries = []", "[entries]"} {
		removed, got := nativeTOMLResult(t, []byte(src), map[string]any{"entries": dropOwnedObject{}})
		if len(got) != 0 || removed == "" {
			t.Fatal("an empty document must remain publishable")
		}
	}
	for _, src := range []string{"entries.removed = true", "[entries.removed]", "[entries]\nremoved = true"} {
		_, got := nativeTOMLResult(t, []byte(src), map[string]any{"entries": ownedTOMLValue{map[string]any{}}})
		if !reflect.DeepEqual(got["entries"], map[string]any{}) {
			t.Fatal("empty object must remain present")
		}
	}
}

func TestNativeTOMLCatalogMapRetainsPersonalEntries(t *testing.T) {
	for name, source := range map[string]string{
		"implicit": `[models."my] # literal"]
size = 0x1F # personal
[models."my] # literal".auth]
enabled = true`,
		"explicit": `[ models ] # root
[models."my] # literal"]
size = 0x1F # personal
[models.managed]
stale = true`,
		"dotted": `models."my] # literal".size = 0x1F # personal
models.managed.stale = true`,
	} {
		t.Run(name, func(t *testing.T) {
			const key = "my] # literal"
			var doc map[string]any
			if err := toml.Unmarshal([]byte(source), &doc); err != nil {
				t.Fatal(err)
			}
			keep := doc["models"].(map[string]any)[key]
			desired := map[string]any{key: keep, "managed": map[string]any{"id": "new/org"}}
			refresh, after := nativeTOMLResult(t, []byte(source), map[string]any{"models": ownedTOMLValue{desired}})
			if !reflect.DeepEqual(after["models"], desired) || !strings.Contains(refresh, "size = 0x1F # personal") || strings.Contains(refresh, "stale") {
				t.Fatal("personal configuration was rewritten")
			}
			reset, _ := nativeTOMLResult(t, []byte(refresh), map[string]any{"models": ownedTOMLValue{map[string]any{key: keep}}})
			if !strings.Contains(reset, "size = 0x1F # personal") || strings.Contains(reset, "new/org") {
				t.Fatal("incorrect map after reset")
			}
		})
	}
}

func TestNativeTOMLCatalogRenderPreservesIndependentProfiles(t *testing.T) {
	file := nativeFile{
		Path: "profile.toml",
		Catalog: []catalogField{
			{Path: []string{"providers"}, MergeBy: "name", Prepend: true, Value: []any{
				map[string]any{"name": "shared", "token": "$key"},
			}},
			{Path: []string{"models"}, MergeBy: "provider", Value: map[string]any{
				"$each": map[string]any{"provider": "shared", "id": "$id"},
			}},
			{Path: []string{"labels"}, MergePrefix: "generated-", Value: map[string]any{
				"$byKey": map[string]any{"source": "$id"},
			}},
		},
	}
	const personal = `[[providers]] # private provider
name = "private"
[providers.headers]
retries = 0x40
[[models]] # private model
id = 'custom/id'
provider = "private"
[labels."personal.1"]
rating = 2_001`
	data := []byte(personal)
	var prior schema.NativeSelection
	for _, step := range []struct {
		key string
		ids []string
	}{
		{"test-A", []string{"org/a", "org/b"}},
		{"test-B", []string{"org/b", "org/new"}},
		{"", nil},
	} {
		values := nativeValues{models: step.ids, keyPrefix: "generated-", tokens: map[string]string{"$key": step.key}}
		var next, again schema.NativeSelection
		updated, err := file.render(data, values, prior, &next)
		if err != nil {
			t.Fatal(err)
		}
		repeated, err := file.render(updated, values, next, &again)
		if err != nil || !bytes.Equal(updated, repeated) {
			t.Fatal("repeat changed the file")
		}
		var doc map[string]any
		if toml.Unmarshal(updated, &doc) != nil {
			t.Fatal("invalid file after catalog refresh")
		}
		for _, line := range strings.Split(personal, "\n") {
			if !strings.Contains(string(updated), line) {
				t.Fatal("personal table was rewritten")
			}
		}
		if len(doc["models"].([]any)) != 1+len(step.ids) || len(doc["labels"].(map[string]any)) != 1+len(step.ids) {
			t.Fatal("old models or aliases survived a refresh")
		}
		if len(step.ids) > 0 {
			if doc["providers"].([]any)[0].(map[string]any)["token"] != step.key || len(next.CatalogHashes) != 3 {
				t.Fatal("replacement was not selected or ownership was lost")
			}
			edited := bytes.Replace(updated, []byte(step.key), []byte("manual-change"), 1)
			if _, err := file.render(edited, nativeValues{}, next, &schema.NativeSelection{}); !errors.Is(err, errNativeConfig) {
				t.Fatal("reset took ownership of a later edit")
			}
		} else if len(next.CatalogHashes) != 0 || strings.Contains(string(updated), "test-") {
			t.Fatal("managed fields survived reset")
		}
		data, prior = updated, next
	}
}
