package bridge

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"orcabox/internal/schema"
)

func launchCatalogPath(id string) (string, error) {
	base, err := configBase()
	if err != nil || !filepath.IsAbs(base) || !filepath.IsLocal(id) || filepath.Base(id) != id {
		return "", errOrcaSettings
	}
	name := filepath.Join(base, "OrcaBox", "launch", id+".json")
	// The argument also reaches terminal shells. A quoted absolute path
	// must not contain character expansions on any of those shells.
	if strings.ContainsAny(name, "\x00\r\n\"$%!\x60") {
		return "", errOrcaSettings
	}
	return name, nil
}

// An Orca account may use a different home from a standalone CLI. Publish
// the same picker to the account's discovery and chat invocations without
// editing its sign-in files. Only marked fields are included. No credentials,
// hooks, personal settings or gateway URLs belong in the launch file.
func publishLaunchCatalog(name string, rule nativeRule, models []string, selected string) error {
	values := nativeValues{models: models, model: selected, tokens: map[string]string{"$model": selected}}.forRule(rule)
	payload := map[string]any{}
	for _, file := range rule.Files {
		if file.LaunchSelection && selected != "" {
			// Include the native model aliases as well. The picker's
			// "default" may resolve separately from the session's model.
			for k, v := range file.Selection {
				payload[k] = values.expand(v)
			}
		}
		for _, field := range file.Catalog {
			if field.Launch && len(field.Path) == 1 {
				payload[field.Path[0]] = values.expand(field.Value)
			}
		}
	}
	data, err := json.Marshal(payload)
	if err != nil || len(payload) == 0 || len(models) == 0 {
		return errOrcaSettings
	}
	before, err := readNativeFile(name)
	if err != nil {
		return err
	}
	if !bytes.Equal(before.data, data) {
		_, err = publishPrivate(name, before, data)
	}
	return err
}

// Keep the user's command line byte-for-byte. A custom launch file takes
// precedence. Only a prefix owned by this installer may be removed.
func catalogArguments(s *schema.State, agent catalogAgent, previous string) (string, error) {
	rule := nativeRules()[agent.ID]
	flag := rule.LaunchCatalogFlag
	if !s.AllAgentSettings || flag == "" {
		return previous, nil
	}
	name, err := launchCatalogPath(agent.ID)
	if err != nil {
		return previous, err
	}
	prefix := flag + " \"" + filepath.ToSlash(name) + "\""
	rest := previous
	if previous == prefix {
		rest = ""
	} else if strings.HasPrefix(previous, prefix+" ") {
		rest = previous[len(prefix)+1:]
	}
	if !usingCatalog(s) || len(s.Models) == 0 || strings.Contains(rest, flag) {
		return rest, nil
	}
	args := prefix
	if rest != "" {
		args += " " + rest
	}
	if len(utf16.Encode([]rune(args))) > 8*1024 {
		return previous, errOrcaSettings
	}
	if err := publishLaunchCatalog(name, rule, s.Models, s.Model); err != nil {
		return previous, err
	}
	return args, nil
}
