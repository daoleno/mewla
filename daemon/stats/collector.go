package stats

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/procspawn"
	"github.com/daoleno/mewla/daemon/providerpaths"
)

// Collector scans local Claude Code, Codex CLI, Grok, OpenCode,
// Pi and Antigravity data files and builds aggregated stats. All reads are read-only —
// it never modifies source files.
type Collector struct {
	usageCacheDir         string
	mu                    sync.RWMutex
	refreshMu             sync.Mutex
	codexRolloutCacheMu   sync.Mutex
	cached                *StatsResponse
	codexRolloutCache     map[string]codexRolloutCacheEntry
	pricingRefresh        *pricingRefresher
	readCodexAccount      codexAccountReader
	codexUsageTimeout     time.Duration
	now                   func() time.Time
	lastCodexSubscription *CodexSubscriptionUsage
	warnChanges           applog.Changes
	openCodeUsageMu       sync.Mutex
	openCodeUsage         map[string]openCodeSessionUsage
	// claudeFiles remembers what each Claude session file contributed, so a
	// refresh reads only the files that changed. Guarded by refreshMu.
	claudeFiles       map[string]claudeFileUsage
	claudeFilesPrices map[string]map[string]modelPricing
	// claudeScans holds the scans of the files that were modified last, to go
	// on from when they grow. Guarded by refreshMu.
	claudeScans map[string]*claudeScan
	// codexThreads is the thread list the last sqlite3 run printed, while the
	// state database it read keeps its size and times. Guarded by refreshMu.
	codexThreads codexThreadList
	// grokFiles remembers what each Grok session contributed. Guarded by
	// refreshMu.
	grokFiles       map[string]grokSessionUsage
	grokFilesPrices map[string]map[string]modelPricing
	// codexSubscriptionAt and codexSubscriptionLast are when Codex was last
	// asked for its quota and what it answered. Guarded by refreshMu.
	codexSubscriptionAt    time.Time
	codexSubscriptionState string
	codexSubscriptionLast  *CodexSubscriptionUsage
	// codexState names the state of Codex's database; tests replace it.
	codexState func() string
	// attribution says what the sessions served (insight.go); nil on a
	// computer without Brain. repoRoots remembers the repository of each
	// folder it named. Guarded by refreshMu.
	attribution func() Attribution
	repoRoots   map[string]string
}

// SetAttribution gives the collector what Brain knows about the sessions.
// Call it before Start.
func (c *Collector) SetAttribution(attribution func() Attribution) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	c.attribution = attribution
}

type codexThreadList struct {
	stamp string
	out   []byte
}

// claudeFileUsage is one session file's aggregate, valid while the file keeps
// its size and modification time.
type claudeFileUsage struct {
	size     int64
	modified time.Time
	byDate   map[string]*dateAgg
}

// warn logs a degraded-state warning once per change. Refreshes repeat every
// few minutes; an unchanged problem would otherwise fill the terminal.
func (c *Collector) warn(key, msg string, err error, attrs ...any) {
	state := msg
	if err != nil {
		state = applog.ErrorText(err)
	} else if len(attrs) > 0 {
		state = fmt.Sprint(msg, attrs)
	}
	if !c.warnChanges.Changed(key, state) {
		return
	}
	if err != nil {
		attrs = append([]any{applog.Err(err)}, attrs...)
	}
	logger.Warn(msg, attrs...)
}

// NewCollector creates a stats collector.
func NewCollector() *Collector {
	loadPricingCache(homeDir())
	cacheDir := filepath.Join(homeDir(), ".cache", "mewla", "usage-v1")
	// A copy of Mewla run beside the person's (an isolated proof daemon) keeps
	// its own: the Claude cache is one file, and another shape of it would make
	// the person's daemon read every session again.
	if dir := strings.TrimSpace(os.Getenv("MEWLA_STATS_CACHE_DIR")); dir != "" {
		cacheDir = dir
	}
	return &Collector{
		usageCacheDir:     cacheDir,
		readCodexAccount:  readCodexAccountWithAppServer,
		codexUsageTimeout: 15 * time.Second,
		now:               time.Now,
		codexRolloutCache: make(map[string]codexRolloutCacheEntry),
		pricingRefresh:    newPricingRefresher(),
	}
}

// Start begins periodic background scanning. The first scan runs immediately.
func (c *Collector) Start(ctx context.Context) {
	pricingDone := make(chan struct{})
	go func() {
		defer close(pricingDone)
		c.pricingRefresh.run(ctx, homeDir(), c.refresh)
	}()
	defer func() { <-pricingDone }()

	if !c.loadRecentSummary() {
		c.refresh()
	}
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.refresh()
		}
	}
}

// Refresh reads what changed since the last refresh and adds it all up again,
// now. Start does it every few minutes.
func (c *Collector) Refresh() {
	c.refresh()
}

// Stats returns the cached stats response (nil if not yet computed).
func (c *Collector) Stats() *StatsResponse {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.cached == nil {
		return nil
	}
	copy := *c.cached
	copy.Pricing = c.pricingRefresh.status()
	return &copy
}

// ObserveModels only queues work; provider discovery never waits for pricing I/O.
func (c *Collector) ObserveModels(ids []string) {
	if c.pricingRefresh != nil {
		c.pricingRefresh.observe(ids)
	}
}

// ── Pricing table ──────────────────────────────────────────

type modelPricing struct {
	displayName  string
	input        float64 // $ per 1M tokens
	output       float64
	cacheRead    float64
	cacheCreate  float64
	present      uint8
	tiered       bool
	contextTiers []contextPriceTier
	source       string
	provider     string
	updatedAt    time.Time
}

// staticPricing is the built-in price table, a last resort. Prices belong to
// the models.dev catalog (modelfacts); this table prices usage only until that
// catalog has been downloaded once, and loadPricingCache says so when it falls
// back to it. Once a catalog is loaded it replaces this table entirely, except
// for retiredPricing.
var staticPricing = map[string]modelPricing{
	// DeepSeek, off-peak (deepSeekPricing)
	"deepseek-v4-flash":            {displayName: "DeepSeek V4 Flash", input: 0.15, output: 0.60, cacheRead: 0.003, cacheCreate: 0.15},
	"deepseek-v4-flash-vision-exp": {displayName: "DeepSeek V4 Flash", input: 0.15, output: 0.60, cacheRead: 0.003, cacheCreate: 0.15},
	"deepseek-v4-pro":              {displayName: "DeepSeek V4 Pro", input: 0.66, output: 1.98, cacheRead: 0.022, cacheCreate: 0.66},
	// Anthropic current models (2026)
	"claude-fable-5":            {displayName: "Claude Fable 5", input: 10, output: 50, cacheRead: 1, cacheCreate: 12.5},
	"claude-opus-5-6":           {displayName: "Claude Opus 5.6", input: 4, output: 20, cacheRead: 0.20, cacheCreate: 5},
	"claude-opus-4-8":           {displayName: "Claude Opus 4.8", input: 5, output: 25, cacheRead: 0.50, cacheCreate: 6.25},
	"claude-opus-4-7":           {displayName: "Claude Opus 4.7", input: 5, output: 25, cacheRead: 0.50, cacheCreate: 6.25},
	"claude-opus-4-6":           {displayName: "Claude Opus 4.6", input: 5, output: 25, cacheRead: 0.50, cacheCreate: 6.25},
	"claude-sonnet-5-6":         {displayName: "Claude Sonnet 5.6", input: 2, output: 10, cacheRead: 0.10, cacheCreate: 2.5},
	"claude-sonnet-5":           {displayName: "Claude Sonnet 5", input: 2, output: 10, cacheRead: 0.20, cacheCreate: 2.5},
	"claude-sonnet-4-6":         {displayName: "Claude Sonnet 4.6", input: 3, output: 15, cacheRead: 0.30, cacheCreate: 3.75},
	"claude-haiku-4-5":          {displayName: "Claude Haiku 4.5 (latest)", input: 1, output: 5, cacheRead: 0.10, cacheCreate: 1.25},
	"claude-haiku-4-5-20251001": {displayName: "Claude Haiku 4.5", input: 1, output: 5, cacheRead: 0.10, cacheCreate: 1.25},
	// Anthropic legacy models
	"claude-opus-4-5":            {displayName: "Claude Opus 4.5 (latest)", input: 5, output: 25, cacheRead: 0.50, cacheCreate: 6.25},
	"claude-opus-4-5-20251101":   {displayName: "Claude Opus 4.5", input: 5, output: 25, cacheRead: 0.50, cacheCreate: 6.25},
	"claude-sonnet-4-5":          {displayName: "Claude Sonnet 4.5 (latest)", input: 3, output: 15, cacheRead: 0.30, cacheCreate: 3.75},
	"claude-sonnet-4-5-20250929": {displayName: "Claude Sonnet 4.5", input: 3, output: 15, cacheRead: 0.30, cacheCreate: 3.75},
	// OpenAI GPT models
	"gpt-4.1":      {displayName: "GPT-4.1", input: 2, output: 8, cacheRead: 0.50},
	"gpt-4.1-mini": {displayName: "GPT-4.1 mini", input: 0.40, output: 1.60, cacheRead: 0.10},
	"gpt-4.1-nano": {displayName: "GPT-4.1 nano", input: 0.10, output: 0.40, cacheRead: 0.03},
	"gpt-4o":       {displayName: "GPT-4o", input: 2.50, output: 10, cacheRead: 1.25},
	"gpt-4o-mini":  {displayName: "GPT-4o mini", input: 0.15, output: 0.60, cacheRead: 0.08},
	// OpenAI reasoning models
	"o3":      {displayName: "o3", input: 2, output: 8, cacheRead: 0.50},
	"o3-mini": {displayName: "o3-mini", input: 1.10, output: 4.40, cacheRead: 0.55},
	"o3-pro":  {displayName: "o3-pro", input: 20, output: 80},
	"o4-mini": {displayName: "o4-mini", input: 1.10, output: 4.40, cacheRead: 0.28},
	// OpenAI GPT-5.x models
	"gpt-5":        {displayName: "GPT-5", input: 1.25, output: 10, cacheRead: 0.125},
	"gpt-5-mini":   {displayName: "GPT-5 Mini", input: 0.25, output: 2, cacheRead: 0.025},
	"gpt-5-nano":   {displayName: "GPT-5 Nano", input: 0.05, output: 0.40, cacheRead: 0.005},
	"gpt-5-pro":    {displayName: "GPT-5 Pro", input: 15, output: 120},
	"gpt-5.1":      {displayName: "GPT-5.1", input: 1.25, output: 10, cacheRead: 0.13},
	"gpt-5.2":      {displayName: "GPT-5.2", input: 1.75, output: 14, cacheRead: 0.175},
	"gpt-5.2-pro":  {displayName: "GPT-5.2 Pro", input: 21, output: 168},
	"gpt-5.4":      {displayName: "GPT-5.4", input: 2.50, output: 15, cacheRead: 0.25},
	"gpt-5.4-mini": {displayName: "GPT-5.4 mini", input: 0.75, output: 4.50, cacheRead: 0.075},
	"gpt-5.4-nano": {displayName: "GPT-5.4 nano", input: 0.20, output: 1.25, cacheRead: 0.02},
	"gpt-5.4-pro":  {displayName: "GPT-5.4 Pro", input: 30, output: 180},
	"gpt-5.5":      {displayName: "GPT-5.5", input: 5, output: 30, cacheRead: 0.50},
	"gpt-5.5-pro":  {displayName: "GPT-5.5 Pro", input: 30, output: 180},
	"gpt-5.6-sol":  {displayName: "GPT-5.6 Sol", input: 5, output: 30, cacheRead: 0.50, cacheCreate: 6.25},
	// OpenAI Codex
	"gpt-5.3-codex":       {displayName: "GPT-5.3 Codex", input: 1.75, output: 14, cacheRead: 0.175},
	"gpt-5.3-codex-spark": {displayName: "GPT-5.3 Codex Spark", input: 1.75, output: 14, cacheRead: 0.175},
	// xAI Grok models
	"grok-4.20-multi-agent-0309": {displayName: "Grok 4.20 Multi-Agent", input: 1.25, output: 2.5, cacheRead: 0.20},
	"grok-4.20-0309-non-reasoning": {
		displayName: "Grok 4.20 (Non-Reasoning)",
		input:       1.25,
		output:      2.5,
		cacheRead:   0.20,
	},
	"grok-4.20-0309-reasoning": {
		displayName: "Grok 4.20 (Reasoning)",
		input:       1.25,
		output:      2.5,
		cacheRead:   0.20,
	},
	"grok-4.3":       {displayName: "Grok 4.3", input: 1.25, output: 2.5, cacheRead: 0.20},
	"grok-4.5":       {displayName: "Grok 4.5", input: 2, output: 6, cacheRead: 0.50},
	"grok-build-0.1": {displayName: "Grok Build 0.1", input: 1, output: 2, cacheRead: 0.20},
}

