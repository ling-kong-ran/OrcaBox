// Package bridge adapts installed, local components to Orca's native CLI,
// declarative plugin format and shared skills directories.
package bridge

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"orcabox/internal/localfs"
	"orcabox/internal/schema"
)

const maxSecret = 8192

func AddPath(dir string) error {
	return addPathDir(filepath.Join(dir, "bin"))
}

// Credential references are scoped to one installation. Component snapshots
// keep the reference only. Native assistant files and their private backups
// can contain keys and are never included in a distributed offline bundle.
func keyFile(dir string) (string, error) {
	return credentialPath(dir, "", "")
}

func credentialPath(dir, gateway, id string) (string, error) {
	base, err := configBase()
	if err != nil || !filepath.IsAbs(base) {
		return "", errors.New("找不到本机用户配置目录")
	}
	identity := filepath.Clean(dir)
	// Empty identifiers belong to early development builds and their snapshots.
	if id != "" {
		identity += "\x00" + GatewayURLs(gateway).OpenAI + "\x00" + id
	}
	sum := sha256.Sum256([]byte(identity))
	return filepath.Join(base, "OrcaBox", "credentials", fmt.Sprintf("%x.key", sum[:16])), nil
}

func SaveKey(dir, key string) error {
	return saveKey(&schema.State{InstallDir: dir}, key)
}

func ValidateKey(key string) error {
	if strings.ContainsAny(key, "\r\n\x00") || len(key) > maxSecret {
		return errors.New("密钥格式无效，请检查是否有换行符")
	}
	for _, c := range key {
		if c < 33 || c > 126 {
			return errors.New("密钥包含空格或无效字符，请重新填写")
		}
	}
	return nil
}

// PrepareCredential creates a new reference before publication. A failed
// change cannot redirect an older launcher's key to the new gateway or
// replace the key in use by a previous version during rollback.
func PrepareCredential(s *schema.State, key string) error {
	var ref [16]byte
	if _, err := rand.Read(ref[:]); err != nil {
		return errors.New("无法生成本机密钥标识")
	}
	s.CredentialID = hex.EncodeToString(ref[:])
	if err := saveKey(s, key); err != nil {
		return errors.New("无法安全保存密钥，请检查用户配置目录权限并重新填写")
	}
	return nil
}

// DiscardCredential removes unpublished keys and retired first-run keys.
// Never discard a legacy key shared with older snapshots.
func DiscardCredential(s *schema.State) {
	if len(s.CredentialID) != 32 {
		return
	}
	if name, err := credentialPath(s.InstallDir, s.Gateway, s.CredentialID); err == nil {
		_ = os.Remove(name)
		for id := range nativeRules() {
			_ = os.Remove(name + readinessSuffix(id))
		}
	}
}

func saveKey(s *schema.State, key string) error {
	if key == "" {
		return nil
	}
	if err := ValidateKey(key); err != nil {
		return err
	}
	name, err := credentialPath(s.InstallDir, s.Gateway, s.CredentialID)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(name), ".key-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if err = restrictKey(temp.Name()); err == nil {
		_, err = io.WriteString(temp, key+"\n")
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(temp.Name(), name)
}

func ReadKey(dir string) (string, error) {
	return ReadServiceKey(&schema.State{InstallDir: dir})
}

func ReadServiceKey(s *schema.State) (string, error) {
	name, err := credentialPath(s.InstallDir, s.Gateway, s.CredentialID)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > maxSecret+1 {
		return "", errors.New("本机密钥文件无效，请重新配置")
	}
	f, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || !localfs.SingleLink(f) {
		return "", errors.New("本机密钥文件无效，请重新配置")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxSecret+2))
	if err != nil || int64(len(data)) != info.Size() {
		return "", errors.New("本机密钥文件读取失败，请重新配置")
	}
	key := strings.TrimSuffix(string(data), "\n")
	if err := ValidateKey(key); err != nil || key == "" {
		return "", errors.New("本机密钥文件无效，请重新配置")
	}
	return key, nil
}

type GatewayRoutes struct {
	OpenAI, Anthropic string
}

