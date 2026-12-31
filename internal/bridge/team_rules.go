package bridge

import (
	"bytes"
	"path/filepath"
	"regexp"

	"orcabox/internal/extensions"
	"orcabox/internal/schema"
)

func recordedDocument(rel string, f documentFile, state *schema.State) string {
	if f.override != "" && state != nil && state.ExtensionFiles[f.override].Hash != "" {
		return f.override
	}
	return rel
}

// Prefer an existing higher-priority instruction file without creating an
// override that would mask the default. Undo uses the exact original target.
func activeDocument(home, rel string, f documentFile, old *schema.State, undo bool) (string, error) {
	if f.override == "" {
		return rel, nil
	}
	if undo {
		return recordedDocument(rel, f, old), nil
	}
	name, err := nativeTarget(home, nativeFile{Path: f.override})
	if err != nil {
		return f.override, err
	}
	current, err := readNativeFile(name)
	if err != nil || current.info != nil {
		return f.override, err
	}
	return rel, nil
}

var backupBatch = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[a-f0-9]{8}$`)

// Restore the real pre-update bytes (possibly empty or non-UTF-8), not a
// reconstruction from an earlier ZIP. Only the batch identifier comes from
// the state. Never remove a file merely because a recipe names its path.
func restoreDocument(name, backup, rel string, before chatFile, prev schema.ExtensionReceipt) error {
	if prev.Hash == "" || !prev.Created && prev.BackupID == "" {
		return nil
	}
	if before.info == nil || extensions.Digest(before.data) != prev.Hash {
		return errChatChanged
	}
	if prev.Created {
		if prev.BackupID != "" || prev.BackupHash != "" {
			return errNativeBackup
		}
		return retireDocument(name, backup, rel, before, true)
	}
	if !backupBatch.MatchString(prev.BackupID) {
		return errNativeBackup
	}
	original, err := readNativeFile(filepath.Join(filepath.Dir(backup), prev.BackupID, filepath.FromSlash(rel)))
	if err != nil || original.info == nil || extensions.Digest(original.data) != prev.BackupHash {
		return errNativeBackup
	}
	if bytes.Equal(before.data, original.data) {
		return nil
	}
	if len(original.data) == 0 {
		return retireDocument(name, backup, rel, before, false)
	}
	_, err = commitNative([]nativeChange{{name: name, relative: rel, before: before, after: original.data}}, backup)
	return err
}

// A packaged skill may temporarily hide an earlier generated fallback.
// Re-publish only into a still-vacant slot or over the exact original
// restored when it was hidden. A manual edit always wins on rollback.
func resumeFallback(home, backup, rel string, receipt schema.ExtensionReceipt, f documentFile) error {
	if len(f.body) == 0 || extensions.Digest(f.body) != receipt.Hash {
		return errChatChanged
	}
	name, err := nativeTarget(home, nativeFile{Path: rel})
	if err != nil {
		return err
	}
	before, err := readNativeFile(name)
	if err != nil {
		return err
	}
	if bytes.Equal(before.data, f.body) {
		return nil
	}
	if receipt.Created {
		if before.info != nil {
			return errChatChanged
		}
	} else if before.info == nil || !backupBatch.MatchString(receipt.BackupID) || extensions.Digest(before.data) != receipt.BackupHash {
		return errChatChanged
	}
	_, err = commitNative([]nativeChange{{name: name, relative: rel, before: before, after: f.body}}, backup)
	return err
}
