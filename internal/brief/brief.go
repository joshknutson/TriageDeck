package brief

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/joshknutson/TriageDeck/internal/clidetect"
	"github.com/joshknutson/TriageDeck/internal/config"
	"github.com/joshknutson/TriageDeck/internal/plugins"
	"github.com/joshknutson/TriageDeck/internal/store"
)

const (
	EnvEnabled         = "AI_BRIEF_ENABLED"
	EnvProvider        = "AI_BRIEF_PROVIDER"
	EnvAutoInterval    = "AI_BRIEF_AUTO_INTERVAL"
	EnvOnlyIfChanged   = "AI_BRIEF_ONLY_IF_CHANGED"
	EnvUrgentInterrupt = "AI_BRIEF_URGENT_INTERRUPT"

	maxPromptItems      = 120
	maxSummaryChars     = 200
	maxUrgentItems      = 5
	maxEasyWinItems     = 5
	maxSlippingItems    = 3
	defaultCLITimeout   = 90 * time.Second
	defaultUrgentWindow = 5 * time.Minute
)

var (
	ErrDisabled       = errors.New("AI daily brief is disabled")
	ErrNoCLIProvider  = errors.New("no supported AI CLI found on PATH (claude, copilot, opencode, agy, gemini)")
	ErrAlreadyRunning = errors.New("AI daily brief generation is already in progress")
)

type Config struct {
	Enabled         bool   `json:"enabled"`
	Provider        string `json:"provider"`
	AutoInterval    string `json:"auto_interval"`
	OnlyIfChanged   bool   `json:"only_if_changed"`
	UrgentInterrupt bool   `json:"urgent_interrupt"`
}

func LoadConfig(lookup func(string) string) Config {
	if lookup == nil {
		lookup = func(string) string { return "" }
	}
	cfg := Config{
		Enabled:         parseBool(lookup(EnvEnabled), false),
		Provider:        normalizeProvider(lookup(EnvProvider)),
		AutoInterval:    normalizeInterval(lookup(EnvAutoInterval)),
		OnlyIfChanged:   parseBool(lookup(EnvOnlyIfChanged), true),
		UrgentInterrupt: parseBool(lookup(EnvUrgentInterrupt), true),
	}
	return cfg
}

func parseBool(raw string, def bool) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return def
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return def
	}
}

func normalizeProvider(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "auto":
		return "auto"
	case "claude", "copilot", "opencode", "agy", "gemini":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "auto"
	}
}

func normalizeInterval(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "30m", "2h", "daily":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "manual"
	}
}

func boolString(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

func PickProvider(preferred string, detected clidetect.DetectedCLIs) (string, error) {
	available := detected.DetectedAIProviders()
	if len(available) == 0 {
		return "", ErrNoCLIProvider
	}
	pref := normalizeProvider(preferred)
	if pref == "auto" {
		return available[0], nil
	}
	for _, name := range available {
		if name == pref {
			return name, nil
		}
	}
	return "", fmt.Errorf("selected AI CLI %q is not installed on PATH", pref)
}

type BriefItem struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	Title  string `json:"title"`
	Reason string `json:"reason"`
}

type Brief struct {
	Provider         string      `json:"provider"`
	Summary          string      `json:"summary"`
	Urgent           []BriefItem `json:"urgent"`
	EasyWins         []BriefItem `json:"easy_wins"`
	Slipping         []BriefItem `json:"slipping"`
	ItemsHash        string      `json:"items_hash"`
	UrgentIDs        []string    `json:"urgent_ids"`
	UrgentAlert      bool        `json:"urgent_alert"`
	UrgentAlertCount int         `json:"urgent_alert_count"`
	ItemCount        int         `json:"item_count"`
	GeneratedAt      time.Time   `json:"generated_at"`
}

type StatusView struct {
	Enabled           bool       `json:"enabled"`
	Provider          string     `json:"provider"`
	ActiveProvider    string     `json:"active_provider,omitempty"`
	AutoInterval      string     `json:"auto_interval"`
	OnlyIfChanged     bool       `json:"only_if_changed"`
	UrgentInterrupt   bool       `json:"urgent_interrupt"`
	DetectedProviders []string   `json:"detected_providers"`
	HasBrief          bool       `json:"has_brief"`
	UrgentAlert       bool       `json:"urgent_alert"`
	UrgentAlertCount  int        `json:"urgent_alert_count"`
	GeneratedAt       *time.Time `json:"generated_at,omitempty"`
	Running           bool       `json:"running"`
	LastError         string     `json:"last_error,omitempty"`
	NewSinceCount     int        `json:"new_since_count"`
}

