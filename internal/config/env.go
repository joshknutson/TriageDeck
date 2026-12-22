package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// EnvStore manages reading and safely updating a local .env file while also honoring OS env vars.
type EnvStore struct {
	mu   sync.RWMutex
	path string
	vals map[string]string
}

// NewEnvStore loads key=value pairs from path (if it exists) into memory and OS environment
// without overwriting variables already set in the process environment.
func NewEnvStore(path string) (*EnvStore, error) {
	if strings.TrimSpace(path) == "" {
		path = ".env"
	}
	s := &EnvStore{
		path: path,
		vals: make(map[string]string),
	}
	if err := s.Reload(); err != nil {
		return nil, err
	}
	return s, nil
}

// Path returns the configured .env file path.
func (s *EnvStore) Path() string {
	return s.path
}

// Reload parses the .env file from disk. Missing files are treated as empty.
func (s *EnvStore) Reload() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	parsed, err := parseEnvFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.vals = make(map[string]string)
			return nil
		}
		return err
	}
	s.vals = parsed
	for k, v := range parsed {
		if _, exists := os.LookupEnv(k); !exists {
			_ = os.Setenv(k, v)
		}
	}
	return nil
}

// Get returns the value for key, checking .env-saved overrides and OS environment variables.
func (s *EnvStore) Get(key string) string {
	s.mu.RLock()
	v, ok := s.vals[key]
	s.mu.RUnlock()
	if ok && strings.TrimSpace(v) != "" {
		return v
	}
	return os.Getenv(key)
}

// IsSet reports whether key has a non-empty value.
func (s *EnvStore) IsSet(key string) bool {
	return strings.TrimSpace(s.Get(key)) != ""
}

// SetMany updates multiple keys in the .env file atomically, preserving comments and unrelated keys,
// and updates the in-process environment immediately so plugins can use new tokens without restart.
func (s *EnvStore) SetMany(updates map[string]string) error {
	if len(updates) == 0 {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	cleanUpdates := make(map[string]string, len(updates))
	for k, v := range updates {
		key := strings.TrimSpace(k)
		if key == "" || strings.ContainsAny(key, "=\r\n ") {
			return fmt.Errorf("invalid env key %q", k)
		}
		cleanUpdates[key] = strings.TrimSpace(v)
	}

	var lines []string
	raw, err := os.ReadFile(s.path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read %q: %w", s.path, err)
	}
	if len(raw) > 0 {
		scanner := bufio.NewScanner(strings.NewReader(string(raw)))
		for scanner.Scan() {
			lines = append(lines, scanner.Text())
		}
	}

	written := make(map[string]bool, len(cleanUpdates))
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		eq := strings.IndexByte(trimmed, '=')
		if eq <= 0 {
			continue
		}
		k := strings.TrimSpace(trimmed[:eq])
		k = strings.TrimPrefix(k, "export ")
		k = strings.TrimSpace(k)
		if newVal, ok := cleanUpdates[k]; ok {
			lines[i] = fmt.Sprintf("%s=%s", k, formatEnvValue(newVal))
			written[k] = true
		}
	}

	var missingKeys []string
	for k := range cleanUpdates {
		if !written[k] {
			missingKeys = append(missingKeys, k)
		}
	}
	sort.Strings(missingKeys)
	if len(missingKeys) > 0 {
		if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "" {
			lines = append(lines, "")
		}
		for _, k := range missingKeys {
			lines = append(lines, fmt.Sprintf("%s=%s", k, formatEnvValue(cleanUpdates[k])))
		}
	}

	content := strings.Join(lines, "\n") + "\n"
	dir := filepath.Dir(s.path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create env dir: %w", err)
		}
	}

	tmpPath := s.path + ".tmp"
	if err := os.WriteFile(tmpPath, []byte(content), 0o600); err != nil {
		return fmt.Errorf("write temp env file: %w", err)
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		// On Windows os.Rename may fail if target exists and is locked; fall back to direct write.
		_ = os.Remove(tmpPath)
		if err2 := os.WriteFile(s.path, []byte(content), 0o600); err2 != nil {
			return fmt.Errorf("write env file: %w", err2)
		}
	}

	for k, v := range cleanUpdates {
		s.vals[k] = v
		_ = os.Setenv(k, v)
	}
	return nil
}

func parseEnvFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	res := make(map[string]string)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:eq])
		val := strings.TrimSpace(line[eq+1:])
		if len(val) >= 2 {
			if (val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'') {
				val = val[1 : len(val)-1]
			}
		}
		res[key] = val
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return res, nil
}

func formatEnvValue(v string) string {
	if v == "" {
		return ""
	}
	if strings.ContainsAny(v, " \t#\"'") {
		escaped := strings.ReplaceAll(v, `"`, `\"`)
		return `"` + escaped + `"`
	}
	return v
}
