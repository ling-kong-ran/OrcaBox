package installer

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"orcabox/internal/schema"
)

// Verify the complete inventory with both shared and independent runtimes.
func multiRuntimeBundle(kind, version string) sample {
	f := scopedBundle(kind, version, "claude-code", "codex", "pi")
	putFile := func(path, text string) {
		f.files[path] = text
		f.m.Files[path] = digest(text)
	}
	a := &f.m.Agents[1]
	delete(f.files, a.Path+"/"+a.Entry)
	delete(f.m.Files, a.Path+"/"+a.Entry)
	a.Runtime, a.Entry = "python", "main.py"
	putFile(a.Path+"/"+a.Entry, "inert codex "+version)
	putFile(a.Path+"/lib/nested/data", "inert payload "+version)
	f.m.Runtimes["python"] = schema.Payload{Path: "runtimes/python", Entry: "bin/python", Version: version}
	putFile("runtimes/python/bin/python", "inert python "+version)
	putFile("runtimes/node/node.exe", "inert node "+version)
	return f
}

func checkAgentInventory(t *testing.T, dir string, inventory, scope []string) *schema.State {
	t.Helper()
	s, err := Detect(dir)
	must(t, err)
	if s == nil || !s.Isolated || s.ServiceAgentIDs == nil || !slices.Equal(agentIDs(s.Agents), inventory) ||
		!slices.Equal(s.ServiceAgentIDs, scope) || !slices.Equal(agentIDs(s.ServiceAgents()), scope) {
		t.Fatalf("expected installed IDs %v and service scope %v", inventory, scope)
	}
	for _, folder := range []string{"agents", "bin"} {
		got, err := os.ReadDir(filepath.Join(dir, folder))
		must(t, err)
		var names, want []string
		for _, item := range got {
			names = append(names, item.Name())
		}
		for _, id := range inventory {
			if folder == "bin" {
				if id == "claude-code" {
					id = "claude"
				}
				id = filepath.Base(agentScript(dir, id))
			}
			want = append(want, id)
		}
		slices.Sort(want)
		if !slices.Equal(names, want) {
			t.Fatalf("%s contains %v, want %v", folder, names, want)
		}
	}
	return s
}

func TestInstallAllAgentsAndRuntimesInArchive(t *testing.T) {
	isolatedServiceProfile(t)
	f := multiRuntimeBundle("full", "1")
	dir := t.TempDir()
	req := schema.InstallRequest{Isolated: true, InstallDir: dir, ZipPath: f.archive(t)}
	must(t, Install(context.Background(), req, nil))
	all := agentIDs(f.m.Agents)
	s := checkAgentInventory(t, dir, all, all)
	if len(s.Skills) != 1 || len(s.MCPs) != 2 || s.Orca == nil || len(s.Runtimes) != 2 ||
		content(t, filepath.Join(dir, "runtimes/node/node.exe")) != "inert node 1" ||
		content(t, filepath.Join(dir, "runtimes/python/bin/python")) != "inert python 1" ||
		content(t, filepath.Join(dir, "mcps/builtin/tools/main.js")) != "tools 1" {
		t.Fatal("incomplete archive installation")
	}
	for _, a := range s.Agents {
		if content(t, filepath.Join(dir, a.Path, a.Entry)) != "inert "+a.ID+" 1" {
			t.Fatal("wrong agent payload", a.ID)
		}
	}
	before := content(t, filepath.Join(dir, stateName))
	for _, name := range []string{"agents/codex/lib/nested/data", "runtimes/python/bin/python"} {
		update := multiRuntimeBundle("update-agents", "2")
		update.files[name] = "modified but structurally valid"
		req.ZipPath = update.archive(t)
		if err := Install(context.Background(), req, nil); err == nil || !strings.Contains(err.Error(), name) {
			t.Fatal("tampered file passed the content check", name, err)
		}
		if content(t, filepath.Join(dir, stateName)) != before || content(t, filepath.Join(dir, "agents/pi/src/cli.js")) != "inert pi 1" {
			t.Fatal("failed verification affected the existing installation")
		}
	}
}

