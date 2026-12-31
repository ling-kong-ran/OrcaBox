package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"orcabox/internal/schema"
)

type pluginHost struct {
	t                            *testing.T
	s                            *schema.State
	x                            schema.Extra
	inspect                      reply
	live                         *pluginRecord
	grantMismatch                bool
	installs, approved, disabled int
}

func pluginFixture(t *testing.T, execution string) *pluginHost {
	t.Helper()
	x := schema.Extra{ID: "plugin-team-test", Kind: "plugin", Source: "local", Target: "plugins/builtin/plugin-team-test", Name: "示例插件"}
	s := &schema.State{InstallDir: tempProfile(t)}
	s.Extensions = []schema.Extra{x}
	p := &pluginHost{t: t, s: s, x: x}
	writeChatFixture(t, filepath.Join(s.InstallDir, x.Target, pluginFile), `{"id":"team-test","manifestVersion":2,"name":"Team","version":"1.2.0","execution":"`+execution+`"}`)
	p.inspect.OK = true
	check := &p.inspect.Result
	check.Valid = true
	check.Plugin.PluginKey = "local.team-test"
	check.Plugin.Version = "1.2.0"
	check.Plugin.Grants.Execution = execution
	check.Plugin.NeedsApproval = execution != "data"
	check.ContentHash = strings.Repeat("a", 64)
	check.FileCount = 2
	return p
}
func (p *pluginHost) run(args ...string) (reply, error) {
	p.t.Helper()
	dir := filepath.Join(p.s.InstallDir, p.x.Target)
	current := p.inspect.Result
	result := reply{OK: true}
	result.Result.PluginKey = current.Plugin.PluginKey
	result.Result.Version = current.Plugin.Version
	result.Result.ContentHash = current.ContentHash
	token := "ap1-" + strings.Repeat("b", 32)
	switch {
	case slices.Equal(args, []string{"plugin", "inspect", dir}):
		return p.inspect, nil
	case slices.Equal(args, []string{"plugin", "list"}):
		result.Result.Plugins = []pluginRecord{}
		if p.live != nil {
			result.Result.Plugins = append(result.Result.Plugins, *p.live)
		}
	case slices.Equal(args, []string{"plugin", "disable", current.Plugin.PluginKey}):
		p.disabled++
	case slices.Equal(args, []string{"plugin", "install", dir}) || slices.Equal(args, []string{"plugin", "install", dir, "--approve", token}):
		p.installs++
		if len(args) == 3 && current.Plugin.NeedsApproval {
			var reject reply
			reject.Error.Code = "approval_required"
			a := &reject.Error.Data
			a.PluginKey = current.Plugin.PluginKey
			a.Version = current.Plugin.Version
			a.Action = "install"
			a.ContentIdentity = current.ContentHash
			a.ApprovalFingerprint = token
			a.Grants = current.Plugin.Grants
			if p.grantMismatch {
				a.Grants.Capabilities = []json.RawMessage{json.RawMessage(`{"kind":"new"}`)}
			}
			return reject, errors.New("review required")
		}
		if len(args) > 3 {
			p.approved++
		}
		p.live = &pluginRecord{PluginKey: current.Plugin.PluginKey, Status: "running", Version: current.Plugin.Version}
		p.live.Source.Kind, p.live.Source.Reference, p.live.Source.ContentHash = "local-path", dir, current.ContentHash
	default:
		p.t.Fatal("unexpected CLI operation", args)
	}
	return result, nil
}