// retiredPricing prices models the models.dev catalog no longer lists but
// whose usage still sits in session logs. It applies beneath the catalog, so a
// model the catalog lists always takes the catalog's price.
var retiredPricing = map[string]modelPricing{
	"claude-opus-4-1":          {displayName: "Claude Opus 4.1 (latest)", input: 15, output: 75, cacheRead: 1.50, cacheCreate: 18.75},
	"claude-opus-4-1-20250805": {displayName: "Claude Opus 4.1", input: 15, output: 75, cacheRead: 1.50, cacheCreate: 18.75},
	"claude-opus-4-0":          {displayName: "Claude Opus 4 (latest)", input: 15, output: 75, cacheRead: 1.50, cacheCreate: 18.75},
	"claude-opus-4-20250514":   {displayName: "Claude Opus 4", input: 15, output: 75, cacheRead: 1.50, cacheCreate: 18.75},
	"claude-sonnet-4-0":        {displayName: "Claude Sonnet 4 (latest)", input: 3, output: 15, cacheRead: 0.30, cacheCreate: 3.75},
	"claude-sonnet-4-20250514": {displayName: "Claude Sonnet 4", input: 3, output: 15, cacheRead: 0.30, cacheCreate: 3.75},
	"gpt-5-chat-latest":        {displayName: "GPT-5 Chat (latest)", input: 1.25, output: 10},
	"gpt-5.1-chat-latest":      {displayName: "GPT-5.1 Chat", input: 1.25, output: 10, cacheRead: 0.125},
	"gpt-5.2-chat-latest":      {displayName: "GPT-5.2 Chat", input: 1.75, output: 14, cacheRead: 0.175},
	"gpt-5.3-chat-latest":      {displayName: "GPT-5.3 Chat (latest)", input: 1.75, output: 14, cacheRead: 0.175},
	"gpt-5-codex":              {displayName: "GPT-5-Codex", input: 1.25, output: 10, cacheRead: 0.125},
	"gpt-5.1-codex":            {displayName: "GPT-5.1 Codex", input: 1.25, output: 10, cacheRead: 0.125},
	"gpt-5.1-codex-mini":       {displayName: "GPT-5.1 Codex mini", input: 0.25, output: 2, cacheRead: 0.025},
	"gpt-5.1-codex-max":        {displayName: "GPT-5.1 Codex Max", input: 1.25, output: 10, cacheRead: 0.125},
	"gpt-5.2-codex":            {displayName: "GPT-5.2 Codex", input: 1.75, output: 14, cacheRead: 0.175},
	"codex-mini-latest":        {displayName: "Codex Mini", input: 1.50, output: 6, cacheRead: 0.375},
}

const (
	grokAgentUnreportedModelID = "grok-agent-unreported-model"
	codexUnreportedModelID     = "codex-unreported-model"
)

var modelDisplayNames = map[string]string{
	"grok-build":               "Grok Build 0.1",
	"grok-composer-2.5-fast":   "Grok Composer 2.5",
	grokAgentUnreportedModelID: "Grok Agent",
	codexUnreportedModelID:     "Codex",
}

func computeCost(modelID string, input, output, reasoning, cacheRead, cacheCreate int64) float64 {
	cost, _ := computeKnownCost(modelID, input, output, reasoning, cacheRead, cacheCreate)
	return cost
}

func computeProviderKnownCost(provider, modelID string, occurredAt time.Time, input, output, cacheRead, cacheCreate int64) (float64, bool) {
	provider = normalizePricingProvider(provider)
	if provider == "deepseek" {
		p, ok := deepSeekPricing(modelID, occurredAt)
		if !ok {
			return 0, false
		}
		return computeTariffCost(p, input, output, cacheRead, cacheCreate)
	}
	p, ok := currentProviderPricing(provider, modelID)
	if !ok {
		return 0, false
	}
	// Usage aggregates do not retain per-request context lengths.
	if p.tiered {
		return 0, false
	}
	return computeTariffCost(p, input, output, cacheRead, cacheCreate)
}

func computeTariffCost(p modelPricing, input, output, cacheRead, cacheCreate int64) (float64, bool) {
	mask := p.ratePresence()
	for i, tokens := range []int64{input, output, cacheRead, cacheCreate} {
		if tokens > 0 && mask&(1<<i) == 0 {
			return 0, false
		}
	}
	return float64(input)/1e6*p.input +
		float64(output)/1e6*p.output +
		float64(cacheRead)/1e6*p.cacheRead +
		float64(cacheCreate)/1e6*p.cacheCreate, true
}

func computeKnownCost(modelID string, input, output, _ int64, cacheRead, cacheCreate int64) (float64, bool) {
	return computeProviderKnownCost(inferOfficialProvider(modelID), modelID, time.Time{}, input, output, cacheRead, cacheCreate)
}

// deepSeekPricing is DeepSeek's tariff at a time. The rates are the shared
// catalog's; the table is only for before any catalog was downloaded. The
// catalog states the off-peak rates and has no word for DeepSeek's peak hours,
// which cost double.
// https://api-docs.deepseek.com/quick_start/pricing (2026-09-07)
func deepSeekPricing(modelID string, occurredAt time.Time) (modelPricing, bool) {
	if occurredAt.IsZero() {
		return modelPricing{}, false
	}
	p, ok := currentProviderPricing("deepseek", modelID)
	if !ok || p.tiered {
		return modelPricing{}, false
	}
	if p.present&rateInput != 0 && p.present&rateCacheCreate == 0 {
		// Filling the cache is an ordinary input token to DeepSeek.
		p.cacheCreate = p.input
		p.present |= rateCacheCreate
	}
	utc := occurredAt.UTC()
	hour := utc.Hour()
	weekday := utc.Weekday() != time.Saturday && utc.Weekday() != time.Sunday
	if weekday && ((hour >= 1 && hour < 4) || (hour >= 6 && hour < 10)) {
		p.input *= 2
		p.output *= 2
		p.cacheRead *= 2
		p.cacheCreate *= 2
	}
	return p, true
}

func displayName(modelID string) string {
	if name := modelDisplayNames[modelID]; name != "" {
		return name
	}
	if p, ok := currentPricing(modelID); ok {
		return p.displayName
	}
	if strings.HasPrefix(modelID, "grok-") {
		parts := strings.Split(modelID, "-")
		for i, part := range parts {
			if part != "" {
				parts[i] = strings.ToUpper(part[:1]) + part[1:]
			}
		}
		return strings.Join(parts, " ")
	}
	return modelID
}

type dateAgg struct {
	models   map[string]modelAggEntry
	tools    map[string]int
	skills   map[string]*skillEntry
	projects map[string]*projectAggEntry
	slots    [4]slotAgg // Night(0-5), Morning(6-11), Afternoon(12-17), Evening(18-23)
	// sessions is the date's use per session, by hour (insight.go).
	sessions map[string]*sessionDay
}

type slotAgg struct {
	totalTokens  int64
	inputTokens  int64
	outputTokens int64
	reasoning    int64
	cacheRead    int64
	cacheCreate  int64
	costUnknown  bool
	sessions     int
}

type projectAggEntry struct {
	totalTokens           int64
	inputTokens           int64
	outputTokens          int64
	reasoning             int64
	cacheRead             int64
	cacheCreate           int64
	cost                  float64
	reportedCost          float64
	estimatedCost         float64
	reported              bool
	estimated             bool
	costUnknown           bool
	totalTokensUnknown    bool
	tokenBreakdownUnknown bool
	sessions              int
}

type sessionUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
}

// ── Refresh logic ──────────────────────────────────────────

func (c *Collector) refresh() {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()

	home := homeDir()
	if home == "" {
		return
	}

	// Collect range-scoped agent usage from timestamped local data files.
	workerByDate := c.collectClaudeSessionStats(home)
	mergeDateAgg(workerByDate, c.collectGrokStats(home))
	mergeDateAgg(workerByDate, c.collectOpenCodeStats())
	mergeDateAgg(workerByDate, c.collectPiStats(home))
	mergeDateAgg(workerByDate, c.collectAntigravityStats(home))

	// Collect Codex CLI data.
	codexDaily, codexModelsByDate, codexProjectsByDate, codexSessions := c.collectCodexStats(home)

	dailyMap := buildDailySessions(workerByDate, codexDaily)
	sessionsByDate := make(map[string]*dateAgg, len(workerByDate))
	for _, source := range []map[string]*dateAgg{workerByDate, codexSessions} {
		for date, agg := range source {
			if len(agg.sessions) > 0 {
				day := ensureDateAgg(sessionsByDate, date)
				day.sessions = mergeSessions(day.sessions, agg.sessions)
			}
		}
	}
	attribution := Attribution{}
	if c.attribution != nil {
		attribution = c.attribution()
	}
	if c.repoRoots == nil {
		c.repoRoots = map[string]string{}
	}

	// Build time-range aggregates
	starts := rangeStarts(time.Now())
	ranges := make(map[string]*RangeData, len(starts))
	for rangeName, fromDate := range starts {
		ranges[rangeName] = c.aggregateRange(dailyMap, fromDate, "9999-99-99")
	}
	for rangeName, rd := range ranges {
		fromDate := starts[rangeName]

		modelAgg := aggregateModelsByDate(workerByDate, fromDate, "9999-99-99")
		mergeModelAgg(modelAgg, aggregateCodexModelsByDate(codexModelsByDate, fromDate, "9999-99-99"))
		rd.Models = buildModelStats(modelAgg)
		if rangeName == "all" && c.pricingRefresh != nil {
			ids := make([]string, 0, len(modelAgg))
			for id, entry := range modelAgg {
				if _, known := modelCostFor(id, entry); !known {
					ids = append(ids, id)
				}
			}
			c.pricingRefresh.request(ids)
		}
		rd.Tools = buildToolStats(aggregateToolsByDate(workerByDate, fromDate, "9999-99-99"))
		rd.Skills = buildSkillStats(aggregateSkillsByDate(workerByDate, fromDate, "9999-99-99"))
		rd.Projects = buildProjectStats(
			aggregateProjectsByDate(workerByDate, fromDate, "9999-99-99"),
			aggregateCodexProjectsByDate(codexProjectsByDate, fromDate, "9999-99-99"),
		)
		attachRangeTotals(rd)

		// Build per-day activity cells for this range.
		rd.Days = buildDayCells(workerByDate, codexModelsByDate, fromDate, "9999-99-99")
		rd.Insight = buildInsight(sessionsByDate, fromDate, attribution, c.repoRoots)
	}

	// Publish local history before the bounded network lookup so an unavailable
	// Codex lookup never delays or removes the existing Stats experience.
	c.mu.Lock()
	c.cached = &StatsResponse{Type: "stats_data", Ranges: ranges}
	c.mu.Unlock()

	subscription := c.codexSubscriptionForRefresh()
	c.mu.Lock()
	c.cached = &StatsResponse{
		Type:              "stats_data",
		Ranges:            ranges,
		CodexSubscription: subscription,
	}
	c.mu.Unlock()

	c.saveSummary()
	logger.Debug("stats refresh complete", slog.Int("days", len(dailyMap)))
}

