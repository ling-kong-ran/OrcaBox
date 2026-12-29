//go:build !windows

package packer

import "os/exec"

func hideWindow(cmd *exec.Cmd) {}