// A shared API origin may include a reverse proxy prefix. The Anthropic
// SDK adds /v1/messages itself while OpenAI-compatible SDKs add /responses,
// /models, or /chat/completions to their supplied /v1 base.
func GatewayURLs(raw string) GatewayRoutes {
	base := strings.TrimRight(strings.TrimSpace(raw), "/")
	if base == "" {
		return GatewayRoutes{}
	}
	u, err := url.Parse(base)
	if err != nil {
		return GatewayRoutes{}
	}
	for _, path := range []string{"/v1/chat/completions", "/v1/responses", "/v1/messages", "/v1/models", "/v1"} {
		if strings.HasSuffix(u.EscapedPath(), path) {
			base = strings.TrimSuffix(base, path)
			break
		}
	}
	return GatewayRoutes{OpenAI: base + "/v1", Anthropic: base}
}

// A configured gateway uses the same bearer credential for both protocols.
// With no gateway, leave the native endpoints in their normal API-key mode.
func (g GatewayRoutes) authName() string {
	if g.Anthropic != "" {
		return "ANTHROPIC_AUTH_TOKEN"
	}
	return "ANTHROPIC_API_KEY"
}

var providerOverrides = []string{
	"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_CUSTOM_HEADERS",
	"CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR", "CLAUDE_CODE_API_KEY_FILE_DESCRIPTOR",
	"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY", "CLAUDE_CODE_USE_AWS",
	"CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST", "OPENAI_API_KEY", "ORCABOX_API_KEY", "ORCABOX_GATEWAY_URL",
}

// Only when the service has supplied an actual catalog do we switch
// from the original dual-protocol launch to per-assistant credentials.
// Otherwise retain the existing URL-only, key-only and legacy workflows.
func usingCatalog(s *schema.State) bool {
	return s.Gateway != "" && !s.Isolated && (s.CatalogReady || len(s.Models) > 0)
}

var modelOverrides = []string{
	"ANTHROPIC_MODEL", "ANTHROPIC_DEFAULT_OPUS_MODEL", "ANTHROPIC_DEFAULT_SONNET_MODEL",
	"ANTHROPIC_DEFAULT_HAIKU_MODEL", "OPENAI_MODEL",
}

// A launcher can only contain public settings and the names of variables
// to be read from the protected credential file at runtime. In particular
// no gateway-supplied model ID is ever passed through a shell.
type launchProfile struct {
	settings, secrets []string
	retire            map[string]string
	readySuffix       string
}

// Don't let an old local provider resolve the new account's credential
// when its URL could not be updated. The common URL marker also removes
// stale broad-provider credentials in the same Orca settings transaction.
func blockedNativeProfile(n *schema.NativeConfig, a catalogAgent) bool {
	return n != nil && (slices.Contains(n.Failed, a.Name) || slices.Contains(n.Incompatible, a.Name) ||
		slices.Contains(n.RequiresHTTPS, a.Name) || slices.Contains(n.ProtocolLimited, a.Name))
}

func catalogProfile(s *schema.State, a catalogAgent) *launchProfile {
	r, ok := nativeRules()[a.ID]
	if s.Isolated || s.Gateway == "" || !ok && !s.AllAgentSettings {
		return nil
	}
	routes := GatewayURLs(s.Gateway)
	p := &launchProfile{settings: []string{"ORCABOX_GATEWAY_URL=" + routes.OpenAI}}
	service := serviceTokens(s, "")
	scoped, available := r.forEndpoint(s, service)
	if !ok || !available || r.API != nil && s.Model == "" || blockedNativeProfile(s.NativeConfig, a) || !r.compatible(scoped) || r.needsHTTPS(scoped) {
		p.retire = r.Environment
		return p
	}
	if !usingCatalog(s) {
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(r.Environment)) {
		value := r.Environment[name]
		switch value {
		case "$key":
			p.secrets = append(p.secrets, name)
			continue
		case "$anthropic":
			value = routes.Anthropic
		case "$openai":
			value = routes.OpenAI
		}
		p.settings = append(p.settings, name+"="+value)
	}
	return p
}

func (p *launchProfile) entries(gateway, key string) []string {
	if p == nil {
		return serviceEnv(gateway, key)
	}
	out := slices.Clone(p.settings)
	if key != "" {
		for _, name := range p.secrets {
			out = append(out, name+"="+key)
		}
	}
	return out
}

