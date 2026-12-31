package installer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A confirmed upgrade can finish without a second dialog if only hidden
// processes outlive the desktop. Reopening it invalidates that consent.
func TestVerifiedUpgradeStopsOnlyWithFreshConsent(t *testing.T) {
	ctx := context.Background()
	f := newUpgradeFixture(t, false)
	zip := fixture("full", "1.4.326").archive(t)
	b, err := openBundle(zip)
	must(t, err)
	defer b.Close()
	requested := time.Now().Add(-time.Minute)
	f.d.closeOrca, f.d.stopOrcaBefore = true, requested
	f.d.backupOrcaData = false
	f.busy = true
	closes, prompts, stops := 0, 0, 0
	var offered time.Time
	f.ops.running = func(registeredDesktop) (desktopUse, error) {
		return desktopUse{gui: f.busy, visible: f.busy && closes == 0}, nil
	}
	f.ops.activity = func(exe string, quit bool) (bool, error) {
		closes++
		if !quit || exe != f.current.gui || closes != 1 || !slices.Contains(f.calls, "verify staged") {
			t.Fatal("unverified or repeated close")
		}
		return false, nil // no window remains
	}
	f.ops.stop = func(_ context.Context, target registeredDesktop, before time.Time) error {
		stops++
		if !f.busy || target != f.current || closes != 1 || slices.Contains(f.calls, "apply") {
			t.Fatal("stopped the wrong process or stopped after update")
		}
		switch stops {
		case 1:
			if before != requested || prompts != 0 {
				t.Fatal("initial confirmation was lost")
			}
		case 2:
			if prompts != 2 || !before.After(requested) || before.After(offered) {
				t.Fatal("old or unconfirmed stop permission was reused")
			}
		default:
			t.Fatal("repeated stop")
		}
		f.busy = false
		return nil
	}
	p := upgradePause{zip: zip, source: b.source, prompt: func(message, line string, canStop bool) (bool, error) {
		prompts++
		offered = time.Now()
		if !canStop || !strings.Contains(message, "后台") || !strings.Contains(line, "已保留") ||
			prompts > 2 || !f.d.stopOrcaBefore.IsZero() || f.d.closeOrca || stops != 1 {
			t.Fatalf("unexpected prompt %d: %s", prompts, message)
		}
		return prompts == 2, nil // choose 'check only' once, then explicitly stop
	}}
	must(t, p.prepare(ctx, f.d, func() error { return planUpgrade(ctx, f.d, reporter(nil), f.ops) }))
	if stops != 1 || !f.d.stopOrcaBefore.IsZero() || f.d.closeOrca {
		t.Fatal("stale consent reached publication")
	}
	f.busy = true
	must(t, f.d.publish(nil))
	if stops != 2 || prompts != 2 || closes != 1 || !f.d.stopOrcaBefore.IsZero() || !slices.Contains(f.calls, "apply") {
		t.Fatalf("stops=%d prompts=%d closes=%d calls=%v", stops, prompts, closes, f.calls)
	}
}

func TestStopCannotBypassSetupOrStageChecks(t *testing.T) {
	ctx := context.Background()
	f := newUpgradeFixture(t, false)
	f.d.closeOrca, f.d.stopOrcaBefore = true, time.Now()
	f.ops.stop = func(context.Context, registeredDesktop, time.Time) error {
		t.Fatal("stop invoked with an invalid setup")
		return nil
	}
	f.ops.running = func(registeredDesktop) (desktopUse, error) {
		t.Fatal("inspected processes before verifying setup")
		return desktopUse{}, nil
	}
	put(t, f.staged, "modified")
	if err := planUpgrade(ctx, f.d, reporter(nil), f.ops); err == nil {
		t.Fatal("invalid setup accepted")
	}
	zip := fixture("full", "1.4.326").archive(t)
	b, err := openBundle(zip)
	must(t, err)
	defer b.Close()
	p := upgradePause{zip: zip, source: b.source, prompt: func(_, _ string, canStop bool) (bool, error) {
		if !canStop {
			t.Fatal("missing background action")
		}
		put(t, f.staged, "changed while waiting")
		return true, nil
	}}
	checks := 0
	err = p.prepare(ctx, f.d, func() error {
		checks++
		return errOrcaBackground
	})
	if checks != 1 || !errors.Is(err, errRetryChanged) || !f.d.stopOrcaBefore.IsZero() {
		t.Fatalf("stale authorization: checks=%d, err=%v", checks, err)
	}
}

