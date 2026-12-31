package bridge

import (
	"os"
	"slices"

	"orcabox/internal/localfs"
	"orcabox/internal/schema"
)

// A wrapper with only an API key gets its URL from an external file. It is
// published before we can edit that file. Until the matching provider has
// committed, do not let this particular credential resolve against old URLs.
// The marker contains no secret and has the same scope as its credential.
func needsReadiness(s *schema.State, id string) bool {
	if !s.AllAgentSettings || s.CredentialID == "" || !usingCatalog(s) {
		return false
	}
	env := nativeRules()[id].Environment
	key := false
	for _, token := range env {
		switch token {
		case "$openai", "$anthropic":
			return false
		case "$key":
			key = true
		}
	}
	return key
}

func readinessSuffix(id string) string { return "." + id + ".ready" }

func publishLauncherReadiness(s *schema.State, result *schema.NativeConfig) {
	for _, a := range s.LauncherAgents() {
		profile, ok := knownAgent(a)
		if !ok || !needsReadiness(s, profile.ID) {
			continue
		}
		key, err := credentialPath(s.InstallDir, s.Gateway, s.CredentialID)
		if err != nil {
			continue
		}
		path := key + readinessSuffix(profile.ID)
		name := profile.Name
		if !slices.Contains(result.Applied, name) || blockedNativeProfile(result, profile) {
			_ = os.Remove(path)
			continue
		}
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
			continue
		}
		if err := localfs.AtomicJSON(path, true); err != nil {
			result.Failed = append(result.Failed, name)
			result.Applied = slices.DeleteFunc(result.Applied, func(v string) bool { return v == name })
			result.LaunchKey = slices.DeleteFunc(result.LaunchKey, func(v string) bool { return v == name })
		}
	}
}
