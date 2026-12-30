//go:build darwin || linux

package installer

// Registered, in-place desktop upgrades are Windows-only.
func waitWithStageGuard(string, func() error) error { return errRetryChanged }