func HashItems(items []plugins.Item) string {
	lines := make([]string, 0, len(items))
	for _, item := range items {
		lines = append(lines, fmt.Sprintf("%s|%s|%s|%s",
			item.ID,
			string(item.Priority),
			strings.TrimSpace(item.Status),
			item.SourceUpdatedAt.UTC().Format(time.RFC3339),
		))
	}
	sort.Strings(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:])
}

func UrgentItemIDs(items []plugins.Item) []string {
	ids := make([]string, 0)
	for _, item := range items {
		if item.Priority == plugins.PriorityCritical || item.Priority == plugins.PriorityHigh {
			ids = append(ids, item.ID)
		}
	}
	sort.Strings(ids)
	return ids
}

func newUrgentIDs(prevIDs, currIDs []string) []string {
	seen := make(map[string]struct{}, len(prevIDs))
	for _, id := range prevIDs {
		seen[id] = struct{}{}
	}
	added := make([]string, 0)
	for _, id := range currIDs {
		if _, ok := seen[id]; !ok {
			added = append(added, id)
		}
	}
	return added
}

type promptItem struct {
	ID        string `json:"id"`
	Source    string `json:"source"`
	Kind      string `json:"kind,omitempty"`
	Priority  string `json:"priority"`
	Status    string `json:"status,omitempty"`
	Title     string `json:"title"`
	UpdatedAt string `json:"updated_at,omitempty"`
	Summary   string `json:"summary,omitempty"`
}

func BuildPrompt(items []plugins.Item) string {
	sorted := make([]plugins.Item, len(items))
	copy(sorted, items)
	sort.SliceStable(sorted, func(i, j int) bool {
		wi, wj := priorityWeight(sorted[i].Priority), priorityWeight(sorted[j].Priority)
		if wi != wj {
			return wi < wj
		}
		return sorted[i].SourceUpdatedAt.After(sorted[j].SourceUpdatedAt)
	})
	if len(sorted) > maxPromptItems {
		sorted = sorted[:maxPromptItems]
	}

	digest := make([]promptItem, 0, len(sorted))
	for _, item := range sorted {
		summary := strings.TrimSpace(strings.ReplaceAll(item.Summary, "\n", " "))
		if len(summary) > maxSummaryChars {
			summary = summary[:maxSummaryChars] + "..."
		}
		updated := ""
		if !item.SourceUpdatedAt.IsZero() {
			updated = item.SourceUpdatedAt.UTC().Format("2006-01-02T15:04Z")
		}
		digest = append(digest, promptItem{
			ID:        item.ID,
			Source:    item.PluginID,
			Kind:      item.Kind,
			Priority:  string(item.Priority),
			Status:    item.Status,
			Title:     item.Title,
			UpdatedAt: updated,
			Summary:   summary,
		})
	}
	payload, _ := json.Marshal(digest)

	return `You are generating a concise daily triage brief from active work queue items.
Respond with ONLY a valid JSON object matching this exact schema (no markdown fences, no extra text):
{
  "summary": "2-3 sentence overview of what matters most right now",
  "urgent": [{"id": "<exact item id>", "reason": "<short <= 14 words why it needs attention now>"}],
  "easy_wins": [{"id": "<exact item id>", "reason": "<short <= 14 words why it is quick to clear>"}],
  "slipping": [{"id": "<exact item id>", "reason": "<short <= 14 words why it risks getting missed>"}]
}
Rules:
- Use ONLY exact "id" values from the JSON list below.
- Include at most 5 items in "urgent", 5 in "easy_wins", and 3 in "slipping".
- Do not repeat the same id across sections unless essential.
- Prioritize outages, client-down cases, critical/high stale items, and aging PR reviews in "urgent".
- Treat small PR reviews, quick replies, or low-effort asks as "easy_wins".
- Treat older medium/high items sitting untouched behind newer work as "slipping".

Active items JSON:
` + string(payload)
}

