// Package agentmodule is the specialist registry.
//
// All specialists are wired this way: own package, then one Register call.
// A new agent does not need significant platform changes — register it, do not
// add a switch. See .claude/rules/agent-modules.md.
package agentmodule

import (
	"context"
	"sync"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/agentschema"
	"github.com/jobshout/server/internal/model"
)

// Module is one builtin specialist. Schema, seed, launch, chat hint, and the
// Task Manager tab all come from here. Extra chat tools attach at Register time.
type Module struct {
	Builtin  string
	Label    string // Task Manager rail
	Icon     string // lucide icon name (briefcase, mail, …)
	TabSlug  string // URL ?agent= — empty means no rail tab
	Hint     string // form blurb
	ChatHint string
	// Examples are short tasks a person could hand this specialist, in their
	// words ("Write a job post for a senior product designer"). Chat offers
	// them as starters and as the message box's placeholder. One is enough.
	Examples []string

	Schema agentschema.Schema
	Seed   func(orgID uuid.UUID) *model.Agent
	Launch LaunchFunc

	// RunScheduled does the specialist's work when a schedule fires for its
	// agent, and returns what happened in words. There is no board card. Nil
	// means a schedule runs the agent as an ordinary prompt.
	RunScheduled func(ctx context.Context, in ScheduledInput) (string, error)

	// AbsorbPrompt maps a free-text prompt onto schema fields when the user
	// said "run X" plus substance. Nil means ignore the prompt.
	AbsorbPrompt func(prompt string, vals map[string]string)

	// StayOnTab: after launch, keep the Task Manager on this agent's tab
	// (used when the product UI, not the board card, is the result surface).
	StayOnTab bool

	// PrefillMailbox: Task Manager loads saved Gmail playbook into the form.
	PrefillMailbox bool

	// PromptRoute handles a chat shortcut before Launch (e.g. mail "drafts").
	PromptRoute *PromptRoute

	// Available limits the specialist to some workspaces, for a feature that
	// is not finished or not for everyone. Elsewhere it is neither created
	// nor listed, and nothing mentions it. Nil means every workspace.
	Available func(orgID uuid.UUID) bool

	// InstallTools registers extra chat tools. Signature is untyped so this
	// package does not import platformtools; the chat registry passes (reg, deps).
	InstallTools func(reg, deps any)

	// Requirements are destination checks declared by the specialist (Gmail,
	// Strix, a career profile). Import/export iterates these — do not add a
	// per-builtin switch in the pack service.
	Requirements []Requirement

	// Ready is a live check for this org. Never return secrets. Nil is fine.
	Ready func(ctx context.Context, orgID uuid.UUID) []Issue

	// Cancel stops a run this specialist launched: runID is the one Launch
	// returned (the task's metadata run_id). It backs Stop on the Tasks page.
	// Nil means the specialist's runs can't be stopped from there.
	Cancel func(ctx context.Context, orgID, runID uuid.UUID) error

	// Status reports on a run this specialist launched, for the Tasks menu
	// (status, progress, a step message, a link to the result). Nil means
	// the task follows its board card: done on the board is completed.
	Status func(ctx context.Context, orgID, runID uuid.UUID) (*RunState, error)

	// TaskType is the kind of work this specialist's runs are in the Tasks
	// menu ("video_generation", "report"). Empty is "agent_run".
	TaskType string

	// Pause asks a run to stop at its next safe point (between pages,
	// servers, chapters or articles) keeping what it has done, and to report
	// "paused" through Status once it has. Resume continues a paused run from
	// there. Both or neither: a specialist with only one is not offered
	// Pause. Return Refuse(...) when the run can't do it now; the user sees
	// the reason.
	Pause  func(ctx context.Context, orgID, runID uuid.UUID) error
	Resume func(ctx context.Context, orgID, runID uuid.UUID) error
	// CanPause narrows Pause to the runs that honour it (an article run
	// with one article has no point to pause at). Nil means every run.
	CanPause func(ctx context.Context, orgID, runID uuid.UUID) bool

	// Abandon fails a run left "running" by a server that went away (its
	// task's heartbeat, jobs.LiveRun, stopped), with reason as its error, so
	// the specialist's page agrees with Tasks. Leave paused and finished runs
	// alone. Nil: the specialist recovers its runs by itself, or has none.
	Abandon func(ctx context.Context, orgID, runID uuid.UUID, reason string) error

	// Steps are the AI steps of one run, in order: which model does what and
	// roughly how much of it a run uses. The agent's page shows them before a
	// run ("Script: … · Voice: …") and estimates its cost from them until the
	// user's own past runs say better. Nil means the agent makes no AI calls.
	// Name where a step's model comes from (CostStep.Model), never a model id.
	Steps []CostStep
}