// serviceEnv is shared by the desktop launch and Orca's per-agent settings.
// Publish routing before authentication so a new key never reaches an old URL.
func serviceEnv(gateway, key string) []string {
	routes := GatewayURLs(gateway)
	var env []string
	if gateway != "" {
		env = append(env, "OPENAI_BASE_URL="+routes.OpenAI, "ANTHROPIC_BASE_URL="+routes.Anthropic)
	}
	if key != "" {
		if gateway != "" {
			env = append(env, "CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST=1")
		}
		env = append(env, "OPENAI_API_KEY="+key, routes.authName()+"="+key)
	}
	return env
}

// Env is used only for processes launched by OrcaBox. A session-level remote
// pairing must never redirect a local plugin installation to another machine.
func Env(s *schema.State, key string) []string {
	return launchEnv(s, key, os.Environ(), os.Getenv("PATH"))
}

func launchEnv(s *schema.State, key string, parent []string, path string) []string {
	env := make([]string, 0, len(parent)+7)
	// Never let an inherited CLI or Electron child environment turn a GUI
	// launch into a headless Node process.
	drop := map[string]bool{"ELECTRON_RUN_AS_NODE": true, "ORCA_PAIRING_CODE": true, "ORCA_ENVIRONMENT": true, "PATH": true}
	if s.ChatDefaultConfigured {
		drop["ORCA_SETTINGS_FILE"] = true
		env = append(env, "ORCA_SETTINGS_FILE=1")
	}
	if s.Gateway != "" || key != "" {
		for _, name := range providerOverrides {
			drop[name] = true
		}
		drop["OPENAI_BASE_URL"], drop["ANTHROPIC_BASE_URL"] = true, true
	}
	if usingCatalog(s) {
		for _, name := range modelOverrides {
			drop[name] = true
		}
	}
	for _, v := range parent {
		name, _, _ := strings.Cut(v, "=")
		if drop[strings.ToUpper(name)] {
			continue
		}
		env = append(env, v)
	}
	env = append(env, "PATH="+filepath.Join(s.InstallDir, "bin")+string(os.PathListSeparator)+path)
	// Broad API variables make CLIs advertise every built-in provider
	// authenticated by that variable. In catalog mode credentials belong
	// only to the selected profile or its protected native configuration.
	// A subset must never expose the new credential through the parent
	// process to retained agents, even before a catalog has been fetched.
	if usingCatalog(s) || s.ServiceAgentIDs != nil && (len(s.ServiceAgentIDs) == 0 || len(s.ServiceAgents()) < len(s.Agents)) {
		return env
	}
	return append(env, serviceEnv(s.Gateway, key)...)
}

type command struct {
	path string
	args []string
}

func resolve(s *schema.State, root, entry, runtime string, args []string) command {
	file := filepath.Join(s.InstallDir, filepath.FromSlash(root), filepath.FromSlash(entry))
	if runtime == "" {
		return command{file, args}
	}
	rt := s.Runtimes[runtime]
	return command{filepath.Join(s.InstallDir, filepath.FromSlash(rt.Path), filepath.FromSlash(rt.Entry)), append([]string{file}, args...)}
}

func WriteLaunchers(stage string, s *schema.State) error {
	dir := filepath.Join(stage, "bin")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	key, err := credentialPath(s.InstallDir, s.Gateway, s.CredentialID)
	if err != nil {
		return err
	}
	for _, a := range s.LauncherAgents() {
		cmd := resolve(s, a.Path, a.Entry, a.Runtime, nil)
		var profile *launchProfile
		if known, ok := knownAgent(a); ok {
			// Staging happens before the native write. A previous failure
			// cannot decide whether this new wrapper may read its key.
			staging := *s
			staging.NativeConfig = nil
			profile = catalogProfile(&staging, known)
			if profile != nil && len(profile.secrets) > 0 && needsReadiness(s, known.ID) {
				profile.readySuffix = readinessSuffix(known.ID)
			}
		}
		if err := writeLauncher(dir, s.InstallDir, a.Command, cmd, s.Gateway, key, profile); err != nil {
			return err
		}
	}
	return nil
}
