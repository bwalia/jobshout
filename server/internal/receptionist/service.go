package receptionist

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/llmtrace"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/orgroute"
	"github.com/jobshout/server/internal/usage"
)

// UsageSource tags the model calls made while on the phone. It is not
// "platform", so they stay out of the monthly AI reply allowance: calls are
// counted in minutes (Usage).
const UsageSource = "receptionist"

// Service runs the receptionist.
type Service struct {
	store Store
	llm   Completer
	cfg   Config
	log   *zap.Logger
	now   func() time.Time

	// match finds FAQs by meaning; nil until UseEmbedder.
	match *matcher

	// Set by UseCRM and UseAlerts; nil means that part is not set up.
	crm      CRM
	channels Channels
	adapter  AdapterFor

	// phone is set by UsePhone. webCallers is who is on each live call from a
	// browser, by channel, so nobody is put through to themselves.
	phone      Phone
	webCallers sync.Map
	guests     guests
}

// NewService builds the service. model is nil when no self-hosted model is
// configured; calls are then answered by taking a message.
func NewService(store Store, m Completer, cfg Config, log *zap.Logger) *Service {
	if log == nil {
		log = zap.NewNop()
	}
	if m == nil {
		m = noModel{}
	}
	return &Service{store: store, llm: m, cfg: cfg, log: log, now: time.Now}
}

type noModel struct{}

func (noModel) Complete(context.Context, []llm.Message, func(string)) (string, error) {
	return "", errors.New("no self-hosted model is configured")
}

// ModelClient is the Completer over the platform's Ollama client.
type ModelClient struct {
	Client llm.Client
	Model  string
}

// Complete asks the self-hosted model for a short spoken reply.
func (m ModelClient) Complete(ctx context.Context, msgs []llm.Message, onToken func(string)) (string, error) {
	resp, err := m.Client.Generate(orgroute.WithSelfHosted(ctx, UsageSource), llm.GenerateRequest{
		Messages: msgs, Model: m.Model, MaxTokens: 90, NumCtx: 4096, Temperature: 0.2, OnToken: onToken,
	})
	if err != nil {
		return "", err
	}
	return resp.Content, nil
}

// Allowed reports whether the receptionist is switched on for a workspace. It
// is off everywhere until RECEPTIONIST_ORGS names the workspace, or is "*".
func (s *Service) Allowed(orgID uuid.UUID) bool {
	return s.cfg.Enabled() && orgID != uuid.Nil && (s.cfg.AllOrgs || s.cfg.Orgs[orgID])
}

// Agents is what EnsureAgents needs of the agent repository.
type Agents interface {
	FindBuiltin(ctx context.Context, orgID uuid.UUID, builtin string) (*model.Agent, error)
	Create(ctx context.Context, a *model.Agent) error
}

// EnsureAgents gives each workspace the receptionist is switched on for its
// agent. No other workspace gets one.
func (s *Service) EnsureAgents(ctx context.Context, agents Agents) {
	ids, err := s.orgs(ctx, s.store.OrgsWithoutAgent)
	if err != nil {
		s.log.Error("receptionist: listing workspaces", zap.Error(err))
		return
	}
	for _, id := range ids {
		have, err := agents.FindBuiltin(ctx, id, model.BuiltinReceptionist)
		if err == nil && have == nil {
			err = agents.Create(ctx, Seed(id))
		}
		if err != nil {
			s.log.Error("receptionist: adding the agent", zap.String("org_id", id.String()), zap.Error(err))
		}
	}
}

// Status is what the Workspace tab needs to know before anything else.
func (s *Service) Status() map[string]any {
	return map[string]any{"enabled": s.cfg.Enabled(), "model": s.cfg.Model, "self_hosted": true, "recording": false,
		"talk": s.cfg.CanTalk()}
}

// ─── Settings ───────────────────────────────────────────────────────────────

