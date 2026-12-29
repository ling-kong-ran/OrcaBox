package installer

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"orcabox/internal/schema"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func content(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	must(t, err)
	return string(b)
}
func put(t *testing.T, name, value string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(name), 0700))
	must(t, os.WriteFile(name, []byte(value), 0600))
}
func digest(data string) string {
	sum := sha256.Sum256([]byte(data))
	return hex.EncodeToString(sum[:])
}

type sample struct {
	m     schema.Manifest
	files map[string]string
}

func fixture(kind, v string) sample {
	f := sample{schema.Manifest{SchemaVersion: schema.SchemaVersion, PackType: kind, TargetOS: runtime.GOOS, TargetArch: runtime.GOARCH, CreatedAt: time.Now().UTC(), Files: map[string]string{}}, map[string]string{}}
	m := &f.m
	if kind != "update-ext" {
		m.Orca = &schema.Payload{Path: "orca/Orca-setup.exe", Version: v}
		f.files[m.Orca.Path] = "fixture, never execute " + v
		m.Orca.SHA256 = digest(f.files[m.Orca.Path])
		m.Runtimes = map[string]schema.Payload{"node": {Version: "24", Path: "runtimes/node", Entry: "node.exe"}}
		f.files["runtimes/node/node.exe"] = "inert node fixture"
		m.Agents = []schema.Agent{{ID: "codex", Name: "Codex", Command: "codex", Version: v, Carrier: "npm_bundle", Path: "agents/codex", Entry: "src/cli.js", Runtime: "node"}}
		f.files["agents/codex/src/cli.js"] = "agent " + v
	}
	if kind != "update-agents" {
		m.Skills = []schema.Extra{{ID: "writing", Name: "写作", Kind: "skill", Source: "local", Target: "skills/writing"}}
		f.files["skills/writing/SKILL.md"] = "skills " + v
		m.MCPs = []schema.Extra{{ID: "docs", Name: "文档", Kind: "mcp", Source: "http", Target: "https://wiki.test/mcp"}, {ID: "tools", Name: "工具", Kind: "mcp", Source: "npm", Target: "mcps/tools", Entry: "main.js", Runtime: "node", Args: []string{"--stdio"}}}
		f.files["mcps/tools/main.js"] = "tools " + v
	}
	for name, data := range f.files {
		m.Files[name] = digest(data)
	}
	return f
}

func (f sample) archive(t *testing.T, other ...*zip.FileHeader) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "离线包.zip")
	file, err := os.Create(name)
	must(t, err)
	z := zip.NewWriter(file)
	w, err := z.Create("manifest.json")
	must(t, err)
	must(t, json.NewEncoder(w).Encode(f.m))
	for name, body := range f.files {
		w, err := z.Create(name)
		must(t, err)
		_, err = w.Write([]byte(body))
		must(t, err)
	}
	for _, h := range other {
		w, err := z.CreateHeader(h)
		must(t, err)
		_, err = w.Write([]byte("x"))
		must(t, err)
	}
	must(t, z.Close())
	must(t, file.Close())
	return name
}

func localSkill(t *testing.T, id, value string) schema.Extra {
	t.Helper()
	dir := t.TempDir()
	put(t, filepath.Join(dir, "SKILL.md"), value)
	return schema.Extra{ID: id, Name: id, Kind: "skill", Source: "local", Target: dir}
}

func TestSkipSetupStillVerifiesPackage(t *testing.T) {
	for _, damaged := range []bool{false, true} {
		f := fixture("update-agents", "1.4.324")
		setup := f.m.Orca.Path
		if damaged {
			f.files[setup] += "changed"
		}
		b, err := openBundle(f.archive(t))
		must(t, err)
		defer b.Close()
		if b.stagingSize(false)-b.stagingSize(true) != uint64(len(f.files[setup])) {
			t.Fatal("unused setup counted in required staging space")
		}
		stage := t.TempDir()
		err = b.extract(context.Background(), stage, true, reporter(nil))
		if _, statErr := os.Lstat(filepath.Join(stage, setup)); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("setup was materialized: %v", statErr)
		}
		if damaged {
			if err == nil || !strings.Contains(err.Error(), setup) {
				t.Fatalf("unused damaged setup escaped verification: %v", err)
			}
			continue
		}
		must(t, err)
		for name, want := range f.files {
			if name != setup && content(t, filepath.Join(stage, name)) != want {
				t.Fatalf("unexpected staged agent file %s", name)
			}
		}
	}
}

