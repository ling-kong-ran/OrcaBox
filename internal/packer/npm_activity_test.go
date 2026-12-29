package packer

import (
	"strings"
	"testing"
	"time"
)

func TestNPMActivityCountsWorkWithoutKeepingAddresses(t *testing.T) {
	var a npmActivity
	for _, part := range []string{"npm htt", "p fetch GET 200 https://", strings.Repeat("x", 100000), "\r\nnpm http cache registry 6ms\nnpm notice hello\nnpm http fetch GET "} {
		if n, err := a.Write([]byte(part)); err != nil || n != len(part) {
			t.Fatal(n, err)
		}
	}
	if a.stalled(29*time.Second) || a.lastCount != 2 || len(a.prefix) > 16 || strings.Contains(string(a.prefix), "https") {
		t.Fatal("invalid activity accounting")
	}
	a.Write([]byte("200\n"))
	if a.stalled(41*time.Second) || a.lastCount != 3 || a.stalled(70*time.Second) || !a.stalled(71*time.Second) {
		t.Fatal("counted active resolution as stalled or missed stalled job")
	}
	var empty npmActivity
	if !empty.stalled(30 * time.Second) {
		t.Fatal("no progress deadline missing")
	}
}
