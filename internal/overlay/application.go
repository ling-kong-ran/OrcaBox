package overlay

import (
	"archive/zip"
	"bytes"
	"debug/pe"
	"errors"
	"fmt"
	"os"
)

type application struct {
	embedded         *zip.Reader
	length           int64
	hasPECertificate bool
}

// Inspect only the running application, never a user-supplied sidecar. A PE
// certificate directory determines the export format, not trust in a signer.
func inspectApplication(f *os.File) (application, error) {
	var magic [2]byte
	if _, err := f.ReadAt(magic[:], 0); err != nil {
		return application{}, err
	}
	if string(magic[:]) == "MZ" {
		table, err := certificateTable(f)
		if err != nil {
			return application{}, fmt.Errorf("无法读取 Windows 应用的证书目录：%w", err)
		}
		if table != (pe.DataDirectory{}) {
			st, err := f.Stat()
			if err != nil {
				return application{}, err
			}
			// The security directory uses a file offset. Refuse an overlay
			// appended after signing, or one included before the signature.
			// Stripping either could break the signature, keeping it would
			// silently carry the previous team's configuration.
			off := int64(table.VirtualAddress)
			if off == 0 || off%8 != 0 || table.Size < 8 || off+int64(table.Size) != st.Size() {
				return application{}, errors.New("Windows 应用的证书边界异常，请使用原始发布版")
			}
			if embedded, err := hasLegacyFooter(f, off); err != nil {
				return application{}, err
			} else if embedded {
				return application{}, errors.New("已签名应用包含旧版内置方案，请使用原始发布版")
			}
			return application{length: st.Size(), hasPECertificate: true}, nil
		}
	}
	z, length, err := read(f)
	return application{embedded: z, length: length}, err
}

// A legacy ZIP ends with a 22-byte end-of-directory record, then our
// comment (marker + decimal length). A PE signer adds up to 7 alignment
// bytes. Check the footer directly so a damaged directory cannot hide it.
func hasLegacyFooter(f *os.File, end int64) (bool, error) {
	const record = 22
	b := make([]byte, min(end, int64(record+len(marker)+20+7)))
	if _, err := f.ReadAt(b, end-int64(len(b))); err != nil {
		return false, err
	}
	i := bytes.LastIndex(b, []byte(marker))
	return i >= record && string(b[i-record:i-record+4]) == "PK\x05\x06", nil
}

func certificateTable(f *os.File) (pe.DataDirectory, error) {
	image, err := pe.NewFile(f)
	if err != nil {
		return pe.DataDirectory{}, err
	}
	defer image.Close()
	switch h := image.OptionalHeader.(type) {
	case *pe.OptionalHeader32:
		return h.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_SECURITY], nil
	case *pe.OptionalHeader64:
		return h.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_SECURITY], nil
	default:
		return pe.DataDirectory{}, errors.New("不支持的 PE 文件头")
	}
}