func (s *Service) validate(b *Business) error {
	b.Name = strings.TrimSpace(b.Name)
	b.Greeting = strings.Join(strings.Fields(b.Greeting), " ")
	b.EmergencyInfo = strings.Join(strings.Fields(b.EmergencyInfo), " ")
	if b.Name == "" || len(b.Name) > 120 {
		return invalid("give the business a name of up to 120 characters")
	}
	if len(b.Greeting) > 300 {
		return invalid("keep the greeting under 300 characters")
	}
	if b.Timezone == "" {
		b.Timezone = "Europe/London"
	}
	if _, err := time.LoadLocation(b.Timezone); err != nil {
		return invalid("unknown time zone; use a name like Europe/London")
	}
	if err := b.Hours.validate(); err != nil {
		return err
	}
	if len(b.EmergencyInfo) > 400 {
		return invalid("keep what to say in an emergency under 400 characters")
	}
	if len(b.SpecialDays) > 60 {
		return invalid("too many special days; remove the ones that have passed")
	}
	seen := map[string]bool{}
	for i := range b.SpecialDays {
		if err := b.SpecialDays[i].validate(); err != nil {
			return err
		}
		if seen[b.SpecialDays[i].Date] {
			return invalid("special days: " + b.SpecialDays[i].Date + " is listed twice")
		}
		seen[b.SpecialDays[i].Date] = true
	}
	if b.RecordingEnabled {
		return invalid("call recording is not available")
	}
	if b.MaxCallSeconds == 0 {
		b.MaxCallSeconds = 600
	}
	if b.TranscriptDays == 0 {
		b.TranscriptDays = maxTranscriptDays
	}
	if b.CallDays == 0 {
		b.CallDays = maxCallDays
	}
	if b.MaxCallSeconds < 60 || b.MaxCallSeconds > 3600 {
		return invalid("the longest call must be between 1 and 60 minutes")
	}
	if b.TranscriptDays < 1 || b.TranscriptDays > maxTranscriptDays || b.CallDays < b.TranscriptDays || b.CallDays > maxCallDays {
		return invalid(fmt.Sprintf("transcripts are kept for 1 to %d days, and call records for at least as long, up to %d days", maxTranscriptDays, maxCallDays))
	}
	b.CRMWebsite = strings.TrimSpace(b.CRMWebsite)
	if len(b.CRMWebsite) > 255 {
		return invalid("the CRM website's name is too long")
	}
	return b.Alerts.validate()
}

// The longest anything is kept. A business may choose less, not more.
const (
	maxTranscriptDays = 30
	maxCallDays       = 90
)

// SaveBusiness creates (no ID) or updates a business.
func (s *Service) SaveBusiness(ctx context.Context, b *Business, by *uuid.UUID) error {
	if err := s.validate(b); err != nil {
		return err
	}
	if err := s.checkChannels(ctx, b.OrgID, b.Alerts); err != nil {
		return err
	}
	return s.store.SaveBusiness(ctx, b, by)
}

// AddNumber gives a business a number callers can dial.
func (s *Service) AddNumber(ctx context.Context, sc Scope, n *Number) error {
	num, err := NormaliseNumber(n.Number)
	if err != nil {
		return err
	}
	n.Number, n.Label = num, clip(strings.TrimSpace(n.Label), 80)
	return s.store.AddNumber(ctx, sc, n)
}

// SaveEntry adds or edits a fact, FAQ or service. by is who approved it.
func (s *Service) SaveEntry(ctx context.Context, sc Scope, e *Entry, by *uuid.UUID) error {
	if err := e.validate(); err != nil {
		return err
	}
	e.ApprovedBy, e.ApprovedAt = nil, nil
	if e.Approved {
		now := s.now()
		e.ApprovedBy, e.ApprovedAt = by, &now
	}
	all, err := s.store.ListEntries(ctx, sc)
	if err != nil {
		return err
	}
	total := len(e.Title) + len(e.Body)
	for _, o := range all {
		if o.ID != e.ID {
			total += len(o.Title) + len(o.Body)
		}
	}
	if total > maxKnowledge {
		return invalid(fmt.Sprintf("facts, FAQs and services can be up to %d characters in all; shorten or remove some", maxKnowledge))
	}
	return s.store.SaveEntry(ctx, sc, e)
}