// rangeStarts names each Stats range by the first local date it covers, today
// included: day, the last 7 days (week), 14 (fortnight), 30 (month), and all.
func rangeStarts(now time.Time) map[string]string {
	daysBack := func(n int) string { return now.AddDate(0, 0, -(n - 1)).Format("2006-01-02") }
	return map[string]string{
		"day":       now.Format("2006-01-02"),
		"week":      daysBack(7),
		"fortnight": daysBack(14),
		"month":     daysBack(30),
		"all":       "0000-00-00",
	}
}

// ── dailyEntry holds per-date aggregated data ──────────────

type dailyEntry struct {
	sessions int
}

// modelRecordedCost is the exact provider-reported component. Token buckets
// remain attached for compatibility with legacy model-only aggregate tests;
// production collectors add exact and estimated records explicitly.
type modelRecordedCost struct {
	cost        float64
	input       int64
	output      int64
	reasoning   int64
	cacheRead   int64
	cacheCreate int64
}

type modelAggEntry struct {
	provider              string
	modelID               string
	totalTokens           int64
	inputTokens           int64
	outputTokens          int64
	reasoning             int64
	cacheRead             int64
	cacheCreate           int64
	costUnknown           bool
	totalTokensUnknown    bool
	tokenBreakdownUnknown bool
	sessions              int
	recorded              *modelRecordedCost // nil until an exact-cost source contributes
	estimatedCost         float64
	estimated             bool
}

func modelAggKey(provider, modelID string) string {
	provider = normalizePricingProvider(provider)
	if provider == "" || provider == inferOfficialProvider(modelID) || strings.HasSuffix(modelID, "-unreported-model") {
		return modelID
	}
	return provider + "\x00" + modelID
}

func splitModelAggKey(key string, m modelAggEntry) (string, string) {
	if m.modelID != "" {
		return m.provider, m.modelID
	}
	if i := strings.IndexByte(key, 0); i >= 0 {
		return key[:i], key[i+1:]
	}
	return inferOfficialProvider(key), key
}

func addEstimatedCost(m *modelAggEntry, provider, modelID string, at time.Time, input, output, cacheRead, cacheCreate int64) {
	m.provider, m.modelID = normalizePricingProvider(provider), modelID
	cost, ok := computeProviderKnownCost(m.provider, modelID, at, input, output, cacheRead, cacheCreate)
	if !ok {
		m.costUnknown = true
		return
	}
	m.estimatedCost += cost
	m.estimated = true
}

// collectClaudeSessionStats scans session JSONL files and groups model/tool/skill/project
// usage by date so the UI range selectors can be scoped correctly.
func (c *Collector) collectClaudeSessionStats(home string) map[string]*dateAgg {
	byDate := make(map[string]*dateAgg)

	projectsDir := filepath.Join(providerpaths.ClaudeConfigDir(home), "projects")
	if _, err := os.Stat(projectsDir); err != nil {
		return byDate
	}

	// A file's aggregate carries cost estimates from the price table, so
	// different rates drop them all. A catalog downloaded again with the same
	// rates is not different: the cache would otherwise be lost to every
	// price refresh and the whole history read again.
	prices.mu.RLock()
	current := cloneProviderPricing(prices.models)
	prices.mu.RUnlock()
	storeKey := claudeUsageStoreKey(current)
	if c.claudeFiles == nil {
		c.claudeFiles, c.claudeFilesPrices = c.loadClaudeFiles(storeKey), current
	} else if !samePricing(cloneProviderPricing(c.claudeFilesPrices), cloneProviderPricing(current)) {
		c.claudeFiles, c.claudeFilesPrices = map[string]claudeFileUsage{}, current
	}
	scanned := 0
	seen := make(map[string]bool, len(c.claudeFiles))
	err := filepath.WalkDir(projectsDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			// Totals built from a partial walk must not look complete.
			c.warn("claude-walk", "Claude sessions could not all be read", err, slog.String("path", path))
			return nil
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		info, statErr := d.Info()
		if statErr != nil {
			return nil
		}
		seen[path] = true
		if cached, ok := c.claudeFiles[path]; ok && cached.size == info.Size() && cached.modified.Equal(info.ModTime()) {
			mergeDateAgg(byDate, cached.byDate)
			return nil
		}
		rel, err := filepath.Rel(projectsDir, path)
		if err != nil {
			return nil
		}
		parts := strings.Split(rel, string(os.PathSeparator))
		// The session file records the folder it ran in. The directory name is
		// a lossy encoding of it (a "-" in a folder name is a "/" too), so it
		// only names the project of a file that records no folder.
		projectName := decodeProjectDir(parts[0])
		if cwd := firstSessionCwd(path); cwd != "" {
			projectName = filepath.Base(cwd)
		}
		fileAgg := make(map[string]*dateAgg)
		c.scanSessionJSONL(path, projectName, fileAgg)
		scanned++
		// A file that grew while it was read is read again next time.
		if after, err := os.Stat(path); err == nil && after.Size() == info.Size() && after.ModTime().Equal(info.ModTime()) {
			c.claudeFiles[path] = claudeFileUsage{size: info.Size(), modified: info.ModTime(), byDate: fileAgg}
		}
		mergeDateAgg(byDate, fileAgg)
		return nil
	})
	removed := 0
	for path := range c.claudeFiles {
		if !seen[path] {
			delete(c.claudeFiles, path)
			removed++
		}
	}
	c.trimClaudeScans(seen)
	if err != nil {
		c.warn("claude-walk", "Claude sessions could not be listed", err)
	}
	// Written only when a refresh changed it, and only after a complete walk
	// (an unreadable directory would otherwise store the files it hid as gone).
	if err == nil && (scanned > 0 || removed > 0) {
		c.saveClaudeFiles(storeKey, c.claudeFiles)
	}

	return byDate
}

// trimClaudeScans drops the scans of files that are gone and keeps those of the
// claudeScansKept files modified last: the ones that grow.
func (c *Collector) trimClaudeScans(seen map[string]bool) {
	for path := range c.claudeScans {
		if !seen[path] {
			delete(c.claudeScans, path)
		}
	}
	if len(c.claudeScans) <= claudeScansKept {
		return
	}
	paths := make([]string, 0, len(c.claudeScans))
	for path := range c.claudeScans {
		paths = append(paths, path)
	}
	sort.Slice(paths, func(i, j int) bool {
		return c.claudeScans[paths[i]].modified.After(c.claudeScans[paths[j]].modified)
	})
	for _, path := range paths[claudeScansKept:] {
		delete(c.claudeScans, path)
	}
}

// firstSessionCwd is the first folder a session file records, from its first
// few lines, or "".
func firstSessionCwd(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for line := 0; line < 50 && scanner.Scan(); line++ {
		var entry struct {
			Cwd string `json:"cwd"`
		}
		if json.Unmarshal(scanner.Bytes(), &entry) == nil && entry.Cwd != "" {
			return entry.Cwd
		}
	}
	return ""
}

type skillEntry struct {
	calls    int
	projects map[string]bool
}

// claudeSessionLine is the part of a session file record the stats read.
type claudeSessionLine struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Cwd       string `json:"cwd"`
	Message   struct {
		ID      string          `json:"id"`
		Model   string          `json:"model"`
		Content json.RawMessage `json:"content"`
		Usage   sessionUsage    `json:"usage"`
	} `json:"message"`
}

type claudeUsageRecord struct {
	occurredAt   time.Time
	date         string
	hour         int // 0-23, for heatmap slot bucketing
	projectName  string
	modelID      string
	totalTokens  int64
	inputTokens  int64
	outputTokens int64
	reasoning    int64
	cacheRead    int64
	cacheCreate  int64
}

// claudeScan is what reading one session file front to back has learned. A
// file that is still being written is read again every refresh; the scan
// goes on from where it stopped, so the refresh costs the bytes the file grew
// by instead of the whole file (a Worker's transcript reaches hundreds of MB).
type claudeScan struct {
	identity    string
	projectName string
	// key is the session the file belongs to (sessionKey); cwd the folder it
	// last recorded.
	key string
	cwd string
	// offset is where the next read starts: after the last line consumed.
	offset int64
	guard  []byte
	// modified is the file's modification time when it was last read.
	modified time.Time

	messageUsage map[string]*claudeUsageRecord
	projectDates map[string]map[string]bool
	// counted holds the tool and skill calls, which add up line by line.
	counted map[string]*dateAgg
	// activity holds, per date, the minutes the session was seen working.
	activity map[string]*sessionDay
}

const claudeScanGuardBytes = 256

// claudeScansKept bounds the scans kept for files that may grow again.
const claudeScansKept = 8

func newClaudeScan(identity, projectName string) *claudeScan {
	return &claudeScan{
		identity:     identity,
		projectName:  projectName,
		messageUsage: make(map[string]*claudeUsageRecord),
		projectDates: make(map[string]map[string]bool),
		counted:      make(map[string]*dateAgg),
		activity:     make(map[string]*sessionDay),
	}
}

// scanSessionJSONL adds up one session file into byDate, reading only what the
// file gained since the last scan of it when it has only grown.
func (c *Collector) scanSessionJSONL(path, projectName string, byDate map[string]*dateAgg) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return
	}
	scan := c.claudeScans[path]
	if scan == nil || !scan.continues(f, info, projectName) {
		scan = newClaudeScan(usageStamp(info).Identity, projectName)
		scan.key = sessionKey(path)
	}
	scan.read(f, info)
	scan.finish(byDate)
	if c.claudeScans == nil {
		c.claudeScans = map[string]*claudeScan{}
	}
	c.claudeScans[path] = scan
}

// continues reports whether the file is the one the scan read, grown by appends.
func (s *claudeScan) continues(f *os.File, info os.FileInfo, projectName string) bool {
	if s.projectName != projectName || usageStamp(info).Identity != s.identity || info.Size() < s.offset {
		return false
	}
	if info.Size() == s.offset && !info.ModTime().Equal(s.modified) {
		return false // rewritten in place
	}
	if len(s.guard) > 0 {
		before := make([]byte, len(s.guard))
		if n, err := f.ReadAt(before, s.offset-int64(len(before))); n != len(before) || (err != nil && err != io.EOF) || !bytes.Equal(before, s.guard) {
			return false
		}
	}
	return true
}

// read consumes the complete lines from the offset to the size the file had
// when it was statted, and a last line that is a whole record already.
func (s *claudeScan) read(f *os.File, info os.FileInfo) {
	size := info.Size()
	s.modified = info.ModTime()
	reader := bufio.NewReaderSize(io.NewSectionReader(f, s.offset, size-s.offset), 1<<20)
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			trimmed := bytes.TrimSpace(line)
			if err != io.EOF || len(trimmed) == 0 || trimmed[0] != '{' || !json.Valid(trimmed) {
				break // a line still being written waits for its newline
			}
		}
		s.offset += int64(len(line))
		s.consume(line)
		if err != nil {
			break
		}
	}
	guard := int64(claudeScanGuardBytes)
	if s.offset < guard {
		guard = s.offset
	}
	s.guard = make([]byte, guard)
	if n, _ := f.ReadAt(s.guard, s.offset-guard); n != len(s.guard) {
		s.guard = nil
	}
}

