package clidetect

import (
	"os/exec"
	"sync"
	"time"
)

type DetectedCLIs struct {
	Az       bool `json:"az"`
	SF       bool `json:"sf"`
	GH       bool `json:"gh"`
	Claude   bool `json:"claude"`
	Copilot  bool `json:"copilot"`
	AGY      bool `json:"agy"`
	OpenCode bool `json:"opencode"`
	Gemini   bool `json:"gemini"`
}

func (d DetectedCLIs) DetectedAIProviders() []string {
	providers := make([]string, 0, 5)
	for _, entry := range []struct {
		ok   bool
		name string
	}{{d.Claude, "claude"}, {d.Copilot, "copilot"}, {d.OpenCode, "opencode"}, {d.AGY, "agy"}, {d.Gemini, "gemini"}} {
		if entry.ok {
			providers = append(providers, entry.name)
		}
	}
	return providers
}

type LookPathFunc func(string) (string, error)

var cache struct {
	sync.Mutex
	value     DetectedCLIs
	expiresAt time.Time
}

func Detect() DetectedCLIs { return detectCached(time.Now(), exec.LookPath) }

func detectCached(now time.Time, lookPath LookPathFunc) DetectedCLIs {
	cache.Lock()
	defer cache.Unlock()
	if now.Before(cache.expiresAt) { return cache.value }
	cache.value = DetectUncachedWith(lookPath)
	cache.expiresAt = now.Add(60 * time.Second)
	return cache.value
}

func DetectUncached() DetectedCLIs { return DetectUncachedWith(exec.LookPath) }

func DetectUncachedWith(lookPath LookPathFunc) DetectedCLIs {
	if lookPath == nil { lookPath = exec.LookPath }
	_, azErr := lookPath("az")
	_, sfErr := lookPath("sf")
	_, ghErr := lookPath("gh")
	_, claudeErr := lookPath("claude")
	_, copilotErr := lookPath("copilot")
	_, agyErr := lookPath("agy")
	_, opencodeErr := lookPath("opencode")
	_, geminiErr := lookPath("gemini")
	return DetectedCLIs{Az: azErr == nil, SF: sfErr == nil, GH: ghErr == nil, Claude: claudeErr == nil, Copilot: copilotErr == nil, AGY: agyErr == nil, OpenCode: opencodeErr == nil, Gemini: geminiErr == nil}
}