// SaveQuote adds or edits a quote. by is who approved it.
func (s *Service) SaveQuote(ctx context.Context, sc Scope, q *Quote, by *uuid.UUID) error {
	if err := q.validate(); err != nil {
		return err
	}
	q.ApprovedBy, q.ApprovedAt = nil, nil
	if q.Approved {
		now := s.now()
		q.ApprovedBy, q.ApprovedAt = by, &now
	}
	if q.ID == uuid.Nil {
		all, err := s.store.ListQuotes(ctx, sc)
		if err != nil {
			return err
		}
		if len(all) >= maxQuotes {
			return invalid(fmt.Sprintf("a business can have up to %d quotes", maxQuotes))
		}
	}
	return s.store.SaveQuote(ctx, sc, q)
}

// SaveTransfer adds or edits someone callers can be put through to.
func (s *Service) SaveTransfer(ctx context.Context, sc Scope, t *Transfer) error {
	if err := t.validate(); err != nil {
		return err
	}
	if t.UserID != nil {
		ok := false
		if s.phone != nil {
			var err error
			if ok, err = s.phone.CanUse(ctx, sc.OrgID, *t.UserID); err != nil {
				return err
			}
		}
		if !ok {
			return invalid("choose someone in this workspace who can use the phone")
		}
	}
	return s.store.SaveTransfer(ctx, sc, t)
}

// SetupOf is the business's checklist, and exactly what its callers can be told.
func (s *Service) SetupOf(ctx context.Context, sc Scope) (*Setup, error) {
	b, err := s.store.GetBusiness(ctx, sc)
	if err != nil {
		return nil, err
	}
	entries, err := s.store.ListEntries(ctx, sc)
	if err != nil {
		return nil, err
	}
	numbers, err := s.store.ListNumbers(ctx, sc)
	if err != nil {
		return nil, err
	}
	transfers, err := s.store.ListTransfers(ctx, sc)
	if err != nil {
		return nil, err
	}
	quotes, err := s.store.ListQuotes(ctx, sc)
	if err != nil {
		return nil, err
	}
	out := setupOf(b, entries, quotes, numbers, transfers, s.now())
	return &out, nil
}

// UsageFor is each business's calls and minutes in the month holding t.
func (s *Service) UsageFor(ctx context.Context, orgID uuid.UUID, t time.Time) ([]Usage, error) {
	if err := s.sweep(ctx, orgID); err != nil {
		return nil, err
	}
	from := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
	return s.store.Usage(ctx, orgID, from, from.AddDate(0, 1, 0))
}

// Calls lists a business's calls, newest first.
func (s *Service) Calls(ctx context.Context, sc Scope, f CallFilter) ([]Call, error) {
	if err := s.sweep(ctx, sc.OrgID); err != nil {
		return nil, err
	}
	return s.store.ListCalls(ctx, sc, f)
}

// ─── Calls ──────────────────────────────────────────────────────────────────

// StartRequest is a ringing phone.
type StartRequest struct {
	Dialled   string `json:"dialled"`
	Caller    string `json:"caller"`
	ChannelID string `json:"channel_id"`
}

// StartResponse is all voice-service gets to know about the business: what to
// say, not who else we answer for.
type StartResponse struct {
	CallID         uuid.UUID `json:"call_id"`
	Token          string    `json:"token"`
	Greeting       string    `json:"greeting"`
	Voice          string    `json:"voice"`
	MaxCallSeconds int       `json:"max_call_seconds"`
	StillThere     string    `json:"still_there"`
	SilentBye      string    `json:"silent_bye"`
	TimeUp         string    `json:"time_up"`
	Trouble        string    `json:"trouble"`
	// Hint is words to expect, for the speech recogniser.
	Hint string `json:"hint,omitempty"`
}

