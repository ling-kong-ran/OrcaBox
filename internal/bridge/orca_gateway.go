package bridge

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"orcabox/internal/schema"
	"orcabox/recipes"
)

// OrcaPeer opens a local socket only after verifying the peer's process,
// executable and user. Never use a TCP, paired or remote runtime for secrets.
type OrcaPeer func(context.Context, string, string, int, string) (net.Conn, error)

var (
	errOrcaNotReady = errors.New("本机 Orca 尚未准备好")
	errOrcaSettings = errors.New("未能确认本机 Orca 的智能体启动设置")
)

// Only the embedded catalog can map a package id to a target in Orca.
// In particular, a ZIP cannot choose an environment key, RPC or target path.
func orcaAgentIDs(agents []schema.Agent) []string {
	var catalog []struct{ ID, Command, OrcaID string }
	if json.Unmarshal(recipes.Agents, &catalog) != nil {
		return nil
	}
	var ids []string
	seen := make(map[string]bool)
	for _, a := range agents {
		for _, r := range catalog {
			if r.ID != a.ID || r.Command != a.Command {
				continue
			}
			id := r.OrcaID
			if id == "" {
				id = r.ID
			}
			if !seen[id] {
				ids = append(ids, id)
				seen[id] = true
			}
			break
		}
	}
	return ids
}

type orcaRuntime struct {
	RuntimeID  string
	PID        int
	AuthToken  string
	Transports []struct{ Kind, Endpoint string }

	desktop string
	dial    OrcaPeer
}

func readOrcaRuntime(desktop string, dial OrcaPeer) (*orcaRuntime, error) {
	dir, err := os.UserConfigDir()
	if err != nil || !filepath.IsAbs(dir) {
		return nil, errOrcaNotReady
	}
	// Follow the packaged desktop's own platform path, never a workspace
	// variable, a custom CLI pairing or a path supplied by the bundle.
	f, err := readChatFile(filepath.Join(dir, "orca", "orca-runtime.json"))
	if err != nil || f.info == nil || len(f.data) > 64<<10 {
		return nil, errOrcaNotReady
	}
	rt := &orcaRuntime{desktop: desktop, dial: dial}
	if json.Unmarshal(f.data, rt) != nil || rt.PID <= 0 || rt.RuntimeID == "" || rt.AuthToken == "" {
		return nil, errOrcaNotReady
	}
	return rt, nil
}

type orcaAgentsEnv map[string]map[string]string

type orcaLaunchSettings struct {
	AgentDefaultEnv  orcaAgentsEnv
	EnvironmentNames map[string][]string
}

// Query only the local desktop. Of the settings returned by Orca, decode
// only its per-agent launch environment. Never log requests, replies, account
// data or untrusted error messages. All callers use fixed local methods.
func (rt *orcaRuntime) call(ctx context.Context, method string, params any) (orcaLaunchSettings, error) {
	var empty orcaLaunchSettings
	if ctx.Err() != nil {
		return empty, errOrcaNotReady
	}
	kind := "unix"
	if runtime.GOOS == "windows" {
		kind = "named-pipe"
	}
	var endpoint string
	for _, t := range rt.Transports {
		if t.Kind == kind {
			endpoint = t.Endpoint
			break
		}
	}
	if endpoint == "" {
		return empty, errOrcaNotReady
	}
	request, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	conn, err := rt.dial(request, kind, endpoint, rt.PID, rt.desktop)
	if err != nil {
		return empty, errOrcaNotReady
	}
	defer conn.Close()
	unblock := context.AfterFunc(request, func() { _ = conn.Close() })
	defer unblock()
	until, _ := request.Deadline()
	if conn.SetDeadline(until) != nil {
		return empty, errOrcaNotReady
	}
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return empty, errOrcaSettings
	}
	nonce[6] = nonce[6]&0x0f | 0x40
	nonce[8] = nonce[8]&0x3f | 0x80
	id := fmt.Sprintf("%x-%x-%x-%x-%x", nonce[:4], nonce[4:6], nonce[6:8], nonce[8:10], nonce[10:])
	if json.NewEncoder(conn).Encode(map[string]any{
		"id": id, "authToken": rt.AuthToken, "method": method, "params": params,
	}) != nil {
		return empty, errOrcaNotReady
	}
	var reply struct {
		ID     string
		OK     bool
		Meta   struct{ RuntimeID string } `json:"_meta"`
		Result struct{ Settings orcaLaunchSettings }
	}
	if json.NewDecoder(io.LimitReader(conn, 2<<20)).Decode(&reply) != nil ||
		reply.ID != id || !reply.OK || reply.Meta.RuntimeID != "" && reply.Meta.RuntimeID != rt.RuntimeID {
		return empty, errOrcaSettings
	}
	return reply.Result.Settings, nil
}

