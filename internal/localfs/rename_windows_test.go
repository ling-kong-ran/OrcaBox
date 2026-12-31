package localfs

import (
	"context"
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"testing"
)

func TestRetryRename(t *testing.T) {
	for _, tc := range []struct {
		scenario      string
		want          error
		calls, checks int
	}{
		{"transient", nil, 3, 2},
		{"cancel", context.Canceled, 1, 0},
		{"changed", os.ErrInvalid, 1, 1},
		{"collision", windows.ERROR_ALREADY_EXISTS, 1, 0},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls, checks := 0, 0
			err := RetryRename(ctx, func() error {
				calls++
				switch {
				case tc.scenario == "collision":
					return windows.ERROR_ALREADY_EXISTS
				case tc.scenario == "cancel":
					cancel()
				case calls == 2:
					return windows.ERROR_SHARING_VIOLATION
				case calls > 2:
					return nil
				}
				return &os.LinkError{Op: "rename", Err: windows.ERROR_ACCESS_DENIED}
			}, func() error {
				checks++
				if tc.scenario == "changed" {
					return os.ErrInvalid
				}
				return nil
			})
			if !errors.Is(err, tc.want) || calls != tc.calls || checks != tc.checks {
				t.Fatalf("calls=%d checks=%d err=%v", calls, checks, err)
			}
		})
	}
}