func (s *claudeScan) consume(line []byte) {
	var entry claudeSessionLine
	if err := json.Unmarshal(line, &entry); err != nil {
		return
	}
	date := dateFromTimestamp(entry.Timestamp)
	if date == "" {
		return
	}

	lineProjectName := s.projectName
	if entry.Cwd != "" {
		lineProjectName = filepath.Base(entry.Cwd)
		s.cwd = entry.Cwd
	}
	// The agent works between a prompt or a tool's result and its answer;
	// the bookkeeping lines Claude Code writes (titles, modes, snapshots,
	// requests) are not work.
	if at := parseOccurrence(entry.Timestamp); !at.IsZero() && (entry.Type == "assistant" || entry.Type == "user") {
		local := at.In(time.Local)
		day := s.activity[local.Format("2006-01-02")]
		if day == nil {
			day = &sessionDay{provider: "claude"}
			s.activity[local.Format("2006-01-02")] = day
		}
		day.mark(local)
	}
	if lineProjectName != "" {
		if s.projectDates[lineProjectName] == nil {
			s.projectDates[lineProjectName] = make(map[string]bool)
		}
		s.projectDates[lineProjectName][date] = true
	}
	if entry.Type != "assistant" {
		return
	}
	if hasUsage(entry.Message.Usage) {
		key := entry.Message.ID
		if key == "" {
			key = entry.Timestamp + ":" + entry.Message.Model
		}
		rec := s.messageUsage[key]
		if rec == nil {
			rec = &claudeUsageRecord{
				occurredAt:  parseOccurrence(entry.Timestamp),
				date:        date,
				hour:        hourFromTimestamp(entry.Timestamp),
				projectName: lineProjectName,
				modelID:     entry.Message.Model,
			}
			s.messageUsage[key] = rec
		}
		rec.inputTokens = max64(rec.inputTokens, entry.Message.Usage.InputTokens)
		rec.outputTokens = max64(rec.outputTokens, entry.Message.Usage.OutputTokens)
		rec.cacheRead = max64(rec.cacheRead, entry.Message.Usage.CacheReadInputTokens)
		rec.cacheCreate = max64(rec.cacheCreate, entry.Message.Usage.CacheCreationInputTokens)
		rec.totalTokens = max64(rec.totalTokens, entry.Message.Usage.InputTokens+
			entry.Message.Usage.OutputTokens+
			entry.Message.Usage.CacheReadInputTokens+
			entry.Message.Usage.CacheCreationInputTokens)
	}

	if !bytes.Contains(line, []byte("tool_use")) {
		return
	}
	var content []struct {
		Type  string          `json:"type"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(entry.Message.Content, &content); err != nil {
		return
	}
	agg := ensureDateAgg(s.counted, date)
	for _, c := range content {
		if c.Type != "tool_use" {
			continue
		}
		if c.Name == "Skill" {
			var inp struct {
				Skill string `json:"skill"`
			}
			if err := json.Unmarshal(c.Input, &inp); err == nil && inp.Skill != "" {
				se := agg.skills[inp.Skill]
				if se == nil {
					se = &skillEntry{projects: make(map[string]bool)}
					agg.skills[inp.Skill] = se
				}
				se.calls++
				if lineProjectName != "" {
					se.projects[lineProjectName] = true
				}
			}
		} else {
			agg.tools[c.Name]++
		}
	}
}

// finish adds what the scan has learned to byDate. It leaves the scan as it
// is, to be read on from.
func (s *claudeScan) finish(byDate map[string]*dateAgg) {
	mergeDateAgg(byDate, s.counted)
	messageUsage, projectDates := s.messageUsage, s.projectDates
	for date, day := range s.activity {
		agg := ensureDateAgg(byDate, date)
		marked := agg.session(s.key, "claude", s.cwd)
		for h := range marked.hours {
			marked.hours[h].minutes |= day.hours[h].minutes
		}
	}

	for name, dates := range projectDates {
		for date := range dates {
			agg := ensureDateAgg(byDate, date)
			pe := agg.projects[name]
			if pe == nil {
				pe = &projectAggEntry{}
				agg.projects[name] = pe
			}
			pe.sessions++
		}
	}

	modelSessionsByDate := make(map[string]map[string]bool)

	for _, rec := range messageUsage {
		if rec.date == "" || rec.modelID == "" {
			continue
		}
		agg := ensureDateAgg(byDate, rec.date)
		key := modelAggKey("anthropic", rec.modelID)
		m := agg.models[key]
		before := useOf(m)
		m.totalTokens += rec.totalTokens
		m.inputTokens += rec.inputTokens
		m.outputTokens += rec.outputTokens
		m.reasoning += rec.reasoning
		m.cacheRead += rec.cacheRead
		m.cacheCreate += rec.cacheCreate
		addEstimatedCost(&m, "anthropic", rec.modelID, rec.occurredAt, rec.inputTokens, rec.outputTokens, rec.cacheRead, rec.cacheCreate)
		if modelSessionsByDate[rec.date] == nil {
			modelSessionsByDate[rec.date] = make(map[string]bool)
		}
		if !modelSessionsByDate[rec.date][rec.modelID] {
			m.sessions++
			modelSessionsByDate[rec.date][rec.modelID] = true
		}
		agg.models[key] = m
		noteModelUse(agg, s.key, "claude", s.cwd, rec.occurredAt.In(time.Local), before, m)

		// Accumulate into time-of-day slot.
		slot := rec.hour / 6
		if slot > 3 {
			slot = 3
		}
		agg.slots[slot].totalTokens += rec.totalTokens
		agg.slots[slot].inputTokens += rec.inputTokens
		agg.slots[slot].outputTokens += rec.outputTokens
		agg.slots[slot].reasoning += rec.reasoning
		agg.slots[slot].cacheRead += rec.cacheRead
		agg.slots[slot].cacheCreate += rec.cacheCreate
		agg.slots[slot].sessions++

		if rec.projectName == "" {
			continue
		}
		p := agg.projects[rec.projectName]
		if p == nil {
			p = &projectAggEntry{}
			agg.projects[rec.projectName] = p
		}
		p.totalTokens += rec.totalTokens
		p.inputTokens += rec.inputTokens
		p.outputTokens += rec.outputTokens
		p.reasoning += rec.reasoning
		p.cacheRead += rec.cacheRead
		p.cacheCreate += rec.cacheCreate
		cost, known := computeProviderKnownCost("anthropic", rec.modelID, rec.occurredAt, rec.inputTokens, rec.outputTokens, rec.cacheRead, rec.cacheCreate)
		p.cost += cost
		if known {
			p.estimatedCost += cost
			p.estimated = true
		}
		if !known {
			p.costUnknown = true
		}
	}
}

// decodeProjectDir converts "-home-daoleno-workspace-mewla" to "mewla" (last path component).
// The Claude Code directory encoding replaces "/" with "-" and prepends "-".
func decodeProjectDir(name string) string {
	name = strings.TrimSuffix(name, ".jsonl")
	// Reconstruct the path: leading "-" becomes "/", internal "-" become "/"
	if strings.HasPrefix(name, "-") {
		path := strings.ReplaceAll(name, "-", "/")
		// Use the last path component as the project name
		parts := strings.Split(strings.TrimRight(path, "/"), "/")
		if len(parts) > 0 {
			last := parts[len(parts)-1]
			if last != "" {
				return last
			}
		}
	}
	return name
}

// ── Grok collection ───────────────────────

type grokStatsSummary struct {
	Info struct {
		ID             string `json:"id"`
		CWD            string `json:"cwd"`
		CurrentModelID string `json:"current_model_id"`
	} `json:"info"`
	CurrentModelID string `json:"current_model_id"`
	UpdatedAt      string `json:"updated_at"`
	CreatedAt      string `json:"created_at"`
}

func (c *Collector) collectGrokStats(home string) map[string]*dateAgg {
	byDate := make(map[string]*dateAgg)

	sessionsRoot := filepath.Join(home, ".grok", "sessions")
	cwdEntries, err := os.ReadDir(sessionsRoot)
	if err != nil {
		return byDate
	}

	// A session's aggregate carries cost estimates from the price table, so
	// other rates drop them all (see collectClaudeSessionStats).
	prices.mu.RLock()
	current := cloneProviderPricing(prices.models)
	prices.mu.RUnlock()
	storeKey := grokUsageStoreKey(current)
	if c.grokFiles == nil {
		c.grokFiles, c.grokFilesPrices = c.loadGrokFiles(storeKey), current
	} else if !samePricing(cloneProviderPricing(c.grokFilesPrices), cloneProviderPricing(current)) {
		c.grokFiles, c.grokFilesPrices = map[string]grokSessionUsage{}, current
	}
	seen := make(map[string]bool, len(c.grokFiles))
	changed, complete := false, true

	for _, cwdEntry := range cwdEntries {
		if !cwdEntry.IsDir() {
			continue
		}
		cwdDir := filepath.Join(sessionsRoot, cwdEntry.Name())
		sessionEntries, err := os.ReadDir(cwdDir)
		if err != nil {
			complete = false
			continue
		}
		for _, sessionEntry := range sessionEntries {
			if !sessionEntry.IsDir() {
				continue
			}
			sessionDir := filepath.Join(cwdDir, sessionEntry.Name())
			seen[sessionDir] = true
			stamp := grokSessionStamp(sessionDir)
			if cached, ok := c.grokFiles[sessionDir]; ok && stamp != "" && cached.stamp == stamp {
				mergeDateAgg(byDate, cached.byDate)
				continue
			}
			sessionAgg := make(map[string]*dateAgg)
			c.scanGrokSession(sessionDir, cwdEntry.Name(), sessionAgg)
			// A session that changed while it was read is read again next time.
			if stamp != "" && grokSessionStamp(sessionDir) == stamp {
				c.grokFiles[sessionDir] = grokSessionUsage{stamp: stamp, byDate: sessionAgg}
				changed = true
			}
			mergeDateAgg(byDate, sessionAgg)
		}
	}
	if complete {
		for dir := range c.grokFiles {
			if !seen[dir] {
				delete(c.grokFiles, dir)
				changed = true
			}
		}
		if changed {
			c.saveGrokFiles(storeKey, c.grokFiles)
		}
	}

	return byDate
}

// grokSessionUsage is what one Grok session contributed, valid while the files
// it was read from keep their sizes and times.
type grokSessionUsage struct {
	stamp  string
	byDate map[string]*dateAgg
}

// grokSessionStamp names the state of the files a session's aggregate comes
// from. It is empty when one of them cannot be examined.
func grokSessionStamp(sessionDir string) string {
	var stamp strings.Builder
	for _, name := range []string{"summary.json", "chat_history.jsonl", "updates.jsonl", ""} {
		info, err := os.Stat(filepath.Join(sessionDir, name))
		if err != nil {
			if os.IsNotExist(err) && name != "" {
				fmt.Fprintf(&stamp, "%s|absent\n", name)
				continue
			}
			return ""
		}
		s := usageStamp(info)
		fmt.Fprintf(&stamp, "%s|%d|%d|%s\n", name, s.Size, s.Modified.UnixNano(), s.Identity)
	}
	return stamp.String()
}

// scanGrokSession adds one Grok session to byDate.
func (c *Collector) scanGrokSession(sessionDir, encodedCWD string, byDate map[string]*dateAgg) {
	summary, _ := readGrokStatsSummary(sessionDir)
	projectName := grokProjectName(summary, encodedCWD)
	modelID := firstNonEmptyString(
		strings.TrimSpace(summary.CurrentModelID),
		strings.TrimSpace(summary.Info.CurrentModelID),
		readGrokHistoryModel(filepath.Join(sessionDir, "chat_history.jsonl")),
	)

	if scanGrokUpdates(filepath.Join(sessionDir, "updates.jsonl"), projectName, modelID, byDate, ledgerSession{key: sessionDir, agent: "grok", cwd: summary.Info.CWD}) {
		return
	}
	if date := grokFallbackSessionDate(summary, sessionDir); date != "" {
		agg := ensureDateAgg(byDate, date)
		sourceModelID := firstNonEmptyString(modelID, grokAgentUnreportedModelID)
		key := modelAggKey("xai", sourceModelID)
		model := agg.models[key]
		model.provider, model.modelID = "xai", sourceModelID
		model.costUnknown = true
		model.totalTokensUnknown = true
		model.tokenBreakdownUnknown = true
		model.sessions++
		agg.models[key] = model
		if projectName != "" {
			incrementProjectSession(agg, projectName)
			project := agg.projects[projectName]
			project.costUnknown = true
			project.totalTokensUnknown = true
			project.tokenBreakdownUnknown = true
		}
	}
}

func readGrokStatsSummary(sessionDir string) (grokStatsSummary, error) {
	data, err := os.ReadFile(filepath.Join(sessionDir, "summary.json"))
	if err != nil {
		return grokStatsSummary{}, err
	}
	var summary grokStatsSummary
	if err := json.Unmarshal(data, &summary); err != nil {
		return grokStatsSummary{}, err
	}
	return summary, nil
}

func grokProjectName(summary grokStatsSummary, encodedCWD string) string {
	if cwd := strings.TrimSpace(summary.Info.CWD); cwd != "" {
		if name := filepath.Base(filepath.Clean(cwd)); name != "." && name != string(filepath.Separator) {
			return name
		}
	}
	return decodeGrokProjectDir(encodedCWD)
}

func decodeGrokProjectDir(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	if decoded, err := url.PathUnescape(name); err == nil {
		name = decoded
	}
	if base := filepath.Base(filepath.Clean(name)); base != "." && base != string(filepath.Separator) {
		return base
	}
	return name
}

func readGrokHistoryModel(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()

	var latest string
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 1024*1024), 16*1024*1024)
	for scanner.Scan() {
		var record struct {
			ModelID string `json:"model_id"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &record); err == nil && strings.TrimSpace(record.ModelID) != "" {
			latest = strings.TrimSpace(record.ModelID)
		}
	}
	return latest
}