// StartCall answers a call: the dialled number picks the business.
func (s *Service) StartCall(ctx context.Context, req StartRequest) (*StartResponse, error) {
	dialled, err := NormaliseNumber(req.Dialled)
	if err != nil {
		return nil, ErrNotFound
	}
	if req.ChannelID == "" || len(req.ChannelID) > 128 {
		return nil, invalid("channel_id is required")
	}
	b, err := s.store.BusinessByNumber(ctx, dialled)
	if err != nil {
		return nil, err
	}
	if !s.Allowed(b.OrgID) {
		return nil, ErrNotFound
	}
	transfers, err := s.store.ListTransfers(ctx, b.Scope())
	if err != nil {
		return nil, err
	}
	// A withheld or odd caller number is no reason not to answer.
	caller, _ := NormaliseNumber(req.Caller)
	c := &Call{Scope: b.Scope(), ChannelID: req.ChannelID, Caller: caller, Dialled: dialled}
	transfers = s.reachable(c, transfers)
	if err := s.store.CreateCall(ctx, c); err != nil {
		return nil, err
	}
	token, err := mintCallToken(s.cfg.VoiceSecret, c.Scope, c.ID, time.Duration(b.MaxCallSeconds)*time.Second+5*time.Minute, s.now())
	if err != nil {
		return nil, err
	}
	c.State.Known = s.callerName(ctx, b, c)
	if c.State.Known != "" {
		// Without it they are only asked their name, so the call goes on.
		if err := s.store.SetCallState(ctx, c.Scope, c.ID, c.State); err != nil {
			s.log.Warn("receptionist: saving who is calling", zap.String("call_id", c.ID.String()), zap.Error(err))
		}
	}
	greeting := opening(b, len(transfers) > 0, c.State.Known)
	if err := s.store.SaveTurn(ctx, c.Scope, c.ID, Turn{Turn: 0, Role: RoleAgent, Content: greeting}); err != nil {
		return nil, err
	}
	go s.warm(context.WithoutCancel(ctx), b, c)
	entries, err := s.store.ListEntries(ctx, b.Scope())
	if err != nil {
		s.log.Warn("receptionist: no hint for the speech recogniser", zap.String("call_id", c.ID.String()), zap.Error(err))
	}
	quotes, err := s.store.ListQuotes(ctx, b.Scope())
	if err != nil {
		s.log.Warn("receptionist: no quotes in the hint", zap.String("call_id", c.ID.String()), zap.Error(err))
	}
	return &StartResponse{Hint: hint(b, entries, quotes), CallID: c.ID, Token: token, Greeting: greeting, Voice: b.Voice, MaxCallSeconds: b.MaxCallSeconds,
		StillThere: sayStillThere, SilentBye: saySilentBye, TimeUp: sayTimeUp,
		Trouble: "Sorry, something went wrong at our end. Please call back in a few minutes. Goodbye."}, nil
}

// warm loads the model and has it read this business's facts while the caller
// listens to the greeting, so the first answer is not the slow one.
func (s *Service) warm(ctx context.Context, b *Business, c *Call) {
	ctx, cancel := context.WithTimeout(s.traced(ctx, c), 20*time.Second)
	defer cancel()
	entries, err := s.store.ListEntries(ctx, c.Scope)
	if err != nil {
		return
	}
	_, err = s.llm.Complete(ctx, []llm.Message{
		{Role: llm.RoleSystem, Content: systemPrompt(b, items(b, entries, c.StartedAt), c.StartedAt)},
		{Role: llm.RoleUser, Content: "Hello"},
	}, func(string) {})
	if err != nil && ctx.Err() == nil {
		s.log.Warn("receptionist: the model could not be warmed", zap.String("call_id", c.ID.String()), zap.Error(err))
	}
	if s.match != nil {
		if err := s.match.learn(ctx, entries); err != nil && ctx.Err() == nil {
			s.log.Warn("receptionist: FAQs could not be readied for matching", zap.String("call_id", c.ID.String()), zap.Error(err))
		}
	}
}

// KeepWarm keeps the model loaded, so that a call after a quiet hour is not
// answered with several seconds of silence. It returns when ctx ends.
func (s *Service) KeepWarm(ctx context.Context) {
	if !s.cfg.Enabled() {
		return
	}
	for {
		c, cancel := context.WithTimeout(ctx, time.Minute)
		_, err := s.llm.Complete(c, []llm.Message{{Role: llm.RoleUser, Content: "Hello"}}, func(string) {})
		if err != nil && c.Err() == nil {
			s.log.Warn("receptionist: the model is not answering", zap.Error(err))
		}
		if s.match != nil {
			if _, err := s.match.one(c, "Hello"); err != nil && c.Err() == nil {
				s.log.Warn("receptionist: the matching model is not answering", zap.Error(err))
			}
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-time.After(4 * time.Minute): // Ollama unloads after five
		}
	}
}

