package installer

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"orcabox/internal/localfs"
	"orcabox/internal/schema"
)

// Simulate a process being interrupted at every rename boundary, both while
// upgrading and while rolling back. Recovery must itself be idempotent.
func TestRecoverInterruptedTransaction(t *testing.T) {
	for _, rollback := range []bool{false, true} {
		tx := transaction{
			Stage:    ".orcabox-prepare-123",
			Rollback: rollback,
			snapshot: snapshot{
				InstalledAt: time.Now().UTC(),
				Changes:     []change{{"agents/new", false, true}, {"agents/prior", true, true}, {stateName, true, true}},
			},
		}
		tx.Backup = "backups/" + tx.InstalledAt.Format(snapshotLayout)
		moves := tx.moves()
		for i := 0; i <= len(moves); i++ {
			t.Run(fmt.Sprintf("rollback=%v/steps=%d", rollback, i), func(t *testing.T) {
				dir := t.TempDir()
				before := map[string]string{}
				for _, c := range tx.Changes {
					if rollback {
						before[c.Path] = "live"
						if c.Had {
							before[tx.Backup+"/"+c.Path] = "restore"
						}
					} else {
						before[tx.Stage+"/"+c.Path] = "prepared"
						if c.Had {
							before[c.Path] = "live"
						}
					}
				}
				for name, data := range before {
					put(t, filepath.Join(dir, name), data)
				}
				must(t, localfs.AtomicJSON(filepath.Join(dir, journalName), tx))
				for _, m := range moves[:i] {
					must(t, rename(dir, m, false))
				}
				for j := 0; j < 2; j++ {
					must(t, recoverTransaction(dir))
				}
				for name, data := range before {
					if got := content(t, filepath.Join(dir, name)); got != data {
						t.Fatalf("%s: got %q, want %q", name, got, data)
					}
				}
			})
		}
	}
}

func TestRecoverInterruptedServiceRollback(t *testing.T) {
	tx := transaction{
		Stage: ".orcabox-prepare-123", Rollback: true,
		snapshot: snapshot{
			InstalledAt: time.Now().UTC(),
			Changes:     []change{{"bin", true, true}, {stateName, true, true}},
		},
		Refresh: []change{{"bin/codex", true, true}, {"bin/" + LauncherName(), false, true}},
	}
	tx.Backup = "backups/" + tx.InstalledAt.Format(snapshotLayout)
	must(t, tx.validate())
	moves := tx.moves()
	for i := 0; i <= len(moves); i++ {
		t.Run(fmt.Sprintf("steps=%d", i), func(t *testing.T) {
			dir := t.TempDir()
			before := map[string]string{
				"bin/codex": "live", "bin/personal": "user", stateName: "live state",
				tx.Backup + "/bin/codex": "prior", tx.Backup + "/bin/custom": "keep",
				tx.Backup + "/" + stateName:                 "prior state",
				tx.Stage + "/service/bin/codex":             "prepared",
				tx.Stage + "/service/bin/" + LauncherName(): "new launcher",
				tx.Stage + "/service/" + stateName:          "prepared state",
			}
			for name, value := range before {
				put(t, filepath.Join(dir, name), value)
			}
			must(t, localfs.AtomicJSON(filepath.Join(dir, journalName), tx))
			for _, m := range moves[:i] {
				must(t, rename(dir, m, false))
			}
			must(t, recoverTransaction(dir))
			for name, value := range before {
				if got := content(t, filepath.Join(dir, name)); got != value {
					t.Fatalf("lost %s after interruption at %d", name, i)
				}
			}
			if _, err := os.Lstat(filepath.Join(dir, tx.Backup, "bin", LauncherName())); !os.IsNotExist(err) {
				t.Fatal("a new launcher leaked into the backup")
			}
		})
	}
	for _, name := range []string{"bin", "../bin", "bin/../outside", "agents/codex", "orca", stateName, "bin/CODEX"} {
		bad := tx
		bad.Refresh = append(bad.Refresh, change{name, false, true})
		if bad.validate() == nil {
			t.Fatalf("accepted invalid launcher path %q", name)
		}
	}
}

func TestTransactionFailureRestoresPreviousFiles(t *testing.T) {
	dir := t.TempDir()
	stage := ".orcabox-prepare-123"
	tx := transaction{Stage: stage, snapshot: snapshot{
		InstalledAt: time.Now().UTC(),
		Changes:     []change{{"agents/prior", true, true}, {stateName, true, true}},
	}}
	tx.Backup = "backups/" + tx.InstalledAt.Format(snapshotLayout)
	put(t, filepath.Join(dir, "agents/prior", "run"), "old")
	put(t, filepath.Join(dir, stage, "agents/prior", "run"), "new")
	put(t, filepath.Join(dir, stateName), "old state")
	// The stage lacks its final state file.
	if err := tx.apply(dir, &schema.State{Isolated: true}); err == nil {
		t.Fatal("accepted incomplete transaction")
	}
	if got := content(t, filepath.Join(dir, "agents/prior", "run")); got != "old" {
		t.Fatal("agent was not restored")
	}
	if got := content(t, filepath.Join(dir, stateName)); got != "old state" {
		t.Fatal("state was not restored")
	}
}

func TestFailedFreshPublicationCanRetry(t *testing.T) {
	dir := t.TempDir()
	stage := ".orcabox-prepare-123"
	tx := transaction{Stage: stage, snapshot: snapshot{InstalledAt: time.Now().UTC(), Changes: []change{{"skills/builtin/team", false, true}, {stateName, false, true}}}}
	put(t, filepath.Join(dir, stage, "skills/builtin/team/SKILL.md"), "new skill")
	if err := tx.apply(dir, &schema.State{Isolated: true}); err == nil {
		t.Fatal("accepted an incomplete stage")
	}
	must(t, requireEmpty(dir))
	if got := content(t, filepath.Join(dir, stage, "skills/builtin/team/SKILL.md")); got != "new skill" {
		t.Fatal("payload lost")
	}
}

func TestInvalidJournalIsNotFollowed(t *testing.T) {
	dir := t.TempDir()
	tx := transaction{Stage: ".orcabox-prepare-123", snapshot: snapshot{
		InstalledAt: time.Now().UTC(), Changes: []change{{"../user", false, true}, {stateName, false, true}},
	}}
	put(t, filepath.Join(dir, stateName), "original")
	must(t, localfs.AtomicJSON(filepath.Join(dir, journalName), tx))
	if err := recoverTransaction(dir); err == nil {
		t.Fatal("accepted path escape")
	}
	if content(t, filepath.Join(dir, stateName)) != "original" {
		t.Fatal("changed active data")
	}
}

func TestManagedDirectoriesRejectLinks(t *testing.T) {
	root := t.TempDir()
	other := t.TempDir()
	if err := os.Symlink(other, filepath.Join(root, "skills")); err != nil {
		t.Skip("symlink creation not available", err)
	}
	if _, err := localPath(root, "skills/builtin/writer"); err == nil {
		t.Fatal("symlink in managed directory was followed")
	}
}
