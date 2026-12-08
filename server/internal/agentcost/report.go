package agentcost

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/usage"
)

// Store reads an agent's runs and what their AI calls cost. A run is the
// agent's launch event (usage_events, action agent_run); its calls are every
// AI call recorded against an event of the run's task, so a video's render,
// filed under its own event, is still in the video's run.
type Store interface {
	// PastRuns are the newest successful runs in scope, for estimates.
	PastRuns(ctx context.Context, s usage.Scope, agentID uuid.UUID, limit int) ([]PastRun, error)
	// Run is one run with its calls by model: the run of taskID, or the
	// newest run when taskID is nil. Nil, nil when there is none.
	Run(ctx context.Context, s usage.Scope, agentID uuid.UUID, taskID *uuid.UUID) (*Run, error)
	// Stats are the agent's totals in scope.
	Stats(ctx context.Context, q StatsQuery) (*Stats, error)
}

// StatsQuery asks for an agent's totals.
type StatsQuery struct {
	Scope    usage.Scope
	AgentID  uuid.UUID
	From, To time.Time
	// Today and Month start in the viewer's zone; Days is the start of the
	// daily series.
	Today, Month, Days time.Time
	TZ                 string
}

// RunModel is what one model did in a run.
type RunModel struct {
	Provider     string      `json:"provider"`
	Model        string      `json:"model"`
	ModelType    string      `json:"model_type"`
	Stage        string      `json:"stage,omitempty"`
	Step         string      `json:"step,omitempty"`
	StepLabel    string      `json:"step_label,omitempty"`
	Does         string      `json:"does,omitempty"`
	Calls        int         `json:"calls"`
	InputTokens  int64       `json:"input_tokens"`
	OutputTokens int64       `json:"output_tokens"`
	Units        float64     `json:"units"`
	UnitType     string      `json:"unit_type,omitempty"`
	Cost         usage.Money `json:"cost"`
	Unpriced     int         `json:"unpriced_calls"`
	SelfHosted   bool        `json:"self_hosted"`
	LastAt       time.Time   `json:"last_at"`
}

// Run is one run of the agent and what it cost: the live card while it runs,
// the receipt once it has finished.
type Run struct {
	EventID    uuid.UUID   `json:"event_id"`
	TaskID     *uuid.UUID  `json:"task_id,omitempty"`
	Title      string      `json:"title"`
	Status     string      `json:"status"`
	Error      string      `json:"error,omitempty"`
	StartedAt  time.Time   `json:"started_at"`
	EndedAt    *time.Time  `json:"ended_at,omitempty"`
	DurationMs *int        `json:"duration_ms,omitempty"`
	Calls      int         `json:"calls"`
	Cost       usage.Money `json:"cost"`
	Unpriced   int         `json:"unpriced_calls"`
	Credits    *float64    `json:"credits"`
	Models     []RunModel  `json:"models"`
	// Current is the model that answered last, while the run is going.
	Current *RunModel `json:"current,omitempty"`
}

// ModelCost is one model's share of the agent's cost.
type ModelCost struct {
	Provider  string      `json:"provider"`
	Model     string      `json:"model"`
	ModelType string      `json:"model_type"`
	Calls     int         `json:"calls"`
	Cost      usage.Money `json:"cost"`
	Unpriced  int         `json:"unpriced_calls"`
}

// DayCost is one day's cost.
type DayCost struct {
	Day  string      `json:"day"`
	Runs int         `json:"runs"`
	Cost usage.Money `json:"cost"`
}

// Stats are a viewer's totals for one agent.
type Stats struct {
	From          time.Time    `json:"from"`
	To            time.Time    `json:"to"`
	Runs          int          `json:"runs"`
	Failed        int          `json:"failed_runs"`
	Total         usage.Money  `json:"total_cost"`
	Average       usage.Money  `json:"average_cost"`
	LastRun       *usage.Money `json:"last_run_cost"`
	LastRunAt     *time.Time   `json:"last_run_at,omitempty"`
	Today         usage.Money  `json:"cost_today"`
	Month         usage.Money  `json:"cost_this_month"`
	RunsThisMonth int          `json:"runs_this_month"`
	Unpriced      int          `json:"unpriced_calls"`
	ByModel       []ModelCost  `json:"by_model"`
	Daily         []DayCost    `json:"daily"`
	// Credits are filled when the app has credits (USAGE_CREDIT_GBP).
	CreditsThisMonth *float64 `json:"credits_this_month"`
}