func priorityWeight(p plugins.Priority) int {
	switch p {
	case plugins.PriorityCritical:
		return 0
	case plugins.PriorityHigh:
		return 1
	case plugins.PriorityMedium:
		return 2
	case plugins.PriorityLow:
		return 3
	default:
		return 4
	}
}

type rawBriefPayload struct {
	Summary  string `json:"summary"`
	Urgent   []struct {
		ID     string `json:"id"`
		Reason string `json:"reason"`
	} `json:"urgent"`
	EasyWins []struct {
		ID     string `json:"id"`
		Reason string `json:"reason"`
	} `json:"easy_wins"`
	Slipping []struct {
		ID     string `json:"id"`
		Reason string `json:"reason"`
	} `json:"slipping"`
}

func ParseResponse(raw string, byID map[string]plugins.Item) (*Brief, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("AI CLI returned an empty response")
	}

	cleaned := stripCodeFences(trimmed)
	jsonCandidate := extractJSONObject(cleaned)
	if jsonCandidate != "" {
		var parsed rawBriefPayload
		if err := json.Unmarshal([]byte(jsonCandidate), &parsed); err == nil {
			return &Brief{
				Summary:  strings.TrimSpace(parsed.Summary),
				Urgent:   hydrateBriefItems(parsed.Urgent, byID, maxUrgentItems),
				EasyWins: hydrateBriefItems(parsed.EasyWins, byID, maxEasyWinItems),
				Slipping: hydrateBriefItems(parsed.Slipping, byID, maxSlippingItems),
			}, nil
		}
	}

	// Graceful fallback if the CLI replied with plain text.
	return &Brief{
		Summary:  trimmed,
		Urgent:   []BriefItem{},
		EasyWins: []BriefItem{},
		Slipping: []BriefItem{},
	}, nil
}

func stripCodeFences(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if idx := strings.Index(s, "\n"); idx >= 0 {
			s = s[idx+1:]
		}
		if end := strings.LastIndex(s, "```"); end >= 0 {
			s = s[:end]
		}
	}
	return strings.TrimSpace(s)
}

func extractJSONObject(s string) string {
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start < 0 || end <= start {
		return ""
	}
	return s[start : end+1]
}

func hydrateBriefItems(entries []struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}, byID map[string]plugins.Item, limit int) []BriefItem {
	out := make([]BriefItem, 0, min(len(entries), limit))
	seen := make(map[string]struct{}, limit)
	for _, entry := range entries {
		id := strings.TrimSpace(entry.ID)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		item, ok := byID[id]
		if !ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, BriefItem{
			ID:     item.ID,
			Source: item.PluginID,
			Title:  item.Title,
			Reason: strings.TrimSpace(entry.Reason),
		})
		if len(out) >= limit {
			break
		}
	}
	return out
}

type Runner interface {
	Run(ctx context.Context, provider, prompt string) (string, error)
}

type ExecRunner struct {
	Timeout time.Duration
}

func (r ExecRunner) Run(ctx context.Context, provider, prompt string) (string, error) {
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = defaultCLITimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	exe, err := clidetect.Resolve(provider)
	if err != nil {
		exe = provider
	}

	var cmd *exec.Cmd
	switch provider {
	case "claude":
		cmd = exec.CommandContext(runCtx, exe, "-p", "--output-format", "text")
		cmd.Stdin = strings.NewReader(prompt)
	case "copilot":
		cmd = exec.CommandContext(runCtx, exe, "-p", prompt, "-s")
		cmd.Stdin = strings.NewReader("")
	case "opencode":
		cmd = exec.CommandContext(runCtx, exe, "run", "--archived")
		cmd.Stdin = strings.NewReader(prompt)
	case "agy":
		cmd = exec.CommandContext(runCtx, exe, "-p", prompt)
		cmd.Stdin = strings.NewReader("")
	case "gemini":
		cmd = exec.CommandContext(runCtx, exe, "-p", "Follow the instructions and analyze the JSON items provided on stdin.")
		cmd.Stdin = strings.NewReader(prompt)
	default:
		return "", fmt.Errorf("unsupported AI CLI provider %q", provider)
	}

	var stdout, stderr bytes.Buffer
	cmd.Env = buildCLIEnv(provider, os.Environ())
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", formatCLIError(provider, stderr.String(), stdout.String(), err)
	}
	return stdout.String(), nil
}

