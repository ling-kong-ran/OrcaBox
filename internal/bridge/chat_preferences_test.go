package bridge

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Never query the real Orca profile or perform an integration launch.
func chatSandbox(t *testing.T) (home, config string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	home, config = filepath.Join(root, "用户"), filepath.Join(root, "配置")
	must(t, os.Mkdir(home, 0700))
	must(t, os.Mkdir(config, 0700))
	return home, config
}

func writeChatFixture(t *testing.T, name, data string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(name), 0700))
	must(t, os.WriteFile(name, []byte(data), 0600))
}

func readChatFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	must(t, err)
	return string(data)
}

func TestChatDefaultNewAndIdempotent(t *testing.T) {
	home, config := chatSandbox(t)
	for _, key := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(key, home)
	}
	for _, key := range []string{"APPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(key, config)
	}
	must(t, ConfigureChatDefault())
	target := filepath.Join(home, ".orca", "settings.json")
	file, err := os.Stat(target)
	must(t, err)
	if runtime.GOOS != "windows" && file.Mode().Perm() != 0600 {
		t.Fatalf("new preferences mode %o", file.Mode().Perm())
	}
	var settings map[string]any
	must(t, json.Unmarshal([]byte(readChatFixture(t, target)), &settings))
	if len(settings) != 1 || settings["agents.openAs"] != "chat" {
		t.Fatalf("unexpected settings %+v", settings)
	}
	must(t, ConfigureChatDefault())
	after, err := os.Stat(target)
	must(t, err)
	if !os.SameFile(file, after) || !file.ModTime().Equal(after.ModTime()) {
		t.Fatal("a second call rewrote an unchanged preference")
	}
	files, err := os.ReadDir(filepath.Dir(target))
	must(t, err)
	if len(files) != 1 {
		t.Fatal("temporary files left behind")
	}
}

func TestChatDefaultActiveProfile(t *testing.T) {
	for _, name := range []string{"Orca", "orca"} {
		t.Run(name, func(t *testing.T) {
			home, config := chatSandbox(t)
			root := filepath.Join(config, name)
			index := filepath.Join(root, "orca-profile-index.json")
			target := filepath.Join(root, "profiles", "work.1-test_id", "settings.json")
			untouched := map[string]string{
				index: `{"activeProfileId":"work.1-test_id","profiles":[{"id":"work.1-test_id"}]}`,
				filepath.Join(home, ".orca/settings.json"):                      `{"agents.openAs":"terminal"}`,
				filepath.Join(root, "profiles/other/settings.json"):             `{"agents.openAs":"terminal"}`,
				filepath.Join(root, "profiles/work.1-test_id/profile-state.db"): "\x00\xffhistory",
			}
			for n, data := range untouched {
				writeChatFixture(t, n, data)
			}
			old := "{\r\n\t// 保留已有设置\r\n\t\"agents.openAs\": /* old */ \"terminal\", // default\r\n" +
				"\t\"agents.claude.openAs\":\"terminal\",\r\n\t\"agents\": {\"agents.openAs\": \"terminal\"},\r\n}\r\n"
			writeChatFixture(t, target, old)
			must(t, os.Chmod(target, 0640))
			if name == "orca" {
				// Exercise both inherited and explicitly protected ACLs.
				must(t, restrictKey(target))
			}
			before, err := os.Stat(target)
			must(t, err)
			must(t, configureChatDefaultAt(home, config))
			if got := readChatFixture(t, target); got != strings.Replace(old, `"terminal"`, `"chat"`, 1) {
				t.Fatalf("overrides or comments changed: %q", got)
			}
			after, err := os.Stat(target)
			must(t, err)
			if before.Mode().Perm() != after.Mode().Perm() {
				t.Fatalf("permissions changed from %o to %o", before.Mode().Perm(), after.Mode().Perm())
			}
			for n, data := range untouched {
				if readChatFixture(t, n) != data {
					t.Fatalf("changed unrelated file %q", n)
				}
			}
		})
	}
}