func TestSingleAgentArchivePreservesOtherAgentsAndRollback(t *testing.T) {
	isolatedServiceProfile(t)
	ctx, dir := context.Background(), t.TempDir()
	initial, changed := []string{"claude-code", "codex", "pi"}, []string{"pi"}
	req := schema.InstallRequest{Isolated: true, InstallDir: dir, Gateway: "https://old.invalid/v1", ZipPath: multiRuntimeBundle("full", "1").archive(t)}
	must(t, Install(ctx, req, nil))
	checkAgentInventory(t, dir, initial, initial)
	preserved := make(map[string]os.FileInfo)
	for _, path := range []string{agentScript(dir, "codex"), agentScript(dir, "claude"), filepath.Join(dir, "agents/codex/main.py"), filepath.Join(dir, "runtimes/python/bin/python")} {
		info, err := os.Stat(path)
		must(t, err)
		preserved[path] = info
	}
	update := scopedBundle("update-agents", "2", changed...)
	update.files["runtimes/node/node.exe"] = "inert node 2"
	update.m.Files["runtimes/node/node.exe"] = digest("inert node 2")
	req.Gateway = "https://new.invalid/v1"
	req.ZipPath = update.archive(t)
	must(t, Install(ctx, req, nil))
	updated := checkAgentInventory(t, dir, initial, changed)
	if updated.Agents[0].Version != "1" || updated.Agents[1].Version != "1" || updated.Agents[2].Version != "2" ||
		updated.Runtimes["python"].Version != "1" || content(t, filepath.Join(dir, "runtimes/node/node.exe")) != "inert node 2" ||
		!strings.Contains(content(t, agentScript(dir, "pi")), "new.invalid") || !strings.Contains(content(t, agentScript(dir, "codex")), "old.invalid") {
		t.Fatal("update changed an agent outside the ZIP or skipped a required dependency")
	}
	req.ZipPath, req.Gateway = scopedBundle("update-ext", "3").archive(t), ""
	must(t, Install(ctx, req, nil))
	checkAgentInventory(t, dir, initial, changed)
	must(t, Rollback(ctx, dir, true, nil))
	checkAgentInventory(t, dir, initial, changed)
	must(t, Rollback(ctx, dir, true, nil))
	checkAgentInventory(t, dir, initial, initial)
	for path, before := range preserved {
		after, err := os.Stat(path)
		must(t, err)
		if !os.SameFile(before, after) {
			t.Fatal("file outside the ZIP was replaced", filepath.Base(path))
		}
	}
}

func TestArchiveKeepsRuntimeForLocalMCP(t *testing.T) {
	isolatedServiceProfile(t)
	src := t.TempDir()
	put(t, filepath.Join(src, "main.py"), "inert local extension")
	item := schema.Extra{Kind: "mcp", Name: "Local", ID: "local", Source: "local", Target: src}
	f := multiRuntimeBundle("full", "1")
	archive := f.archive(t)
	all := agentIDs(f.m.Agents)
	for _, team := range []bool{true, false} {
		req := schema.InstallRequest{Isolated: true, InstallDir: t.TempDir(), ZipPath: archive}
		if team {
			req.Builtins = []schema.Extra{item}
		} else {
			item.Entry, item.Runtime = "main.py", "python"
			req.Extras = []schema.Extra{item}
		}
		must(t, Install(context.Background(), req, nil))
		state := checkAgentInventory(t, req.InstallDir, all, all)
		if _, ok := state.Runtimes["python"]; !ok || !slices.ContainsFunc(state.MCPs, func(x schema.Extra) bool { return x.ID == item.ID && x.Runtime == "python" && x.User != team }) {
			t.Fatal("local extension lost its own interpreter")
		}
	}
}