// buildCLIEnv filters environment variables that TriageDeck loads from its own .env
// so they do not override an AI CLI's own login session.
func buildCLIEnv(provider string, baseEnv []string) []string {
	var strip []string
	switch provider {
	case "copilot":
		strip = []string{"GITHUB_TOKEN", "GH_TOKEN"}
	default:
		return baseEnv
	}
	filtered := make([]string, 0, len(baseEnv))
	for _, entry := range baseEnv {
		key, _, ok := strings.Cut(entry, "=")
		if !ok {
			filtered = append(filtered, entry)
			continue
		}
		skip := false
		for _, blocked := range strip {
			if strings.EqualFold(key, blocked) {
				skip = true
				break
			}
		}
		if !skip {
			filtered = append(filtered, entry)
		}
	}
	return filtered
}

// formatCLIError returns combined stderr and stdout output when a CLI exits non-zero
// so warnings on stderr do not mask the real error printed to stdout.
func formatCLIError(provider, stderr, stdout string, runErr error) error {
	parts := make([]string, 0, 2)
	if s := strings.TrimSpace(stderr); s != "" {
		parts = append(parts, s)
	}
	if s := strings.TrimSpace(stdout); s != "" {
		parts = append(parts, s)
	}
	errText := strings.Join(parts, "\n")
	if errText == "" {
		errText = runErr.Error()
	}
	return fmt.Errorf("%s CLI failed: %s", provider, errText)
}

type Service struct {
	store          *store.Store
	env            *config.EnvStore
	detect         func() clidetect.DetectedCLIs
	runner         Runner
	logger         *slog.Logger
	nowFunc        func() time.Time
	urgentCooldown time.Duration

	mu               sync.Mutex
	running          bool
	lastError        string
	lastUrgentRunAt  time.Time
}

func NewService(st *store.Store, env *config.EnvStore, detect func() clidetect.DetectedCLIs, runner Runner, logger *slog.Logger) *Service {
	if detect == nil {
		detect = clidetect.Detect
	}
	if runner == nil {
		runner = ExecRunner{Timeout: defaultCLITimeout}
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		store:          st,
		env:            env,
		detect:         detect,
		runner:         runner,
		logger:         logger,
		nowFunc:        func() time.Time { return time.Now().UTC() },
		urgentCooldown: defaultUrgentWindow,
	}
}

func (s *Service) Config() Config {
	lookup := func(string) string { return "" }
	if s.env != nil {
		lookup = s.env.Get
	}
	return LoadConfig(lookup)
}

func (s *Service) SaveConfig(cfg Config) error {
	if s.env == nil {
		return errors.New("env store is not configured")
	}
	cfg.Provider = normalizeProvider(cfg.Provider)
	cfg.AutoInterval = normalizeInterval(cfg.AutoInterval)
	return s.env.SetMany(map[string]string{
		EnvEnabled:         boolString(cfg.Enabled),
		EnvProvider:        cfg.Provider,
		EnvAutoInterval:    cfg.AutoInterval,
		EnvOnlyIfChanged:   boolString(cfg.OnlyIfChanged),
		EnvUrgentInterrupt: boolString(cfg.UrgentInterrupt),
	})
}

func (s *Service) GetBrief(ctx context.Context) (*Brief, error) {
	if s.store == nil {
		return nil, nil
	}
	stored, err := s.store.GetBrief(ctx)
	if err != nil || stored == nil {
		return nil, err
	}
	return fromStored(stored), nil
}

func (s *Service) Status(ctx context.Context) (StatusView, error) {
	cfg := s.Config()
	detected := s.detect()
	providers := detected.DetectedAIProviders()
	activeProvider, _ := PickProvider(cfg.Provider, detected)

	s.mu.Lock()
	running := s.running
	lastError := s.lastError
	s.mu.Unlock()

	view := StatusView{
		Enabled:           cfg.Enabled,
		Provider:          cfg.Provider,
		ActiveProvider:    activeProvider,
		AutoInterval:      cfg.AutoInterval,
		OnlyIfChanged:     cfg.OnlyIfChanged,
		UrgentInterrupt:   cfg.UrgentInterrupt,
		DetectedProviders: providers,
		Running:           running,
		LastError:         lastError,
	}

	if s.store == nil {
		return view, nil
	}
	stored, err := s.store.GetBrief(ctx)
	if err != nil {
		return view, err
	}
	if stored != nil {
		t := stored.GeneratedAt
		view.HasBrief = true
		view.UrgentAlert = stored.UrgentAlert
		view.UrgentAlertCount = stored.UrgentAlertCount
		view.GeneratedAt = &t
		if activeItems, err := s.store.ListItems(ctx, store.ItemFilter{States: []plugins.TriageState{plugins.StateActive}}); err == nil {
			for _, item := range activeItems {
				if item.FirstSeenAt.After(stored.GeneratedAt) {
					view.NewSinceCount++
				}
			}
		}
	}
	return view, nil
}