func TestChatDefaultProfileSelection(t *testing.T) {
	for _, id := range []string{"local-default", "work-123"} {
		t.Run(id, func(t *testing.T) {
			home, config := chatSandbox(t)
			index := filepath.Join(config, "Orca", "orca-profile-index.json")
			writeChatFixture(t, index, `{"activeProfileId":"`+id+`"}`)
			must(t, configureChatDefaultAt(home, filepath.Join(home, ".config"), config))
			selected, other := filepath.Join(home, ".orca/settings.json"), filepath.Join(config, "Orca/profiles", id, "settings.json")
			if id != "local-default" {
				selected, other = other, selected
			}
			if !strings.Contains(readChatFixture(t, selected), `"agents.openAs": "chat"`) {
				t.Fatal("missing default")
			}
			if _, err := os.Lstat(other); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("created unrelated profile %v", err)
			}
		})
	}
}

func TestChatDefaultPreservesJSONC(t *testing.T) {
	tests := []struct{ input, want string }{
		{`{}`, `{"agents.openAs": "chat"}`},
		{`{"a":12345678901234567890}`, `{"agents.openAs": "chat", "a":12345678901234567890}`},
		{"{/* only comment */}", `{"agents.openAs": "chat"/* only comment */}`},
		{"{\r\n\t// one\r\n\t\"x\": [1, 2,],\r\n}", "{\r\n\t\"agents.openAs\": \"chat\",\r\n\t// one\r\n\t\"x\": [1, 2,],\r\n}"},
		{`{"agents\u002eopenAs" : "termi\u006eal" }`, `{"agents\u002eopenAs" : "chat" }`},
		{`{"agents.openAs" /*name*/ : /*value*/ "chat",}`, `{"agents.openAs" /*name*/ : /*value*/ "chat",}`},
		{`/* foo */ {"x":"https://test/a\"/*text*/}", "agents.openAs":"terminal",/* trailing */} // end`,
			`/* foo */ {"x":"https://test/a\"/*text*/}", "agents.openAs":"chat",/* trailing */} // end`},
		{`{"agents.openAsHint":"literal","nested":{"agents.openAs":"terminal"}}`, `{"agents.openAs": "chat", "agents.openAsHint":"literal","nested":{"agents.openAs":"terminal"}}`},
		{"\ufeff// comment\n{\n}\n", "\ufeff// comment\n{\n  \"agents.openAs\": \"chat\"\n}\n"},
	}
	for _, tc := range tests {
		got, err := chatPreference([]byte(tc.input))
		must(t, err)
		if string(got) != tc.want {
			t.Errorf("input %q produced %q, want %q", tc.input, got, tc.want)
		}
		same, err := chatPreference(got)
		must(t, err)
		if !bytes.Equal(same, got) {
			t.Errorf("not idempotent %q", same)
		}
	}
}

func TestChatDefaultRejectsInvalidSettings(t *testing.T) {
	home, config := chatSandbox(t)
	target := filepath.Join(home, ".orca", "settings.json")
	for i, bad := range []string{"", "\xff", "[]", "null", "{", "{,}", `{"a":[,]}`,
		`{"a":1,,}`, `{"a":}`, `{"a":1} {}`, `{"agents.openAs":null}`, `{"agents.openAs":"other"}`,
		`{"agents.openAs":true}`, `{"agents.openAs":"chat","agents\u002eopenAs":"terminal"}`,
		`{"a":1,"a":2}`, `{"x":"missing end}`, `{"a":1} /* unterminated`, "/*only*/", strings.Repeat(" ", maxChatSettings+1)} {
		writeChatFixture(t, target, bad)
		if err := configureChatDefaultAt(home, config); err == nil || readChatFixture(t, target) != bad {
			t.Errorf("unsafe edit of invalid case %d", i)
		}
	}
	writeChatFixture(t, target, "{}")
	must(t, os.Chmod(target, 0400))
	defer os.Chmod(target, 0600)
	if err := configureChatDefaultAt(home, config); err == nil || readChatFixture(t, target) != "{}" {
		t.Fatal("changed a read-only file")
	}
}

