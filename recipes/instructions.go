package recipes

import (
	"encoding/json"
	"maps"
	"path"
	"slices"
	"strings"
	"sync"
)

// InstructionNames exposes only the recognized filenames to the import UI.
// Neither file contents nor a portable preset can add a write destination.
var InstructionNames = sync.OnceValue(func() []string {
	var entries []struct {
		Documents map[string]struct {
			Path, Override string
			Paths          map[string]string
		}
	}
	if json.Unmarshal(OrcaAgents, &entries) != nil {
		return nil
	}
	names := map[string]bool{}
	for _, entry := range entries {
		rule := entry.Documents["rule"]
		for _, rel := range append([]string{rule.Path, rule.Override}, slices.Collect(maps.Values(rule.Paths))...) {
			if rel != "" {
				names[strings.ToLower(path.Base(rel))] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(names))
})
