package bridge

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"orcabox/internal/schema"
)

func TestLauncherWaitsForNativeRoute(t *testing.T) {
	_, s := catalogFixture(t)
	s.AllAgentSettings = true
	a := catalogAgents()["opencode"]
	agent := schema.Agent{ID: a.ID, Command: a.Command, Path: "agents/fixture", Entry: "run"}
	program := "#!/bin/sh\nif [ -n \"$ORCABOX_API_KEY\" ]; then echo authorized; fi\n"
	if runtime.GOOS == "windows" {
		agent.Entry = "run.cmd"
		program = "@echo off\r\nif defined ORCABOX_API_KEY echo authorized\r\n"
	}
	s.Agents = []schema.Agent{agent}
	path := filepath.Join(s.InstallDir, agent.Path, agent.Entry)
	must(t, os.MkdirAll(filepath.Dir(path), 0700))
	must(t, os.WriteFile(path, []byte(program), 0700))
	t.Setenv("ORCABOX_API_KEY", "parent-should-not-be-used")
	launch := func(active bool) {
		t.Helper()
		dir := filepath.Join(s.InstallDir, "bin")
		cmd := exec.Command(filepath.Join(dir, a.Command))
		if runtime.GOOS == "windows" {
			cmd = exec.Command("cmd.exe", "/d", "/c", a.Command+".cmd")
		}
		cmd.Dir = dir
		data, err := cmd.CombinedOutput()
		if active != (err == nil) || active != (strings.TrimSpace(string(data)) == "authorized") || !active && !strings.Contains(string(data), "refresh models") {
			t.Fatalf("invalid launcher status (expected ready %v, code %v)", active, err)
		}
	}
	const old = "fixture-first-credential"
	must(t, PrepareCredential(s, old))
	must(t, WriteLaunchers(s.InstallDir, s))
	launch(false)
	s.NativeConfig = InstallNativeConfig(s, old)
	launch(true)
	const next = "fixture-next-credential"
	s.Gateway = "https://second.invalid/another/v1"
	must(t, PrepareCredential(s, next))
	must(t, WriteLaunchers(s.InstallDir, s))
	launch(false)
	// Redirected personal configuration outside the profile must be preserved.
	t.Setenv("OPENCODE_CONFIG_DIR", t.TempDir())
	s.NativeConfig = InstallNativeConfig(s, next)
	if !slices.Contains(s.NativeConfig.Failed, a.Name) {
		t.Fatal("expected redirected path to be refused")
	}
	launch(false)
	must(t, WriteLaunchers(s.InstallDir, s))
	t.Setenv("OPENCODE_CONFIG_DIR", "")
	s.NativeConfig = InstallNativeConfig(s, next)
	if !slices.Contains(s.NativeConfig.Applied, a.Name) {
		t.Fatal("retry failed")
	}
	launch(true)
	DiscardCredential(s)
	launch(false)
}
