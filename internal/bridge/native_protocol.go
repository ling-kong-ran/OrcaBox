package bridge

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"

	"orcabox/internal/schema"
)

// Some clients speak a different wire protocol even for a matching model
// name. Use only explicit capability markers on a verified catalog row.
// A model ID, server hostname or list position cannot select a protocol.
type modelAPI struct {
	Name  string
	Match map[string][]string
}

var modelAPIs = sync.OnceValue(func() map[string]modelAPI {
	apis := map[string]modelAPI{}
	for _, rule := range nativeRules() {
		if rule.API != nil && rule.API.Name != "" {
			apis[rule.API.Name] = *rule.API
		}
	}
	return apis
})

// RecordModelAPIs retains only trusted format names and local list indexes.
// An endpoint returned by the gateway cannot become a new destination.
func RecordModelAPIs(found schema.ModelAPIs, index int, entry map[string]json.RawMessage) {
	for name, api := range modelAPIs() {
		if api.advertised(entry) {
			found[name] = append(found[name], index)
		}
	}
}

func (api modelAPI) advertised(entry map[string]json.RawMessage) bool {
	for key, expected := range api.Match {
		var list []string
		raw, ok := entry[key]
		if !ok || json.Unmarshal(raw, &list) != nil {
			continue
		}
		for _, item := range list {
			if slices.ContainsFunc(expected, func(want string) bool { return strings.EqualFold(item, want) }) {
				return true
			}
		}
	}
	return false
}

func (r nativeRule) forEndpoint(s *schema.State, values nativeValues) (nativeValues, bool) {
	if r.API == nil {
		return values, true
	}
	values.models = s.ModelAPIs.Models(r.API.Name, s.Models)
	if len(values.models) == 0 || values.model != "" && !slices.Contains(values.models, values.model) {
		// Retire any previously managed selection without passing the new
		// account's credential or choosing a different model for the user.
		return serviceTokens(&schema.State{Gateway: s.Gateway}, ""), false
	}
	return values, true
}