func TestChatDefaultRejectsUnsafeProfile(t *testing.T) {
	home, config := chatSandbox(t)
	index := filepath.Join(config, "Orca", "orca-profile-index.json")
	for _, bad := range []string{
		`{"activeProfileId":""}`, `{"activeProfileId":".."}`, `{"activeProfileId":"a/other"}`,
		`{"activeProfileId":"..\\other"}`, `{"activeProfileId":"C:\\users\\x"}`,
		`{"activeProfileId":"a:target"}`, `{"activeProfileId":"a."}`, `{"activeProfileId":true}`,
		`{"activeProfileId":null}`, `{"activeProfileId":"a","activeProfileId":"b"}`,
		`{"activeProfileId":"bad\u0000name"}`, `{"activeProfileId":"x"`, "[]",
	} {
		writeChatFixture(t, index, bad)
		if err := configureChatDefaultAt(home, config); err == nil || readChatFixture(t, index) != bad {
			t.Errorf("accepted invalid profile %q", bad)
		}
	}
	if _, err := os.Lstat(filepath.Join(home, ".orca")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("invalid index unexpectedly fell back to local default")
	}
}

func TestChatDefaultRejectsLinks(t *testing.T) {
	for _, target := range []string{"preferences", "index", "parent", "profile", "config"} {
		t.Run(target, func(t *testing.T) {
			home, config := chatSandbox(t)
			other, _ := chatSandbox(t)
			outside := filepath.Join(other, "settings.json")
			writeChatFixture(t, outside, "{}")
			index := filepath.Join(config, "Orca", "orca-profile-index.json")
			switch target {
			case "preferences", "index":
				name := filepath.Join(home, ".orca", "settings.json")
				if target == "index" {
					name = index
				}
				must(t, os.MkdirAll(filepath.Dir(name), 0700))
				must(t, os.Link(outside, name))
			case "parent":
				must(t, linkDir(other, filepath.Join(home, ".orca")))
			case "config":
				must(t, linkDir(other, filepath.Join(config, "Orca")))
			case "profile":
				writeChatFixture(t, index, `{"activeProfileId":"active"}`)
				must(t, os.Mkdir(filepath.Join(config, "Orca", "profiles"), 0700))
				must(t, linkDir(other, filepath.Join(config, "Orca", "profiles", "active")))
			}
			if err := configureChatDefaultAt(home, config); err == nil || readChatFixture(t, outside) != "{}" {
				t.Fatal("followed unsafe link")
			}
		})
	}
}

func TestChatDefaultDoesNotClobberConcurrentChanges(t *testing.T) {
	for _, change := range []string{"created", "edited", "switched"} {
		t.Run(change, func(t *testing.T) {
			home, config := chatSandbox(t)
			path := filepath.Join(home, ".orca", "settings.json")
			if change != "created" {
				writeChatFixture(t, path, `{"key":"one"}`)
			}
			before, err := readChatFile(path)
			must(t, err)
			keep := `{"key":"two"}`
			if change == "switched" {
				writeChatFixture(t, filepath.Join(config, "Orca", "orca-profile-index.json"), `{"activeProfileId":"work"}`)
				keep = string(before.data)
			} else {
				writeChatFixture(t, path, keep)
			}
			err = saveChatPreference(home, []string{config}, path, before, []byte(`{"agents.openAs":"chat"}`))
			if !errors.Is(err, errChatChanged) || readChatFixture(t, path) != keep {
				t.Fatalf("concurrent change lost: %v", err)
			}
			items, err := os.ReadDir(filepath.Dir(path))
			must(t, err)
			if len(items) != 1 {
				t.Fatal("abandoned temporary settings")
			}
		})
	}
}
