package bridge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const offlineHelp = `orca skills install [--all] [--json] [--dry-run]
Reads the bundled skill registry locally and needs no
network, Node, Git or npx.`

const skillsInstalled = `{"executed":true,"scope":"global","plan":{"homeDirectory":"private-home","skills":[{"name":"first"},{"name":"second"},{"name":"private-skill"}]},
"summary":{"ok":true,"leftAloneCount":0,"skills":[{"name":"second","text":"Installed"},
{"name":"first","text":"No change","leftAlone":[]},{"name":"private-skill","text":"Linked"}]}}`

// No real Orca launcher or user PATH is used by these tests.
func mockOrca(t *testing.T) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "已有工作台", "resources", "bin", orcaCommandName())
	must(t, os.MkdirAll(filepath.Dir(exe), 0700))
	must(t, os.WriteFile(exe, []byte("test fixture"), 0600))
	return exe
}

func TestOrcaToolsOfflineInstall(t *testing.T) {
	home := tempProfile(t)
	s := sample(t)
	exe := mockOrca(t)
	for _, name := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "ARBITRARY_TOKEN", "ORCA_PAIRING_CODE", "ORCA_ENVIRONMENT", "ORCA_CLI_COMMAND", "ORCA_CLI_CWD", "NODE_OPTIONS"} {
		t.Setenv(name, "private-token")
	}
	var paths, commands, messages []string
	addPath := func(dir string) error {
		paths = append(paths, dir)
		return nil
	}
	progress := func(percent int, message, log string) {
		messages = append(messages, fmt.Sprint(percent, message, log))
	}
	run := func(cmd *exec.Cmd) error {
		if cmd.Path != exe || cmd.Dir != s.InstallDir || cmd.Cancel == nil || cmd.WaitDelay <= 0 {
			t.Fatal("expected the verified local launcher with a cancellable command")
		}
		if !slices.Contains(cmd.Env, "HOME="+home) || !slices.Contains(cmd.Env, "NPM_CONFIG_OFFLINE=true") {
			t.Fatal("missing local installation environment")
		}
		env := strings.Join(cmd.Env, "\n")
		if strings.Contains(env, "private-token") || strings.Contains(env, s.Gateway) || strings.Contains(env, "runtimes") {
			t.Fatal("leaked remote, credential or runtime environment")
		}
		command := strings.Join(cmd.Args[1:], " ")
		commands = append(commands, command)
		switch command {
		case "skills install --help":
			_, err := io.WriteString(cmd.Stdout, offlineHelp)
			return err
		case "skills install --all --json":
			_, err := io.WriteString(cmd.Stdout, skillsInstalled)
			return err
		default:
			t.Fatalf("unexpected CLI arguments %q", command)
			return nil
		}
	}
	warnings := installOrcaTools(context.Background(), exe, s, progress, addPath, run)
	if len(warnings) > 0 || !slices.Equal(commands, []string{"skills install --help", "skills install --all --json"}) {
		t.Fatalf("unexpected commands or warnings %v, %v", commands, warnings)
	}
	if !slices.Equal(paths, []string{filepath.Dir(exe)}) {
		t.Fatal("should register the original, possibly reused Orca installation")
	}
	log := strings.Join(messages, "\n")
	for _, text := range []string{"Orca CLI", "3 项"} {
		if !strings.Contains(log, text) {
			t.Errorf("missing progress message %q", text)
		}
	}
	if strings.Contains(log, "private") || strings.Contains(log, exe) || strings.Contains(log, home) {
		t.Fatal("CLI payload exposed in progress")
	}
}

