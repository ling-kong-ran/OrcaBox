package overlay

import (
	"context"
	"debug/macho"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"orcabox/internal/localfs"
	"orcabox/internal/schema"
)

// codesign adds a signature blob after the ZIP. Limit ZIP discovery to
// the unsigned region without relying on a fixed signature size.
func archiveEnd(f *os.File, size int64) int64 {
	m, err := macho.NewFile(f)
	if err != nil {
		return size
	} // standard ZIP companion
	defer m.Close()
	const lcCodeSignature = 0x1d
	for _, cmd := range m.Loads {
		p := cmd.Raw()
		if len(p) < 16 || m.ByteOrder.Uint32(p) != lcCodeSignature {
			continue
		}
		off := int64(m.ByteOrder.Uint32(p[8:]))
		length := int64(m.ByteOrder.Uint32(p[12:]))
		if off > 0 && off+length == size {
			return off
		}
	}
	return size
}

func signedExport(src *os.File, base int64, dir, name string, b schema.Builtin) (string, error) {
	work, err := os.MkdirTemp(dir, ".orcabox-sign-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	temp := filepath.Join(work, name)
	dst := filepath.Join(dir, name+"-User")
	if _, e := os.Lstat(dst); e == nil {
		dst += "-" + localfs.ID()[:8]
	}
	st, err := src.Stat()
	if err != nil {
		return "", err
	}
	if err = localfs.NewFile(temp, io.NewSectionReader(src, 0, st.Size()), 0700, st.Size()); err != nil {
		return "", err
	}
	sign := func(args ...string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		return exec.CommandContext(ctx, "/usr/bin/codesign", append(args, temp)...).Run()
	}
	if archiveEnd(src, st.Size()) < st.Size() {
		if err = sign("--remove-signature"); err != nil {
			return "", err
		}
	}
	f, err := os.OpenFile(temp, os.O_RDWR, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	off, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return "", err
	}
	if base < off {
		if err = f.Truncate(base); err != nil {
			return "", err
		}
		off, err = f.Seek(0, io.SeekEnd)
		if err != nil {
			return "", err
		}
	}
	if err = writePack(f, off, b); err != nil {
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	if err = sign("--force", "--sign", "-"); err != nil {
		return "", err
	}
	if err = sign("--verify", "--strict"); err != nil {
		return "", err
	}
	// Some versions of the signing utility cannot preserve a trailing archive.
	// In this case the caller will keep the original executable and a sidecar.
	reader, err := os.Open(temp)
	if err != nil {
		return "", err
	}
	defer reader.Close()
	z, got, err := read(reader)
	if err != nil || z == nil || got != off {
		return "", errors.New("重签后无法验证内置资产")
	}
	if err = os.Link(temp, dst); err != nil {
		return "", err
	}
	return dst, nil
}