func TestPluginConsentAndSource(t *testing.T) {
	p := pluginFixture(t, "trusted-worker")
	if warnings := syncPlugins(p.run, p.s, nil); len(warnings) != 0 || len(p.s.Plugins) != 1 {
		t.Fatal(warnings)
	}
	shown := p.s.Plugins[0]
	if shown.State != "approval" || len(shown.Access) == 0 || p.installs != 0 {
		t.Fatalf("ran code before approval: %+v", shown)
	}
	for _, key := range []string{"hash", "id", "version", "prompt", "permissions"} {
		wrong := shown
		switch key {
		case "hash":
			wrong.ContentHash = strings.Repeat("b", 64)
		case "id":
			wrong.ID = "plugin-other"
		case "version":
			wrong.Version = "0.1.0"
		case "prompt":
			wrong.Access = []string{"different"}
		case "permissions":
			wrong.Approval = "different"
		}
		if got := integratePlugin(p.run, p.s, p.x, &wrong); got.State != "approval" || p.installs != 0 {
			t.Fatal("stale consent", key, got)
		}
	}
	p.grantMismatch = true
	if got := integratePlugin(p.run, p.s, p.x, &shown); got.State != "approval" || p.approved != 0 {
		t.Fatal("accepted changed grants", got)
	}
	p.grantMismatch = false
	ready := integratePlugin(p.run, p.s, p.x, &shown)
	if ready.State != "installed" || p.approved != 1 {
		t.Fatal("approved plugin not installed", ready)
	}
	p.s.Plugins[0] = ready
	if got := integratePlugin(p.run, p.s, p.x, nil); got.State != "installed" || p.approved != 1 {
		t.Fatal("repeated grant", got)
	}
	empty := &schema.State{InstallDir: p.s.InstallDir}
	if warnings := syncPlugins(p.run, empty, p.s); len(warnings) != 0 || p.disabled != 1 {
		t.Fatal("did not disable previous plugin", warnings)
	}
	p.live.Source.Reference = t.TempDir()
	if warnings := syncPlugins(p.run, empty, p.s); len(warnings) != 1 || p.disabled != 1 {
		t.Fatal("changed user's own plugin", warnings)
	}
	if got := integratePlugin(p.run, p.s, p.x, &shown); got.State != "kept" || p.approved != 1 {
		t.Fatal("overwrote another source", got)
	}
}
func TestPluginStaticAndDisabled(t *testing.T) {
	p := pluginFixture(t, "data")
	if got := integratePlugin(p.run, p.s, p.x, nil); got.State != "installed" || p.installs != 1 || p.approved != 0 {
		t.Fatal(got)
	}
	p.live.Status = "disabled"
	if got := integratePlugin(p.run, p.s, p.x, nil); got.State != "kept" || p.installs != 1 {
		t.Fatal(got)
	}
	p.inspect.Result.Plugin.PluginKey = "local.different"
	if got := integratePlugin(p.run, p.s, p.x, nil); got.State != "failed" || p.installs != 1 {
		t.Fatal(got)
	}
}

// Only "inspect" is forwarded to the real CLI. No plugin is installed,
// enabled, approved, or disabled on the development machine.
func TestInspectLocalPlugin(t *testing.T) {
	exe, src := os.Getenv("ORCABOX_TEST_ORCA"), os.Getenv("ORCABOX_TEST_PLUGIN")
	if exe == "" || src == "" {
		t.Skip("pass a local plugin folder and Orca CLI")
	}
	if !filepath.IsAbs(exe) || !filepath.IsAbs(src) {
		t.Fatal("use absolute paths")
	}
	tempProfile(t)
	s := &schema.State{InstallDir: filepath.Dir(src)}
	run := teamPluginCLI(context.Background(), exe, s)
	r, err := run("plugin", "inspect", src)
	must(t, err)
	key := r.Result.Plugin.PluginKey
	id := strings.TrimPrefix(key, "local.")
	if !r.OK || !r.Result.Valid || key == id || r.Result.FileCount < 1 || len(r.Result.ContentHash) != 64 {
		t.Fatal("invalid inspection response")
	}
	x := schema.Extra{Kind: "plugin", Source: "local", Name: "example", ID: "plugin-" + id, Target: filepath.Base(src)}
	status := integratePlugin(func(args ...string) (reply, error) {
		if !slices.Equal(args, []string{"plugin", "inspect", src}) {
			t.Fatalf("unexpected access %v", args)
		}
		return r, nil
	}, s, x, nil)
	if status.State != "approval" || len(status.Access) == 0 || status.Key != key {
		t.Fatal(status)
	}
}
