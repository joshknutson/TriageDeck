package updater

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultRepo       = "joshknutson/TriageDeck"
	defaultAPIBaseURL = "https://api.github.com"
	defaultCacheTTL   = 6 * time.Hour
	defaultTimeout    = 8 * time.Second
)

// Status describes the result of the most recent update check.
type Status struct {
	CurrentVersion  string    `json:"current_version"`
	LatestVersion   string    `json:"latest_version,omitempty"`
	UpdateAvailable bool      `json:"update_available"`
	ReleaseURL      string    `json:"release_url,omitempty"`
	ReleaseName     string    `json:"release_name,omitempty"`
	ReleaseNotes    string    `json:"release_notes,omitempty"`
	PublishedAt     string    `json:"published_at,omitempty"`
	AssetName       string    `json:"asset_name,omitempty"`
	AssetURL        string    `json:"asset_url,omitempty"`
	ChecksumURL     string    `json:"checksum_url,omitempty"`
	CanSelfUpdate   bool      `json:"can_self_update"`
	CheckedAt       time.Time `json:"checked_at,omitempty"`
	Error           string    `json:"error,omitempty"`
}

// Checker checks GitHub Releases and tags for a newer version.
type Checker struct {
	Repo           string
	CurrentVersion string
	APIBaseURL     string
	HTTPClient     *http.Client
	CacheTTL       time.Duration

	mu     sync.Mutex
	cached Status
}

// New creates a checker configured for the TriageDeck GitHub repository.
func New(currentVersion string) *Checker {
	return &Checker{
		Repo:           defaultRepo,
		CurrentVersion: currentVersion,
		APIBaseURL:     defaultAPIBaseURL,
		HTTPClient:     &http.Client{Timeout: defaultTimeout},
		CacheTTL:       defaultCacheTTL,
	}
}

// Status returns a thread-safe snapshot of the last known status.
func (c *Checker) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	status := c.cached
	status.CurrentVersion = c.CurrentVersion
	return status
}

// Check checks for a newer release, reusing a successful cached result unless forced.
func (c *Checker) Check(ctx context.Context, force bool) (Status, error) {
	c.mu.Lock()
	if !force && c.cached.Error == "" && !c.cached.CheckedAt.IsZero() &&
		c.CacheTTL > 0 && time.Since(c.cached.CheckedAt) < c.CacheTTL {
		status := c.cached
		status.CurrentVersion = c.CurrentVersion
		c.mu.Unlock()
		return status, nil
	}
	c.mu.Unlock()

	status := Status{CurrentVersion: c.CurrentVersion}
	latest, err := c.check(ctx, &status)
	status.CheckedAt = time.Now()
	if err != nil {
		status.Error = err.Error()
	} else {
		status.LatestVersion = latest
		status.UpdateAvailable = IsNewer(c.CurrentVersion, latest)
	}
	status.CanSelfUpdate = status.UpdateAvailable && status.AssetURL != "" && c.CurrentVersion != "dev"

	c.mu.Lock()
	c.cached = status
	c.mu.Unlock()
	return status, err
}

type releaseResponse struct {
	TagName     string         `json:"tag_name"`
	HTMLURL     string         `json:"html_url"`
	Name        string         `json:"name"`
	Body        string         `json:"body"`
	PublishedAt string         `json:"published_at"`
	Assets      []releaseAsset `json:"assets"`
}

type releaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type tagResponse struct {
	Name string `json:"name"`
}

