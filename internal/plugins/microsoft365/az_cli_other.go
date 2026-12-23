//go:build !windows

package microsoft365

import "os/exec"

func hideWindow(*exec.Cmd) {}
