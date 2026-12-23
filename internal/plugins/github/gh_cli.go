package github

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

func defaultGHToken(ctx context.Context) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", "auth", "token")
	hideWindow(cmd)
	output, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if errors.Is(err, exec.ErrNotFound) {
			return "", errors.New("GitHub CLI (gh) is not installed; install it and run `gh auth login`")
		}
		return "", errors.New("could not get a GitHub token; run `gh auth login` and try again")
	}
	token := strings.TrimSpace(string(output))
	if token == "" {
		return "", errors.New("GitHub CLI returned no token; run `gh auth login` and try again")
	}
	return token, nil
}

func (p *Plugin) TestGHCLI(ctx context.Context) (string, error) {
	var token string
	var err error
	if p.GHTokenFunc != nil {
		token, err = p.GHTokenFunc(ctx)
	} else {
		token, err = defaultGHToken(ctx)
	}
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(token) == "" {
		return "", errors.New("GitHub CLI returned no token; run `gh auth login` and try again")
	}
	return strings.TrimSpace(token), nil
}