func scanGrokUpdates(path, projectName, fallbackModelID string, byDate map[string]*dateAgg, session ledgerSession) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()

	type updateMeta struct {
		TotalTokens      json.RawMessage `json:"totalTokens"`
		ModelID          string          `json:"modelId"`
		ModelIDSnake     string          `json:"model_id"`
		AgentTimestampMs json.RawMessage `json:"agentTimestampMs"`
	}
	type updateLine struct {
		Timestamp json.RawMessage `json:"timestamp"`
		Params    struct {
			Meta   updateMeta `json:"_meta"`
			Update struct {
				Meta updateMeta `json:"_meta"`
			} `json:"update"`
		} `json:"params"`
	}

	lastModelID := strings.TrimSpace(fallbackModelID)
	var previousTotal int64
	hasPrevious := false
	hasActivity := false
	seenModelDate := make(map[string]bool)
	seenProjectDate := make(map[string]bool)
	seenSlotDate := make(map[string]bool)

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 1024*1024), 16*1024*1024)
	for scanner.Scan() {
		var line updateLine
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			continue
		}

		if modelID := firstNonEmptyString(
			line.Params.Meta.ModelID,
			line.Params.Meta.ModelIDSnake,
			line.Params.Update.Meta.ModelID,
			line.Params.Update.Meta.ModelIDSnake,
		); modelID != "" {
			lastModelID = modelID
		}

		total, ok := firstRawInt64(line.Params.Meta.TotalTokens, line.Params.Update.Meta.TotalTokens)
		if !ok || total <= 0 {
			continue
		}
		timestamp, ok := unixTimestampFromRaw(line.Timestamp)
		if !ok {
			timestamp, ok = unixTimestampFromRaw(line.Params.Meta.AgentTimestampMs)
		}
		if !ok {
			continue
		}

		delta := total
		if hasPrevious {
			if total >= previousTotal {
				delta = total - previousTotal
			} else {
				delta = total
			}
		}
		previousTotal = total
		hasPrevious = true
		if delta <= 0 {
			continue
		}

		local := time.Unix(timestamp, 0).In(time.Local)
		date := local.Format("2006-01-02")
		slot := local.Hour() / 6
		if slot > 3 {
			slot = 3
		}
		modelID := firstNonEmptyString(lastModelID, fallbackModelID, grokAgentUnreportedModelID)

		agg := ensureDateAgg(byDate, date)
		key := modelAggKey("xai", modelID)
		m := agg.models[key]
		before := useOf(m)
		m.provider, m.modelID = "xai", modelID
		m.totalTokens += delta
		m.costUnknown = true
		m.tokenBreakdownUnknown = true
		modelDateKey := date + "\x00" + modelID
		if !seenModelDate[modelDateKey] {
			m.sessions++
			seenModelDate[modelDateKey] = true
		}
		agg.models[key] = m
		noteModel(agg, session.key, session.agent, session.cwd, local, before, m)

		if projectName != "" {
			p := ensureProjectAgg(agg, projectName)
			p.totalTokens += delta
			p.costUnknown = true
			p.tokenBreakdownUnknown = true
			projectDateKey := date + "\x00" + projectName
			if !seenProjectDate[projectDateKey] {
				p.sessions++
				seenProjectDate[projectDateKey] = true
			}
		}

		agg.slots[slot].totalTokens += delta
		agg.slots[slot].costUnknown = true
		slotDateKey := fmt.Sprintf("%s\x00%d", date, slot)
		if !seenSlotDate[slotDateKey] {
			agg.slots[slot].sessions++
			seenSlotDate[slotDateKey] = true
		}
		hasActivity = true
	}
	return hasActivity
}

func grokFallbackSessionDate(summary grokStatsSummary, sessionDir string) string {
	for _, value := range []string{summary.UpdatedAt, summary.CreatedAt} {
		if date := dateFromTimestamp(value); date != "" {
			return date
		}
	}
	for _, name := range []string{"updates.jsonl", "chat_history.jsonl", "summary.json"} {
		if info, err := os.Stat(filepath.Join(sessionDir, name)); err == nil {
			return info.ModTime().In(time.Local).Format("2006-01-02")
		}
	}
	if info, err := os.Stat(sessionDir); err == nil {
		return info.ModTime().In(time.Local).Format("2006-01-02")
	}
	return ""
}

// ── Codex CLI collection ───────────────────────────────────

type codexDailyEntry struct {
	sessions        int
	totalTokens     int64
	inputTokens     int64
	outputTokens    int64
	reasoningTokens int64
	cacheRead       int64
}

// codexStateStamp names the state of Codex's database: its file and the
// write-ahead log beside it. It is empty when a file cannot be examined, which
// reads as "changed".
func codexStateStamp(dbPath string) string {
	var stamp strings.Builder
	for _, path := range []string{dbPath, dbPath + "-wal"} {
		info, err := os.Stat(path)
		if err != nil {
			if os.IsNotExist(err) && path != dbPath {
				continue
			}
			return ""
		}
		s := usageStamp(info)
		fmt.Fprintf(&stamp, "%s|%d|%d|%s\n", path, s.Size, s.Modified.UnixNano(), s.Identity)
	}
	return stamp.String()
}

func (c *Collector) collectCodexStats(home string) (map[string]codexDailyEntry, map[string]map[string]modelAggEntry, map[string]map[string]*projectAggEntry, map[string]*dateAgg) {
	daily := make(map[string]codexDailyEntry)
	modelsByDate := make(map[string]map[string]modelAggEntry)
	projectsByDate := make(map[string]map[string]*projectAggEntry)
	sessionsByDate := make(map[string]*dateAgg)

	dbPath := providerpaths.CodexStateDB(home)
	if _, err := os.Stat(dbPath); err != nil {
		return daily, modelsByDate, projectsByDate, sessionsByDate
	}

	// Check if sqlite3 is available
	sqlite3, err := exec.LookPath("sqlite3")
	if err != nil {
		c.warn("codex-sqlite3", "sqlite3 not found, skipping Codex stats", nil)
		return daily, modelsByDate, projectsByDate, sessionsByDate
	}

	// The sqlite3 process reads the state database, and the daemon is charged
	// for what its children read: an unchanged database is not asked again.
	stamp := codexStateStamp(dbPath)
	out := c.codexThreads.out
	if stamp == "" || stamp != c.codexThreads.stamp {
		var err error
		out, err = procspawn.Command("sqlite3 stats", sqlite3, "-readonly", "-json", dbPath,
			"SELECT id, cwd, model, rollout_path FROM threads WHERE tokens_used > 0").Output()
		if err != nil {
			c.warn("codex-query", "Codex sqlite3 query failed", err)
			return daily, modelsByDate, projectsByDate, sessionsByDate
		}
		c.codexThreads = codexThreadList{stamp: stamp, out: out}
	}

	var threads []struct {
		ID          string `json:"id"`
		Cwd         string `json:"cwd"`
		Model       string `json:"model"`
		RolloutPath string `json:"rollout_path"`
	}
	if err := json.Unmarshal(out, &threads); err != nil {
		c.warn("codex-parse", "could not parse Codex sqlite3 output", err)
		return daily, modelsByDate, projectsByDate, sessionsByDate
	}

	skipped := 0
	var skippedExamples []string
	for _, t := range threads {
		modelID := t.Model
		if modelID == "" {
			modelID = codexUnreportedModelID
		}
		projectName := filepath.Base(t.Cwd)
		if projectName == "." || projectName == "/" {
			projectName = ""
		}

		usageByDate, err := c.readCodexUsageByDate(t.RolloutPath, time.Local)
		if errors.Is(err, os.ErrNotExist) || (err == nil && len(usageByDate) == 0) {
			continue
		}
		if err != nil {
			skipped++
			if len(skippedExamples) < 3 {
				threadID := t.ID
				if threadID == "" {
					threadID = t.RolloutPath
				}
				skippedExamples = append(skippedExamples, fmt.Sprintf("%s (%s)", threadID, err))
			}
			continue
		}

		for date, usage := range usageByDate {
			if !usage.hasTokens() {
				continue
			}

			d := daily[date]
			d.sessions++
			d.totalTokens += usage.totalTokens
			d.inputTokens += usage.inputTokens
			d.outputTokens += usage.outputTokens
			d.reasoningTokens += usage.reasoningTokens
			d.cacheRead += usage.cacheRead
			daily[date] = d

			models := modelsByDate[date]
			if models == nil {
				models = make(map[string]modelAggEntry)
				modelsByDate[date] = models
			}
			key := modelAggKey("openai", modelID)
			m := models[key]
			m.totalTokens += usage.totalTokens
			m.inputTokens += usage.inputTokens
			m.outputTokens += usage.outputTokens
			m.reasoning += usage.reasoningTokens
			m.cacheRead += usage.cacheRead
			cost, known := computeCodexContextCost(modelID, usage)
			m.provider, m.modelID = "openai", modelID
			m.estimatedCost += cost
			m.estimated = m.estimated || known || cost > 0
			m.costUnknown = m.costUnknown || !known
			m.sessions++
			models[key] = m
			addCodexSession(ensureDateAgg(sessionsByDate, date), t.RolloutPath, t.Cwd, usage, cost, known)

			if projectName == "" {
				continue
			}

			projects := projectsByDate[date]
			if projects == nil {
				projects = make(map[string]*projectAggEntry)
				projectsByDate[date] = projects
			}
			p := projects[projectName]
			if p == nil {
				p = &projectAggEntry{}
				projects[projectName] = p
			}
			p.totalTokens += usage.totalTokens
			p.inputTokens += usage.inputTokens
			p.outputTokens += usage.outputTokens
			p.reasoning += usage.reasoningTokens
			p.cacheRead += usage.cacheRead
			p.cost += cost
			p.estimatedCost += cost
			if known || cost > 0 {
				p.estimated = true
			}
			if !known {
				p.costUnknown = true
			}
			p.sessions++
		}
	}
	if skipped > 0 {
		c.warn("codex-skipped", "skipped Codex threads without a parsable token_count rollout", nil,
			slog.Int("count", skipped), slog.String("examples", strings.Join(skippedExamples, "; ")))
	}

	return daily, modelsByDate, projectsByDate, sessionsByDate
}