func (s *Service) Generate(ctx context.Context, force bool) (*Brief, error) {
	return s.generateInternal(ctx, force, false, 0)
}

func (s *Service) generateInternal(ctx context.Context, force bool, urgentTrigger bool, newUrgentCount int) (*Brief, error) {
	cfg := s.Config()
	if !cfg.Enabled && !force {
		return nil, ErrDisabled
	}
	provider, err := PickProvider(cfg.Provider, s.detect())
	if err != nil {
		s.setLastError(err.Error())
		return nil, err
	}

	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return nil, ErrAlreadyRunning
	}
	s.running = true
	s.lastError = ""
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
	}()

	items, err := s.store.ListItems(ctx, store.ItemFilter{States: []plugins.TriageState{plugins.StateActive}})
	if err != nil {
		s.setLastError(err.Error())
		return nil, err
	}
	hash := HashItems(items)
	urgentIDs := UrgentItemIDs(items)

	prev, err := s.store.GetBrief(ctx)
	if err != nil {
		s.setLastError(err.Error())
		return nil, err
	}
	if !force && cfg.OnlyIfChanged && prev != nil && prev.ItemsHash == hash {
		return fromStored(prev), nil
	}

	if len(items) == 0 {
		now := s.nowFunc()
		empty := &Brief{
			Provider:    provider,
			Summary:     "No active items in your queue right now.",
			Urgent:      []BriefItem{},
			EasyWins:    []BriefItem{},
			Slipping:    []BriefItem{},
			ItemsHash:   hash,
			UrgentIDs:   urgentIDs,
			ItemCount:   0,
			GeneratedAt: now,
		}
		if err := s.store.SaveBrief(ctx, toStored(empty)); err != nil {
			s.setLastError(err.Error())
			return nil, err
		}
		return empty, nil
	}

	byID := make(map[string]plugins.Item, len(items))
	for _, item := range items {
		byID[item.ID] = item
	}
	prompt := BuildPrompt(items)
	raw, err := s.runner.Run(ctx, provider, prompt)
	if err != nil {
		s.setLastError(err.Error())
		return nil, err
	}
	parsed, err := ParseResponse(raw, byID)
	if err != nil {
		s.setLastError(err.Error())
		return nil, err
	}

	parsed.Provider = provider
	parsed.ItemsHash = hash
	parsed.UrgentIDs = urgentIDs
	parsed.ItemCount = len(items)
	parsed.GeneratedAt = s.nowFunc()
	if urgentTrigger && newUrgentCount > 0 {
		parsed.UrgentAlert = true
		parsed.UrgentAlertCount = newUrgentCount
		s.mu.Lock()
		s.lastUrgentRunAt = parsed.GeneratedAt
		s.mu.Unlock()
	}

	if err := s.store.SaveBrief(ctx, toStored(parsed)); err != nil {
		s.setLastError(err.Error())
		return nil, err
	}
	return parsed, nil
}

func (s *Service) AckAlert(ctx context.Context) error {
	if s.store == nil {
		return nil
	}
	return s.store.ClearBriefUrgentAlert(ctx)
}