func (c *Checker) check(ctx context.Context, status *Status) (string, error) {
	repo := strings.Trim(c.Repo, "/")
	if repo == "" {
		repo = defaultRepo
	}
	apiBase := strings.TrimRight(c.APIBaseURL, "/")
	if apiBase == "" {
		apiBase = defaultAPIBaseURL
	}
	base := apiBase + "/repos/" + repo

	var release releaseResponse
	code, err := c.getJSON(ctx, base+"/releases/latest", &release)
	if err != nil {
		if code != http.StatusNotFound {
			return "", err
		}
		return c.checkTags(ctx, base, repo, status)
	}
	if strings.TrimSpace(release.TagName) == "" {
		return "", fmt.Errorf("GitHub release response is missing tag_name")
	}
	status.ReleaseURL = release.HTMLURL
	status.ReleaseName = release.Name
	status.ReleaseNotes = release.Body
	status.PublishedAt = release.PublishedAt
	status.AssetName = releaseAssetName(release.TagName, runtime.GOOS, runtime.GOARCH)
	for _, asset := range release.Assets {
		switch asset.Name {
		case status.AssetName:
			status.AssetURL = asset.BrowserDownloadURL
		case "checksums.txt":
			status.ChecksumURL = asset.BrowserDownloadURL
		}
	}
	return release.TagName, nil
}

func releaseAssetName(version, goos, goarch string) string {
	version = strings.TrimPrefix(strings.TrimSpace(version), "v")
	extension := ".tar.gz"
	if goos == "windows" {
		extension = ".zip"
	}
	return "triagedeck_" + version + "_" + goos + "_" + goarch + extension
}

func (c *Checker) checkTags(ctx context.Context, base, repo string, status *Status) (string, error) {
	var tags []tagResponse
	if _, err := c.getJSON(ctx, base+"/tags?per_page=10", &tags); err != nil {
		return "", err
	}
	var latest string
	latestIsPrerelease := true
	for _, tag := range tags {
		isPrerelease := strings.Contains(tag.Name, "-")
		if !validVersion(tag.Name) {
			continue
		}
		if latest == "" {
			latest = tag.Name
			latestIsPrerelease = isPrerelease
			continue
		}
		isNewer := IsNewer(latest, tag.Name)
		sameVersion := !isNewer && !IsNewer(tag.Name, latest)
		if isNewer || sameVersion && latestIsPrerelease && !isPrerelease {
			latest = tag.Name
			latestIsPrerelease = isPrerelease
		}
	}
	if latest == "" {
		return "", fmt.Errorf("GitHub returned no valid version tags")
	}
	status.ReleaseURL = "https://github.com/" + repo + "/releases/tag/" + url.PathEscape(latest)
	status.ReleaseName = latest
	status.AssetName = releaseAssetName(latest, runtime.GOOS, runtime.GOARCH)
	return latest, nil
}

func (c *Checker) getJSON(ctx context.Context, endpoint string, destination any) (int, error) {
	client := c.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultTimeout}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, fmt.Errorf("create GitHub request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "TriageDeck/"+c.CurrentVersion)

	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("request GitHub update information: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, fmt.Errorf("GitHub returned HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(destination); err != nil {
		return resp.StatusCode, fmt.Errorf("decode GitHub response: %w", err)
	}
	return resp.StatusCode, nil
}

// IsNewer reports whether latest has a greater major, minor, or patch version.
// A leading v and prerelease/build suffixes are ignored.
func IsNewer(current, latest string) bool {
	currentParts, ok := parseVersion(current)
	if !ok {
		return false
	}
	latestParts, ok := parseVersion(latest)
	if !ok {
		return false
	}
	for i := range currentParts {
		if latestParts[i] != currentParts[i] {
			return latestParts[i] > currentParts[i]
		}
	}
	return false
}

func validVersion(version string) bool {
	_, ok := parseVersion(version)
	return ok
}

func parseVersion(version string) ([3]uint64, bool) {
	version = strings.TrimSpace(version)
	version = strings.TrimPrefix(version, "v")
	if suffix := strings.IndexAny(version, "-+"); suffix >= 0 {
		version = version[:suffix]
	}
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return [3]uint64{}, false
	}
	var parsed [3]uint64
	for i, part := range parts {
		if part == "" {
			return [3]uint64{}, false
		}
		value, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return [3]uint64{}, false
		}
		parsed[i] = value
	}
	return parsed, true
}