// Exercise both pause points with a real deployment journal. All desktop
// operations are fakes. An opted-in full bundle is only unpacked, never run.
func TestRetryAcrossPreparationAndPublication(t *testing.T) {
	ctx := context.Background()
	f := newUpgradeFixture(t, false)
	zip := os.Getenv("ORCABOX_FULL_ZIP")
	if zip == "" {
		zip = fixture("full", "1.4.326").archive(t)
	}
	b, err := openBundle(zip)
	must(t, err)
	defer b.Close()
	agent := filepath.Join(f.d.stage, "agents", "demo")
	// The test publishes only the files that have actually been verified.
	must(t, b.extract(ctx, agent, false, reporter(nil)))
	f.d.changed["agents/demo"] = true
	before, err := os.Open(agent)
	must(t, err)
	identity, err := before.Stat()
	must(t, err)
	must(t, before.Close())
	f.busy, f.d.closeOrca = true, true
	closes, prompts := 0, 0
	f.ops.activity = func(_ string, quit bool) (bool, error) {
		if !quit {
			t.Fatal("unexpected poll after failed close request")
		}
		closes++
		return true, errors.New("simulated failed close")
	}
	root := f.d.state.InstallDir
	p := upgradePause{zip: zip, source: b.source, prompt: func(_, _ string, canStop bool) (bool, error) {
		prompts++
		_, journalErr := os.Stat(filepath.Join(root, journalName))
		if (prompts == 1 && !errors.Is(journalErr, os.ErrNotExist)) || (prompts == 2 && journalErr != nil) || prompts > 2 {
			t.Fatalf("unexpected pause %d, journal error %v", prompts, journalErr)
		}
		if canStop || f.d.closeOrca || content(t, filepath.Join(root, stateName)) != f.previousState {
			t.Fatal("reused prior close authorization or published early")
		}
		f.busy = false
		return false, nil
	}}
	must(t, p.prepare(ctx, f.d, func() error { return planUpgrade(ctx, f.d, reporter(nil), f.ops) }))
	f.busy = true // A new instance appears between planning and the final gate.
	must(t, f.d.publish(nil))
	after, err := os.Stat(filepath.Join(root, "agents", "demo"))
	must(t, err)
	if !os.SameFile(identity, after) || closes != 1 || prompts != 2 {
		t.Fatalf("lost staged files or repeated consent: %d closes, %d prompts", closes, prompts)
	}
	for _, op := range []string{"backup", "apply"} {
		var count int
		for _, call := range f.calls {
			if call == op {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("%s called %d times", op, count)
		}
	}
	t.Logf("published %d staged files after two pauses, one backup, one upgrade", len(b.manifest.Files))
}

func TestVerifiedStageContinuesWithoutExtractingAgain(t *testing.T) {
	ctx := context.Background()
	zip := fixture("full", "1.4.326").archive(t)
	b, err := openBundle(zip)
	must(t, err)
	defer b.Close()
	stage := t.TempDir()
	var logs int
	must(t, b.extract(ctx, stage, false, func(percent int, message, line string) {
		if strings.Contains(line, "离线包已校验") {
			logs++
		}
	}))
	initial := logs
	path := filepath.Join(stage, "agents/codex/src/cli.js")
	file, err := os.Stat(path)
	must(t, err)
	tries, pauses := 0, 0
	p := upgradePause{zip: zip, prepared: &deployment{stage: stage}, source: b.source, prompt: func(message, log string, canStop bool) (bool, error) {
		if canStop || !strings.Contains(log, "已保留") || message == "" {
			t.Fatal("missing resume explanation")
		}
		pauses++
		// The UI may read files or inspect the archive while waiting.
		_ = content(t, path)
		return false, nil
	}}
	must(t, p.check(ctx, func() error {
		tries++
		switch tries {
		case 1:
			return errDesktopBusy
		case 2:
			return errOrcaRunning
		}
		return nil
	}))
	after, err := os.Stat(path)
	must(t, err)
	if tries != 3 || pauses != 2 || initial == 0 || logs != initial || !os.SameFile(file, after) {
		t.Fatalf("restarted the installation: %d checks, %d prompts, %d/%d logs", tries, pauses, logs, initial)
	}
}

func TestUntrustedChangeWhileWaitingStopsUpgrade(t *testing.T) {
	for _, action := range []string{"replace content", "inject", "delete", "cancel"} {
		t.Run(action, func(t *testing.T) {
			zip := fixture("full", "1.4.326").archive(t)
			info, err := os.Stat(zip)
			must(t, err)
			stage := t.TempDir()
			path := filepath.Join(stage, "agents/demo/bin/app.exe")
			put(t, path, "original")
			before, err := os.Stat(path)
			must(t, err)
			p := upgradePause{zip: zip, source: info, prepared: &deployment{stage: stage}, prompt: func(_, _ string, _ bool) (bool, error) {
				switch action {
				case "replace content":
					put(t, path, "tampered")
					must(t, os.Chtimes(path, before.ModTime(), before.ModTime()))
				case "inject":
					put(t, path+".dll", "extra")
				case "delete":
					must(t, os.Remove(path))
				case "cancel":
					return false, context.Canceled
				}
				return true, nil
			}}
			checked := 0
			err = p.check(context.Background(), func() error {
				checked++
				if checked > 1 {
					t.Fatal("retried with an invalid staging directory")
				}
				return errDesktopStatus
			})
			want := errRetryChanged
			if action == "cancel" {
				want = context.Canceled
			}
			if !errors.Is(err, want) {
				t.Fatalf("got %v, expected %v", err, want)
			}
		})
	}
}

// The write-time event for a folder may arrive later than extraction.
// A following file write must still be seen, even at equal size and mtime.
func TestStageGuardDirectoryNotifications(t *testing.T) {
	stage := t.TempDir()
	dir := filepath.Join(stage, "agents", "测试")
	path := filepath.Join(dir, "payload")
	put(t, path, "original")
	before, err := os.Stat(path)
	must(t, err)
	changeFolder := func() error {
		mt := time.Now().Add(-time.Hour)
		return os.Chtimes(dir, mt, mt)
	}
	must(t, waitWithStageGuard(stage, changeFolder))
	err = waitWithStageGuard(stage, func() error {
		must(t, changeFolder())
		must(t, changeFolder())
		put(t, path, "modified")
		return os.Chtimes(path, before.ModTime(), before.ModTime())
	})
	if !errors.Is(err, errRetryChanged) {
		t.Fatal("a late directory event masked a same-length file write")
	}
	for _, buf := range [][]byte{nil, {0}, make([]byte, 12), {0, 0, 0, 0, 3, 0, 0, 0, 255, 255, 255, 255}} {
		if onlyDirectoryDates(stage, buf) {
			t.Fatal("accepted a malformed change record")
		}
	}
}
