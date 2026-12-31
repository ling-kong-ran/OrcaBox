package bridge

import (
	"bytes"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func nativeTOMLResult(t *testing.T, raw []byte, patch map[string]any) (string, map[string]any) {
	t.Helper()
	original := bytes.Clone(raw)
	result, err := patchNativeTOML(raw, patch)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, original) {
		t.Fatal("input mutated")
	}
	var after map[string]any
	if err := toml.Unmarshal(bytes.TrimPrefix(result, []byte("\xef\xbb\xbf")), &after); err != nil {
		t.Fatal("invalid result")
	}
	again, err := patchNativeTOML(result, patch)
	if err != nil || !bytes.Equal(result, again) {
		t.Fatalf("not idempotent: %v", err)
	}
	return string(result), after
}

func TestNativeTOMLCreate(t *testing.T) {
	provider := map[string]any{
		"name": "测试服务", "wire_api": "responses",
		"experimental_bearer_token": "test'quoted\\\n# [other]\nx = true\r\n\t\x00",
		"base_url":                  "https://example.invalid/v1",
		"enabled":                   true,
		"unused":                    nil,
	}
	patch := map[string]any{"model": "model-one", "model_provider": "orcabox", "model_providers": map[string]any{"orcabox": provider}}
	raw, got := nativeTOMLResult(t, nil, patch)
	if !strings.Contains(raw, "[model_providers.orcabox]") || strings.Contains(raw, "unused") {
		t.Fatal("missing table or spurious deletion")
	}
	if _, exists := provider["unused"]; !exists {
		t.Fatal("patch input mutated")
	}
	delete(provider, "unused")
	if !reflect.DeepEqual(got, patch) {
		t.Fatal("incorrect model or provider values")
	}
}

func TestNativeTOMLPreservesOtherData(t *testing.T) {
	original := "\xef\xbb\xbf" + strings.ReplaceAll(`# keep before
model_provider    = "before"   # provider
model = """old
[not.a.table]
# a string"""
retries = 1_024
price = 1.000_5e+7
big = 9_223_372_036_854_775_807
negative = -0.0
limit = +inf
unknown = nan
future = 2030-01-01T01:02:03.123456789Z
hex = 0xCA_FE
policies = ["abc", "def"] # untouched

[model_providers."orca.box"] # existing custom
name = "custom"
base_url = 'old-url' # original comment
experimental_bearer_token = 'stale-fake' # preserve this
custom_header = "unchanged"

[model_providers.other]
name = 'other'
base_url = 'not this'

[[jobs]]
model = 'job-one'
[[jobs]]
model = 'job-two'`, "\n", "\r\n")
	patch := map[string]any{
		"model_provider": "orca.box", "model": "new", "active": true,
		"model_providers": map[string]any{"orca.box": map[string]any{
			"base_url": "https://test.invalid/api", "experimental_bearer_token": nil, "wire_api": "responses",
		}},
	}
	raw, m := nativeTOMLResult(t, []byte(original), patch)
	if !strings.HasPrefix(raw, "\xef\xbb\xbf") || strings.Contains(strings.ReplaceAll(raw, "\r\n", ""), "\n") {
		t.Fatal("BOM or line endings changed")
	}
	for _, line := range []string{"# keep before", "   # provider", "# original comment", "# preserve this", `[model_providers."orca.box"] # existing custom`,
		"retries = 1_024", "price = 1.000_5e+7", "big = 9_223_372_036_854_775_807", "negative = -0.0", "limit = +inf", "unknown = nan",
		"future = 2030-01-01T01:02:03.123456789Z", "hex = 0xCA_FE", `policies = ["abc", "def"] # untouched`,
		`custom_header = "unchanged"`, "base_url = 'not this'", "model = 'job-one'", "model = 'job-two'"} {
		if !strings.Contains(raw, line) {
			t.Errorf("changed unrelated line %q", line)
		}
	}
	nested := m["model_providers"].(map[string]any)["orca.box"].(map[string]any)
	if m["model"] != "new" || m["active"] != true || m["model_provider"] != "orca.box" || nested["base_url"] != "https://test.invalid/api" || nested["wire_api"] != "responses" || nested["name"] != "custom" || nested["experimental_bearer_token"] != nil || strings.Contains(raw, "stale-fake") || strings.Contains(raw, "not.a.table") || m["big"] != int64(math.MaxInt64) || !math.Signbit(m["negative"].(float64)) {
		t.Fatal("wrong field updated or numeric identity lost")
	}
}

