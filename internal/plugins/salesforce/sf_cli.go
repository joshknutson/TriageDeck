package salesforce

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

func runSFCLI(ctx context.Context, args ...string) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sf", args...)
	cmd.Env = append(os.Environ(), "SF_DISABLE_AUTOUPDATE=true", "SF_NO_COLOR=true")
	hideWindow(cmd)
	output, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, exec.ErrNotFound) {
			return nil, errors.New("Salesforce CLI (sf) is not installed; install it and run `sf org login web`")
		}
		return nil, errors.New("Salesforce CLI command failed; run `sf org login web` and try again")
	}
	return output, nil
}

func listSFOrgs(ctx context.Context) ([]SFOrg, error) {
	output, err := runSFCLI(ctx, "org", "list", "--json")
	if err != nil {
		return nil, err
	}
	return parseSFOrgs(output)
}

func parseSFOrgs(output []byte) ([]SFOrg, error) {
	var response struct {
		Result struct {
			NonScratchOrgs []sfOrgJSON `json:"nonScratchOrgs"`
			ScratchOrgs    []sfOrgJSON `json:"scratchOrgs"`
			Other          []sfOrgJSON `json:"other"`
		} `json:"result"`
	}
	if err := json.Unmarshal(output, &response); err != nil {
		return nil, fmt.Errorf("decode Salesforce CLI org list: %w", err)
	}
	orgs := make([]SFOrg, 0,
		len(response.Result.NonScratchOrgs)+len(response.Result.ScratchOrgs)+len(response.Result.Other))
	for _, list := range [][]sfOrgJSON{
		response.Result.NonScratchOrgs, response.Result.ScratchOrgs, response.Result.Other,
	} {
		for _, org := range list {
			orgs = append(orgs, org.toOrg())
		}
	}
	return orgs, nil
}

func pickBestSFOrg(orgs []SFOrg) string {
	for _, org := range orgs {
		if org.IsDefault && org.Connected {
			if org.Alias != "" {
				return org.Alias
			}
			if org.Username != "" {
				return org.Username
			}
		}
	}
	for _, org := range orgs {
		if org.Connected {
			if org.Alias != "" {
				return org.Alias
			}
			if org.Username != "" {
				return org.Username
			}
		}
	}
	for _, org := range orgs {
		if org.Alias != "" {
			return org.Alias
		}
		if org.Username != "" {
			return org.Username
		}
	}
	return ""
}

func isRedactedToken(token string) bool {
	trimmed := strings.TrimSpace(token)
	if trimmed == "" || strings.ContainsAny(trimmed, " \t\r\n") {
		return true
	}
	lower := strings.ToLower(trimmed)
	return strings.Contains(lower, "redacted") ||
		strings.HasPrefix(trimmed, "[") ||
		strings.HasPrefix(trimmed, "<")
}

func testSFCLI(ctx context.Context, targetOrg string) (SFAuthInfo, error) {
	return testSFCLIWith(ctx, targetOrg, runSFCLI, listSFOrgs)
}

func testSFCLIWith(ctx context.Context, targetOrg string, run func(context.Context, ...string) ([]byte, error), list func(context.Context) ([]SFOrg, error)) (SFAuthInfo, error) {
	args := []string{"org", "display", "--json"}
	targetOrg = strings.TrimSpace(targetOrg)
	resolvedOrg := targetOrg
	if targetOrg != "" {
		args = append(args, "--target-org", targetOrg)
	}
	output, err := run(ctx, args...)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "not installed") {
			return SFAuthInfo{}, err
		}
		if targetOrg == "" && list != nil {
			if orgs, listErr := list(ctx); listErr == nil {
				if fallback := pickBestSFOrg(orgs); fallback != "" {
					if retryOut, retryErr := run(ctx, "org", "display", "--json", "--target-org", fallback); retryErr == nil {
						output = retryOut
						err = nil
						resolvedOrg = fallback
					}
				}
			}
		}
		if err != nil {
			return SFAuthInfo{}, fmt.Errorf("no authenticated Salesforce org is available; run `sf org login web`: %w", err)
		}
	}
	info, err := parseSFAuthInfo(output)
	if err != nil {
		return SFAuthInfo{}, err
	}
	if resolvedOrg == "" {
		if info.Alias != "" {
			resolvedOrg = info.Alias
		} else {
			resolvedOrg = info.Username
		}
	}
	if isRedactedToken(info.AccessToken) {
		info.AccessToken = ""
		tokArgs := []string{"org", "auth", "show-access-token", "--json", "--no-prompt"}
		if resolvedOrg != "" {
			tokArgs = append(tokArgs, "--target-org", resolvedOrg)
		}
		if tokOut, tokErr := run(ctx, tokArgs...); tokErr == nil {
			if tok := parseSFAccessToken(tokOut); !isRedactedToken(tok) {
				info.AccessToken = tok
			}
		}
	}
	return info, nil
}

