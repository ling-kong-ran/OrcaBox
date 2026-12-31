package installer

import "orcabox/internal/schema"

// Always return an explicit slice, even for a workbench-only package.
func agentIDs(agents []schema.Agent) []string {
	ids := make([]string, 0, len(agents))
	for _, a := range agents {
		ids = append(ids, a.ID)
	}
	return ids
}

// A pre-install save may narrow an existing installation to what is in the
// preview. Only publication of a verified package can enroll new assistants.
func limitServiceAgents(s *schema.State, only []string) bool {
	if only == nil {
		return false
	}
	allowed := make(map[string]bool, len(only))
	for _, id := range only {
		allowed[id] = true
	}
	current := s.ServiceAgents()
	ids := make([]string, 0, len(current))
	for _, a := range current {
		if allowed[a.ID] {
			ids = append(ids, a.ID)
		}
	}
	if len(ids) == len(current) {
		return false
	}
	s.ServiceAgentIDs = ids
	resetAgentReport(s)
	return true
}

func resetAgentReport(s *schema.State) {
	if s.NativeConfig != nil && len(s.NativeConfig.Managed) > 0 {
		s.NativeConfig = &schema.NativeConfig{Managed: s.NativeConfig.Managed}
	} else {
		s.NativeConfig = nil
	}
	if !s.HasServiceTargets() {
		s.GatewaySync = ""
	}
}

// Old records combined all previous releases. The component snapshot, unlike
// the inventory, records exactly which agent roots the update switched, even
// on a same-version reinstall. A service-only save has a different timestamp.
// Never use a path from the snapshot as an executable or a config destination.
func restoreServiceScope(s *schema.State) {
	if s.ServiceAgentIDs != nil {
		return
	}
	all := agentIDs(s.Agents)
	s.ServiceAgentIDs = all
	if !s.CanRollback || len(all) == 0 {
		return // First installation: the inventory is the original manifest.
	}
	// An extension-only update doesn't change the assistant selection. Follow
	// only its own chain of local snapshots, with bounded work on bad metadata.
	record := s
	ids := []string{}
	for range 32 {
		rel, snap, err := findSnapshot(s.InstallDir, record)
		if err != nil {
			break
		}
		if record.PackType != "update-ext" {
			changed := make(map[string]bool)
			for _, c := range snap.Changes {
				if c.Has {
					changed[c.Path] = true
				}
			}
			for _, a := range s.Agents {
				if changed[a.Path] {
					ids = append(ids, a.ID)
				}
			}
			break
		}
		name, err := localPath(s.InstallDir, rel+"/"+stateName)
		var prev schema.State
		if err != nil || readJSON(name, &prev) != nil || prev.InstallDir != s.InstallDir ||
			prev.InstalledAt.IsZero() || !prev.InstalledAt.Before(record.InstalledAt) {
			break
		}
		if prev.ServiceAgentIDs != nil {
			ids = prev.ServiceAgentIDs
			break
		}
		if !prev.CanRollback {
			ids = agentIDs(prev.Agents)
			break
		}
		record = &prev
	}
	// A missing snapshot cannot authorize reconfiguring the entire history.
	// A new verified installation will populate the selection in that case.
	limitServiceAgents(s, ids)
}
