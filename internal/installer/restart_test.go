package installer

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestOpenDesktopConsent(t *testing.T) {
	for _, tc := range []struct {
		name                string
		running, confirm    bool
		wantStart, wantQuit int
		wantErr             error
	}{
		{"stopped", false, false, 1, 0, nil},
		{"stopped before consent", false, true, 1, 0, nil},
		{"needs consent", true, false, 0, 0, ErrRestartRequired},
		{"confirmed", true, true, 1, 1, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			starts, quits := 0, 0
			running := tc.running
			activity := func(exe string, quit bool) (bool, error) {
				if exe != "selected" {
					t.Fatal("wrong target")
				}
				if quit {
					quits++
					return true, nil
				}
				if quits > 0 {
					running = false
				}
				return running, nil
			}
			err := openDesktop(context.Background(), "selected", tc.confirm, activity, func() error {
				if running {
					t.Fatal("launched before the previous process exited")
				}
				starts++
				return nil
			})
			if !errors.Is(err, tc.wantErr) || starts != tc.wantStart || quits != tc.wantQuit {
				t.Fatalf("err %v, starts %d, closes %d", err, starts, quits)
			}
		})
	}
}

func TestDesktopGracefulQuit(t *testing.T) {
	never := func() error { t.Fatal("unexpected launch"); return nil }
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := openDesktop(ctx, "desktop", true, nil, never); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled launch", err)
	}
	calls := 0
	stillOpen := func(_ string, quit bool) (bool, error) {
		if quit {
			calls++
		}
		return true, nil
	}
	if err := waitForDesktopExit(context.Background(), "desktop", stillOpen, time.Millisecond); !errors.Is(err, errDesktopBusy) || calls != 1 {
		t.Fatal("unconfirmed exit must time out without repeated close requests", calls, err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	interrupted := func(_ string, quit bool) (bool, error) {
		if quit {
			cancel()
		}
		return true, nil
	}
	if err := openDesktop(ctx, "desktop", true, interrupted, never); !errors.Is(err, context.Canceled) {
		t.Fatal("aborted restart", err)
	}
	for i, want := range []error{errDesktopStatus, errDesktopQuit, errDesktopStatus} {
		calls = 0
		fail := func(_ string, _ bool) (bool, error) {
			calls++
			if calls == i+1 {
				return false, errors.New("internal failure")
			}
			return true, nil
		}
		if err := openDesktop(context.Background(), "desktop", true, fail, never); !errors.Is(err, want) {
			t.Fatalf("step %d: got %v, want %v", i, err, want)
		}
	}
}
