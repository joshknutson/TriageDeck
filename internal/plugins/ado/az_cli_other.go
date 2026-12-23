//go:build !windows

package ado

import "os/exec"

func hideWindow(*exec.Cmd) {}
