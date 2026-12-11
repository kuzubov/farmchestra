//go:build !windows

package camera

import "os/exec"

func hideWindow(*exec.Cmd) {}
