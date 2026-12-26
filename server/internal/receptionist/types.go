// Package receptionist is the AI Receptionist: it answers phone calls for one
// or more businesses of an org. The phone system and the speech live in
// voice-service/; this package owns who the business is, what may be said,
// what the caller is told, and what is kept.
//
// A call's words never leave our servers: the model runs under
// orgroute.WithSelfHosted.
//
// Registered with agentmodule; see .claude/rules/agent-modules.md.
package receptionist

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

var (
	// ErrNotFound covers a row that does not exist and one that belongs to
	// another org or business: callers cannot tell the two apart.
	ErrNotFound = errors.New("not found")
	// ErrConflict is a name or number that is already taken.
	ErrConflict = errors.New("already in use")
	// ErrCallEnded refuses anything more on a finished call.
	ErrCallEnded = errors.New("the call has ended")
)

// InvalidError is a setting the user has to fix; its text is shown as is.
type InvalidError struct{ Msg string }

func (e *InvalidError) Error() string { return e.Msg }

func invalid(msg string) error { return &InvalidError{Msg: msg} }

// Scope names one business of one org. Everything below a business is read
// and written through a Scope, so a query cannot forget either half.
type Scope struct {
	OrgID      uuid.UUID
	BusinessID uuid.UUID
}

// Business is one business the receptionist answers for.
type Business struct {
	ID    uuid.UUID `json:"id"`
	OrgID uuid.UUID `json:"-"`
	Name  string    `json:"name"`
	// Enabled: calls to its numbers are answered. New businesses start off.
	Enabled bool `json:"enabled"`
	// Greeting opens the call. That it is an AI is always added after it.
	Greeting string `json:"greeting"`
	Timezone string `json:"timezone"`
	Hours    Hours  `json:"hours"`
	// SpecialDays replace the weekly hours on their dates (bank holidays).
	SpecialDays []SpecialDay `json:"special_days"`
	// EmergencyInfo is what to tell a caller with an emergency. While it is
	// empty the receptionist says it does not know; it never works it out.
	EmergencyInfo  string `json:"emergency_info"`
	Voice          string `json:"voice"`
	MaxCallSeconds int    `json:"max_call_seconds"`
	// RecordingEnabled is always false for now: calls are not recorded.
	RecordingEnabled bool `json:"recording_enabled"`
	TranscriptDays   int  `json:"transcript_days"`
	CallDays         int  `json:"call_days"`
	// CRMWebsite names the org's OpsAPI website whose CRM gets this
	// business's leads. Empty means none: it is never guessed.
	CRMWebsite string `json:"crm_website"`
	Alerts     Alerts `json:"alerts"`
	// GreetByName: a caller whose number is on file is greeted by name.
	GreetByName bool      `json:"greet_by_name"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Scope is the business's own scope.
func (b *Business) Scope() Scope { return Scope{OrgID: b.OrgID, BusinessID: b.ID} }

// Number is a phone number that reaches a business.
type Number struct {
	ID        uuid.UUID `json:"id"`
	Number    string    `json:"number"`
	Label     string    `json:"label"`
	CreatedAt time.Time `json:"created_at"`
}

// Call is one phone call.
type Call struct {
	ID              uuid.UUID  `json:"id"`
	Scope           Scope      `json:"-"`
	ChannelID       string     `json:"-"`
	Caller          string     `json:"caller"`
	Dialled         string     `json:"dialled"`
	Status          string     `json:"status"`
	EndReason       string     `json:"end_reason,omitempty"`
	State           State      `json:"-"`
	StartedAt       time.Time  `json:"started_at"`
	EndedAt         *time.Time `json:"ended_at,omitempty"`
	DurationSeconds int        `json:"duration_seconds"`

	// Written shortly after the call ends; WrappedAt is nil until then.
	WrappedAt     *time.Time `json:"wrapped_at,omitempty"`
	Outcome       string     `json:"outcome"`
	Urgent        bool       `json:"urgent"`
	TransferredTo string     `json:"transferred_to,omitempty"`
	Summary       string     `json:"summary"`
	Questions     []Question `json:"questions"`
	LeadID        *uuid.UUID `json:"lead_id,omitempty"`
	// TranscriptDeletedAt is set once the words of the call are gone.
	TranscriptDeletedAt *time.Time `json:"transcript_deleted_at,omitempty"`
}

// Question is something the caller asked, in their words.
type Question struct {
	Text     string `json:"text"`
	Answered bool   `json:"answered"`
}

// Lead is a caller who left their details.
type Lead struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Phone     string    `json:"phone"`
	Email     string    `json:"email"`
	Status    string    `json:"status"`
	Calls     int       `json:"calls"`
	CRMLeadID string    `json:"crm_lead_id,omitempty"`
	CRMTarget string    `json:"-"`
	// CRM is none, pending, done or failed; CRMError says why.
	CRM      string    `json:"crm"`
	CRMError string    `json:"crm_error,omitempty"`
	FirstAt  time.Time `json:"first_at"`
	LastAt   time.Time `json:"last_at"`
}

// Lead statuses. A new message puts a finished lead back to new.
const (
	LeadNew  = "new"
	LeadDone = "done"
)

// Alerts says who is told about a business's calls, and when.
type Alerts struct {
	// Channels are the workspace's notification channels to use.
	Channels []uuid.UUID `json:"channels"`
	// On lists the calls worth telling: message, urgent, transferred, unanswered, failed.
	On []string `json:"on"`
	// Details adds the caller's name, number and message. Off by default: a
	// copy in Slack or Teams is not removed when we delete the call.
	Details bool `json:"details"`
}

// Delivery is one thing still to tell the CRM or a channel, or told.
type Delivery struct {
	ID        uuid.UUID  `json:"id"`
	Scope     Scope      `json:"-"`
	CallID    uuid.UUID  `json:"call_id"`
	Kind      string     `json:"kind"`
	ChannelID uuid.UUID  `json:"channel_id"`
	Status    string     `json:"status"`
	Attempts  int        `json:"attempts"`
	NextAt    time.Time  `json:"next_at"`
	LastError string     `json:"last_error,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	DoneAt    *time.Time `json:"done_at,omitempty"`
}

// Delivery kinds and statuses.
const (
	KindCRM   = "crm"
	KindAlert = "alert"

	StatusPending = "pending"
	StatusDone    = "done"
	StatusFailed  = "failed"
)

// Call statuses.
const (
	CallActive = "active"
	CallEnded  = "ended"
)

// Turn roles.
const (
	RoleCaller = "caller"
	RoleAgent  = "agent"
)

// Turn is one side of one exchange. An interrupted agent turn holds only what
// the caller heard.
type Turn struct {
	Turn        int             `json:"turn"`
	Role        string          `json:"role"`
	Content     string          `json:"content"`
	Interrupted bool            `json:"interrupted"`
	Timings     json.RawMessage `json:"timings,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
}

// Message is what a caller asked to have passed on. Confirmed is false when
// they rang off, or never clearly agreed, before it was read back.
type Message struct {
	ID         uuid.UUID `json:"id"`
	CallID     uuid.UUID `json:"call_id"`
	CallerName string    `json:"caller_name"`
	Phone      string    `json:"phone"`
	Body       string    `json:"body"`
	Confirmed  bool      `json:"confirmed"`
	CreatedAt  time.Time `json:"created_at"`
}

// Usage is a business's calls in one month.
type Usage struct {
	BusinessID   uuid.UUID `json:"business_id"`
	BusinessName string    `json:"business_name"`
	Calls        int       `json:"calls"`
	Seconds      int       `json:"seconds"`
	Minutes      float64   `json:"minutes"`
}