func TestNativeTOMLTableStyles(t *testing.T) {
	for _, tc := range []struct{ name, source string }{
		{"root dotted", `providers.office.endpoint = "previous"
providers.office.custom = 0xFF`},
		{"table dotted", `[providers]
office.endpoint = 'previous'
office.custom = 0xFF`},
		{"explicit table", `[providers.office]
endpoint = 'previous'
custom = 0xFF`},
		{"implicit parent", `[providers.office.sibling]
custom = 0xFF`},
		{"table header without final newline", `[providers.office] # end`},
		{"unrelated table with same key", `[elsewhere]
endpoint = 'other'
custom = 0xFF`},
		{"inline", `providers = { office = { endpoint = "previous", custom = 0xFF } } # end`},
		{"inline dotted", `providers = { office.endpoint = 'previous', office.custom = 0xFF }`},
		{"empty inline", `providers = {}`},
		{"nested empty inline", `[providers]
office = { }`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			patch := map[string]any{"providers": map[string]any{"office": map[string]any{"endpoint": "updated", "flag": false, "new.child": map[string]any{"k=e=y": "added"}}}}
			raw, after := nativeTOMLResult(t, []byte(tc.source), patch)
			office := after["providers"].(map[string]any)["office"].(map[string]any)
			if office["endpoint"] != "updated" || office["flag"] != false || office["new.child"].(map[string]any)["k=e=y"] != "added" {
				t.Fatal("did not patch nested keys")
			}
			if strings.Contains(tc.source, "0xFF") && !strings.Contains(raw, "0xFF") {
				t.Fatal("number reformatted")
			}
			if strings.Contains(tc.source, "other") && !strings.Contains(raw, "endpoint = 'other'") {
				t.Fatal("wrong table touched")
			}
		})
	}
}

func TestNativeTOMLDeleteInline(t *testing.T) {
	for _, text := range []string{
		`p = { remove = 'sample', a = 1, b = true }`,
		`p = { a = 1, remove = 'sample', b = true }`,
		`p = { a = 1, b = true, remove = 'sample' }`,
		`p = { remove = 'sample' }`,
		`p = { remove = 'sample', }`,
		`p = { a = 1, # preserve, this
remove = 'sample' # and, this
, b = true }`,
	} {
		raw, after := nativeTOMLResult(t, []byte(text), map[string]any{"p": map[string]any{"remove": nil, "unknown": nil}})
		table := after["p"].(map[string]any)
		if strings.Contains(raw, "sample") || table["remove"] != nil {
			t.Fatal("stale key retained")
		}
		if strings.Contains(text, "a = 1") && (table["a"] != int64(1) || table["b"] != true) {
			t.Fatal("sibling deleted")
		}
		if strings.Contains(text, "# preserve") && (!strings.Contains(raw, "# preserve, this") || !strings.Contains(raw, "# and, this")) {
			t.Fatal("lost comments")
		}
	}
}

func TestNativeTOMLRejectsConflictsPrivately(t *testing.T) {
	cycle := map[string]any{}
	cycle["nested"] = cycle
	for _, tc := range []struct {
		raw   string
		patch map[string]any
	}{
		{"api_key = 'secret-source", nil},
		{"api_key = 'secret-source'\napi_key = 'second'", map[string]any{"api_key": "secret-new"}},
		{"[provider]\n[provider]", nil},
		{"item=1", map[string]any{"item": "secret-new"}},
		{"item=true", map[string]any{"item": "secret-new"}},
		{"item='secret-source'", map[string]any{"item": false}},
		{"item='secret-source'", map[string]any{"item": map[string]any{"k": "secret-new"}}},
		{"[item]", map[string]any{"item": nil}},
		{"item={}", map[string]any{"item": false}},
		{"item=[1,2]", map[string]any{"item": nil}},
		{"[[item]]", map[string]any{"item": map[string]any{"k": "secret-new"}}},
		{"", map[string]any{"api_key": 123}},
		{"", map[string]any{"api_key": []string{"secret-new"}}},
		{"", map[string]any{"api_key": "\xff"}},
		{"", map[string]any{"\xff": "test"}},
		{"\xff", nil},
		{"", cycle},
	} {
		got, err := patchNativeTOML([]byte(tc.raw), tc.patch)
		if got != nil || !errors.Is(err, errNativeConfig) || strings.Contains(err.Error(), "secret") {
			t.Fatalf("unsafe or detailed result: %v", err)
		}
	}
}

func TestNativeTOMLNoChanges(t *testing.T) {
	src := []byte("# retained\nmodel='same' # comment\n")
	out, err := patchNativeTOML(src, map[string]any{"model": "same", "missing": map[string]any{"key": nil}})
	if err != nil || !bytes.Equal(src, out) {
		t.Fatal("noop changed content", err)
	}
}

func TestNativeTOMLLiteralKeysAndValues(t *testing.T) {
	for _, k := range []string{"", "a.b", "a=b", "one two", "🔑 模型", "a\"'b", "[] #", "x\nvalue = 'bad'", "tab\tkey", "\x00", "\x7f", "\u00a0key "} {
		value := k + "\n# test only\n[not_another_table]"
		child := map[string]any{k: value}
		want := map[string]any{"first": child, "second": child}
		_, got := nativeTOMLResult(t, nil, want)
		if !reflect.DeepEqual(got, want) {
			t.Fatal("literal TOML key or value became syntax")
		}
	}
}