func TestIsolatedInstallUpdateAndMultiStepRollback(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	config := filepath.Join(root, "private")
	for _, name := range []string{"HOME", "USERPROFILE", "LOCALAPPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(name, config)
	}
	dir := filepath.Join(root, "中文 目录")
	old, err := Detect(dir)
	if err != nil || old != nil {
		t.Fatalf("unexpected initial state %+v %v", old, err)
	}
	first := fixture("full", "1").archive(t)
	m, err := Inspect(first)
	must(t, err)
	if len(m.Agents) != 1 || m.Agents[0].Version != "1" {
		t.Fatal("inspect lost data")
	}
	const secret = "private-key-not-in-install-or-logs"
	req := schema.InstallRequest{Isolated: true, ZipPath: first, InstallDir: dir, APIKey: secret, Gateway: "https://gateway.test/v1", Builtins: []schema.Extra{localSkill(t, "team", "shared")}, Extras: []schema.Extra{localSkill(t, "mine", "personal"), {ID: "mine-http", Name: "个人服务", Kind: "mcp", Source: "http", Target: "https://personal.test/mcp"}}}
	last := -1
	must(t, Install(ctx, req, func(i int, msg, line string) {
		if i < last || strings.Contains(msg+line, secret) {
			t.Errorf("bad progress at %d", i)
		}
		last = i
	}))
	if last != 99 {
		t.Fatal("missing completion event")
	}
	check := func(agent, skill string, canRollback bool) {
		t.Helper()
		s, err := Detect(dir)
		must(t, err)
		if s == nil || s.Orca.Version != agent || s.Agents[0].Version != agent || s.Gateway != req.Gateway || s.CanRollback != canRollback || !s.Isolated || len(s.Skills) != 3 || len(s.MCPs) != 3 || len(s.Files) != 0 {
			t.Fatalf("incorrect installed state %+v", s)
		}
		for name, want := range map[string]string{
			"skills/builtin/writing/SKILL.md": "skills " + skill,
			"skills/builtin/team/SKILL.md":    "shared",
			"skills/user/mine/SKILL.md":       "personal edit",
			"mcps/builtin/tools/main.js":      "tools " + skill,
			"agents/codex/src/cli.js":         "agent " + agent,
			"orca/Orca-setup.exe":             "fixture, never execute " + agent,
		} {
			if got := content(t, filepath.Join(dir, name)); got != want {
				t.Errorf("%s = %q, want %q", name, got, want)
			}
		}
		var plug struct {
			Contributes struct {
				MCPServers []struct {
					Name, Command, URL string
					Args               []string
				}
			}
		}
		must(t, json.Unmarshal([]byte(content(t, filepath.Join(dir, "orca-mcp-plugin", "orca-plugin.json"))), &plug))
		ts := plug.Contributes.MCPServers
		if len(ts) != 3 || ts[1].Command != filepath.Join(dir, "runtimes", "node", "node.exe") || ts[1].Args[0] != filepath.Join(dir, "mcps", "builtin", "tools", "main.js") || ts[1].Args[1] != "--stdio" || ts[2].URL != "https://personal.test/mcp" {
			t.Fatalf("incorrect plugin: %+v", ts)
		}
		cmd := "codex"
		if runtime.GOOS == "windows" {
			cmd += ".cmd"
		}
		wrapper := content(t, filepath.Join(dir, "bin", cmd))
		if !strings.Contains(wrapper, "cli.js") || !strings.Contains(wrapper, req.Gateway) {
			t.Fatal("incomplete launcher")
		}
	}
	put(t, filepath.Join(dir, "skills/user/mine/SKILL.md"), "personal edit")
	check("1", "1", false)
	if err := Launch(dir); err == nil {
		t.Fatal("must not launch isolated state")
	}
	if err := Rollback(ctx, dir, true, nil); err == nil {
		t.Fatal("no backup before update")
	}
	delta := fixture("update-ext", "2")
	delta.m.Skills = append(delta.m.Skills, schema.Extra{ID: "mine", Name: "同名", Kind: "skill", Source: "local", Target: "skills/mine", User: true})
	delta.files["skills/mine/SKILL.md"] = "do not overwrite"
	delta.m.Files["skills/mine/SKILL.md"] = digest("do not overwrite")
	delta.m.MCPs = append(delta.m.MCPs, schema.Extra{ID: "mine-http", Name: "同名服务", Kind: "mcp", Source: "http", Target: "https://other.test/mcp"})
	upd := schema.InstallRequest{Isolated: true, InstallDir: dir, ZipPath: delta.archive(t), Extras: req.Extras}
	must(t, Install(ctx, upd, nil))
	check("1", "2", true)
	upd.ZipPath = fixture("update-agents", "3").archive(t)
	must(t, Install(ctx, upd, nil))
	check("3", "2", true)
	if err := Rollback(ctx, dir, false, nil); err == nil {
		t.Fatal("isolated state accepted a real rollback")
	}
	must(t, Rollback(ctx, dir, true, nil))
	check("1", "2", true)
	must(t, Rollback(ctx, dir, true, nil))
	check("1", "1", false)
	if _, err = os.Stat(config); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("isolated install modified user profile")
	}
	must(t, filepath.WalkDir(dir, func(name string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if isStage(d.Name()) || d.Name() == journalName {
			t.Errorf("leaked staging area %q", name)
		}
		if d.Type().IsRegular() && strings.Contains(content(t, name), secret) {
			t.Errorf("secret leaked to %q", name)
		}
		return nil
	}))
}