func (s *Service) traced(ctx context.Context, c *Call) context.Context {
	ctx = usage.WithActor(ctx, c.Scope.OrgID.String(), "", UsageSource)
	return llmtrace.WithTrace(ctx, llmtrace.TraceInfo{TraceName: "receptionist-call", SessionID: c.ID.String(), OrgID: c.Scope.OrgID.String(),
		// A trace is not deleted with the transcript, so it does not get the words.
		Private: true})
}

// TurnRequest is what the caller said, or the key they pressed.
type TurnRequest struct {
	Turn int    `json:"turn"`
	Text string `json:"text"`
	Key  string `json:"key"`
}

// Turn answers one caller turn, emitting events as they are ready. It returns
// an error only when nothing sensible can be said.
func (s *Service) Turn(ctx context.Context, sc Scope, callID uuid.UUID, req TurnRequest, emit func(Event) error) error {
	c, err := s.store.GetCall(ctx, sc, callID)
	if err != nil {
		return err
	}
	if c.Status != CallActive {
		return ErrCallEnded
	}
	b, err := s.store.GetBusiness(ctx, sc)
	if err != nil {
		return err
	}
	entries, err := s.store.ListEntries(ctx, sc)
	if err != nil {
		return err
	}
	transfers, err := s.store.ListTransfers(ctx, sc)
	if err != nil {
		return err
	}
	transfers = s.reachable(c, transfers)
	quotes, err := s.store.ListQuotes(ctx, sc)
	if err != nil {
		return err
	}
	history, err := s.store.ListTurns(ctx, sc, callID)
	if err != nil {
		return err
	}
	if req.Turn < 1 {
		return invalid("turn must be 1 or more")
	}
	c.State = c.State.begin(req.Turn)
	history = slices.DeleteFunc(history, func(t Turn) bool { return t.Turn >= req.Turn })
	text := clip(strings.TrimSpace(req.Text), 1000)
	said := text
	if req.Key != "" {
		said = "[pressed " + clip(req.Key, 1) + "]"
	}
	if err := s.store.SaveTurn(ctx, sc, callID, Turn{Turn: req.Turn, Role: RoleCaller, Content: said}); err != nil {
		return err
	}
	x := &exchange{biz: b, entries: entries, transfers: transfers, quotes: quotes, call: c, history: history, llm: s.llm, match: s.match, log: s.log, timeout: s.cfg.ReplyTimeout, now: s.now(), emit: emit,
		save: func(m Message) error {
			m.CallID = callID
			// The caller hanging up now must not lose what they agreed.
			return s.store.SaveMessage(context.WithoutCancel(ctx), sc, c.State.Messages+1, &m)
		}}
	err = x.answer(s.traced(ctx, c), text, req.Key)

	// What was said and where we are is kept even when the caller spoke over
	// it: the next turn starts from here.
	keep, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if serr := s.store.SetCallState(keep, sc, callID, c.State); serr != nil {
		s.log.Error("receptionist: saving call state", zap.String("call_id", callID.String()), zap.Error(serr))
	}
	if serr := s.store.SaveTurn(keep, sc, callID, Turn{Turn: req.Turn, Role: RoleAgent, Content: strings.Join(x.said, " ")}); serr != nil {
		s.log.Error("receptionist: saving turn", zap.String("call_id", callID.String()), zap.Error(serr))
	}
	if len(x.blocked) > 0 {
		s.log.Info("receptionist: guard stopped a reply", zap.String("call_id", callID.String()), zap.Strings("why", x.blocked))
	}
	if err != nil {
		return err
	}
	return emit(Event{Type: "done", Expect: c.State.Step})
}

// NoteRequest reports how a reply was played.
type NoteRequest struct {
	Turn int `json:"turn"`
	// Heard is set when the caller spoke over the reply: the part that had
	// been played by then.
	Heard   *string         `json:"heard,omitempty"`
	Timings json.RawMessage `json:"timings,omitempty"`
}

