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
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"orcabox/internal/localfs"
	"orcabox/internal/schema"
)

const maxSecret = 8192

func AddPath(dir string) error {
	return addPathDir(filepath.Join(dir, "bin"))
}

// Secrets are scoped to one installation in the user's private config
// directory. Neither backups nor a shared offline bundle contain the key.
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
	"CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST", "OPENAI_API_KEY",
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
	drop := map[string]bool{"ORCA_PAIRING_CODE": true, "ORCA_ENVIRONMENT": true, "PATH": true}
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
	for _, v := range parent {
		name, _, _ := strings.Cut(v, "=")
		if drop[strings.ToUpper(name)] {
			continue
		}
		env = append(env, v)
	}
	env = append(env, "PATH="+filepath.Join(s.InstallDir, "bin")+string(os.PathListSeparator)+path)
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
	for _, a := range s.Agents {
		cmd := resolve(s, a.Path, a.Entry, a.Runtime, nil)
		if err := writeLauncher(dir, s.InstallDir, a.Command, cmd, s.Gateway, key); err != nil {
			return err
		}
	}
	return nil
}