type codexUsage struct {
	totalTokens     int64
	inputTokens     int64
	outputTokens    int64
	reasoningTokens int64
	cacheRead       int64
	byContext       map[int64]codexContextUse
	// hours is the date's tokens and working minutes by local hour.
	hours [24]codexHour
}

// codexContextUse is the tokens of the requests of one input context. There is
// one for nearly every request a session made, for every session on the
// machine, all kept in memory: it holds the counts pricing reads and nothing
// else. Its field names are the on-disk usage cache's.
type codexContextUse struct {
	Total, Input, Output, Reasoning, Cache int64
}

func (u codexContextUse) add(delta codexUsage) codexContextUse {
	u.Total += delta.totalTokens
	u.Input += delta.inputTokens
	u.Output += delta.outputTokens
	u.Reasoning += delta.reasoningTokens
	u.Cache += delta.cacheRead
	return u
}

type codexHour struct {
	tokens  int64
	minutes uint64
}

type codexRolloutCacheEntry struct {
	size     int64
	modTime  time.Time
	timezone string
	byDate   map[string]codexUsage
	err      error
}

func (u codexUsage) hasTokens() bool {
	return u.totalTokens > 0 ||
		u.inputTokens > 0 ||
		u.outputTokens > 0 ||
		u.reasoningTokens > 0 ||
		u.cacheRead > 0
}

func readCodexUsage(path string) (codexUsage, error) {
	byDate, err := readCodexUsageByDate(path, time.Local)
	if err != nil {
		return codexUsage{}, err
	}

	var usage codexUsage
	for _, bucket := range byDate {
		usage = addCodexUsage(usage, bucket)
	}
	if !usage.hasTokens() {
		return codexUsage{}, fmt.Errorf("no token_count event found")
	}
	return usage, nil
}

func (c *Collector) readCodexUsageByDate(path string, loc *time.Location) (map[string]codexUsage, error) {
	info, err := os.Stat(path)
	if err != nil {
		c.codexRolloutCacheMu.Lock()
		delete(c.codexRolloutCache, path)
		c.codexRolloutCacheMu.Unlock()
		return nil, err
	}
	timezone := ""
	if loc != nil {
		timezone = loc.String()
	}

	c.codexRolloutCacheMu.Lock()
	if cached, ok := c.codexRolloutCache[path]; ok && cached.size == info.Size() &&
		cached.modTime.Equal(info.ModTime()) && cached.timezone == timezone {
		c.codexRolloutCacheMu.Unlock()
		return cloneCodexUsageByDate(cached.byDate), cached.err
	}
	c.codexRolloutCacheMu.Unlock()

	byDate, readErr := storedUsageFile(c.usageCacheDir, "codex-hours:"+timezone, path, func() (map[string]codexUsage, error) { return readCodexUsageByDate(path, loc) })
	c.codexRolloutCacheMu.Lock()
	if c.codexRolloutCache == nil {
		c.codexRolloutCache = make(map[string]codexRolloutCacheEntry)
	}
	c.codexRolloutCache[path] = codexRolloutCacheEntry{
		size: info.Size(), modTime: info.ModTime(), timezone: timezone, byDate: cloneCodexUsageByDate(byDate), err: readErr,
	}
	c.codexRolloutCacheMu.Unlock()
	return byDate, readErr
}

func cloneCodexUsageByDate(source map[string]codexUsage) map[string]codexUsage {
	if source == nil {
		return nil
	}
	clone := make(map[string]codexUsage, len(source))
	for date, usage := range source {
		if usage.byContext != nil {
			usage.byContext = maps.Clone(usage.byContext)
		}
		clone[date] = usage
	}
	return clone
}

func readCodexUsageByDate(path string, loc *time.Location) (map[string]codexUsage, error) {
	if path == "" {
		return nil, fmt.Errorf("empty rollout path")
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	type tokenCountLine struct {
		Timestamp string `json:"timestamp"`
		Type      string `json:"type"`
		Payload   struct {
			Type string `json:"type"`
			Info *struct {
				LastTokenUsage *struct {
					InputTokens           int64 `json:"input_tokens"`
					CachedInputTokens     int64 `json:"cached_input_tokens"`
					OutputTokens          int64 `json:"output_tokens"`
					ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
					TotalTokens           int64 `json:"total_tokens"`
				} `json:"last_token_usage"`
				TotalTokenUsage *struct {
					InputTokens           int64 `json:"input_tokens"`
					CachedInputTokens     int64 `json:"cached_input_tokens"`
					OutputTokens          int64 `json:"output_tokens"`
					ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
					TotalTokens           int64 `json:"total_tokens"`
				} `json:"total_token_usage"`
			} `json:"info"`
		} `json:"payload"`
	}

	byDate := make(map[string]codexUsage)
	var previous *codexUsage
	// working marks the minutes the session worked, joined as sessionDay does.
	working := map[string]*sessionDay{}
	reader := bufio.NewReader(f)
	for {
		raw, err := reader.ReadBytes('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		if len(raw) == 0 {
			break
		}
		if !bytes.Contains(raw, []byte(`"token_count"`)) {
			continue
		}
		var line tokenCountLine
		if err := json.Unmarshal(raw, &line); err != nil {
			continue
		}
		if line.Type != "event_msg" || line.Payload.Type != "token_count" {
			continue
		}
		if line.Payload.Info == nil || line.Payload.Info.TotalTokenUsage == nil {
			continue
		}

		date, hour, ok := localDateHourFromTimestamp(line.Timestamp, loc)
		if !ok || date == "" {
			continue
		}
		if loc == nil {
			loc = time.Local
		}
		if day := working[date]; day == nil {
			working[date] = &sessionDay{}
		}
		working[date].mark(parseOccurrence(line.Timestamp).In(loc))

		current := codexUsageFromTotals(line.Payload.Info.TotalTokenUsage)
		if !current.hasTokens() {
			continue
		}

		delta := current
		if previous != nil {
			delta = diffCodexUsage(current, *previous)
		}
		if !delta.hasTokens() {
			previous = &current
			continue
		}

		bucket := addCodexUsage(byDate[date], delta)
		bucket.hours[hour].tokens += delta.totalTokens
		if bucket.byContext == nil {
			bucket.byContext = make(map[int64]codexContextUse)
		}
		inputContext := int64(-1)
		if last := line.Payload.Info.LastTokenUsage; last != nil {
			request := codexUsageFromTotals(last)
			// Duplicate reports, missing events and cumulative gaps are not
			// single requests. Only an exact delta match establishes context.
			if request.totalTokens == delta.totalTokens && request.inputTokens == delta.inputTokens &&
				request.outputTokens == delta.outputTokens && request.cacheRead == delta.cacheRead &&
				request.reasoningTokens == delta.reasoningTokens && last.InputTokens >= last.CachedInputTokens {
				inputContext = last.InputTokens
			}
		}
		bucket.byContext[inputContext] = bucket.byContext[inputContext].add(delta)
		byDate[date] = bucket
		previous = &current
	}
	for date, day := range working {
		bucket, ok := byDate[date]
		if !ok {
			continue
		}
		for h := range bucket.hours {
			bucket.hours[h].minutes |= day.hours[h].minutes
		}
		byDate[date] = bucket
	}
	return byDate, nil
}

func codexUsageFromTotals(total *struct {
	InputTokens           int64 `json:"input_tokens"`
	CachedInputTokens     int64 `json:"cached_input_tokens"`
	OutputTokens          int64 `json:"output_tokens"`
	ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
	TotalTokens           int64 `json:"total_tokens"`
}) codexUsage {
	if total == nil {
		return codexUsage{}
	}

	uncachedInput := total.InputTokens - total.CachedInputTokens
	if uncachedInput < 0 {
		uncachedInput = total.InputTokens
	}

	totalTokens := total.TotalTokens
	if totalTokens <= 0 {
		totalTokens = total.InputTokens + total.OutputTokens
	}

	return codexUsage{
		totalTokens:     totalTokens,
		inputTokens:     uncachedInput,
		outputTokens:    total.OutputTokens,
		reasoningTokens: total.ReasoningOutputTokens,
		cacheRead:       total.CachedInputTokens,
	}
}

// addCodexSession adds one rollout's use on a date to its session. Codex
// reports tokens, not prices, per hour: the date's cost is spread over the
// hours by their tokens.
func addCodexSession(agg *dateAgg, rolloutPath, cwd string, usage codexUsage, cost float64, known bool) {
	s := agg.session(rolloutPath, "codex", cwd)
	s.tokens += usage.totalTokens
	s.cost += cost
	if !known {
		s.costUnknown = true
	}
	placed := int64(0)
	for h := range usage.hours {
		placed += usage.hours[h].tokens
	}
	for h := range usage.hours {
		hour := usage.hours[h]
		s.hours[h].tokens += hour.tokens
		s.hours[h].minutes |= hour.minutes
		if placed > 0 {
			s.hours[h].cost += cost * float64(hour.tokens) / float64(placed)
		}
	}
	if placed != usage.totalTokens {
		// A cache written before hours were kept: the date's use, at noon.
		s.hours[12].tokens += usage.totalTokens - placed
		if placed == 0 {
			s.hours[12].cost += cost
		}
	}
}

func addCodexUsage(dst, src codexUsage) codexUsage {
	dst.totalTokens += src.totalTokens
	dst.inputTokens += src.inputTokens
	dst.outputTokens += src.outputTokens
	dst.reasoningTokens += src.reasoningTokens
	dst.cacheRead += src.cacheRead
	for h := range dst.hours {
		dst.hours[h].tokens += src.hours[h].tokens
		dst.hours[h].minutes |= src.hours[h].minutes
	}
	return dst
}

func diffCodexUsage(current, previous codexUsage) codexUsage {
	// Token totals should normally be monotonic. If they reset, treat the new
	// snapshot as a fresh baseline instead of producing negative deltas.
	if current.totalTokens < previous.totalTokens ||
		current.inputTokens < previous.inputTokens ||
		current.outputTokens < previous.outputTokens ||
		current.reasoningTokens < previous.reasoningTokens ||
		current.cacheRead < previous.cacheRead {
		return current
	}

	return codexUsage{
		totalTokens:     current.totalTokens - previous.totalTokens,
		inputTokens:     current.inputTokens - previous.inputTokens,
		outputTokens:    current.outputTokens - previous.outputTokens,
		reasoningTokens: current.reasoningTokens - previous.reasoningTokens,
		cacheRead:       current.cacheRead - previous.cacheRead,
	}
}

// ── Aggregation helpers ────────────────────────────────────

func (c *Collector) aggregateRange(dailyMap map[string]dailyEntry, fromDate, toDate string) *RangeData {
	rd := &RangeData{}
	for date, d := range dailyMap {
		if date < fromDate || date > toDate {
			continue
		}
		rd.Sessions += d.sessions
	}
	return rd
}

func buildDailySessions(claudeByDate map[string]*dateAgg, codexDaily map[string]codexDailyEntry) map[string]dailyEntry {
	dailyMap := make(map[string]dailyEntry)
	for date, agg := range claudeByDate {
		d := dailyMap[date]
		seenProjects := make(map[string]bool)
		for name, project := range agg.projects {
			if project.sessions <= 0 || seenProjects[name] {
				continue
			}
			d.sessions += project.sessions
			seenProjects[name] = true
		}
		dailyMap[date] = d
	}
	for date, cd := range codexDaily {
		d := dailyMap[date]
		d.sessions += cd.sessions
		dailyMap[date] = d
	}
	return dailyMap
}

// modelCostFor adds the explicit reported and estimated components. known is
// false when any record lacked both an exact charge and an applicable provider
// tariff. The legacy branch supports model-only fixtures predating provider
// identity; production records always take the explicit branch.
func modelCostFor(modelID string, m modelAggEntry) (cost float64, known bool) {
	if m.estimated || m.provider != "" || m.modelID != "" {
		if m.recorded != nil {
			cost += m.recorded.cost
		}
		return cost + m.estimatedCost, !m.costUnknown
	}
	estInput, estOutput, estReasoning, estCacheRead, estCacheCreate := m.inputTokens, m.outputTokens, m.reasoning, m.cacheRead, m.cacheCreate
	if m.recorded != nil {
		estInput = max64(0, estInput-m.recorded.input)
		estOutput = max64(0, estOutput-m.recorded.output)
		estReasoning = max64(0, estReasoning-m.recorded.reasoning)
		estCacheRead = max64(0, estCacheRead-m.recorded.cacheRead)
		estCacheCreate = max64(0, estCacheCreate-m.recorded.cacheCreate)
		cost = m.recorded.cost
	}
	if estInput+estOutput+estReasoning+estCacheRead+estCacheCreate == 0 {
		return cost, true
	}
	estimate, known := computeKnownCost(modelID, estInput, estOutput, estReasoning, estCacheRead, estCacheCreate)
	return cost + estimate, known
}

func buildModelStats(modelAgg map[string]modelAggEntry) []ModelStat {
	var result []ModelStat
	for modelID, m := range modelAgg {
		provider, rawModelID := splitModelAggKey(modelID, m)
		cost, known := modelCostFor(modelID, m)
		costKnown := known && !m.costUnknown
		unpricedReason := ""
		if !costKnown {
			switch p, exists := currentProviderPricing(provider, rawModelID); {
			case provider == antigravityStatsProvider:
				// agy runs on the person's Google plan, not a per-token tariff.
				unpricedReason = "plan"
			case known:
				unpricedReason = "missing_usage"
			case !exists:
				unpricedReason = "missing_model"
			case p.tiered:
				unpricedReason = "insufficient_context"
			default:
				unpricedReason = "missing_rate"
			}
		}
		reported := 0.0
		if m.recorded != nil {
			reported = m.recorded.cost
		}
		source, referenceProvider := "", ""
		pricingUpdatedAt := ""
		if p, ok := currentProviderPricing(provider, rawModelID); ok {
			source, referenceProvider = p.priceSource(), provider
			if !p.updatedAt.IsZero() {
				pricingUpdatedAt = p.updatedAt.Format(time.RFC3339)
			}
		}
		result = append(result, ModelStat{
			ID: rawModelID, ReportedCost: reported, EstimatedCost: cost - reported,
			EstimateSource: source, ReferenceProvider: referenceProvider,
			PricingUpdatedAt:    pricingUpdatedAt,
			UnpricedReason:      unpricedReason,
			Name:                displayName(rawModelID),
			Provider:            provider,
			TotalTokens:         m.totalTokens,
			TotalTokensKnown:    !m.totalTokensUnknown,
			InputTokens:         m.inputTokens,
			OutputTokens:        m.outputTokens,
			ReasoningTokens:     m.reasoning,
			CacheRead:           m.cacheRead,
			CacheCreate:         m.cacheCreate,
			TokenBreakdownKnown: !m.tokenBreakdownUnknown,
			Cost:                cost,
			CostKnown:           costKnown,
			CostReported:        recordedCost(m),
			CostEstimated:       m.estimatedCost,
			CostProvenance:      costProvenance(m),
			Sessions:            m.sessions,
		})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].CostKnown != result[j].CostKnown {
			return result[i].CostKnown
		}
		if result[i].Cost == result[j].Cost {
			if result[i].TotalTokens == result[j].TotalTokens {
				return result[i].Sessions > result[j].Sessions
			}
			return result[i].TotalTokens > result[j].TotalTokens
		}
		return result[i].Cost > result[j].Cost
	})
	return result
}