// Where a step's model comes from. agentcost resolves each at request time
// from configuration, so the page names the model the next run will use.
const (
	// ModelAgent is the agent's text model: the model set on the agent, else
	// AGENT_PROVIDER__/AGENT_MODEL__<BUILTIN>, else LLM_PROVIDER's default.
	ModelAgent = "agent"
	// ModelChat is the chat model (CHAT_MODEL).
	ModelChat = "chat"
	// ModelImage is the image service's model for the agent (IMAGE_PROVIDER /
	// IMAGE_DEFAULT_MODEL, or the org's image route).
	ModelImage = "image"
	// ModelVideo is the video render model (the workstation's).
	ModelVideo = "video"
	// ModelVideoHosted is the hosted video model a launch can pick instead
	// (Gemini Omni Flash), named by the agent's own configuration.
	ModelVideoHosted = "video_hosted"
	// ModelSpeech is the voice-over model (the workstation's).
	ModelSpeech = "speech"
	// ModelKeyframes is the workstation's still-image model for video shots.
	ModelKeyframes = "keyframes"
	// ModelExternal is a service that does the work with models of its own
	// (Strix, a sidecar): shown, never priced.
	ModelExternal = "external"
)

// CostStep is one AI step of an agent's run.
type CostStep struct {
	// Key names the step; it is also the stage (llm.WithStage) its calls
	// record under, unless Stages lists others.
	Key    string
	Stages []string
	// Label is a word or two ("Script"); Does says what it does for the user
	// ("Writes your script").
	Label string
	Does  string
	// Kind is the model type: usage.TypeText, TypeImage, TypeVideo, TypeAudio.
	Kind string
	// Model is where the step's model comes from (ModelAgent, ...).
	Model string
	// Service names an external service step ("Strix"), for ModelExternal.
	Service string
	// ModelEnv are further variables naming the step's model, read after
	// AGENT_MODEL__<BUILTIN> (VIDEO_MODEL, BLOG_PROSE_MODEL).
	ModelEnv []string
	// ProviderDefault: the step always uses its provider's default model.
	ProviderDefault bool
	// AgentChoice: the model set on the agent (its Models tab) runs this
	// step, so the page may offer other models for it.
	AgentChoice bool
	// OnlyIf is a server setting the step needs ("BLOG_COVER_IMAGES"): the
	// step is left out unless it is true. "!COURSE_IMAGES" means the step is
	// made unless the setting is false.
	OnlyIf string
	// ImageSource is the image route the step draws under ("course",
	// "blog_cover"), for ModelImage.
	ImageSource string

	// A typical run, when the user has none of their own yet: Calls calls of
	// about InTokens in and OutTokens out each, or Units of UnitType (image,
	// second, character).
	Calls     float64
	InTokens  int
	OutTokens int
	Units     float64
	UnitType  string

	// ScaleBy is the launch field whose number the step grows with
	// ("duration_seconds", "limit"); Calls and Units are per one of it.
	// Default is its value when the field is blank, and Max caps it.
	ScaleBy string
	Default float64
	Max     float64

	// Optional steps are left out of a run whose launch field says no:
	// "tailor_cv" (skipped when blank or false) or "motion=animated"
	// (made only when the field has that value).
	Optional string
}

// RefusedError is an action a run can't take in its current state. Its
// Reason is shown to the user as is.
type RefusedError struct{ Reason string }

func (e *RefusedError) Error() string { return e.Reason }

// Refuse returns a RefusedError with reason.
func Refuse(reason string) error { return &RefusedError{Reason: reason} }

// RunState is a specialist's report on one of its runs.
type RunState struct {
	// Status is the run's own status word; RunStatus maps it.
	Status string
	// Progress 0–100, when the run knows it.
	Progress *int
	// Message is the current step in plain English ("Rendering scene 3 of 5").
	Message string
	Error   string
	// ResultURL opens what the run made (the video, the article); ResultLabel
	// names the button ("Open video").
	ResultURL   string
	ResultLabel string
}

// RunStatus maps a specialist run's status word onto a task status:
// pending, running, paused, stopped, completed or failed. Unknown words are
// running: the run is still going.
func RunStatus(raw string) string {
	switch raw {
	case "queued", "pending", "scripting", "starting":
		return "pending"
	case "paused":
		return "paused"
	case "cancelled", "canceled", "stopped":
		return "stopped"
	case "completed", "complete", "done", "succeeded", "success", "published", "posted", "draft", "scheduled":
		return "completed"
	case "failed", "error", "budget_exceeded", "timed_out":
		return "failed"
	}
	return "running"
}

// Percent is a helper for Status hooks: done of total as 0–100.
func Percent(done, total int) *int {
	if total <= 0 {
		return nil
	}
	p := done * 100 / total
	if p > 100 {
		p = 100
	}
	return &p
}

// Requirement is a static dependency the specialist needs on the destination.
type Requirement struct {
	Key      string // gmail_oauth, strix, career_profile, github_integration
	Kind     string // integration | capability | config
	Blocking bool
	Message  string
}

// Issue is a preview finding produced by Ready or by the pack service.
type Issue struct {
	Severity string // error | warning | info
	Code     string
	Message  string
}

var (
	toolMu         sync.RWMutex
	toolInstallers = map[string]func(reg, deps any){}
)

