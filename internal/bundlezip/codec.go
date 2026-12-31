// Package bundlezip configures compression for offline payloads and their
// local dependency cache. Application overlays use ordinary Deflate ZIPs.
package bundlezip

import (
	"archive/zip"
	"io"
	"path"
	"strings"

	"github.com/klauspost/compress/flate"
	"github.com/klauspost/compress/zstd"
)

const (
	Zstandard = zstd.ZipMethodWinZip // ZIP method 93
	window    = 8 << 20
)

func Supported(method uint16) bool {
	return method == zip.Store || method == zip.Deflate || method == Zstandard
}

// Keep already compressed installers and assets byte-for-byte. For small
// files the cost of a new Zstd frame and match table outweighs the savings.
func Method(name string, size int64) uint16 {
	if size < 80 || strings.HasPrefix(name, "orca/") {
		return zip.Store
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".zip", ".gz", ".xz", ".jpg", ".jpeg", ".png", ".woff2", ".webp", ".mp4", ".tgz", ".bz2", ".zst", ".7z", ".br", ".gif", ".avif":
		return zip.Store
	}
	if size >= 256<<10 {
		return Zstandard
	}
	return zip.Deflate
}

func ConfigureWriter(z *zip.Writer) {
	// A zip.Writer handles one entry at a time. Reuse its deflater across
	// thousands of small files without retaining a process-wide encoder.
	var deflater *flate.Writer
	z.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) {
		if deflater == nil {
			var err error
			deflater, err = flate.NewWriter(w, 5)
			return deflater, err
		}
		deflater.Reset(w)
		return deflater, nil
	})
	z.RegisterCompressor(Zstandard, zstd.ZipCompressor(
		zstd.WithEncoderLevel(zstd.SpeedBetterCompression),
		zstd.WithWindowSize(window), zstd.WithEncoderConcurrency(2),
		zstd.WithEncoderCRC(false), // ZIP CRC and per-file SHA-256 are both checked.
	))
}

// Install the decoder only on readers of OrcaBox archives. A bounded window
// prevents a forged frame header from allocating an arbitrary dictionary.
func ConfigureReader(z *zip.Reader) {
	z.RegisterDecompressor(Zstandard, zstd.ZipDecompressor(
		zstd.WithDecoderMaxWindow(window), zstd.WithDecoderLowmem(true),
	))
}
