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
	"sync"
	"time"

	"orcabox/internal/schema"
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
	var ids []string
	seen := make(map[string]bool)
	for _, a := range agents {
		if r, ok := knownAgent(a); ok && !seen[r.OrcaID] {
			ids = append(ids, r.OrcaID)
			seen[r.OrcaID] = true
		}
	}
	return ids
}

// Unlike the executable inventory, settings target the complete trusted
// Orca launch catalog. Variants can share one native profile. Neither the
// ZIP nor an endpoint can supply a new agent name, path, or variable.
var workbenchAgents = sync.OnceValue(func() []catalogAgent {
	entries := launchEntries()
	byOrca := map[string]catalogAgent{}
	for _, a := range catalogAgents() {
		byOrca[a.OrcaID] = a
	}
	out := make([]catalogAgent, 0, len(entries))
	byID := map[string]int{}
	for i, entry := range entries {
		if _, exists := byID[entry.ID]; exists || entry.ID == "" {
			return nil
		}
		byID[entry.ID] = i
	}
	for _, entry := range entries {
		a := byOrca[entry.ID]
		if entry.Profile != "" {
			a = catalogAgents()[entry.Profile]
		}
		a.OrcaID = entry.ID
		if entry.Inherit != "" {
			i, ok := byID[entry.Inherit]
			if !ok || entries[i].Inherit != "" || entry.Documents != nil || entry.Skills != "" || entry.RetiredSkills != nil {
				return nil
			}
			entry = entries[i]
		}
		a.Skills, a.RetiredSkills = entry.Skills, entry.RetiredSkills
		if a.Skills == "shared" {
			a.Skills = documentCatalog().SharedSkills
		}
		a.Documents = entry.Documents
		out = append(out, a)
	}
	return out
})

func orcaSettingsAgents(s *schema.State) []catalogAgent {
	if s.AllAgentSettings {
		return workbenchAgents()
	}
	var result []catalogAgent
	for _, a := range s.ServiceAgents() {
		if known, ok := knownAgent(a); ok {
			result = append(result, known)
		}
	}
	return result
}

type orcaTransport struct{ Kind, Endpoint string }

type orcaRuntime struct {
	RuntimeID  string
	PID        int
	AuthToken  string
	Transports []orcaTransport
	Transport  *orcaTransport // older local runtime metadata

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
	if len(rt.Transports) == 0 && rt.Transport != nil {
		rt.Transports = []orcaTransport{*rt.Transport}
	}
	return rt, nil
}

type orcaAgentsEnv map[string]map[string]string

type orcaLaunchSettings struct {
	AgentDefaultEnv  orcaAgentsEnv
	EnvironmentNames map[string][]string
	AgentChoices     struct {
		Defaults map[string]struct{ Model string }
		UserArgs map[string]string
	}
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
	// The desktop can emit keepalives before the response while starting.
	// Bound all frames together and never surface runtime messages or data.
	input := &io.LimitedReader{R: conn, N: 2 << 20}
	decoder := json.NewDecoder(input)
	for {
		var reply struct {
			ID        string
			OK        bool
			Keepalive bool                       `json:"_keepalive"`
			Meta      struct{ RuntimeID string } `json:"_meta"`
			Result    struct{ Settings orcaLaunchSettings }
			Error     json.RawMessage
		}
		if err := decoder.Decode(&reply); err != nil {
			var netErr net.Error
			if input.N > 0 && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
				request.Err() != nil || errors.As(err, &netErr) && netErr.Timeout()) {
				return empty, errOrcaNotReady
			}
			return empty, errOrcaSettings
		}
		if reply.Keepalive && reply.ID == "" && !reply.OK && reply.Error == nil {
			continue
		}
		if reply.ID != id || reply.Meta.RuntimeID != "" && reply.Meta.RuntimeID != rt.RuntimeID {
			return empty, errOrcaSettings
		}
		if !reply.OK {
			var failure struct{ Code string }
			if json.Unmarshal(reply.Error, &failure) == nil && (failure.Code == "runtime_unavailable" || failure.Code == "runtime_busy") {
				return empty, errOrcaNotReady
			}
			return empty, errOrcaSettings
		}
		return reply.Result.Settings, nil
	}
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
// Only withdraw protocol-specific bindings we previously routed. If
// someone has since changed the destination, keep their account intact.
func (p *launchProfile) retiringBindings(env map[string]string) bool {
	if p == nil || len(p.retire) == 0 || env["ORCABOX_GATEWAY_URL"] == "" {
		return false
	}
	previous := GatewayURLs(env["ORCABOX_GATEWAY_URL"])
	for name, token := range p.retire {
		if token == "$openai" && env[name] != previous.OpenAI || token == "$anthropic" && env[name] != previous.Anthropic {
			return false
		}
	}
	return true
}

