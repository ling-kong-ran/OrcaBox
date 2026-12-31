package installer

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// BenchmarkExtract only measures opening, validating and staging a local
// bundle. It never launches its contents or changes the current profile.
func BenchmarkExtract(b *testing.B) {
	file := os.Getenv("ORCABOX_FULL_ZIP")
	if file == "" {
		b.Skip("set ORCABOX_FULL_ZIP to a local bundle")
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		stage, err := os.MkdirTemp(b.TempDir(), "payload-")
		if err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		z, err := openBundle(filepath.Clean(file))
		if err != nil {
			b.Fatal(err)
		}
		b.SetBytes(int64(z.expanded))
		err = z.extract(context.Background(), stage, false, reporter(nil))
		z.Close()
		b.StopTimer()
		if err != nil {
			b.Fatal(err)
		}
		if err = os.RemoveAll(stage); err != nil {
			b.Fatal(err)
		}
	}
}
