package ado

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

const adoResourceID = "499b84ac-1321-427f-aa17-267ca6975798"

func defaultAzToken(ctx context.Context) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "az", "account", "get-access-token",
		"--resource", adoResourceID, "--query", "accessToken", "-o", "tsv")
	hideWindow(cmd)
	output, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if errors.Is(err, exec.ErrNotFound) {
			return "", errors.New("Azure CLI (az) is not installed; install it and run `az login`")
		}
		return "", errors.New("could not get an Azure DevOps access token; run `az login` and try again")
	}
	token := strings.TrimSpace(string(output))
	if token == "" {
		return "", errors.New("Azure CLI returned no access token; run `az login` and try again")
	}
	return token, nil
}

func (p *Plugin) TestAzCLI(ctx context.Context) (string, error) {
	var token string
	var err error
	if p.AzTokenFunc != nil {
		token, err = p.AzTokenFunc(ctx)
	} else {
		token, err = defaultAzToken(ctx)
	}
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(token) == "" {
		return "", errors.New("Azure CLI returned no access token; run `az login` and try again")
	}
	return strings.TrimSpace(token), nil
}
