package usage

import (
	"time"

	"github.com/google/uuid"
)

// Scope is whose usage a report covers. OrgID nil: every org (platform
// admins only). UserID nil: everyone in the org.
type Scope struct {
	OrgID  *uuid.UUID
	UserID *uuid.UUID
}

// Filter narrows a report.
type Filter struct {
	Scope
	From, To time.Time
	Feature  string
	Action   string
	Agent    string
	Status   string
	Model    string
	Search   string
	// GroupBy is day, week or month; TZ the IANA zone buckets are cut in.
	GroupBy string
	TZ      string
}

// Money is an amount in both currencies. Both are nil when the cost is
// hidden from the viewer.
type Money struct {
	USD *float64 `json:"usd"`
	GBP *float64 `json:"gbp"`
}

// Summary is the dashboard's headline numbers for a period.
type Summary struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`

	TotalActions int `json:"total_actions"`
	VideosMade   int `json:"videos_generated"`
	// AgentRuns is jobs started in the period and TasksRun jobs that
	// finished (completed or failed); both from the jobs table. The JSON
	// names are kept for older clients.
	AgentRuns       int       `json:"agent_runs"`
	TasksRun        int       `json:"tasks_run"`
	FailedActions   int       `json:"failed_actions"`
	AICalls         int       `json:"ai_calls"`
	AICost          Money     `json:"ai_cost"`
	UnpricedCalls   int       `json:"unpriced_calls"`
	MostUsedModel   *ModelRef `json:"most_used_model"`
	MostCostlyModel *ModelRef `json:"most_expensive_model"`

	ByFeature []FeatureCount `json:"by_feature"`

	// Previous is the same numbers for the period of equal length just
	// before, for "↑ 12% vs last period".
	Previous *PeriodTotals `json:"previous,omitempty"`

	// Admin only: what the platform paid (its own keys) and what ran on
	// customers' own keys.
	PlatformCost *Money `json:"platform_cost,omitempty"`
	OwnKeyCost   *Money `json:"own_key_cost,omitempty"`
}

// PeriodTotals are the comparable totals of a period.
type PeriodTotals struct {
	TotalActions int   `json:"total_actions"`
	VideosMade   int   `json:"videos_generated"`
	AgentRuns    int   `json:"agent_runs"`
	TasksRun     int   `json:"tasks_run"`
	AICost       Money `json:"ai_cost"`
}

// ModelRef names a model.
type ModelRef struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Calls    int    `json:"calls"`
	Cost     Money  `json:"cost"`
}

// FeatureCount is one feature's activity and cost.
type FeatureCount struct {
	Feature string `json:"feature"`
	Actions int    `json:"actions"`
	Failed  int    `json:"failed"`
	Cost    Money  `json:"cost"`
}

// EventRow is one event in the activity list.
type EventRow struct {
	ID           uuid.UUID      `json:"id"`
	CreatedAt    time.Time      `json:"created_at"`
	UserID       *uuid.UUID     `json:"user_id,omitempty"`
	UserName     string         `json:"user_name,omitempty"`
	Feature      string         `json:"feature"`
	Action       string         `json:"action"`
	Description  string         `json:"description"`
	AgentName    string         `json:"agent_name,omitempty"`
	ResourceType string         `json:"resource_type,omitempty"`
	ResourceID   string         `json:"resource_id,omitempty"`
	ResourceName string         `json:"resource_name,omitempty"`
	Link         string         `json:"link,omitempty"`
	TaskID       *uuid.UUID     `json:"task_id,omitempty"`
	Quantity     *float64       `json:"quantity,omitempty"`
	Unit         string         `json:"unit,omitempty"`
	Status       string         `json:"status"`
	Error        string         `json:"error,omitempty"`
	DurationMs   *int           `json:"duration_ms,omitempty"`
	Source       string         `json:"source,omitempty"`
	Models       []string       `json:"models"`
	AICalls      int            `json:"ai_calls"`
	Cost         Money          `json:"cost"`
	CostUnknown  bool           `json:"cost_unknown"`
	Metadata     map[string]any `json:"metadata,omitempty"`
}

// EventPage is a page of events.
type EventPage struct {
	Data    []EventRow `json:"data"`
	Total   int        `json:"total"`
	Page    int        `json:"page"`
	PerPage int        `json:"per_page"`
}

// EventDetail is one event with every AI call made for it.
type EventDetail struct {
	EventRow
	Calls []CallRow `json:"calls"`
}

// CallRow is one AI model call.
type CallRow struct {
	ID           uuid.UUID `json:"id"`
	CreatedAt    time.Time `json:"created_at"`
	Provider     string    `json:"provider"`
	Model        string    `json:"model"`
	ModelType    string    `json:"model_type"`
	Stage        string    `json:"stage,omitempty"`
	InputTokens  *int      `json:"input_tokens"`
	OutputTokens *int      `json:"output_tokens"`
	CachedTokens *int      `json:"cached_tokens"`
	Units        *float64  `json:"units"`
	UnitType     string    `json:"unit_type,omitempty"`
	Cost         Money     `json:"cost"`
	CostSource   string    `json:"cost_source"`
	// Unit prices that applied (USD), for "unit price" in the details panel.
	InputPerM  *float64 `json:"input_price_per_m,omitempty"`
	OutputPerM *float64 `json:"output_price_per_m,omitempty"`
	UnitPrice  *float64 `json:"unit_price,omitempty"`
	Status     string   `json:"status"`
	LatencyMs  int      `json:"latency_ms"`
	KeySource  string   `json:"key_source,omitempty"`
}

// Bucket is one point of a time series.
type Bucket struct {
	Start     time.Time      `json:"start"`
	Actions   int            `json:"actions"`
	Failed    int            `json:"failed"`
	ByFeature map[string]int `json:"by_feature"`
}

// CostBucket is the cost of one period, split by model.
type CostBucket struct {
	Start   time.Time        `json:"start"`
	Total   Money            `json:"total"`
	ByModel map[string]Money `json:"by_model"`
}

// ModelUsage is one model's use over a period.
type ModelUsage struct {
	Provider     string  `json:"provider"`
	Model        string  `json:"model"`
	ModelType    string  `json:"model_type"`
	Calls        int     `json:"calls"`
	Failed       int     `json:"failed"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	CachedTokens int64   `json:"cached_tokens"`
	Units        float64 `json:"units"`
	UnitType     string  `json:"unit_type,omitempty"`
	Cost         Money   `json:"cost"`
	AvgCost      Money   `json:"avg_cost"`
	// Calls with no price: their cost is not in Cost.
	Unpriced   int  `json:"unpriced_calls"`
	SelfHosted bool `json:"self_hosted"`
}

// ModelReport is the AI Models & Costs tab.
type ModelReport struct {
	Models    []ModelUsage   `json:"models"`
	ByFeature []FeatureCount `json:"by_feature"`
	ByAgent   []AgentCost    `json:"by_agent"`
}

// AgentCost is one agent's AI spend.
type AgentCost struct {
	Agent string `json:"agent"`
	Runs  int    `json:"runs"`
	Cost  Money  `json:"cost"`
}

// UserTotal is one user's usage, for the admin view.
type UserTotal struct {
	UserID  *uuid.UUID `json:"user_id"`
	Name    string     `json:"name"`
	Email   string     `json:"email"`
	OrgID   *uuid.UUID `json:"org_id"`
	Actions int        `json:"actions"`
	AICalls int        `json:"ai_calls"`
	Cost    Money      `json:"cost"`
}

// CallTotals sums an event's AI calls, for the CSV export.
type CallTotals struct {
	InputTokens  int64
	OutputTokens int64
	Units        float64
	UnitType     string
}
