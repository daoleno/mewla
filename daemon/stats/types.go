package stats

type CostProvenance string

const (
	CostProvenanceReported  CostProvenance = "reported"
	CostProvenanceEstimated CostProvenance = "estimated"
	CostProvenanceMixed     CostProvenance = "mixed"
	CostProvenanceUnknown   CostProvenance = "unknown"
)

// StatsResponse is sent to the app in response to a "get_stats" request.
type StatsResponse struct {
	Type              string                  `json:"type"`
	Ranges            map[string]*RangeData   `json:"ranges"`
	CodexSubscription *CodexSubscriptionUsage `json:"codexSubscription,omitempty"`
	Pricing           PricingStatus           `json:"pricing"`
}

// Catalog estimates are reference prices, never the custom gateway's bill.
type PricingStatus struct {
	Basis     string `json:"basis"`
	Source    string `json:"source"`
	UpdatedAt string `json:"updatedAt,omitempty"`
	Stale     bool   `json:"stale"`
	LastError string `json:"lastError,omitempty"`
}

// CodexSubscriptionUsage describes official ChatGPT-backed Codex quota. It
// intentionally contains no credential or account identifiers.
type CodexSubscriptionUsage struct {
	AuthKind  string             `json:"authKind"`
	State     string             `json:"state"`
	Plan      string             `json:"plan,omitempty"`
	Windows   []CodexUsageWindow `json:"windows,omitempty"`
	FetchedAt string             `json:"fetchedAt,omitempty"`
	Stale     bool               `json:"stale,omitempty"`
}

// CodexUsageWindow is one rolling quota window. UsedPercent uses the Codex
// backend's consumed-percentage semantics (0 means unused, 100 exhausted).
type CodexUsageWindow struct {
	Name          string  `json:"name"`
	UsedPercent   float64 `json:"usedPercent"`
	WindowMinutes int64   `json:"windowMinutes,omitempty"`
	ResetsAt      string  `json:"resetsAt,omitempty"`
}

// RangeData holds aggregated stats for a single time range.
type RangeData struct {
	Cost                float64        `json:"cost"`
	CostKnown           bool           `json:"costKnown"`
	CostReported        float64        `json:"costReported"`
	CostEstimated       float64        `json:"costEstimated"`
	CostProvenance      CostProvenance `json:"costProvenance"`
	TotalTokens         int64          `json:"totalTokens"`
	TotalTokensKnown    bool           `json:"totalTokensKnown"`
	InputTokens         int64          `json:"inputTokens"`
	OutputTokens        int64          `json:"outputTokens"`
	ReasoningTokens     int64          `json:"reasoningTokens"`
	CacheRead           int64          `json:"cacheRead"`
	CacheCreate         int64          `json:"cacheCreate"`
	TokenBreakdownKnown bool           `json:"tokenBreakdownKnown"`
	Sessions            int            `json:"sessions"`
	Models              []ModelStat    `json:"models"`
	Projects            []ProjectStat  `json:"projects"`
	Skills              []SkillStat    `json:"skills"`
	Tools               []ToolStat     `json:"tools"`
	Days                []DayCell      `json:"days"` // Per-day activity, sorted by date ascending
	// Insight is where the range's time and tokens went (insight.go).
	Insight *Insight `json:"insight,omitempty"`
}

// DayCell represents a single day's aggregated activity.
type DayCell struct {
	Date                string         `json:"date"` // "2006-01-02"
	TotalTokens         int64          `json:"totalTokens"`
	TotalTokensKnown    bool           `json:"totalTokensKnown"`
	InputTokens         int64          `json:"inputTokens"`
	OutputTokens        int64          `json:"outputTokens"`
	ReasoningTokens     int64          `json:"reasoningTokens"`
	CacheRead           int64          `json:"cacheRead"`
	CacheCreate         int64          `json:"cacheCreate"`
	TokenBreakdownKnown bool           `json:"tokenBreakdownKnown"`
	Cost                float64        `json:"cost"`
	CostKnown           bool           `json:"costKnown"`
	CostReported        float64        `json:"costReported"`
	CostEstimated       float64        `json:"costEstimated"`
	CostProvenance      CostProvenance `json:"costProvenance"`
	Sessions            int            `json:"sessions"`
}

// ModelStat tracks usage for a single LLM model.
type ModelStat struct {
	ID                  string         `json:"id"`
	ReportedCost        float64        `json:"reportedCost"`
	EstimatedCost       float64        `json:"estimatedCost"`
	EstimateSource      string         `json:"estimateSource,omitempty"`
	ReferenceProvider   string         `json:"referenceProvider,omitempty"`
	PricingUpdatedAt    string         `json:"pricingUpdatedAt,omitempty"`
	UnpricedReason      string         `json:"unpricedReason,omitempty"`
	Name                string         `json:"name"`
	Provider            string         `json:"provider,omitempty"`
	TotalTokens         int64          `json:"totalTokens"`
	TotalTokensKnown    bool           `json:"totalTokensKnown"`
	InputTokens         int64          `json:"inputTokens"`
	OutputTokens        int64          `json:"outputTokens"`
	ReasoningTokens     int64          `json:"reasoningTokens"`
	CacheRead           int64          `json:"cacheRead"`
	CacheCreate         int64          `json:"cacheCreate"`
	TokenBreakdownKnown bool           `json:"tokenBreakdownKnown"`
	Cost                float64        `json:"cost"`
	CostKnown           bool           `json:"costKnown"`
	CostReported        float64        `json:"costReported"`
	CostEstimated       float64        `json:"costEstimated"`
	CostProvenance      CostProvenance `json:"costProvenance"`
	Sessions            int            `json:"sessions"`
}

// ProjectStat tracks usage for a single project directory.
type ProjectStat struct {
	Name                string         `json:"name"`
	TotalTokens         int64          `json:"totalTokens"`
	TotalTokensKnown    bool           `json:"totalTokensKnown"`
	InputTokens         int64          `json:"inputTokens"`
	OutputTokens        int64          `json:"outputTokens"`
	ReasoningTokens     int64          `json:"reasoningTokens"`
	CacheRead           int64          `json:"cacheRead"`
	CacheCreate         int64          `json:"cacheCreate"`
	TokenBreakdownKnown bool           `json:"tokenBreakdownKnown"`
	Cost                float64        `json:"cost"`
	CostKnown           bool           `json:"costKnown"`
	CostReported        float64        `json:"costReported"`
	CostEstimated       float64        `json:"costEstimated"`
	CostProvenance      CostProvenance `json:"costProvenance"`
	Sessions            int            `json:"sessions"`
}

// SkillStat tracks invocation counts for a Claude Code skill (slash command).
type SkillStat struct {
	Name     string   `json:"name"`
	Calls    int      `json:"calls"`
	Projects []string `json:"projects"`
}

// ToolStat tracks invocation counts for a low-level tool (Read, Edit, Bash, etc.).
type ToolStat struct {
	Name  string `json:"name"`
	Calls int    `json:"calls"`
}
