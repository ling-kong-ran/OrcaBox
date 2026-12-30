package main

import "testing"

func TestWindowsVersion(t *testing.T) {
	for _, tc := range []struct{ tag, want string }{
		{"v0.1.1", "0.1.1.0"},
		{"v1.12.350-rc.2", "1.12.350.0"},
		{"65535.65535.65535+local", "65535.65535.65535.0"},
		{"dev", "0.0.0.0"},
	} {
		if got, err := windowsVersion(tc.tag); err != nil || got != tc.want {
			t.Errorf("windowsVersion(%q) = %q, %v, want %q", tc.tag, got, err, tc.want)
		}
	}
	for _, tag := range []string{"v65536.1.0", "v1.65536.0", "v1.0.65536"} {
		if _, err := windowsVersion(tag); err == nil {
			t.Errorf("accepted overflowing version %q", tag)
		}
	}
}