func TestOrcaToolsWarningsAndLegacyCLI(t *testing.T) {
	tempProfile(t)
	s := sample(t)
	exe := mockOrca(t)
	privateErr := errors.New("private error")
	for _, tc := range []struct {
		name, help, reply, warning string
		err, pathErr               error
	}{
		{"legacy", "skills install --all --json --dry-run via npx", "", "离线", nil, nil},
		{"offline but external npx", "skills install --all --json --dry-run reads bundled skill registry locally, needs no network but requires npx", "", "离线", nil, nil},
		{"help failed", offlineHelp, "", "离线", privateErr, nil},
		{"skipped local edits", offlineHelp, strings.Replace(skillsInstalled, "Count\":0", "Count\":1", 1), "保留", nil, nil},
		{"unknown skill", offlineHelp, strings.Replace(skillsInstalled, "first", "missing", 1), "完整", nil, nil},
		{"duplicate skill", offlineHelp, strings.Replace(skillsInstalled, "second", "first", 1), "完整", nil, nil},
		{"missing install plan", offlineHelp, strings.Replace(skillsInstalled, "plan", "ignored", 1), "完整", nil, nil},
		{"left alone flag", offlineHelp, strings.Replace(skillsInstalled, `"text":"Installed"`, `"text":"Installed","leftAlone":[{"reason":"private"}]`, 1), "保留", nil, nil},
		{"dry run only", offlineHelp, strings.Replace(skillsInstalled, "executed\":true", "executed\":false", 1), "未能确认", nil, nil},
		{"malformed", offlineHelp, "private-output", "未能确认", nil, nil},
		{"command failed", offlineHelp, skillsInstalled, "未能确认", privateErr, nil},
		{"failed path still installs skills", offlineHelp, skillsInstalled, "命令路径", nil, privateErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs []string
			var ranInstall bool
			progress := func(_ int, message, log string) { logs = append(logs, message, log) }
			run := func(cmd *exec.Cmd) error {
				switch strings.Join(cmd.Args[1:], " ") {
				case "skills install --help":
					io.WriteString(cmd.Stdout, tc.help)
					if tc.reply == "" {
						return tc.err
					}
					return nil
				case "skills install --all --json":
					ranInstall = true
					io.WriteString(cmd.Stdout, tc.reply)
					return tc.err
				default:
					t.Fatal("must not run npx, use --force or retry with other commands")
					return nil
				}
			}
			w := installOrcaTools(context.Background(), exe, s, progress, func(string) error { return tc.pathErr }, run)
			if ranInstall != (tc.reply != "") {
				t.Fatal("unexpected install decision")
			}
			if len(w) != 1 || !strings.Contains(w[0], tc.warning) || !slices.Contains(logs, w[0]) {
				t.Fatalf("expected a visible %q warning, got %v", tc.warning, w)
			}
			if strings.Contains(strings.Join(logs, "\n"), "private") {
				t.Fatal("private details leaked to progress")
			}
		})
	}
}

func TestOrcaToolsIsolationAndCancellation(t *testing.T) {
	s := sample(t)
	exe := mockOrca(t)
	s.Isolated = true
	if w := InstallOrcaTools(context.Background(), exe, s, nil); len(w) != 0 {
		t.Fatal(w)
	}
	s.Isolated = false
	noPath := func(string) error { t.Fatal("unexpected PATH change"); return nil }
	noRun := func(*exec.Cmd) error { t.Fatal("unexpected command"); return nil }
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if len(installOrcaTools(ctx, exe, s, nil, noPath, noRun)) == 0 {
		t.Fatal("cancelled installation should have a warning")
	}
	for _, bad := range []string{"orca", filepath.Join(t.TempDir(), orcaCommandName())} {
		if len(installOrcaTools(context.Background(), bad, s, nil, noPath, noRun)) == 0 {
			t.Fatal("invalid executable should have a warning")
		}
	}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	n := 0
	run := func(cmd *exec.Cmd) error {
		n++
		cancel()
		_, err := io.WriteString(cmd.Stdout, offlineHelp)
		return err
	}
	if len(installOrcaTools(ctx, exe, s, nil, func(string) error { return nil }, run)) == 0 || n != 1 {
		t.Fatal("cancellation between probe and install must prevent the write")
	}
}
