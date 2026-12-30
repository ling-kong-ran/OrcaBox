package installer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
	p := upgradePause{zip: zip, source: b.source, prompt: func(_, _ string) error {
		prompts++
		_, journalErr := os.Stat(filepath.Join(root, journalName))
		if (prompts == 1 && !errors.Is(journalErr, os.ErrNotExist)) || (prompts == 2 && journalErr != nil) || prompts > 2 {
			t.Fatalf("unexpected pause %d, journal error %v", prompts, journalErr)
		}
		if f.d.closeOrca || content(t, filepath.Join(root, stateName)) != f.previousState {
			t.Fatal("reused prior close authorization or published early")
		}
		f.busy = false
		return nil
	}}
	must(t, p.prepare(ctx, f.d, func() error { return planUpgrade(ctx, f.d, reporter(nil), f.ops) }))
	f.busy = true // A new instance appears between planning and the final gate.
	must(t, f.d.publish())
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
	p := upgradePause{zip: zip, stage: stage, source: b.source, prompt: func(message, log string) error {
		if !strings.Contains(log, "已保留") || message == "" {
			t.Fatal("missing resume explanation")
		}
		pauses++
		// The UI may read files or inspect the archive while waiting.
		_ = content(t, path)
		return nil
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
			p := upgradePause{zip: zip, source: info, stage: stage, prompt: func(_, _ string) error {
				switch action {
				case "replace content":
					put(t, path, "tampered")
					must(t, os.Chtimes(path, before.ModTime(), before.ModTime()))
				case "inject":
					put(t, path+".dll", "extra")
				case "delete":
					must(t, os.Remove(path))
				case "cancel":
					return context.Canceled
				}
				return nil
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