func recordedCost(m modelAggEntry) float64 {
	if m.recorded != nil {
		return m.recorded.cost
	}
	return 0
}
func costProvenance(m modelAggEntry) CostProvenance {
	hasReported := m.recorded != nil
	hasEstimated := m.estimated
	if (hasReported && hasEstimated) || ((hasReported || hasEstimated) && m.costUnknown) {
		return CostProvenanceMixed
	}
	if hasReported {
		return CostProvenanceReported
	}
	if hasEstimated {
		return CostProvenanceEstimated
	}
	return CostProvenanceUnknown
}

func buildProjectStats(projectAgg map[string]*projectAggEntry, extra ...map[string]*projectAggEntry) []ProjectStat {
	for _, more := range extra {
		mergeProjectAgg(projectAgg, more)
	}

	var result []ProjectStat
	for name, p := range projectAgg {
		result = append(result, ProjectStat{
			Name:                name,
			TotalTokens:         p.totalTokens,
			TotalTokensKnown:    !p.totalTokensUnknown,
			InputTokens:         p.inputTokens,
			OutputTokens:        p.outputTokens,
			ReasoningTokens:     p.reasoning,
			CacheRead:           p.cacheRead,
			CacheCreate:         p.cacheCreate,
			TokenBreakdownKnown: !p.tokenBreakdownUnknown,
			Cost:                p.cost,
			CostKnown:           !p.costUnknown,
			CostReported:        p.reportedCost,
			CostEstimated:       p.estimatedCost,
			CostProvenance:      projectCostProvenance(p),
			Sessions:            p.sessions,
		})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].CostKnown != result[j].CostKnown {
			return result[i].CostKnown
		}
		if result[i].Cost == result[j].Cost {
			if result[i].TotalTokens == result[j].TotalTokens {
				return result[i].Sessions > result[j].Sessions
			}
			return result[i].TotalTokens > result[j].TotalTokens
		}
		return result[i].Cost > result[j].Cost
	})
	return result
}

func projectCostProvenance(p *projectAggEntry) CostProvenance {
	if (p.reported && p.estimated) || ((p.reported || p.estimated) && p.costUnknown) {
		return CostProvenanceMixed
	}
	if p.reported {
		return CostProvenanceReported
	}
	if p.estimated {
		return CostProvenanceEstimated
	}
	return CostProvenanceUnknown
}

func buildToolStats(tools map[string]int) []ToolStat {
	var result []ToolStat
	for name, calls := range tools {
		result = append(result, ToolStat{Name: name, Calls: calls})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Calls > result[j].Calls })
	return result
}

func buildSkillStats(skills map[string]*skillEntry) []SkillStat {
	var result []SkillStat
	for name, se := range skills {
		projects := make([]string, 0, len(se.projects))
		for p := range se.projects {
			projects = append(projects, p)
		}
		sort.Strings(projects)
		result = append(result, SkillStat{Name: name, Calls: se.calls, Projects: projects})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Calls > result[j].Calls })
	return result
}

func attachRangeTotals(rd *RangeData) {
	var totalCost float64
	var totalTokens, totalInput, totalOutput, totalReasoning, totalCacheRead, totalCacheCreate int64
	costKnown := true
	totalTokensKnown := true
	tokenBreakdownKnown := true
	for _, m := range rd.Models {
		totalCost += m.Cost
		rd.CostReported += m.CostReported
		rd.CostEstimated += m.CostEstimated
		rd.CostProvenance = mergeCostProvenance(rd.CostProvenance, m.CostProvenance)
		totalTokens += m.TotalTokens
		totalInput += m.InputTokens
		totalOutput += m.OutputTokens
		totalReasoning += m.ReasoningTokens
		totalCacheRead += m.CacheRead
		totalCacheCreate += m.CacheCreate
		if !m.CostKnown {
			costKnown = false
		}
		if !m.TotalTokensKnown {
			totalTokensKnown = false
		}
		if !m.TokenBreakdownKnown {
			tokenBreakdownKnown = false
		}
	}
	for _, p := range rd.Projects {
		if !p.CostKnown {
			costKnown = false
		}
		if !p.TotalTokensKnown {
			totalTokensKnown = false
		}
		if !p.TokenBreakdownKnown {
			tokenBreakdownKnown = false
		}
	}
	rd.Cost = totalCost
	rd.CostKnown = costKnown
	if rd.CostProvenance == "" {
		rd.CostProvenance = CostProvenanceUnknown
	}
	rd.TotalTokens = totalTokens
	rd.TotalTokensKnown = totalTokensKnown
	rd.InputTokens = totalInput
	rd.OutputTokens = totalOutput
	rd.ReasoningTokens = totalReasoning
	rd.CacheRead = totalCacheRead
	rd.CacheCreate = totalCacheCreate
	rd.TokenBreakdownKnown = tokenBreakdownKnown
}

// buildDayCells aggregates per-day activity from Claude and Codex data.
func buildDayCells(claudeByDate map[string]*dateAgg, codexModelsByDate map[string]map[string]modelAggEntry, fromDate, toDate string) []DayCell {
	dayCosts := make(map[string]*DayCell)

	// Claude data
	for date, agg := range claudeByDate {
		if date < fromDate || date > toDate {
			continue
		}
		dc := dayCosts[date]
		if dc == nil {
			dc = &DayCell{Date: date, CostKnown: true, TotalTokensKnown: true, TokenBreakdownKnown: true}
			dayCosts[date] = dc
		}
		for modelID, m := range agg.models {
			dc.TotalTokens += m.totalTokens
			dc.InputTokens += m.inputTokens
			dc.OutputTokens += m.outputTokens
			dc.ReasoningTokens += m.reasoning
			dc.CacheRead += m.cacheRead
			dc.CacheCreate += m.cacheCreate
			dc.Sessions += m.sessions
			cost, known := modelCostFor(modelID, m)
			dc.Cost += cost
			dc.CostReported += recordedCost(m)
			dc.CostEstimated += m.estimatedCost
			dc.CostProvenance = mergeCostProvenance(dc.CostProvenance, costProvenance(m))
			if !known || m.costUnknown {
				dc.CostKnown = false
			}
			if m.totalTokensUnknown {
				dc.TotalTokensKnown = false
			}
			if m.tokenBreakdownUnknown {
				dc.TokenBreakdownKnown = false
			}
		}
		if projectSessions := projectSessionCount(agg.projects); projectSessions > dc.Sessions {
			dc.Sessions = projectSessions
		}
		for _, project := range agg.projects {
			if project != nil {
				if project.costUnknown {
					dc.CostKnown = false
				}
				if project.totalTokensUnknown {
					dc.TotalTokensKnown = false
				}
				if project.tokenBreakdownUnknown {
					dc.TokenBreakdownKnown = false
				}
			}
		}
	}

	// Codex data
	for date, models := range codexModelsByDate {
		if date < fromDate || date > toDate {
			continue
		}
		dc := dayCosts[date]
		if dc == nil {
			dc = &DayCell{Date: date, CostKnown: true, TotalTokensKnown: true, TokenBreakdownKnown: true}
			dayCosts[date] = dc
		}
		for modelID, m := range models {
			dc.TotalTokens += m.totalTokens
			dc.InputTokens += m.inputTokens
			dc.OutputTokens += m.outputTokens
			dc.ReasoningTokens += m.reasoning
			dc.CacheRead += m.cacheRead
			dc.Sessions += m.sessions
			cost, known := modelCostFor(modelID, m)
			dc.Cost += cost
			dc.CostReported += recordedCost(m)
			dc.CostEstimated += m.estimatedCost
			dc.CostProvenance = mergeCostProvenance(dc.CostProvenance, costProvenance(m))
			if !known || m.costUnknown {
				dc.CostKnown = false
			}
			if m.totalTokensUnknown {
				dc.TotalTokensKnown = false
			}
			if m.tokenBreakdownUnknown {
				dc.TokenBreakdownKnown = false
			}
		}
	}

	// Sort by date ascending
	result := make([]DayCell, 0, len(dayCosts))
	for _, dc := range dayCosts {
		if dc.CostProvenance == "" {
			dc.CostProvenance = CostProvenanceUnknown
		}
		result = append(result, *dc)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Date < result[j].Date })
	return result
}

