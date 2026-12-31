package installer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"orcabox/internal/schema"
)

func TestStopOrcaPermissionRequiresConfirmedUpgrade(t *testing.T) {
	for _, req := range []schema.InstallRequest{
		{StopOrcaBackground: true},
		{StopOrcaBackground: true, CloseOrca: true},
		{StopOrcaBackground: true, UpgradeOrca: true},
		{StopOrcaBackground: true, UpgradeOrca: true, CloseOrca: true, Isolated: true},
	} {
		err := Install(context.Background(), req, nil)
		if err == nil || !strings.Contains(err.Error(), "确认退出") {
			t.Fatalf("unexpected request accepted: %+v, %v", req, err)
		}
	}
}

func TestRetryPreflightDoesNotAcceptChangesOrIgnoreCancellation(t *testing.T) {
	for _, action := range []string{"continue", "cancel", "changed", "replaced", "no client", "non-retryable"} {
		t.Run(action, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			zip := filepath.Join(t.TempDir(), "offline.zip")
			put(t, zip, "package")
			file, err := os.Open(zip)
			must(t, err)
			info, err := file.Stat()
			must(t, err)
			must(t, file.Close())
			paused, checked := 0, 0
			p := upgradePause{zip: zip, source: info, prompt: func(message, line string, canStop bool) (bool, error) {
				paused++
				if canStop || !strings.Contains(line, "尚未展开") || message == "" {
					t.Fatal(line)
				}
				switch action {
				case "cancel":
					cancel()
				case "changed":
					put(t, zip, "different package")
				case "replaced":
					must(t, os.Rename(zip, zip+".old"))
					put(t, zip, "package")
					must(t, os.Chtimes(zip, info.ModTime(), info.ModTime()))
				}
				return false, nil
			}}
			if action == "no client" {
				p.prompt = nil
			}
			fatal := errors.New("signature failure")
			err = p.check(ctx, func() error {
				checked++
				if action == "non-retryable" {
					return fatal
				}
				if checked == 1 {
					return fmt.Errorf("busy: %w", errOrcaRunning)
				}
				return nil
			})
			expected := map[string]error{
				"cancel": context.Canceled, "changed": errRetryChanged, "replaced": errRetryChanged,
				"no client": errOrcaRunning, "non-retryable": fatal,
			}
			if !errors.Is(err, expected[action]) || (checked == 2) != (action == "continue") ||
				(paused == 0) != (action == "no client" || action == "non-retryable") {
				t.Fatalf("checked=%d paused=%d err=%v", checked, paused, err)
			}
		})
	}
}
