package schema

import (
	"maps"
	"slices"
)

// ModelAPIs contains indexes into a single verified Models snapshot.
// Values come from matching the gateway's advertised interfaces against
// the embedded catalog. Never persist arbitrary endpoint data or URLs.
type ModelAPIs map[string][]int

func (m ModelAPIs) Equal(other ModelAPIs) bool {
	return maps.EqualFunc(m, other, slices.Equal[[]int])
}

func (m ModelAPIs) Models(api string, models []string) []string {
	var out []string
	prev := -1
	for _, i := range m[api] {
		if i <= prev || i >= len(models) {
			return nil
		}
		out = append(out, models[i])
		prev = i
	}
	return out
}
