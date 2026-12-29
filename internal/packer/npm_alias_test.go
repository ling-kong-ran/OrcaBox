package packer

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestResolvedNPMAliasesVerifyPublishedIdentityAndDeduplicate(t *testing.T) {
	for _, tc := range []struct {
		name, edge, identity string
		valid                bool
	}{
		{"range alias", "npm:util@^1", "util", true},
		{"plain alias", "npm:util", "util", true},
		{"undeclared alias", "*", "util", false},
		{"mismatched edge", "npm:another@1", "util", false},
		{"mismatched archive", "npm:another@1", "another", false},
		{"missing published name", "npm:util@1", "", false},
		{"unsafe name", "npm:../util@1", "../util", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, pkg, lock := resolvedNPMFixture(t, "@demo/example", "2.1.0")
			head, real, alias := "node_modules/"+pkg.Name, "node_modules/util", "node_modules/@local/ui"
			var parent, child map[string]any
			if err := json.Unmarshal(lock.Packages[head], &parent); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(lock.Packages[real], &child); err != nil {
				t.Fatal(err)
			}
			child["name"] = tc.identity
			pkg.Dependencies["@local/ui"] = tc.edge
			parent["dependencies"] = pkg.Dependencies
			lock.Packages[head], lock.Packages[alias] = npmResolveTestJSON(t, parent), npmResolveTestJSON(t, child)

			plan, err := lock.targetPlan(pkg, b.target)
			if !tc.valid {
				if err == nil && len(plan) > 0 {
					t.Fatalf("invalid alias accepted %+v", plan)
				}
				return
			}
			if err != nil || len(plan) != 2 {
				t.Fatalf("expected two archives, got %+v %v", plan, err)
			}
			found := false
			for _, asset := range plan {
				if asset.name == "util" && slices.Equal(asset.roots, []string{alias, real}) {
					found = true
				}
			}
			if !found {
				t.Fatal("alias directory was not retained", plan)
			}
			dir := t.TempDir()
			if ok, err := b.installNPMPlan(dir, pkg, plan, npmResolveTestJSON(t, lock)); err != nil || !ok {
				t.Fatal(err)
			}
			bundle := b.npmBundles[dir]
			if digest := bundle.Files[alias+"/package.json"]; digest == "" || digest != bundle.Files[real+"/package.json"] {
				t.Fatal("alias package missing from compressed tree")
			}
		})
	}
}