func mergeOrcaEnv(original orcaAgentsEnv, ids []string, gateway, key string, profiles map[string]*launchProfile, replaceAuth bool) (orcaAgentsEnv, error) {
	out := maps.Clone(original)
	for _, id := range ids {
		profile := profiles[id]
		desired := profile.entries(gateway, key)
		retiring := profile.retiringBindings(original[id])
		target := make(map[string]string)
		for name, value := range original[id] {
			field := name
			if runtime.GOOS == "windows" {
				field = strings.ToUpper(field)
			}
			if retiring && profile.retire[field] != "" {
				continue
			}
			if profile != nil && slices.Contains(modelOverrides, field) {
				continue
			}
			switch field {
			case "OPENAI_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY", "ORCABOX_API_KEY":
				if key == "" && value != "" {
					return nil, errOrcaSettings
				}
			case "OPENAI_BASE_URL", "ANTHROPIC_BASE_URL", "CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST", "ORCABOX_GATEWAY_URL",
				"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY", "CLAUDE_CODE_USE_AWS":
				// Replaced together with the selected service.
			case "ANTHROPIC_CUSTOM_HEADERS", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR", "CLAUDE_CODE_API_KEY_FILE_DESCRIPTOR":
				// Never forward a previous login or a custom Authorization
				// header to another service. A full gateway setup backs up
				// these fields before removing them.
				if replaceAuth && gateway != "" && key != "" {
					continue
				}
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

func matchingArguments(settings orcaLaunchSettings, id string, changed map[string]string) bool {
	want, check := changed[id]
	return !check || settings.AgentChoices.UserArgs != nil && settings.AgentChoices.UserArgs[id] == want
}

// Orca owns per-agent defaults independently of the process environment.
// Patch the selected model and, for profiles with a separate account
// directory, the catalog reference. Never persist a composed argument
// string with Orca's generated permissions and defaults in the user field.
func (rt *orcaRuntime) publishModels(ctx context.Context, s *schema.State, ids []string) error {
	if s.Model == "" && s.OrcaModel == "" && !s.AllAgentSettings {
		return nil
	}
	choices := map[string]string{}
	retiring := map[string]bool{}
	catalogs := map[string]catalogAgent{}
	for _, a := range orcaSettingsAgents(s) {
		r := nativeRules()[a.ID]
		if !slices.Contains(ids, a.OrcaID) {
			continue
		}
		if s.AllAgentSettings && r.LaunchCatalogFlag != "" {
			catalogs[a.OrcaID] = a
		}
		model := s.Model
		if blockedNativeProfile(s.NativeConfig, a) {
			// The chosen ID can stay available while a client loses the
			// protocol or transport needed for that ID. Don't leave its
			// previous managed selection pointing at a retired connection.
			if slices.Contains(s.NativeConfig.Failed, a.Name) {
				continue
			}
			model = ""
		}
		if model == "" {
			model = s.OrcaModel
			if model == "" {
				continue
			}
			retiring[a.OrcaID] = true
		}
		// A provider qualifier is optional. Every registered Orca agent
		// shares the same selection even without a writable native catalog.
		choices[a.OrcaID] = model
		if r.Model != "" && (!r.CatalogOnly || usingCatalog(s) || retiring[a.OrcaID]) {
			choices[a.OrcaID] = serviceTokens(&schema.State{Model: model}, "").forRule(r).expand(r.Model).(string)
		}
	}
	if len(choices) == 0 && len(catalogs) == 0 {
		return nil
	}
	read := func() (orcaLaunchSettings, error) { return rt.call(ctx, "settings.getAgentLaunch", nil) }
	initial, err := read()
	if err != nil {
		return err
	}
	changed := make(map[string]string)
	arguments := make(map[string]string)
	failed := false
	for _, id := range ids {
		previous := initial.AgentChoices.Defaults[id].Model
		want, setModel := choices[id]
		if !setModel || retiring[id] {
			// Clear a retired default only if the user hasn't changed it.
			if setModel && previous == want {
				want = ""
			} else {
				want = previous
			}
		}
		params := map[string]any{"type": "launch-choices", "agent": id}
		if previous != want {
			var value any = want
			if want == "" {
				value = nil
			}
			params["patch"] = map[string]any{"model": value}
		}
		if a, ok := catalogs[id]; ok && initial.AgentChoices.UserArgs != nil {
			old := initial.AgentChoices.UserArgs[id]
			args, err := catalogArguments(s, a, old)
			if err != nil {
				failed = true
			} else if args != old {
				arguments[id] = args
				params["userArgs"] = args
			}
		}
		if _, update := arguments[id]; !update && previous == want {
			continue
		}
		ack, err := rt.call(ctx, "settings.mutateAgentLaunch", params)
		if err != nil || ack.AgentChoices.Defaults[id].Model != want || !matchingArguments(ack, id, arguments) {
			failed = true
			continue
		}
		changed[id] = want
	}
	if len(changed) > 0 {
		after, err := read()
		if err != nil {
			return err
		}
		for id, want := range changed {
			if after.AgentChoices.Defaults[id].Model != want || !matchingArguments(after, id, arguments) {
				return errOrcaSettings
			}
		}
	}
	if failed {
		return errOrcaSettings
	}
	return nil
}

// Keep only the settings being replaced. Never copy the entire settings
// response, account information, or a newly supplied credential to a log.
func backupOrcaEnvironment(before, after orcaAgentsEnv) error {
	removed := orcaAgentsEnv{}
	for id, entries := range before {
		for name, value := range entries {
			if value != "" && value != after[id][name] {
				if removed[id] == nil {
					removed[id] = map[string]string{}
				}
				removed[id][name] = value
			}
		}
	}
	if len(removed) == 0 {
		return nil
	}
	base, err := configBase()
	if err != nil || !filepath.IsAbs(base) {
		return errNativeBackup
	}
	data, err := json.MarshalIndent(removed, "", "  ")
	if err != nil {
		return errNativeBackup
	}
	if _, err = publishPrivate(filepath.Join(configBackupDir(base), "orca", "agentDefaultEnv.json"), chatFile{}, data); err != nil {
		return errNativeBackup
	}
	return nil
}

func (rt *orcaRuntime) publishAgentEnv(ctx context.Context, ids []string, original orcaAgentsEnv, gateway, key string, profiles map[string]*launchProfile, replaceAuth bool) error {
	desired, err := mergeOrcaEnv(original, ids, gateway, key, profiles, replaceAuth)
	if err != nil {
		return err
	}
	if sameOrcaEnv(original, desired) {
		return nil
	}
	if replaceAuth {
		if err := backupOrcaEnvironment(original, desired); err != nil {
			return err
		}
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
	name, value, _ := strings.Cut(profiles[ids[0]].entries(gateway, key)[0], "=")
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
func SyncOrcaGateway(ctx context.Context, s *schema.State, key, desktop string, dial OrcaPeer, starting bool) error {
	if s.Isolated || !s.HasServiceTargets() || key == "" && s.Gateway == "" {
		return nil
	}
	agents := orcaSettingsAgents(s)
	if len(agents) == 0 || !filepath.IsAbs(desktop) || ValidateKey(key) != nil {
		return errOrcaSettings
	}
	ids := make([]string, 0, len(agents))
	profiles := make(map[string]*launchProfile, len(agents))
	for _, a := range agents {
		ids = append(ids, a.OrcaID)
		profiles[a.OrcaID] = catalogProfile(s, a)
	}
	// A running window may precede the local settings endpoint. Retry only
	// the very first read, never replay a write or ignore a profile conflict.
	readiness := 2 * time.Second
	if starting {
		readiness = 20 * time.Second
	}
	start, cancel := context.WithTimeout(ctx, readiness)
	defer cancel()
	for {
		rt, err := readOrcaRuntime(desktop, dial)
		if err == nil {
			var env orcaAgentsEnv
			env, err = rt.readAgentEnv(start)
			if err == nil {
				// A conflict on one assistant must not prevent safe profiles
				// from receiving the new address and credential together.
				safe := make([]string, 0, len(ids))
				for _, id := range ids {
					if _, err := mergeOrcaEnv(env, []string{id}, s.Gateway, key, profiles, s.AllAgentSettings); err == nil {
						safe = append(safe, id)
					}
				}
				if len(safe) == 0 {
					return errOrcaSettings
				}
				if err = rt.publishAgentEnv(ctx, safe, env, s.Gateway, key, profiles, s.AllAgentSettings); err != nil {
					return err
				}
				if err = rt.publishModels(ctx, s, safe); err != nil {
					return err
				}
				if len(safe) != len(agents) {
					return errOrcaSettings
				}
				return nil
			}
		}
		if !errors.Is(err, errOrcaNotReady) {
			return err
		}
		select {
		case <-start.Done():
			return errOrcaNotReady
		case <-time.After(200 * time.Millisecond):
		}
	}
}
