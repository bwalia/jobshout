// Package jobs records every piece of work a user starts anywhere in
// JobShout (an agent run, a video, a workflow, an upload...) so the Tasks menu
// can list it with its live status, and lets the user pause, resume, stop,
// retry and delete it.
//
// Features report through the package-level helpers (Start, Progress,
// Complete, Fail, Check). They never block and never fail the work they
// describe: writes go through an ordered background queue, and a tracking
// error is logged and dropped.
//
// What actually stops or pauses the work is a Driver, registered by run kind
// (an agent builtin, "task_run", "workflow"...). Work with no driver is
// cooperative: its loop calls Check between units of work and obeys it.
package jobs

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

// Statuses.
const (
	StatusPending   = "pending"
	StatusRunning   = "running"
	StatusPaused    = "paused"
	StatusStopped   = "stopped"
	StatusCompleted = "completed"
	StatusFailed    = "failed"
)

// AllStatuses in the order the Tasks menu shows its tabs.
var AllStatuses = []string{StatusRunning, StatusPending, StatusPaused, StatusCompleted, StatusFailed, StatusStopped}

// ActiveStatuses are the statuses work can still change from.
var ActiveStatuses = []string{StatusPending, StatusRunning, StatusPaused}

// IsActive reports whether status is pending, running or paused.
func IsActive(status string) bool {
	return status == StatusPending || status == StatusRunning || status == StatusPaused
}

// ValidStatus reports whether s is one of the six statuses.
func ValidStatus(s string) bool {
	for _, v := range AllStatuses {
		if v == s {
			return true
		}
	}
	return false
}

// Actions a user can take on a job.
const (
	ActionPause  = "pause"
	ActionResume = "resume"
	ActionStop   = "stop"
	ActionRetry  = "retry"
	ActionDelete = "delete"
)

// Signal is what Check tells a worker to do next.
type Signal string

const (
	Continue Signal = "continue"
	Pause    Signal = "pause"
	Stop     Signal = "stop"
)

// Types: what kind of work a job is.
const (
	TypeAgentRun        = "agent_run"
	TypeVideoGeneration = "video_generation"
	TypeWorkflow        = "workflow"
	TypeChat            = "chat"
	TypeImage           = "image_generation"
	TypeImport          = "import"
	TypeExport          = "export"
	TypeEmail           = "email_send"
	TypeUpload          = "file_processing"
	TypeReport          = "report"
	TypeScraping        = "scraping"
	TypeScheduled       = "scheduled_run"
	// TypeAction is a quick one-off action (publish, clone, sync).
	TypeAction = "action"
)

// Job is one piece of work.
type Job struct {
	ID               uuid.UUID       `json:"id"`
	OrgID            uuid.UUID       `json:"org_id"`
	UserID           *uuid.UUID      `json:"user_id,omitempty"`
	UserName         string          `json:"user_name,omitempty"`
	Title            string          `json:"title"`
	Source           string          `json:"source"`
	Type             string          `json:"type"`
	Status           string          `json:"status"`
	Progress         *int            `json:"progress,omitempty"`
	ProgressMessage  string          `json:"progress_message,omitempty"`
	CanPause         bool            `json:"can_pause"`
	CanStop          bool            `json:"can_stop"`
	ControlRequested *string         `json:"control_requested,omitempty"`
	Checkpoint       json.RawMessage `json:"-"`
	HasCheckpoint    bool            `json:"has_checkpoint"`
	Input            json.RawMessage `json:"input,omitempty"`
	Result           json.RawMessage `json:"result,omitempty"`
	ErrorMessage     string          `json:"error_message,omitempty"`
	UsageEventID     *uuid.UUID      `json:"usage_event_id,omitempty"`
	RunKind          string          `json:"run_kind,omitempty"`
	RunID            *uuid.UUID      `json:"run_id,omitempty"`
	BoardTaskID      *uuid.UUID      `json:"board_task_id,omitempty"`
	AgentID          *uuid.UUID      `json:"agent_id,omitempty"`
	RetryOf          *uuid.UUID      `json:"retry_of,omitempty"`
	StartedAt        *time.Time      `json:"started_at,omitempty"`
	PausedAt         *time.Time      `json:"paused_at,omitempty"`
	StoppedAt        *time.Time      `json:"stopped_at,omitempty"`
	StoppedBy        *uuid.UUID      `json:"stopped_by,omitempty"`
	CompletedAt      *time.Time      `json:"completed_at,omitempty"`
	CreatedAt        time.Time       `json:"created_at"`
	UpdatedAt        time.Time       `json:"updated_at"`

	// Actions are the buttons the caller may press now. Filled per request.
	Actions []string `json:"actions"`
}

// Result is the shape features store in Job.Result. Any extra keys are kept.
type Result struct {
	URL   string `json:"url,omitempty"`
	Label string `json:"label,omitempty"`
}

// Event is one line of a job's history.
type Event struct {
	ID        int64      `json:"id"`
	Kind      string     `json:"kind"` // status | progress | control
	Status    string     `json:"status,omitempty"`
	Progress  *int       `json:"progress,omitempty"`
	Message   string     `json:"message,omitempty"`
	ActorID   *uuid.UUID `json:"actor_id,omitempty"`
	ActorName string     `json:"actor_name,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

// Event kinds.
const (
	EventStatus   = "status"
	EventProgress = "progress"
	EventControl  = "control"
)

// Scope is whose jobs a read may see: one user's, or (UserID nil) the whole
// org's.
type Scope struct {
	OrgID  uuid.UUID
	UserID *uuid.UUID
}

// Filter narrows a list.
type Filter struct {
	Scope
	Statuses []string
	Source   string
	Type     string
	Search   string
	// AgentID keeps jobs one agent ran (the Runs page's agent filter).
	AgentID *uuid.UUID
	// BoardTaskID keeps jobs launched for one board card.
	BoardTaskID *uuid.UUID
	From    *time.Time
	To      *time.Time
	Page    int
	Limit   int
}

// DayCount is one day of the Runs throughput chart: jobs that finished that
// day, in the viewer's time zone.
type DayCount struct {
	Day       string `json:"day"` // YYYY-MM-DD
	Completed int    `json:"completed"`
	Failed    int    `json:"failed"`
}

// Page is one page of jobs.
type Page struct {
	Data       []Job          `json:"data"`
	Total      int            `json:"total"`
	Page       int            `json:"page"`
	Limit      int            `json:"limit"`
	TotalPages int            `json:"total_pages"`
	Counts     map[string]int `json:"counts"`
	Sources    []string       `json:"sources"`
}

// Change is a guarded status change: it applies only while the job is in one
// of From (and not deleted), so a late write can't undo a Stop.
type Change struct {
	To       string
	From     []string
	Message  string
	Error    string
	Result   json.RawMessage
	Progress *int
	By       *uuid.UUID
}

// Errors.
var ErrNotFound = errors.New("task not found")

// InvalidError is an action the job's status does not allow; the message says
// why, for a 409.
type InvalidError struct{ Reason string }

func (e *InvalidError) Error() string { return e.Reason }

// IsInvalid reports whether err is an InvalidError.
func IsInvalid(err error) bool {
	var e *InvalidError
	return errors.As(err, &e)
}

func invalid(reason string) error { return &InvalidError{Reason: reason} }

func clampProgress(p int) int {
	if p < 0 {
		return 0
	}
	if p > 100 {
		return 100
	}
	return p
}