func TestHTTPOnlyUpdateAndFailedRequests(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "install")
	only := fixture("update-ext", "2")
	only.m.MCPs = only.m.MCPs[:1]
	only.m.MCPs[0].Target = "https://new.test/mcp"
	only.m.Skills, only.m.Files, only.files = nil, nil, nil
	zipPath := only.archive(t)
	req := schema.InstallRequest{Isolated: true, InstallDir: dir, ZipPath: zipPath}
	if err := Install(ctx, req, nil); err == nil {
		t.Fatal("update must require a base")
	}
	req.ZipPath = fixture("full", "1").archive(t)
	must(t, Install(ctx, req, nil))
	req.ZipPath = zipPath
	must(t, Install(ctx, req, nil))
	s, err := Detect(dir)
	must(t, err)
	if s.MCPs[0].Target != "https://new.test/mcp" {
		t.Fatal("HTTP endpoint was not updated")
	}
	original := content(t, filepath.Join(dir, stateName))
	bad := fixture("full", "3")
	bad.files["agents/codex/src/cli.js"] = "tampered"
	req.ZipPath = bad.archive(t)
	if err = Install(ctx, req, nil); err == nil || !strings.Contains(err.Error(), "校验失败") {
		t.Fatalf("expected checksum error, got %v", err)
	}
	req.ZipPath = fixture("full", "4").archive(t)
	canceled, cancel := context.WithCancel(ctx)
	defer cancel()
	err = Install(canceled, req, func(i int, _, _ string) {
		if i >= 6 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation lost: %v", err)
	}
	req.Isolated = false
	if err = Install(ctx, req, nil); err == nil {
		t.Fatal("cannot upgrade non-executing install into production")
	}
	if got := content(t, filepath.Join(dir, stateName)); got != original {
		t.Fatal("a failed request changed active state")
	}
	if got := content(t, filepath.Join(dir, "agents/codex/src/cli.js")); got != "agent 1" {
		t.Fatal("a failed request changed an agent")
	}
}

func TestRejectsUnmanagedDestinationAndConcurrentInstall(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "notes")
	put(t, data, "do not overwrite")
	req := schema.InstallRequest{Isolated: true, InstallDir: dir, ZipPath: fixture("full", "1").archive(t)}
	if err := Install(context.Background(), req, nil); err == nil {
		t.Fatal("accepted user's existing folder")
	}
	if content(t, data) != "do not overwrite" {
		t.Fatal("changed existing file")
	}
	if _, err := os.Stat(filepath.Join(dir, lockName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("lock file leaked into an unrelated folder")
	}
	dir = t.TempDir()
	lock, err := acquire(dir)
	must(t, err)
	defer lock.Close()
	if other, err := acquire(dir); err == nil {
		other.Close()
		t.Fatal("overlapping lock succeeded")
	}
}
