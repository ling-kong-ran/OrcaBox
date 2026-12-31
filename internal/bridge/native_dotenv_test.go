package bridge

import (
	"bytes"
	"errors"
	"maps"
	"strings"
	"testing"
)

func TestDotenvSettingsReadLiterals(t *testing.T) {
	raw := "\ufeff# retained\n\n export TOKEN  = 'a=1#2 $HOME' # old\n" +
		"X = \"quoted # text\\\" and slash \\\\ here\" # comment\n" +
		"RAW=ab#cd==   # two # marks\nEMPTY=\n" +
		"REF=${NOT_EXPANDED}\nSHELL=$(not-a-program)"
	want := map[string]any{
		"TOKEN": "a=1#2 $HOME", "X": "quoted # text\" and slash \\ here",
		"RAW": "ab#cd==", "EMPTY": "", "REF": "${NOT_EXPANDED}", "SHELL": "$(not-a-program)",
	}
	got, err := dotenvSettings([]byte(raw))
	if err != nil || !maps.Equal(got, want) {
		t.Fatalf("literal settings differ: %v", err)
	}
	if doc, err := dotenvSettings(nil); err != nil || doc == nil || len(doc) != 0 {
		t.Fatalf("empty document: %v", err)
	}
}

func TestPatchNativeDotenvPreservesFile(t *testing.T) {
	const prefix = "\ufeff# settings\r\nOTHER=\"keep this\"   # unchanged\r\n\r\n"
	const raw = prefix + "  export KEY  =  old\t # retained\r\n" +
		"    REMOVE = old # keep comment\r\n\tGONE=secret\r\n" +
		"END=last-value"
	const want = prefix + "  export KEY  =  'abc#$HOME==:!'\t # retained\r\n" +
		"    # keep comment\r\nEND=last-value\r\nA_FIRST=a\r\nZ_LAST=z"
	patch := map[string]any{
		"KEY": "abc#$HOME==:!", "REMOVE": nil, "GONE": nil, "MISSING": nil, "Z_LAST": "z", "A_FIRST": "a",
	}
	input := []byte(raw)
	got, err := patchNativeDotenv(input, patch)
	if err != nil || string(got) != want || string(input) != raw {
		t.Fatalf("existing bytes changed unexpectedly: %v", err)
	}
	again, err := patchNativeDotenv(got, patch)
	if err != nil || !bytes.Equal(got, again) {
		t.Fatalf("second write changed the file: %v", err)
	}
}

func TestPatchNativeDotenvLineEndingsAndClear(t *testing.T) {
	for _, tt := range []struct {
		name, before, after string
		value               any
	}{
		{"new", "", "TOKEN=value\n", "value"},
		{"no final newline", "ROOT=1", "ROOT=1\nTOKEN=value", "value"},
		{"mixed endings", "# a\r\nROOT=1\n", "# a\r\nROOT=1\nTOKEN=value\r\n", "value"},
		{"old inline comment", "TOKEN='old'# note\n", "TOKEN=value # note\n", "value"},
		{"two markers", "TOKEN=old # note #2\n", "TOKEN='value' # note #2\n", "value"},
		{"placeholder with comment", "TOKEN=   # note\n", "TOKEN=value   # note\n", "value"},
		{"absent", "# nothing", "# nothing", nil},
		{"empty", "", "", nil},
		{"clear final", "TOKEN=old\r\n", "\r\n", nil},
		{"clear first", "  TOKEN=old\n\n# leave\n", "\n# leave\n", nil},
		{"clear last without newline", "  # keep \t\n   TOKEN=old", "  # keep \t\n", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := patchNativeDotenv([]byte(tt.before), map[string]any{"TOKEN": tt.value})
			if err != nil || string(got) != tt.after {
				t.Fatalf("incorrect line layout: %v", err)
			}
		})
	}
}

func TestPatchNativeDotenvLiteralEncoding(t *testing.T) {
	for _, tt := range []struct{ value, literal string }{
		{"part:abc-123_XY+/==", "part:abc-123_XY+/=="},
		{"$ABC #&!*=+/` ~", "'$ABC #&!*=+/` ~'"},
		{"a'b#cd", "\"a'b#cd\""},
		{"a'b\"c", "\"a'b\\\"c\""},
		{"ab$!#'\"=", "\"ab$!#'\\\"=\""},
		{`one\npath`, `'one\npath'`},
		{`many\\paths`, `"many\\\\paths"`},
		{"@公司/默认 模型", "'@公司/默认 模型'"},
		{"", "''"},
	} {
		got, err := patchNativeDotenv(nil, map[string]any{"KEY": tt.value})
		if err != nil || string(got) != "KEY="+tt.literal+"\n" {
			t.Fatalf("literal encoding mismatch: %v", err)
		}
		doc, err := dotenvSettings(got)
		if err != nil || doc["KEY"] != tt.value {
			t.Fatalf("literal round trip failed: %v", err)
		}
	}
}

func TestNativeDotenvRejectsAmbiguousDocuments(t *testing.T) {
	for _, raw := range []string{
		"TOKEN=first\nTOKEN=last", "TOKEN=x\nexport token=y",
		"OTHER=\"unterminated\nTOKEN=x", "OTHER='first\nTOKEN=x\nlast'",
		"OTHER=\"ambiguous\\\\\"\nTOKEN=x", "KEY=old\r",
		"OTHER='closed' trailing\n", "export 1BAD=1", "KEY: old", "NOT_A_BINDING",
		"TOKEN=x\rSEPARATE=y", "# comment\x00\n", "KEY=\xff",
	} {
		input := []byte(raw)
		doc, err := dotenvSettings(input)
		if !errors.Is(err, errNativeDotenv) || doc != nil {
			t.Fatal("read accepted ambiguous data")
		}
		updated, err := patchNativeDotenv(input, map[string]any{"TOKEN": "private-value"})
		if !errors.Is(err, errNativeDotenv) || updated != nil || !bytes.Equal(input, []byte(raw)) {
			t.Fatal("write did not fail closed")
		}
	}
}

func TestNativeDotenvRefusesUnsafePatch(t *testing.T) {
	for _, patch := range []map[string]any{
		{"TOKEN": "private-value\nINJECTED=yes"}, {"TOKEN": "private-value\rnext"},
		{"TOKEN": "private-value\x00"}, {"TOKEN": "private-value\xff"},
		{"TOKEN": "private-value${LOOKUP}"}, {"TOKEN": "private-value'$OTHER"},
		{"TOKEN": "private-value\\"}, {"TOKEN": true}, {"TOKEN": []any{"value"}},
		{"TOKEN": struct{}{}}, {"bad-key": "x"},
		{"TOKEN=second": "x"}, {"PRIVATE\nOTHER": "x"}, {"token": "x"},
	} {
		got, err := patchNativeDotenv([]byte("TOKEN=original-private-value\n"), patch)
		if got != nil || !errors.Is(err, errNativeDotenv) || strings.Contains(err.Error(), "private-value") {
			t.Fatal("unsafe edit succeeded or exposed its contents")
		}
	}
}
