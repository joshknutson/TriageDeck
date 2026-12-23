package clidetect

import (
	"os/exec"
	"sync"
	"time"
)

type DetectedCLIs struct {
	Az bool `json:"az"`
	SF bool `json:"sf"`
	GH bool `json:"gh"`
}

type LookPathFunc func(string) (string, error)

var cache struct {
	sync.Mutex
	value     DetectedCLIs
	expiresAt time.Time
}

func Detect() DetectedCLIs {
	return detectCached(time.Now(), exec.LookPath)
}

func detectCached(now time.Time, lookPath LookPathFunc) DetectedCLIs {
	cache.Lock()
	defer cache.Unlock()
	if now.Before(cache.expiresAt) {
		return cache.value
	}
	cache.value = DetectUncachedWith(lookPath)
	cache.expiresAt = now.Add(60 * time.Second)
	return cache.value
}

func DetectUncached() DetectedCLIs {
	return DetectUncachedWith(exec.LookPath)
}

func DetectUncachedWith(lookPath LookPathFunc) DetectedCLIs {
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	_, azErr := lookPath("az")
	_, sfErr := lookPath("sf")
	_, ghErr := lookPath("gh")
	return DetectedCLIs{Az: azErr == nil, SF: sfErr == nil, GH: ghErr == nil}
}
