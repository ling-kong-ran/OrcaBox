package installer

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"orcabox/internal/bridge"
	"orcabox/internal/localfs"
	"orcabox/internal/schema"
)

const (
	gatewayPending = "pending"
	gatewaySynced  = "synced"
	gatewayFailed  = "failed"
)

// The deployment is authoritative even if the local Orca process is stopped.
// Only a successfully published, non-isolated deployment may contact the GUI.
func syncRunningOrca(s *schema.State) {
	if s.Isolated || s.GatewaySync != gatewayPending {
		return
	}
	exe, err := selectDesktop(s, desktopGUI)
	if err != nil {
		return
	}
	active, err := desktopStatus(exe, false)
	if err != nil || !active {
		return
	}
	syncAgentSettings(context.Background(), s, exe, false)
}

func syncAgentSettings(parent context.Context, s *schema.State, exe string, starting bool) {
	// One batch for the entire catalog, with a separate cold-start budget.
	timeout := 20 * time.Second
	if starting {
		timeout += 20 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), timeout)
	defer cancel()
	key, err := bridge.ReadServiceKey(s)
	s.GatewaySync = gatewayFailed
	if err != nil || key == "" && s.Gateway == "" {
		return
	}
	if err = bridge.SyncOrcaGateway(ctx, s, key, exe, dialOrcaPeer, starting); err == nil {
		s.GatewaySync = gatewaySynced
		s.OrcaModel = s.Model
	}
}

func saveSyncState(s *schema.State) error {
	if err := localfs.AtomicJSON(filepath.Join(s.InstallDir, stateName), s); err != nil {
		return errors.New("已保存服务配置，无法记录 Orca 的同步状态，请重新检查")
	}
	return nil
}
