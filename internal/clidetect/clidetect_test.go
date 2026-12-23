package clidetect

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestDetectUncachedWith(t *testing.T) {
	var names []string
	got := DetectUncachedWith(func(name string) (string, error) {
		names = append(names, name)
		if name == "az" || name == "gh" {
			return "C:\\tools\\" + name + ".exe", nil
		}
		return "", errors.New("not found")
	})
	if !reflect.DeepEqual(names, []string{"az", "sf", "gh"}) {
		t.Fatalf("lookups = %#v", names)
	}
	if got != (DetectedCLIs{Az: true, GH: true}) {
		t.Fatalf("detected = %+v", got)
	}
}

func TestDetectCachesForSixtySeconds(t *testing.T) {
	cache.Lock()
	oldValue, oldExpires := cache.value, cache.expiresAt
	cache.value = DetectedCLIs{}
	cache.expiresAt = time.Time{}
	cache.Unlock()
	t.Cleanup(func() {
		cache.Lock()
		cache.value, cache.expiresAt = oldValue, oldExpires
		cache.Unlock()
	})
	calls := 0
	lookPath := func(name string) (string, error) {
		calls++
		return name, nil
	}
	now := time.Now()
	first := detectCached(now, lookPath)
	second := detectCached(now.Add(59*time.Second), lookPath)
	if first != (DetectedCLIs{Az: true, SF: true, GH: true}) || first != second || calls != 3 {
		t.Fatalf("first=%+v second=%+v lookups=%d", first, second, calls)
	}
	third := detectCached(now.Add(61*time.Second), lookPath)
	if third != first || calls != 6 {
		t.Fatalf("expired detection=%+v lookups=%d", third, calls)
	}
}
