//go:build windows || darwin || linux

package installer

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestOrcaPeerIdentity(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// On Windows the kernel reports the spelling used to launch the image,
	// which can include an 8.3 name in the Go build directory.
	if runtime.GOOS != "windows" {
		self, err = filepath.EvalSymlinks(self)
		if err != nil {
			t.Fatal(err)
		}
	}
	other := filepath.Join(t.TempDir(), filepath.Base(self))
	if err := os.WriteFile(other, []byte("different application"), 0600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name    string
		pid     int
		desktop string
		want    string
	}{
		{"verified", os.Getpid(), self, "verified"},
		{"wrong pid", os.Getpid() + 1, self, ""},
		{"same filename in another directory", os.Getpid(), other, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ln, kind, addr := listenOrcaTestPeer(t)
			type received struct {
				data string
				err  error
			}
			done := make(chan received, 1)
			go func() {
				server, err := ln.Accept()
				if err != nil {
					done <- received{err: err}
					return
				}
				defer server.Close()
				if err := server.SetReadDeadline(time.Now().Add(4 * time.Second)); err != nil {
					done <- received{err: err}
					return
				}
				b, err := io.ReadAll(io.LimitReader(server, 64))
				done <- received{string(b), err}
			}()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			client, err := dialOrcaPeer(ctx, kind, addr, tc.pid, tc.desktop)
			if tc.want != "" {
				if err != nil {
					t.Fatal(err)
				}
				_, err = io.WriteString(client, tc.want)
				client.Close()
				if err != nil {
					t.Fatal(err)
				}
			} else {
				if client != nil {
					client.Close()
					t.Fatal("unverified connection returned")
				}
				if !errors.Is(err, errOrcaPeer) {
					t.Fatalf("unexpected error: %v", err)
				}
			}
			select {
			case got := <-done:
				if got.err != nil || got.data != tc.want {
					t.Fatalf("received %q, %v; want %q", got.data, got.err, tc.want)
				}
			case <-ctx.Done():
				t.Fatal("peer remained connected")
			}
		})
	}
}

func TestOrcaPeerRejectsInvalidMetadata(t *testing.T) {
	_, kind, addr := listenOrcaTestPeer(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for _, tc := range []struct {
		kind    string
		pid     int
		desktop string
	}{
		{"tcp", os.Getpid(), exe},
		{kind, 0, exe},
		{kind, os.Getpid(), filepath.Base(exe)},
	} {
		if c, err := dialOrcaPeer(ctx, tc.kind, addr, tc.pid, tc.desktop); c != nil || !errors.Is(err, errOrcaPeer) {
			if c != nil {
				c.Close()
			}
			t.Errorf("invalid metadata accepted or dial attempted: %v", err)
		}
	}
	cancel()
	if c, err := dialOrcaPeer(ctx, kind, addr, os.Getpid(), exe); c != nil || !errors.Is(err, context.Canceled) {
		if c != nil {
			c.Close()
		}
		t.Errorf("expected cancellation: %v", err)
	}
}
