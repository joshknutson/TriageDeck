//go:build !windows

package salesforce

import "os/exec"

func hideWindow(*exec.Cmd) {}