func parseSFAccessToken(output []byte) string {
	var response struct {
		Result struct {
			AccessToken string `json:"accessToken"`
		} `json:"result"`
	}
	if err := json.Unmarshal(output, &response); err != nil {
		return ""
	}
	return strings.TrimSpace(response.Result.AccessToken)
}

func queryCasesViaSFCLI(ctx context.Context, targetOrg, soql string) ([]caseRecord, error) {
	return queryCasesViaSFCLIWith(ctx, targetOrg, soql, runSFCLI)
}

func queryCasesViaSFCLIWith(ctx context.Context, targetOrg, soql string, run func(context.Context, ...string) ([]byte, error)) ([]caseRecord, error) {
	args := []string{"data", "query", "--query", soql, "--json"}
	if targetOrg = strings.TrimSpace(targetOrg); targetOrg != "" {
		args = append(args, "--target-org", targetOrg)
	}
	output, err := run(ctx, args...)
	if err != nil {
		return nil, fmt.Errorf("query Salesforce cases via sf CLI: %w", err)
	}
	var response struct {
		Result struct {
			Records []caseRecord `json:"records"`
		} `json:"result"`
	}
	if err := json.Unmarshal(output, &response); err != nil {
		return nil, fmt.Errorf("decode sf CLI case query response: %w", err)
	}
	return response.Result.Records, nil
}

func parseSFAuthInfo(output []byte) (SFAuthInfo, error) {
	var response struct {
		Result struct {
			AccessToken string `json:"accessToken"`
			InstanceURL string `json:"instanceUrl"`
			Username    string `json:"username"`
			Alias       string `json:"alias"`
		} `json:"result"`
	}
	if err := json.Unmarshal(output, &response); err != nil {
		return SFAuthInfo{}, fmt.Errorf("decode Salesforce CLI org display: %w", err)
	}
	result := response.Result
	if strings.TrimSpace(result.InstanceURL) == "" {
		return SFAuthInfo{}, errors.New("no authenticated Salesforce org is available; run `sf org login web` and select a default org")
	}
	accessToken := strings.TrimSpace(result.AccessToken)
	if isRedactedToken(accessToken) {
		accessToken = ""
	}
	return SFAuthInfo{
		Alias: result.Alias, Username: result.Username,
		InstanceURL: result.InstanceURL, AccessToken: accessToken,
	}, nil
}

type sfOrgJSON struct {
	Alias                   string `json:"alias"`
	Username                string `json:"username"`
	InstanceURL             string `json:"instanceUrl"`
	IsDefault               bool   `json:"isDefault"`
	IsDefaultUsername       bool   `json:"isDefaultUsername"`
	IsDefaultDevHubUsername bool   `json:"isDefaultDevHubUsername"`
	Connected               bool   `json:"connected"`
	ConnectedStatus         string `json:"connectedStatus"`
}

func (org sfOrgJSON) toOrg() SFOrg {
	return SFOrg{
		Alias: org.Alias, Username: org.Username, InstanceURL: org.InstanceURL,
		IsDefault: org.IsDefault || org.IsDefaultUsername || org.IsDefaultDevHubUsername,
		Connected: org.Connected || strings.EqualFold(org.ConnectedStatus, "connected"),
	}
}