// Note records an interruption or a turn's timings.
func (s *Service) Note(ctx context.Context, sc Scope, callID uuid.UUID, req NoteRequest) error {
	if req.Heard != nil {
		h := clip(*req.Heard, 2000)
		req.Heard = &h
	}
	return s.store.NoteTurn(ctx, sc, callID, req.Turn, req.Heard, req.Timings)
}

// SaveLead corrects a lead's name or email, or marks it dealt with. The CRM's
// copy is edited in the CRM.
func (s *Service) SaveLead(ctx context.Context, sc Scope, l *Lead) error {
	l.Name = strings.Join(strings.Fields(l.Name), " ")
	l.Email = strings.TrimSpace(l.Email)
	if len([]rune(l.Name)) > 120 {
		return invalid("keep the name under 120 characters")
	}
	if l.Email != "" {
		if a, err := mail.ParseAddress(l.Email); err != nil || a.Address != l.Email || len(l.Email) > 255 {
			return invalid("that email address does not look right")
		}
	}
	if l.Status != LeadNew && l.Status != LeadDone {
		return invalid("a lead is new or done")
	}
	return s.store.SaveLead(ctx, sc, l)
}

// EndCall closes the call. A message the caller had given but not confirmed
// is kept, marked unconfirmed.
func (s *Service) EndCall(ctx context.Context, sc Scope, callID uuid.UUID, reason string) error {
	c, err := s.store.GetCall(ctx, sc, callID)
	if err != nil {
		return err
	}
	return s.finish(ctx, c, reason, nil)
}

// sweep closes an org's calls that ran past their limit without an end: the
// voice service died. They end at their last exchange.
func (s *Service) sweep(ctx context.Context, orgID uuid.UUID) error {
	calls, err := s.store.LostCalls(ctx, orgID)
	if err != nil {
		return err
	}
	for i := range calls {
		if err := s.finish(ctx, &calls[i], "lost", calls[i].EndedAt); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) finish(ctx context.Context, c *Call, reason string, at *time.Time) error {
	if c.Status != CallActive {
		return nil
	}
	sc, callID := c.Scope, c.ID
	if st := c.State; st.Step == stepConfirm && st.Body != "" {
		if err := s.store.SaveMessage(ctx, sc, st.Messages+1, &Message{CallID: callID, CallerName: st.Name, Phone: st.Phone, Body: st.Body}); err != nil {
			s.log.Error("receptionist: saving an unconfirmed message", zap.String("call_id", callID.String()), zap.Error(err))
		}
	}
	return s.store.FinishCall(ctx, sc, callID, clip(reason, 40), at)
}

// Try answers one typed question as a business would on the phone. Nothing is
// kept as a call.
func (s *Service) Try(ctx context.Context, orgID uuid.UUID, business, question string) (string, error) {
	list, err := s.store.ListBusinesses(ctx, orgID)
	if err != nil {
		return "", err
	}
	var b *Business
	for i := range list {
		if strings.EqualFold(list[i].Name, strings.TrimSpace(business)) || (business == "" && len(list) == 1) {
			b = &list[i]
		}
	}
	if b == nil {
		if len(list) == 0 {
			return "", invalid("add a business to the AI Receptionist first")
		}
		names := make([]string, len(list))
		for i := range list {
			names[i] = list[i].Name
		}
		return "", invalid("which business? One of: " + strings.Join(names, ", "))
	}
	entries, err := s.store.ListEntries(ctx, b.Scope())
	if err != nil {
		return "", err
	}
	transfers, err := s.store.ListTransfers(ctx, b.Scope())
	if err != nil {
		return "", err
	}
	quotes, err := s.store.ListQuotes(ctx, b.Scope())
	if err != nil {
		return "", err
	}
	c := &Call{ID: uuid.New(), Scope: b.Scope(), StartedAt: s.now()}
	x := &exchange{biz: b, entries: entries, transfers: transfers, quotes: quotes, call: c, llm: s.llm, match: s.match, log: s.log, timeout: 20 * time.Second, now: s.now(),
		emit: func(Event) error { return nil }, save: func(Message) error { return nil }}
	if err := x.answer(s.traced(ctx, c), question, ""); err != nil {
		return "", err
	}
	return strings.Join(x.said, " "), nil
}