func (s *Service) OnSyncComplete(ctx context.Context, _ string, _ plugins.SyncMode) {
	cfg := s.Config()
	if !cfg.Enabled || s.store == nil {
		return
	}

	items, err := s.store.ListItems(ctx, store.ItemFilter{States: []plugins.TriageState{plugins.StateActive}})
	if err != nil {
		s.logger.Debug("brief sync hook list items failed", "error", err)
		return
	}
	prev, err := s.store.GetBrief(ctx)
	if err != nil {
		s.logger.Debug("brief sync hook get brief failed", "error", err)
		return
	}

	now := s.nowFunc()
	currHash := HashItems(items)
	currUrgent := UrgentItemIDs(items)

	// 1. Check urgent interrupt on newly arrived critical/high items.
	if cfg.UrgentInterrupt && prev != nil {
		var prevUrgent []string
		_ = json.Unmarshal([]byte(prev.UrgentIDsJSON), &prevUrgent)
		added := newUrgentIDs(prevUrgent, currUrgent)
		if len(added) > 0 {
			s.mu.Lock()
			cooldownOK := s.lastUrgentRunAt.IsZero() || now.Sub(s.lastUrgentRunAt) >= s.urgentCooldown
			s.mu.Unlock()
			if cooldownOK {
				s.logger.Info("triggering urgent AI daily brief", "new_urgent_count", len(added))
				if _, err := s.generateInternal(ctx, true, true, len(added)); err != nil && !errors.Is(err, ErrAlreadyRunning) {
					s.logger.Warn("urgent AI daily brief failed", "error", err)
				}
				return
			}
		}
	}

	// 2. Check scheduled auto-refresh interval.
	if cfg.AutoInterval == "manual" {
		return
	}
	if prev != nil {
		if cfg.OnlyIfChanged && prev.ItemsHash == currHash {
			return
		}
		if !isIntervalDue(cfg.AutoInterval, prev.GeneratedAt, now) {
			return
		}
	}

	if _, err := s.generateInternal(ctx, false, false, 0); err != nil && !errors.Is(err, ErrAlreadyRunning) {
		s.logger.Warn("scheduled AI daily brief failed", "error", err)
	}
}

func isIntervalDue(interval string, last, now time.Time) bool {
	switch interval {
	case "30m":
		return now.Sub(last) >= 30*time.Minute
	case "2h":
		return now.Sub(last) >= 2*time.Hour
	case "daily":
		ly, lm, ld := last.Local().Date()
		ny, nm, nd := now.Local().Date()
		return ly != ny || lm != nm || ld != nd
	default:
		return false
	}
}

func (s *Service) setLastError(msg string) {
	s.mu.Lock()
	s.lastError = msg
	s.mu.Unlock()
}

func toStored(b *Brief) *store.StoredBrief {
	urgentJSON, _ := json.Marshal(nonNilItems(b.Urgent))
	easyJSON, _ := json.Marshal(nonNilItems(b.EasyWins))
	slipJSON, _ := json.Marshal(nonNilItems(b.Slipping))
	urgentIDsJSON, _ := json.Marshal(nonNilStrings(b.UrgentIDs))
	return &store.StoredBrief{
		Provider:         b.Provider,
		Summary:          b.Summary,
		UrgentJSON:       string(urgentJSON),
		EasyWinsJSON:     string(easyJSON),
		SlippingJSON:     string(slipJSON),
		ItemsHash:        b.ItemsHash,
		UrgentIDsJSON:    string(urgentIDsJSON),
		UrgentAlert:      b.UrgentAlert,
		UrgentAlertCount: b.UrgentAlertCount,
		ItemCount:        b.ItemCount,
		GeneratedAt:      b.GeneratedAt,
	}
}

func fromStored(s *store.StoredBrief) *Brief {
	b := &Brief{
		Provider:         s.Provider,
		Summary:          s.Summary,
		Urgent:           []BriefItem{},
		EasyWins:         []BriefItem{},
		Slipping:         []BriefItem{},
		ItemsHash:        s.ItemsHash,
		UrgentIDs:        []string{},
		UrgentAlert:      s.UrgentAlert,
		UrgentAlertCount: s.UrgentAlertCount,
		ItemCount:        s.ItemCount,
		GeneratedAt:      s.GeneratedAt,
	}
	_ = json.Unmarshal([]byte(s.UrgentJSON), &b.Urgent)
	_ = json.Unmarshal([]byte(s.EasyWinsJSON), &b.EasyWins)
	_ = json.Unmarshal([]byte(s.SlippingJSON), &b.Slipping)
	_ = json.Unmarshal([]byte(s.UrgentIDsJSON), &b.UrgentIDs)
	return b
}

func nonNilItems(in []BriefItem) []BriefItem {
	if in == nil {
		return []BriefItem{}
	}
	return in
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}