func mergeCostProvenance(current, next CostProvenance) CostProvenance {
	if current == "" {
		return next
	}
	if current == next {
		return current
	}
	return CostProvenanceMixed
}

func homeDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

func ensureDateAgg(byDate map[string]*dateAgg, date string) *dateAgg {
	agg := byDate[date]
	if agg != nil {
		return agg
	}
	agg = &dateAgg{
		models:   make(map[string]modelAggEntry),
		tools:    make(map[string]int),
		skills:   make(map[string]*skillEntry),
		projects: make(map[string]*projectAggEntry),
	}
	byDate[date] = agg
	return agg
}

func ensureProjectAgg(agg *dateAgg, projectName string) *projectAggEntry {
	if agg.projects == nil {
		agg.projects = make(map[string]*projectAggEntry)
	}
	p := agg.projects[projectName]
	if p == nil {
		p = &projectAggEntry{}
		agg.projects[projectName] = p
	}
	return p
}

func incrementProjectSession(agg *dateAgg, projectName string) {
	if projectName == "" {
		return
	}
	ensureProjectAgg(agg, projectName).sessions++
}

// hourFromTimestamp extracts the local hour (0-23) from an ISO 8601 timestamp.
// Returns 12 as a safe default if parsing fails.
func hourFromTimestamp(ts string) int {
	_, hour, ok := localDateHourFromTimestamp(ts, time.Local)
	if ok {
		return hour
	}
	return fallbackHourFromTimestamp(ts)
}

func dateFromTimestamp(ts string) string {
	date, _, ok := localDateHourFromTimestamp(ts, time.Local)
	if ok {
		return date
	}
	return fallbackDateFromTimestamp(ts)
}

func localDateHourFromTimestamp(ts string, loc *time.Location) (string, int, bool) {
	if loc == nil {
		loc = time.Local
	}

	parsed, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(ts))
	if err != nil {
		return "", 12, false
	}

	local := parsed.In(loc)
	return local.Format("2006-01-02"), local.Hour(), true
}

func parseOccurrence(ts string) time.Time {
	parsed, _ := time.Parse(time.RFC3339Nano, strings.TrimSpace(ts))
	return parsed
}

func localDateFromUnixTimestamp(sec int64, loc *time.Location) string {
	if loc == nil {
		loc = time.Local
	}
	return time.Unix(sec, 0).In(loc).Format("2006-01-02")
}

func unixTimestampFromRaw(raw json.RawMessage) (int64, bool) {
	value, ok := rawFloat64(raw)
	if !ok {
		return 0, false
	}
	if value > 1e14 {
		value = value / 1e9
	} else if value > 1e11 {
		value = value / 1e3
	}
	if value <= 0 {
		return 0, false
	}
	return int64(value), true
}

func firstRawInt64(values ...json.RawMessage) (int64, bool) {
	for _, raw := range values {
		value, ok := rawFloat64(raw)
		if !ok {
			continue
		}
		return int64(value), true
	}
	return 0, false
}

func rawFloat64(raw json.RawMessage) (float64, bool) {
	if len(raw) == 0 || strings.EqualFold(strings.TrimSpace(string(raw)), "null") {
		return 0, false
	}
	var number float64
	if err := json.Unmarshal(raw, &number); err == nil {
		return number, true
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return 0, false
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, false
	}
	if parsed, err := strconv.ParseFloat(text, 64); err == nil {
		return parsed, true
	}
	if parsed, err := time.Parse(time.RFC3339Nano, text); err == nil {
		return float64(parsed.Unix()), true
	}
	return 0, false
}

func fallbackHourFromTimestamp(ts string) int {
	if len(ts) < 13 {
		return 12
	}
	h := 0
	for _, c := range ts[11:13] {
		if c < '0' || c > '9' {
			return 12
		}
		h = h*10 + int(c-'0')
	}
	if h > 23 {
		return 12
	}
	return h
}

func fallbackDateFromTimestamp(ts string) string {
	if len(ts) < len("2006-01-02") {
		return ""
	}
	return ts[:10]
}

func hasUsage(usage struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
}) bool {
	return usage.InputTokens > 0 ||
		usage.OutputTokens > 0 ||
		usage.CacheReadInputTokens > 0 ||
		usage.CacheCreationInputTokens > 0
}

func aggregateModelsByDate(byDate map[string]*dateAgg, fromDate, toDate string) map[string]modelAggEntry {
	result := make(map[string]modelAggEntry)
	for date, agg := range byDate {
		if date < fromDate || date > toDate {
			continue
		}
		mergeModelAgg(result, agg.models)
	}
	return result
}

func aggregateCodexModelsByDate(byDate map[string]map[string]modelAggEntry, fromDate, toDate string) map[string]modelAggEntry {
	result := make(map[string]modelAggEntry)
	for date, models := range byDate {
		if date < fromDate || date > toDate {
			continue
		}
		mergeModelAgg(result, models)
	}
	return result
}

func aggregateToolsByDate(byDate map[string]*dateAgg, fromDate, toDate string) map[string]int {
	result := make(map[string]int)
	for date, agg := range byDate {
		if date < fromDate || date > toDate {
			continue
		}
		for name, calls := range agg.tools {
			result[name] += calls
		}
	}
	return result
}

func aggregateSkillsByDate(byDate map[string]*dateAgg, fromDate, toDate string) map[string]*skillEntry {
	result := make(map[string]*skillEntry)
	for date, agg := range byDate {
		if date < fromDate || date > toDate {
			continue
		}
		for name, skill := range agg.skills {
			dst := result[name]
			if dst == nil {
				dst = &skillEntry{projects: make(map[string]bool)}
				result[name] = dst
			}
			dst.calls += skill.calls
			for project := range skill.projects {
				dst.projects[project] = true
			}
		}
	}
	return result
}

func aggregateProjectsByDate(byDate map[string]*dateAgg, fromDate, toDate string) map[string]*projectAggEntry {
	result := make(map[string]*projectAggEntry)
	for date, agg := range byDate {
		if date < fromDate || date > toDate {
			continue
		}
		mergeProjectAgg(result, agg.projects)
	}
	return result
}

func aggregateCodexProjectsByDate(byDate map[string]map[string]*projectAggEntry, fromDate, toDate string) map[string]*projectAggEntry {
	result := make(map[string]*projectAggEntry)
	for date, projects := range byDate {
		if date < fromDate || date > toDate {
			continue
		}
		mergeProjectAgg(result, projects)
	}
	return result
}

func mergeModelAgg(dst, src map[string]modelAggEntry) {
	for modelID, item := range src {
		current := dst[modelID]
		current.totalTokens += item.totalTokens
		current.inputTokens += item.inputTokens
		current.outputTokens += item.outputTokens
		current.reasoning += item.reasoning
		current.cacheRead += item.cacheRead
		current.cacheCreate += item.cacheCreate
		if current.provider == "" {
			current.provider = item.provider
		}
		if current.modelID == "" {
			current.modelID = item.modelID
		}
		current.estimatedCost += item.estimatedCost
		current.estimated = current.estimated || item.estimated
		if item.recorded != nil {
			if current.recorded == nil {
				recorded := *item.recorded
				current.recorded = &recorded
			} else {
				current.recorded.cost += item.recorded.cost
				current.recorded.input += item.recorded.input
				current.recorded.output += item.recorded.output
				current.recorded.reasoning += item.recorded.reasoning
				current.recorded.cacheRead += item.recorded.cacheRead
				current.recorded.cacheCreate += item.recorded.cacheCreate
			}
		}
		current.costUnknown = current.costUnknown || item.costUnknown
		current.totalTokensUnknown = current.totalTokensUnknown || item.totalTokensUnknown
		current.tokenBreakdownUnknown = current.tokenBreakdownUnknown || item.tokenBreakdownUnknown
		current.sessions += item.sessions
		dst[modelID] = current
	}
}

func mergeDateAgg(dst, src map[string]*dateAgg) {
	for date, srcAgg := range src {
		if srcAgg == nil {
			continue
		}
		dstAgg := ensureDateAgg(dst, date)
		mergeModelAgg(dstAgg.models, srcAgg.models)
		for name, calls := range srcAgg.tools {
			dstAgg.tools[name] += calls
		}
		for name, skill := range srcAgg.skills {
			current := dstAgg.skills[name]
			if current == nil {
				current = &skillEntry{projects: make(map[string]bool)}
				dstAgg.skills[name] = current
			}
			current.calls += skill.calls
			for project := range skill.projects {
				current.projects[project] = true
			}
		}
		mergeProjectAgg(dstAgg.projects, srcAgg.projects)
		dstAgg.sessions = mergeSessions(dstAgg.sessions, srcAgg.sessions)
		for i := range dstAgg.slots {
			dstAgg.slots[i].totalTokens += srcAgg.slots[i].totalTokens
			dstAgg.slots[i].inputTokens += srcAgg.slots[i].inputTokens
			dstAgg.slots[i].outputTokens += srcAgg.slots[i].outputTokens
			dstAgg.slots[i].reasoning += srcAgg.slots[i].reasoning
			dstAgg.slots[i].cacheRead += srcAgg.slots[i].cacheRead
			dstAgg.slots[i].cacheCreate += srcAgg.slots[i].cacheCreate
			dstAgg.slots[i].costUnknown = dstAgg.slots[i].costUnknown || srcAgg.slots[i].costUnknown
			dstAgg.slots[i].sessions += srcAgg.slots[i].sessions
		}
	}
}

func mergeProjectAgg(dst, src map[string]*projectAggEntry) {
	for name, item := range src {
		current := dst[name]
		if current == nil {
			current = &projectAggEntry{}
			dst[name] = current
		}
		current.totalTokens += item.totalTokens
		current.inputTokens += item.inputTokens
		current.outputTokens += item.outputTokens
		current.reasoning += item.reasoning
		current.cacheRead += item.cacheRead
		current.cacheCreate += item.cacheCreate
		current.cost += item.cost
		current.reportedCost += item.reportedCost
		current.estimatedCost += item.estimatedCost
		current.reported = current.reported || item.reported
		current.estimated = current.estimated || item.estimated
		current.costUnknown = current.costUnknown || item.costUnknown
		current.totalTokensUnknown = current.totalTokensUnknown || item.totalTokensUnknown
		current.tokenBreakdownUnknown = current.tokenBreakdownUnknown || item.tokenBreakdownUnknown
		current.sessions += item.sessions
	}
}

func projectSessionCount(projects map[string]*projectAggEntry) int {
	total := 0
	for _, project := range projects {
		if project != nil {
			total += project.sessions
		}
	}
	return total
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