// SetToolInstaller attaches extra chat tools for a builtin. Called from the
// tools package init so Register does not import platformtools.
//
// All specialists are wired this way: extra tools live with the agent.
// NewRegistryWithTools iterates the registry — do not add a switch there.
func SetToolInstaller(builtin string, fn func(reg, deps any)) {
	if builtin == "" || fn == nil {
		return
	}
	toolMu.Lock()
	toolInstallers[builtin] = fn
	toolMu.Unlock()
}

// ToolInstaller returns extra chat tools for a builtin, if any were registered
// via SetToolInstaller. NewRegistryWithTools uses this so attach order does
// not depend on package init order.
func ToolInstaller(builtin string) func(reg, deps any) {
	toolMu.RLock()
	defer toolMu.RUnlock()
	return toolInstallers[builtin]
}

// PromptRoute is a data-driven agent_execute shortcut. No per-agent if in execute.go.
type PromptRoute struct {
	IfContains     string
	UnlessContains string
	Tool           string
	OnlyIfNoLaunch bool
}

// LaunchFunc runs after the board task exists. Closures capture the service.
type LaunchFunc func(ctx context.Context, in LaunchInput) (*LaunchOutput, error)

// ScheduledInput is what RunScheduled sees.
type ScheduledInput struct {
	OrgID uuid.UUID
	// UserID is who made the schedule; nil when they are gone.
	UserID *uuid.UUID
	Agent  *model.Agent
	Values map[string]string
}

// LaunchInput is what every specialist Launch sees.
type LaunchInput struct {
	OrgID  uuid.UUID
	UserID uuid.UUID
	Agent  *model.Agent
	Task   *model.Task
	Values map[string]string
	Source string
}

// LaunchOutput is applied to the board task and the HTTP/chat result.
type LaunchOutput struct {
	RunID        *uuid.UUID
	SyncQueued   bool
	Brief        any
	ImageURL     string
	EvaluationID *uuid.UUID
	Message      string
	Description  string
	Status       string // done | in_progress | empty = leave in_progress
	ExtraMeta    map[string]any
}

var (
	mu      sync.RWMutex
	modules []Module
	byName  = map[string]int{}
)

// Register adds or replaces a specialist.
//
// All specialists are wired this way: own package, then register. A new agent
// does not need significant platform changes — register it, do not add a switch.
func Register(m Module) {
	if m.InstallTools == nil {
		m.InstallTools = ToolInstaller(m.Builtin)
	}
	if m.Builtin == "" {
		panic("agentmodule: Register missing builtin")
	}
	mu.Lock()
	defer mu.Unlock()
	if i, ok := byName[m.Builtin]; ok {
		modules[i] = m
		syncLookupLocked()
		return
	}
	byName[m.Builtin] = len(modules)
	modules = append(modules, m)
	syncLookupLocked()
}

// Reset clears the registry (tests).
func Reset() {
	mu.Lock()
	defer mu.Unlock()
	modules = nil
	byName = map[string]int{}
	syncLookupLocked()
}

func syncLookupLocked() {
	lookup := make(map[string]agentschema.Schema, len(modules))
	order := make([]string, 0, len(modules))
	for _, m := range modules {
		lookup[m.Builtin] = m.Schema
		order = append(order, m.Builtin)
	}
	agentschema.SetRegistry(lookup, order)
}

// All returns registered modules in register order.
func All() []Module {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]Module, len(modules))
	copy(out, modules)
	return out
}

// Lookup finds a module by metadata.builtin.
func Lookup(builtin string) (Module, bool) {
	mu.RLock()
	defer mu.RUnlock()
	i, ok := byName[builtin]
	if !ok {
		return Module{}, false
	}
	return modules[i], true
}

// AvailableTo reports whether orgID may see and use the specialist.
func (m Module) AvailableTo(orgID uuid.UUID) bool { return m.Available == nil || m.Available(orgID) }

// AllFor lists the specialists orgID may see, in registration order.
func AllFor(orgID uuid.UUID) []Module {
	out := All()
	kept := out[:0]
	for _, m := range out {
		if m.AvailableTo(orgID) {
			kept = append(kept, m)
		}
	}
	return kept
}

// Hidden lists the builtins orgID must not see. Never nil, for SQL ANY.
func Hidden(orgID uuid.UUID) []string {
	out := []string{}
	for _, m := range All() {
		if !m.AvailableTo(orgID) {
			out = append(out, m.Builtin)
		}
	}
	return out
}

// ChatHints is the specialist section of the chat system prompt: the
// specialists every workspace has. LimitedChatHints adds the rest.
func ChatHints() string {
	return chatHints(func(m Module) bool { return m.Available == nil })
}

// LimitedChatHints are the hints of specialists only some workspaces have,
// for one that has them.
func LimitedChatHints(orgID uuid.UUID) string {
	return chatHints(func(m Module) bool { return m.Available != nil && m.Available(orgID) })
}

func chatHints(use func(Module) bool) string {
	var b string
	for _, m := range All() {
		if m.ChatHint == "" || !use(m) {
			continue
		}
		b += "- " + m.ChatHint + "\n"
	}
	return b
}
