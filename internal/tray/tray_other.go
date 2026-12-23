//go:build !windows

package tray

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
)

func IsStartupEnabled() (bool, error) {
	return false, nil
}

func SetStartupEnabled(bool, string) error {
	return fmt.Errorf("windows startup toggle is only supported on Windows")
}

func OpenBrowser(targetURL string) error {
	if targetURL == "" {
		return nil
	}
	command := "xdg-open"
	if runtime.GOOS == "darwin" {
		command = "open"
	}
	return exec.Command(command, targetURL).Start()
}

func Run(ctx context.Context, _ Options) error {
	<-ctx.Done()
	return nil
}