func (rt *orcaRuntime) readAgentEnv(ctx context.Context) (orcaAgentsEnv, error) {
	settings, err := rt.call(ctx, "settings.get", nil)
	if err != nil {
		return nil, err
	}
	if settings.AgentDefaultEnv == nil {
		return nil, errOrcaSettings
	}
	return settings.AgentDefaultEnv, nil
}

func sameOrcaEnv(a, b orcaAgentsEnv) bool {
	return maps.EqualFunc(a, b, maps.Equal[map[string]string, map[string]string])
}

// A route and its credentials must change together. Never reuse an existing
// agent's secret for a new URL-only preset. Preserve all other environment
// entries, including per-agent launch options, as well as untouched agents.
func mergeOrcaEnv(original orcaAgentsEnv, ids []string, gateway, key string) (orcaAgentsEnv, error) {
	out := maps.Clone(original)
	desired := serviceEnv(gateway, key)
	for _, id := range ids {
		target := make(map[string]string)
		for name, value := range original[id] {
			field := name
			if runtime.GOOS == "windows" {
				field = strings.ToUpper(field)
			}
			switch field {
			case "OPENAI_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY":
				if key == "" && value != "" {
					return nil, errOrcaSettings
				}
			case "OPENAI_BASE_URL", "ANTHROPIC_BASE_URL", "CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST":
				// Replaced together with the selected service.
			case "ANTHROPIC_CUSTOM_HEADERS", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR", "CLAUDE_CODE_API_KEY_FILE_DESCRIPTOR":
				// A custom credential could be sent to another provider. Do
				// not overwrite it or forward it to the new service.
				if value != "" {
					return nil, errOrcaSettings
				}
				target[name] = value
			default:
				target[name] = value
			}
		}
		for _, entry := range desired {
			name, value, _ := strings.Cut(entry, "=")
			target[name] = value
		}
		out[id] = target
	}
	return out, nil
}

func (rt *orcaRuntime) publishAgentEnv(ctx context.Context, ids []string, original orcaAgentsEnv, gateway, key string) error {
	desired, err := mergeOrcaEnv(original, ids, gateway, key)
	if err != nil {
		return err
	}
	if sameOrcaEnv(original, desired) {
		return nil
	}
	// settings.update takes the whole environment map. Refuse to replace
	// settings the user edited while we were preparing the patch.
	current, err := rt.readAgentEnv(ctx)
	if err != nil || !sameOrcaEnv(original, current) {
		return errOrcaSettings
	}
	ack, err := rt.call(ctx, "settings.update", map[string]any{"agentDefaultEnv": desired})
	if err != nil || !sameOrcaEnv(ack.AgentDefaultEnv, desired) {
		return errOrcaSettings
	}
	// The bulk update may still be queued for persistence. Orca's native
	// launch mutation waits for a durable profile commit. Reassert a single
	// field from the same patch, then verify what the active profile returns.
	name, value, _ := strings.Cut(serviceEnv(gateway, key)[0], "=")
	committed, err := rt.call(ctx, "settings.mutateAgentLaunch", map[string]string{
		"type": "environment-set", "agent": ids[0], "name": name, "value": value,
	})
	if err != nil || !slices.Contains(committed.EnvironmentNames[ids[0]], name) {
		return errOrcaSettings
	}
	after, err := rt.readAgentEnv(ctx)
	if err != nil || !sameOrcaEnv(after, desired) {
		return errOrcaSettings
	}
	return nil
}

// SyncOrcaGateway edits only the current desktop's local launch settings.
// The caller supplies a bounded lifetime and a verified local peer dialer.
func SyncOrcaGateway(ctx context.Context, s *schema.State, key, desktop string, dial OrcaPeer, wait bool) error {
	if s.Isolated || len(s.Agents) == 0 || key == "" && s.Gateway == "" {
		return nil
	}
	ids := orcaAgentIDs(s.Agents)
	if len(ids) == 0 || !filepath.IsAbs(desktop) || ValidateKey(key) != nil {
		return errOrcaSettings
	}
	start, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	for {
		rt, err := readOrcaRuntime(desktop, dial)
		if err == nil {
			var env orcaAgentsEnv
			env, err = rt.readAgentEnv(start)
			if err == nil {
				if err = rt.publishAgentEnv(ctx, ids, env, s.Gateway, key); err != nil {
					return err
				}
				if len(ids) != len(s.Agents) {
					return errOrcaSettings
				}
				return nil
			}
		}
		if !wait || !errors.Is(err, errOrcaNotReady) {
			return err
		}
		select {
		case <-start.Done():
			return errOrcaNotReady
		case <-time.After(200 * time.Millisecond):
		}
	}
}
