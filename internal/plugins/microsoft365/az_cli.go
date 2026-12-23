package microsoft365

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

var execErrNotFound = exec.ErrNotFound

func defaultAzToken(ctx context.Context) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "az", "account", "get-access-token",
		"--resource", "https://graph.microsoft.com", "--query", "accessToken", "-o", "tsv")
	hideWindow(cmd)
	output, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if errors.Is(err, exec.ErrNotFound) {
			return "", exec.ErrNotFound
		}
		return "", err
	}
	return strings.TrimSpace(string(output)), nil
}
