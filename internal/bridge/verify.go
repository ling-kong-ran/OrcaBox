package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"orcabox/internal/schema"
)

const maxOutput = 1 << 20

// Do not put arbitrary CLI output (which may include credentials or very
// large diagnostics) in progress events or installation records.
type limitedOutput struct{ b bytes.Buffer }

func (o *limitedOutput) Write(p []byte) (int, error) {
	n := min(len(p), maxOutput-o.b.Len())
	o.b.Write(p[:n])
	return len(p), nil
}
func (o *limitedOutput) Bytes() []byte { return o.b.Bytes() }

// Start with no inherited shell settings or credentials. Callers add only
// the profile locations and PATH entries required by their operation.
func localCommand(ctx context.Context, exe string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Env = []string{"CI=1", "NO_COLOR=1", "DISABLE_AUTOUPDATER=1", "DO_NOT_TRACK=1"}
	for _, name := range []string{"SystemRoot", "WINDIR", "ComSpec", "PATHEXT", "LANG", "LC_ALL"} {
		if value := os.Getenv(name); value != "" {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	cmd.WaitDelay = time.Second
	HideWindow(cmd)
	return cmd
}

func systemPaths() []string {
	if windir := os.Getenv("SystemRoot"); windir != "" {
		return []string{filepath.Join(windir, "System32"), windir}
	}
	return []string{"/usr/bin", "/bin"}
}

func probeCmd(ctx context.Context, s *schema.State, scratch string, c command) *exec.Cmd {
	cmd := localCommand(ctx, c.path, c.args...)
	// Keep startup caches and implicit settings temporary for probes.
	cmd.Dir = scratch
	for _, name := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "TEMP", "TMP", "TMPDIR"} {
		cmd.Env = append(cmd.Env, name+"="+scratch)
	}
	paths := []string{}
	for _, rt := range s.Runtimes {
		paths = append(paths, filepath.Dir(filepath.Join(s.InstallDir, filepath.FromSlash(rt.Path), filepath.FromSlash(rt.Entry))))
	}
	paths = append(paths, systemPaths()...)
	cmd.Env = append(cmd.Env, "PATH="+strings.Join(paths, string(os.PathListSeparator)))
	return cmd
}

func verifyAgent(parent context.Context, s *schema.State, scratch string, a schema.Agent) bool {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	c := resolve(s, a.Path, a.Entry, a.Runtime, []string{"--version"})
	cmd := probeCmd(ctx, s, scratch, c)
	var out limitedOutput
	cmd.Stdout = &out
	cmd.Stderr = &out
	return cmd.Run() == nil && strings.TrimSpace(string(out.Bytes())) != ""
}

type handshake struct {
	line []byte
	got  chan bool
}

func (h *handshake) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		before, after, found := bytes.Cut(p, []byte("\n"))
		if len(h.line)+len(before) > maxOutput {
			return 0, io.ErrShortBuffer
		}
		h.line = append(h.line, before...)
		if !found {
			break
		}
		var response struct {
			JSONRPC string
			ID      int
			Result  struct{ ProtocolVersion string }
		}
		if json.Unmarshal(h.line, &response) == nil && response.JSONRPC == "2.0" && response.ID == 1 {
			select {
			case h.got <- response.Result.ProtocolVersion != "":
			default:
			}
		}
		h.line = h.line[:0]
		p = after
	}
	return n, nil
}

func verifyServer(parent context.Context, s *schema.State, scratch string, e schema.Extra) bool {
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	defer cancel()
	spec := server(s, e)
	cmd := probeCmd(ctx, s, scratch, command{spec.Command, spec.Args})
	h := &handshake{got: make(chan bool, 1)}
	cmd.Stdout = h
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return false
	}
	if err = cmd.Start(); err != nil {
		stdin.Close()
		return false
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	defer func() { stdin.Close(); cancel(); <-done }()
	if _, err = io.WriteString(stdin, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"OrcaBox","version":"1.0.0"}}}`+"\n"); err != nil {
		return false
	}
	select {
	case ok := <-h.got:
		return ok
	case <-done:
		select {
		case ok := <-h.got:
			return ok
		default:
			return false
		}
	case <-ctx.Done():
		return false
	}
}

// Verify never contacts HTTP servers. Only local, installed executables are
// probed; agent authentication and interactive setup remain under user control.
func Verify(ctx context.Context, s *schema.State, report func(string)) []string {
	scratch, err := os.MkdirTemp("", "orcabox-check-")
	if err != nil {
		return []string{"无法创建临时目录，已跳过本机检查"}
	}
	defer os.RemoveAll(scratch)
	if report == nil {
		report = func(string) {}
	}
	var warnings []string
	for _, a := range s.ServiceAgents() {
		if ctx.Err() != nil {
			break
		}
		report("检查 " + a.Name)
		if !verifyAgent(ctx, s, scratch, a) {
			warnings = append(warnings, fmt.Sprintf("%s 版本检查未通过，请在 Orca 中确认能否启动", a.Name))
		}
	}
	for _, m := range s.MCPs {
		if ctx.Err() != nil {
			break
		}
		if m.Source == "http" {
			continue
		}
		report("检查 " + m.Name)
		if !verifyServer(ctx, s, scratch, m) {
			warnings = append(warnings, fmt.Sprintf("%s 未完成连接测试，请检查本机服务配置", m.Name))
		}
	}
	if ctx.Err() != nil {
		warnings = append(warnings, "部分启动检查未完成，请在工作台中确认")
	}
	return warnings
}
