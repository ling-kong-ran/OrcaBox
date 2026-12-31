package bundlezip

import (
	"archive/zip"
	"bytes"
	"io"
	"testing"
)

func TestMethodAndRoundTrip(t *testing.T) {
	var packed bytes.Buffer
	w := zip.NewWriter(&packed)
	ConfigureWriter(w)
	files := []struct {
		name   string
		data   []byte
		method uint16
	}{
		{"orca/signed.exe", bytes.Repeat([]byte("wrapped"), 65000), zip.Store},
		{"other/already.tgz", bytes.Repeat([]byte("tgz"), 90555), zip.Store},
		{"agents/one/cli.exe", bytes.Repeat([]byte("executable"), 55123), Zstandard},
		{"agents/two/script.js", bytes.Repeat([]byte("var name;"), 33544), Zstandard},
		{"plugins/theme/plugin.json", bytes.Repeat([]byte("color"), 124), zip.Deflate},
		{"commands/m/command.md", []byte("tiny"), zip.Store},
		{"manifest.json", bytes.Repeat([]byte("a"), 270), zip.Deflate},
	}
	for _, v := range files {
		method := Method(v.name, int64(len(v.data)))
		if method != v.method || !Supported(method) {
			t.Fatal("bad method", v.name, method)
		}
		f, err := w.CreateHeader(&zip.FileHeader{Name: v.name, Method: method})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write(v.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := zip.NewReader(bytes.NewReader(packed.Bytes()), int64(packed.Len()))
	if err != nil {
		t.Fatal(err)
	}
	ConfigureReader(r)
	if len(r.File) != len(files) || Supported(99) {
		t.Fatal("invalid index")
	}
	for i, item := range r.File {
		f, err := item.Open()
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(f)
		if err != nil || !bytes.Equal(got, files[i].data) {
			t.Fatal(item.Name, err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		if item.Method == Zstandard && item.CompressedSize64 >= item.UncompressedSize64 {
			t.Fatal("no compression")
		}
	}
}
