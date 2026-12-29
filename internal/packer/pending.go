package packer

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"orcabox/internal/localfs"
	"orcabox/internal/schema"
)

// Serialise writers across windows and processes. Keep the lock alongside
// the cache so deleting cached data cannot release or replace a live lock.
func lockCache(cache string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(cache), 0700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Clean(cache)+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = localfs.LockFile(lock); err != nil {
		lock.Close()
		return nil, fmt.Errorf("另一个窗口正在使用下载缓存，请稍后再试")
	}
	return lock, nil
}

// ClearCache removes verified assets, partial downloads and the saved selection.
func ClearCache(cache string) error {
	lock, err := lockCache(cache)
	if err != nil {
		return err
	}
	defer lock.Close()
	return os.RemoveAll(cache)
}

const pendingFile = "pending.json"

// A bootstrap request may still be reading while the next asset starts.
// Avoid Windows sharing conflicts with our own readers before replacing it.
var checkpointMu sync.RWMutex

func saveCheckpoint(cache string, p *checkpoint) error {
	checkpointMu.Lock()
	defer checkpointMu.Unlock()
	return localfs.AtomicJSON(filepath.Join(cache, pendingFile), p)
}

// Only persist the public request fields, display names and current asset key.
// Byte counts come from the file itself, even after an abrupt process exit.
type checkpoint struct {
	schema.PackRequest
	AgentNames []string `json:"agentNames"`
	Partial    string   `json:"partial,omitempty"`
	Batch      []string `json:"batch,omitempty"`
}

func validAssetKey(key string) bool {
	if len(key) != 64 && len(key) != 128 {
		return false
	}
	_, err := hex.DecodeString(key)
	return err == nil
}

func loadCheckpoint(cache string) *checkpoint {
	checkpointMu.RLock()
	defer checkpointMu.RUnlock()
	if !cacheDirectory(cache) {
		return nil
	}
	path := filepath.Join(cache, pendingFile)
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	if now, err := file.Stat(); err != nil || !os.SameFile(st, now) || !localfs.SingleLink(file) {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(file, 1<<20))
	var p checkpoint
	if err != nil || json.Unmarshal(data, &p) != nil || !filepath.IsAbs(p.OutputDir) {
		return nil
	}
	if p.Partial != "" && !validAssetKey(p.Partial) || len(p.Batch) > 2048 {
		return nil
	}
	for _, key := range p.Batch {
		if !validAssetKey(key) {
			return nil
		}
	}
	return &p
}

// Pending returns the most recent unfinished job without exposing internal
// paths, signed download links, or package configuration.
func Pending(cache string) *schema.PendingPack {
	p := loadCheckpoint(cache)
	if p == nil {
		return nil
	}
	result := &schema.PendingPack{PackRequest: p.PackRequest, AgentNames: p.AgentNames}
	// A completed download or verified import wins over a stale HTTP prefix.
	// Bootstrap only needs sizes, so never rescan npm's store or rehash blobs.
	keys := p.Batch
	if p.Partial != "" {
		keys = append(keys, p.Partial)
	}
	assets := filepath.Join(cache, "assets")
	fullOK, partialOK := cacheDirectory(assets), cacheDirectory(filepath.Join(cache, "partial"))
	seen := make(map[string]bool, len(keys))
	size := func(name string) int64 {
		if st, err := os.Lstat(name); err == nil && st.Mode().IsRegular() && st.Size() <= maxAssetBytes {
			return st.Size()
		}
		return 0
	}
	for _, key := range keys {
		if seen[key] {
			continue
		}
		seen[key] = true
		var n int64
		if fullOK {
			n = size(filepath.Join(assets, key))
		}
		if n == 0 && partialOK {
			n = size(partialPath(cache, key))
		}
		result.DownloadedBytes += n
	}
	return result
}

func (b *builder) beginCheckpoint(req schema.PackRequest) error {
	names := make([]string, 0, len(req.Recipes))
	for _, r := range req.Recipes {
		names = append(names, r.Name)
	}
	req.AgentIDs = append([]string{}, req.AgentIDs...)
	req.Recipes, req.Extras, req.CacheDir = nil, nil, ""
	p := &checkpoint{PackRequest: req, AgentNames: names}
	if old := loadCheckpoint(b.cache); old != nil &&
		old.PackType == req.PackType && old.OutputDir == req.OutputDir &&
		old.TargetOS == req.TargetOS && old.TargetArch == req.TargetArch &&
		slices.Equal(old.AgentIDs, req.AgentIDs) {
		// Keep the previous offset visible if metadata fetches fail on retry.
		p.Partial = old.Partial
		p.Batch = old.Batch
	}
	b.pending = p
	return saveCheckpoint(b.cache, p)
}

func (b *builder) trackAsset(want string) error {
	if b.pending == nil || b.pending.Partial == want {
		return nil
	}
	b.pending.Partial, b.pending.Batch = want, nil
	return saveCheckpoint(b.cache, b.pending)
}

func (b *builder) trackBatch(keys []string) error {
	if b.pending == nil || slices.Equal(keys, b.pending.Batch) {
		return nil
	}
	b.pending.Partial, b.pending.Batch = "", keys
	return saveCheckpoint(b.cache, b.pending)
}

func removeCheckpoint(cache string) error {
	checkpointMu.Lock()
	defer checkpointMu.Unlock()
	err := os.Remove(filepath.Join(cache, pendingFile))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// ForgetPending dismisses the saved job. Matching assets are still reusable.
func ForgetPending(cache string) error {
	lock, err := lockCache(cache)
	if err != nil {
		return err
	}
	defer lock.Close()
	return removeCheckpoint(cache)
}
