package service

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/audience"
	"github.com/jobshout/server/internal/blog"
	"github.com/jobshout/server/internal/integration/adapters/opsapi"
	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/llmtrace"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/repository"
	"github.com/jobshout/server/internal/research"
)

// blogSourceSchedule is the source of a run the scheduler launched.
const blogSourceSchedule = "schedule"

// Terminal reasons written onto a run that did not fail on its own. Shown in
// the UI as error_message, so they are written for a person, not a log line.
var (
	errRunCancelled   = errors.New("cancelled")
	errRunInterrupted = errors.New("interrupted: server shutting down")
	errRunOrphaned    = errors.New("interrupted: timed out or server restarted")
	errRunTimedOut    = errors.New("interrupted: run exceeded maximum runtime")
	errRunStopping    = errors.New("blog_svc: server is shutting down")
	// errRunSuperseded is what a writer sees when its attempt is no longer the
	// run's: cancelled or retried, possibly from another replica. It is never
	// written to the run — the run belongs to someone else by then.
	errRunSuperseded = errors.New("blog_svc: run was cancelled or retried elsewhere")
)

// BlogService orchestrates blog.Runner invocations and persists each run.
type BlogService interface {
	// Generate starts a run and returns immediately with the pending record.
	// The pipeline continues in the background; poll GetByID for progress.
	Generate(ctx context.Context, orgID uuid.UUID, triggeredBy *uuid.UUID, source string, req model.GenerateBlogRequest) (*model.BlogRun, error)
	// Publish creates one CMS draft per article of a completed run.
	Publish(ctx context.Context, orgID uuid.UUID, runID uuid.UUID) (*model.BlogRun, error)
	// PublishInsights files each article of a completed run in the
	// JobShout.com Insights review queue. Independent of Publish.
	PublishInsights(ctx context.Context, orgID uuid.UUID, runID uuid.UUID) (*model.BlogRun, error)
	GetByID(ctx context.Context, id uuid.UUID) (*model.BlogRun, error)
	// Delete removes a run and everything it produced.
	Delete(ctx context.Context, orgID uuid.UUID, runID uuid.UUID) error
	// Retry re-runs a failed run's original topics in place, so a transient
	// failure does not leave a dead card the user has to clean up by hand.
	Retry(ctx context.Context, orgID uuid.UUID, runID uuid.UUID) (*model.BlogRun, error)
	// Cancel stops an in-flight run and marks it failed so Retry and Delete
	// work. A run left `running` by a previous process (a deploy killed the
	// goroutine) has no writer to abort; Cancel still marks it failed.
	Cancel(ctx context.Context, orgID uuid.UUID, runID uuid.UUID) (*model.BlogRun, error)
	// InterruptAll cancels every generation this process is writing and marks
	// those runs failed. Called on SIGTERM so a deploy does not leave rows
	// stuck at running.
	InterruptAll(reason error)
	// ReapOrphans fails in-flight runs whose writer is gone (heartbeat older
	// than BLOG_ORPHAN_TIMEOUT), then retries a scheduled one, once.
	ReapOrphans(ctx context.Context) (int, error)
	// StartPublishRetrier tries automatic publishes that failed again, a few
	// times over the day. Blocks until ctx is cancelled.
	StartPublishRetrier(ctx context.Context)
	ListByOrg(ctx context.Context, orgID uuid.UUID, params model.PaginationParams) (*model.PaginatedResponse[model.BlogRun], error)
	// ListByWriter lists one writer builtin's runs (a key of model.BlogWriters).
	ListByWriter(ctx context.Context, orgID uuid.UUID, builtin string, params model.PaginationParams) (*model.PaginatedResponse[model.BlogRun], error)
	// PublishLive makes a completed run's CMS drafts public and publishes its
	// articles on jobshout.com, for writers whose articles go live on a
	// person's say-so (the JobShout.com Content Writer).
	PublishLive(ctx context.Context, orgID uuid.UUID, runID uuid.UUID) (*model.BlogRun, error)
	// CanPublishLive reports whether both halves of PublishLive are configured.
	CanPublishLive() bool
	ListArticles(ctx context.Context, runID uuid.UUID) ([]model.BlogArticle, error)
	GetArticle(ctx context.Context, id uuid.UUID) (*model.BlogArticle, error)
	// RegenerateCover redraws one article's cover from its finished content.
	// When syncCMS is true and the article already has a CMS post UUID, the
	// new cover is also written to opsapi's featured_image_url so listing
	// cards update without re-publishing the body.
	RegenerateCover(ctx context.Context, orgID, articleID uuid.UUID, syncCMS bool, choice blog.ImageChoice) (*model.BlogArticle, error)
	// RedrawImages redraws one article's in-body figures and its cover from
	// its content. With syncCMS and a CMS post, the post's body and featured
	// image are updated. The result says what changed and, in its notes, why
	// anything did not.
	RedrawImages(ctx context.Context, orgID, articleID uuid.UUID, syncCMS bool, choice blog.ImageChoice) (*model.BlogArticle, blog.RedrawResult, error)
	// ResendArticle sends one stored article to its CMS again without
	// rewriting it: its existing post is updated in place, or a new draft is
	// filed when it has none or the CMS lost it. The outcome is recorded on
	// the article (LastResend) whether it succeeds or not. See blog_resend.go.
	ResendArticle(ctx context.Context, orgID, articleID uuid.UUID) (*model.BlogArticle, error)
	// BindTasks updates the Task Manager card when a launched run finishes.
	BindTasks(tasks TaskService)
	// BindIntegrations lets a writer agent file to its own website: the named
	// opsapi integration in its settings, instead of the ring's CMS.
	// opsapiBaseURL is this ring's OpsAPI, where a bare namespace is looked up.
	BindIntegrations(store IntegrationLister, opsapiBaseURL string)
	// ListByAgentID lists the runs of one writer agent — the original or a
	// clone of it.
	ListByAgentID(ctx context.Context, orgID, agentID uuid.UUID, params model.PaginationParams) (*model.PaginatedResponse[model.BlogRun], error)
	// ListDestinations lists the websites a writer can be pointed at — the
	// org's opsapi integrations — without their credentials.
	ListDestinations(ctx context.Context, orgID uuid.UUID) ([]model.BlogDestination, error)
	// WebsiteForms lists a website's own forms a brief may put in its
	// article: its published forms, and its templates. destination is a
	// writer's website ("" is the ring's).
	WebsiteForms(ctx context.Context, orgID uuid.UUID, destination string) ([]model.WebsiteForm, error)
	// CheckWebsite validates namespace and reports whether the org already
	// saved it as a website on baseURL, so a form asks for a key only when it
	// is new. Errors wrap ErrInvalidIntegration for a bad namespace or URL.
	CheckWebsite(ctx context.Context, orgID uuid.UUID, namespace, baseURL string) (*model.WebsiteCheck, error)
	// CanPublish reports whether the CMS connection is configured, so the UI
	// can disable the action instead of offering a button that always fails.
	CanPublish() bool
	// CMSNamespace is the ring's default CMS namespace, "" when unset.
	CMSNamespace() string
	// CanPublishInsights reports whether JobShout.com Insights is reachable.
	CanPublishInsights() bool
	// Provider is the LLM provider the writing pipeline is bound to, and
	// EffectiveModels what each role falls back to. Both are for the model
	// picker, so it can offer only models that will work and show what an
	// unset choice resolves to.
	Provider() string
	EffectiveModels() map[string]string
	// EnsureArticleWriter resolves the org's built-in Article Writer, creating
	// it if it is missing. Runs are attributed to it.
	EnsureArticleWriter(ctx context.Context, orgID uuid.UUID) (*model.Agent, error)
}

// trackedRun is one in-process generation. The cancel func aborts LLM/HTTP
// work; reason is why, so the goroutine can write that onto the run rather
// than a generic context.Canceled.
type trackedRun struct {
	cancel context.CancelFunc
	reason error
}

type blogService struct {
	runner *blog.Runner
	repo   repository.BlogRepository
	// research is used only for topic discovery. Article research goes through
	// the runner, which holds its own reference — this one is for runs that
	// arrive without a subject at all.
	research  ResearchService
	agentRepo repository.AgentRepository
	tasks     TaskService
	logger    *zap.Logger

	mu       sync.Mutex
	active   map[uuid.UUID]*trackedRun
	stopping bool
	// finishMu serialises the terminal write (failed vs completed) so Cancel,
	// SIGTERM and the generation goroutine cannot overwrite each other.
	finishMu sync.Mutex

	orphanTimeout time.Duration
	maxRuntime    time.Duration
	// autoFileCMS files every completed run in the CMS as drafts, however it
	// was launched — the ring-wide form of a run's auto_publish, limited to the
	// CMS. See BLOG_AUTO_FILE_CMS.
	autoFileCMS bool
	// integrations resolves a writer's named destination; nil means every
	// writer files to the ring's CMS.
	integrations IntegrationLister
	// opsapiBaseURL is this ring's OpsAPI (OPSAPI_BASE_URL): a destination
	// given as a bare namespace means that namespace here.
	opsapiBaseURL string

	// write is the article pipeline; nil is runner.Generate. Tests stand in
	// a writer here to drive the run lifecycle without an LLM.
	write func(ctx context.Context, req blog.GenerateRequest, progress blog.ProgressFunc) ([]blog.GeneratedArticle, error)
}

// IntegrationLister reads an org's integrations.
type IntegrationLister interface {
	ListByOrg(ctx context.Context, orgID uuid.UUID) ([]model.Integration, error)
}

// NewBlogService creates a BlogService.
func NewBlogService(
	runner *blog.Runner,
	repo repository.BlogRepository,
	research ResearchService,
	agentRepo repository.AgentRepository,
	logger *zap.Logger,
	orphanTimeout time.Duration,
	maxRuntime time.Duration,
	autoFileCMS bool,
) BlogService {
	if orphanTimeout <= 0 {
		orphanTimeout = 45 * time.Minute
	}
	if maxRuntime <= 0 {
		maxRuntime = 45 * time.Minute
	}
	return &blogService{
		runner:        runner,
		repo:          repo,
		research:      research,
		agentRepo:     agentRepo,
		logger:        logger,
		active:        make(map[uuid.UUID]*trackedRun),
		orphanTimeout: orphanTimeout,
		maxRuntime:    maxRuntime,
		autoFileCMS:   autoFileCMS,
	}
}

func (s *blogService) BindIntegrations(store IntegrationLister, opsapiBaseURL string) {
	if s != nil {
		s.integrations = store
		s.opsapiBaseURL = opsapiBaseURL
	}
}

func (s *blogService) BindTasks(tasks TaskService) {
	if s != nil {
		s.tasks = tasks
	}
}

func (s *blogService) CanPublish() bool {
	return s.runner != nil && s.runner.CanPublish()
}

// CMSNamespace is the ring's own CMS namespace — where a run with no
// destination files — or "" when the ring has no CMS.
func (s *blogService) CMSNamespace() string {
	if s.runner == nil {
		return ""
	}
	return s.runner.CMSNamespace()
}

func (s *blogService) CanPublishInsights() bool {
	return s.runner != nil && s.runner.CanPublishInsights()
}

// persistCtx is used for terminal writes after a run is cancelled. The
// generation ctx is dead by then, and a cancelled ctx would leave the row
// stuck at running — the failure we are trying to record.
func persistCtx() context.Context {
	return context.Background()
}

// beginGeneration registers the run and starts it, or refuses if this process
// is already shutting down. Must be called after the row exists so InterruptAll
// can find it if the goroutine has not started yet.
// runtimeBudget is the wall-clock cap for one run: maxRuntime per article.
// A flat per-run cap killed single-article runs on int that finished every
// step just past 25m, and made a multi-article batch impossible.
func (s *blogService) runtimeBudget(req model.GenerateBlogRequest) time.Duration {
	n := len(req.Briefs)
	if req.Trending {
		n = req.ResolvedTrendingCount(blog.HardMaxArticles)
	}
	if req.MaxArticles > 0 && n > req.MaxArticles {
		n = req.MaxArticles
	}
	n = min(max(n, 1), blog.HardMaxArticles)
	budget := s.maxRuntime * time.Duration(n)
	if req.Trending {
		// Discovery runs before any article and used to spend the first
		// article's budget: a sweep, seven focus searches and a topic call on
		// a queued Ollama left too little for writing.
		budget += discoveryAllowance
	}
	return budget
}

// discoveryAllowance is added to a trending run's budget for choosing its
// topics. Discovery took about three minutes on a shared local model; this
// covers a queued one.
const discoveryAllowance = 15 * time.Minute

func (s *blogService) beginGeneration(run *model.BlogRun, agent *model.Agent, req model.GenerateBlogRequest) error {
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		return errRunStopping
	}
	ctx, cancel := context.WithCancel(context.Background())
	if s.maxRuntime > 0 {
		var timeoutCancel context.CancelFunc
		ctx, timeoutCancel = context.WithTimeout(ctx, s.runtimeBudget(req))
		prev := cancel
		cancel = func() {
			timeoutCancel()
			prev()
		}
	}
	if s.active == nil {
		s.active = make(map[uuid.UUID]*trackedRun)
	}
	tracked := &trackedRun{cancel: cancel}
	s.active[run.ID] = tracked
	s.mu.Unlock()

	go func() {
		defer s.untrack(run.ID, tracked)
		// A panic here used to take the pod down, leaving every run on it in
		// "running" until the reaper noticed. Fail this run and keep the rest.
		defer func() {
			if rec := recover(); rec != nil {
				s.logger.Error("blog: generation panicked",
					zap.String("blog_run_id", run.ID.String()), zap.Any("panic", rec),
					zap.Stack("stack"))
				s.failCreatedRun(run, fmt.Errorf("internal error during generation: %v", rec))
			}
		}()
		s.runGeneration(ctx, run, agent, req)
	}()
	return nil
}

// untrack removes t from the active set. A retry of the same run can replace
// the entry before the previous attempt's goroutine has unwound; that
// goroutine must not remove its successor.
func (s *blogService) untrack(id uuid.UUID, t *trackedRun) {
	s.mu.Lock()
	if s.active[id] == t {
		delete(s.active, id)
	}
	s.mu.Unlock()
}

func (s *blogService) signalCancel(id uuid.UUID, reason error) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.active[id]
	if !ok {
		return false
	}
	t.reason = reason
	t.cancel()
	return true
}

func (s *blogService) consumeReason(id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.active[id]; ok && t.reason != nil {
		return t.reason
	}
	return nil
}

// settle serialises the terminal write so Cancel, shutdown and the generation
// goroutine cannot flip a completed run back to failed, or a cancelled run
// back to completed.
//
// It also refuses a writer whose attempt is no longer the run's: after a
// retry, the previous attempt's goroutine — on this replica or another — sees
// a running row again and would otherwise settle the new attempt.
//
// A paused run is settled too: its writer stopped between articles, and only
// Resume or Cancel moves it on. A late writer — interrupted, timed out, or
// finishing on another replica — must not record failed or completed over it.
func (s *blogService) settle(run *model.BlogRun, write func()) bool {
	return s.settleWhen(run, unsettled, func(string) { write() })
}

// unsettled reports whether a writer may still settle a run in status.
func unsettled(status string) bool {
	switch status {
	case model.BlogRunStatusCompleted, model.BlogRunStatusFailed,
		model.BlogRunStatusCancelled, model.BlogRunStatusPaused:
		return false
	}
	return true
}

// settleWhen is settle with the statuses it may write over chosen by may.
// write is told the status it is replacing ("" when the row could not be
// read, which, as before, does not stop the write).
func (s *blogService) settleWhen(run *model.BlogRun, may func(status string) bool, write func(current string)) bool {
	s.finishMu.Lock()
	defer s.finishMu.Unlock()
	current, err := s.repo.GetByID(persistCtx(), run.ID)
	status := ""
	if err == nil && current != nil {
		if !may(current.Status) {
			return false
		}
		if current.Attempt != run.Attempt {
			return false
		}
		status = current.Status
	}
	write(status)
	return true
}

func (s *blogService) Provider() string {
	if s.runner == nil {
		return ""
	}
	return s.runner.ProviderName()
}

// EffectiveModels returns an empty map rather than nil when there is no runner,
// so the UI receives {} and renders no inherited value — instead of null, which
// it would have to special-case.
func (s *blogService) EffectiveModels() map[string]string {
	if s.runner == nil {
		return map[string]string{}
	}
	return s.runner.EffectiveModels()
}

// articleWriterSeed is the built-in agent definition. It must stay in step with
// the backfill in migration 000019 — that covers organizations which already
// existed, this covers everything created since.
func articleWriterSeed(orgID uuid.UUID) *model.Agent { return blog.Seed(orgID) }

// agentModels reads the model choices set on the Article Writer in the UI.
//
// Both are optional and a blank one simply falls through to the server's
// settings, so an org that has never opened the agent page is unaffected. The
// values are not validated against the installed models here: the picker offers
// what the provider actually has, and a stale name is better surfaced as a
// clear failure from the provider than silently swapped for something else.
func agentModels(agent *model.Agent) (prose, structured string) {
	if agent == nil {
		return "", ""
	}
	if agent.ModelName != nil {
		prose = strings.TrimSpace(*agent.ModelName)
	}
	if agent.EngineConfig != nil {
		if v, ok := agent.EngineConfig[model.EngineConfigStructuredModel].(string); ok {
			structured = strings.TrimSpace(v)
		}
	}
	return prose, structured
}

// redrawModels is the writer's model choice for redrawing a's images, so they
// are planned by the model that wrote it. The server's when the run or its
// agent cannot be found.
func (s *blogService) redrawModels(ctx context.Context, a *model.BlogArticle) blog.GenerateRequest {
	if s.agentRepo == nil {
		return blog.GenerateRequest{}
	}
	run, err := s.repo.GetByID(ctx, a.RunID)
	if err != nil || run == nil {
		return blog.GenerateRequest{}
	}
	agent, err := s.runAgent(ctx, run)
	if err != nil {
		return blog.GenerateRequest{}
	}
	provider, prose, structured := runModels(agent, model.GenerateBlogRequest{})
	return blog.GenerateRequest{AgentProvider: provider, AgentProseModel: prose, AgentStructuredModel: structured}
}

// runModels is the provider a run calls and the agent's models it may use. A
// provider named on the run beats the agent's; one that differs drops the
// agent's models, which belong to the agent's provider. A model named on the
// run still beats both; see blog.GenerateRequest for the full order.
func runModels(agent *model.Agent, req model.GenerateBlogRequest) (provider, prose, structured string) {
	provider = agentProvider(agent)
	prose, structured = agentModels(agent)
	if p := llm.NormalizeProvider(req.Provider); p != "" && p != provider {
		return p, "", ""
	}
	return provider, prose, structured
}

// agentProvider is the LLM provider set on the agent, or "" for the server's.
func agentProvider(agent *model.Agent) string {
	if agent == nil || agent.ModelProvider == nil {
		return ""
	}
	return llm.NormalizeProvider(*agent.ModelProvider)
}

func (s *blogService) EnsureArticleWriter(ctx context.Context, orgID uuid.UUID) (*model.Agent, error) {
	return s.ensureWriter(ctx, orgID, model.BuiltinArticleWriter)
}

// ensureWriter resolves the org's agent for a blog writer builtin, seeding it
// when missing. Writers other than the Article Writer are seeded from their
// registered module, so this package needs no knowledge of them.
func (s *blogService) ensureWriter(ctx context.Context, orgID uuid.UUID, builtin string) (*model.Agent, error) {
	existing, err := s.agentRepo.FindBuiltin(ctx, orgID, builtin)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return existing, nil
	}
	if builtin != model.BuiltinArticleWriter {
		m, ok := agentmodule.Lookup(builtin)
		if !ok || m.Seed == nil {
			return nil, fmt.Errorf("blog_svc: writer %q is not registered", builtin)
		}
		agent := m.Seed(orgID)
		if err := s.agentRepo.Create(ctx, agent); err != nil {
			return nil, fmt.Errorf("blog_svc: seed %s: %w", builtin, err)
		}
		return agent, nil
	}

	agent := articleWriterSeed(orgID)
	if err := s.agentRepo.Create(ctx, agent); err != nil {
		return nil, fmt.Errorf("blog_svc: seed article writer: %w", err)
	}
	s.logger.Info("blog: seeded built-in Article Writer agent",
		zap.String("org_id", orgID.String()), zap.String("agent_id", agent.ID.String()))
	return agent, nil
}

// writerAgent is the agent a run is written by: the one the request names, or
// the org's original agent for the writer builtin.
//
// A named agent must belong to the org and be the same kind of writer — a
// clone of the Article Writer carries the article_writer builtin — so a run
// cannot be filed under, or take its settings from, some unrelated agent.
func (s *blogService) writerAgent(ctx context.Context, orgID uuid.UUID, builtin string, agentID *uuid.UUID) (*model.Agent, error) {
	if agentID == nil || *agentID == uuid.Nil {
		return s.ensureWriter(ctx, orgID, builtin)
	}
	a, err := s.agentRepo.FindByID(ctx, *agentID)
	if err != nil {
		return nil, err
	}
	if a == nil || a.OrgID != orgID {
		return nil, fmt.Errorf("blog_svc: writer agent %s was not found in this organization", agentID)
	}
	if b, _ := a.Metadata[model.MetadataKeyBuiltin].(string); b != builtin {
		return nil, fmt.Errorf("blog_svc: agent %q is not a %s", a.Name, model.BlogWriters[builtin])
	}
	return a, nil
}

// runAgent is the agent an existing run belongs to, for a retry: the agent it
// was filed under while that agent exists, else the writer's original.
func (s *blogService) runAgent(ctx context.Context, run *model.BlogRun) (*model.Agent, error) {
	builtin := model.BlogWriterBuiltin(run.Options.Writer)
	if run.AgentID != nil {
		if a, err := s.agentRepo.FindByID(ctx, *run.AgentID); err == nil && a != nil && a.OrgID == run.OrgID {
			if b, _ := a.Metadata[model.MetadataKeyBuiltin].(string); b == builtin {
				return a, nil
			}
		}
	}
	return s.ensureWriter(ctx, run.OrgID, builtin)
}

// ErrBlogDestination marks a launch that names a website this org cannot
// file to: no such opsapi integration, or one missing its key, namespace or
// URL. The handler answers it with 400, since the caller can fix it.
var ErrBlogDestination = errors.New("blog_svc: destination")

// destinationName is the website a run files to: the one recorded on the run
// at launch, else — for runs from before that was recorded — its agent's.
// Empty is the ring's CMS.
func (s *blogService) destinationName(ctx context.Context, run *model.BlogRun) (string, error) {
	if name := strings.TrimSpace(run.Options.Destination); name != "" {
		return name, nil
	}
	if run.AgentID == nil {
		return "", nil
	}
	agent, err := s.agentRepo.FindByID(ctx, *run.AgentID)
	if err != nil || agent == nil {
		return "", err
	}
	return model.WriterSettingsOf(agent).Destination, nil
}

// postSettings is how a run's posts are filed on its website — byline,
// categories, tags, images — read from its writer agent when it is filed, so
// fixing a writer's category or byline applies to a run waiting for Publish.
// A run with no agent files as before.
func (s *blogService) postSettings(ctx context.Context, run *model.BlogRun) (model.PostSettings, error) {
	if run.AgentID == nil {
		return model.PostSettings{}, nil
	}
	agent, err := s.agentRepo.FindByID(ctx, *run.AgentID)
	if err != nil {
		return model.PostSettings{}, fmt.Errorf("blog_svc: read the run's writer: %w", err)
	}
	if agent == nil || agent.OrgID != run.OrgID {
		return model.PostSettings{}, nil
	}
	return model.WriterSettingsOf(agent).Post, nil
}

// destination is the CMS a run's articles are filed in: its named opsapi
// integration when it has one, else nil for the ring's CMS.
//
// A named destination that cannot be resolved is an error rather than a quiet
// fall-back to the ring's CMS: filing a Workstation article on some other site
// is worse than not filing it.
func (s *blogService) destination(ctx context.Context, run *model.BlogRun) (CMSDestination, error) {
	name, err := s.destinationName(ctx, run)
	if err != nil || name == "" {
		return nil, err
	}
	return s.resolveDestination(ctx, run.OrgID, name)
}

// resolveDestination builds the CMS client for the org's opsapi website
// called name, or saved for namespace name (see findDestination). The key is
// read here, server-side, and never leaves.
//
// The ring's own CMS namespace needs no saved website: it resolves to nil,
// the ring's CMS and its configured key, as a run with no destination does.
func (s *blogService) resolveDestination(ctx context.Context, orgID uuid.UUID, name string) (CMSDestination, error) {
	var list []model.Integration
	if s.integrations != nil {
		var err error
		if list, err = s.integrations.ListByOrg(ctx, orgID); err != nil {
			return nil, fmt.Errorf("blog_svc: list integrations: %w", err)
		}
	}
	dest, err := findDestination(list, name, s.opsapiBaseURL)
	if errors.Is(err, errNoDestination) && s.isRingNamespace(name) {
		return nil, nil
	}
	return dest, err
}

// isRingNamespace reports whether name is the namespace the ring's own CMS
// files to — a website that exists without being saved by the org.
func (s *blogService) isRingNamespace(name string) bool {
	ns := s.CMSNamespace()
	return ns != "" && strings.EqualFold(strings.TrimSpace(name), ns)
}

// errNoDestination is findDestination finding nothing by that name or
// namespace, as opposed to finding a website it cannot use.
var errNoDestination = errors.New("blog_svc: no such website")

// findDestination picks the opsapi website a run names: the integration
// called name (case-insensitively), else the one saved for namespace name —
// on ringBaseURL when the namespace is saved on several OpsAPIs.
func findDestination(list []model.Integration, name, ringBaseURL string) (CMSDestination, error) {
	name = strings.TrimSpace(name)
	for _, in := range list {
		if strings.EqualFold(strings.TrimSpace(in.Name), name) {
			return opsapiDestination(in)
		}
	}
	var matches []model.Integration
	for _, in := range list {
		if in.Provider != model.ProviderOpsAPI {
			continue
		}
		ns, _ := in.Config["namespace_slug"].(string)
		if !strings.EqualFold(strings.TrimSpace(ns), name) {
			continue
		}
		if ringBaseURL != "" && sameWebsite(in, name, ringBaseURL) {
			return opsapiDestination(in)
		}
		matches = append(matches, in)
	}
	switch len(matches) {
	case 0:
		return nil, fmt.Errorf("%w: articles file to %q, but this organization has no website of that name or namespace — connect the namespace with its OpsAPI API key", errNoDestination, name)
	case 1:
		return opsapiDestination(matches[0])
	}
	return nil, fmt.Errorf("blog_svc: namespace %q is saved on %d OpsAPIs — pick the website by name", name, len(matches))
}

// hasDestination reports whether the run files to a website of its own.
func (s *blogService) hasDestination(ctx context.Context, run *model.BlogRun) bool {
	name, err := s.destinationName(ctx, run)
	return err == nil && name != ""
}

// initialSteps is the trace a run starts with. Steps are pre-seeded as pending
// so the UI can render the whole pipeline up front and light each one up as it
// happens, rather than growing a list from nothing.
// The agent on each step is seeded here rather than only stamped when the step
// runs, so the trace shows who will do what before anything has started.
//
// discovering adds the topic-discovery step, which only exists on runs that
// were not given a subject. Seeding it conditionally keeps a normal run's trace
// free of a step it will never reach.
func initialSteps(discovering bool) []model.BlogStep {
	writer, researcher := model.AgentNameArticleWriter, model.AgentNameResearcher
	steps := []model.BlogStep{
		{Key: model.BlogStepQueued, Label: "Queued", Status: model.StepStatusDone},
	}
	if discovering {
		steps = append(steps, model.BlogStep{
			Key:    model.BlogStepDiscovering,
			Label:  "Finding what is trending",
			Agent:  researcher,
			Status: model.StepStatusPending,
		})
	}
	return append(steps, writeSteps(writer, researcher)...)
}

// writeSteps is the per-article pipeline, shared by every run.
func writeSteps(writer, researcher string) []model.BlogStep {
	return []model.BlogStep{
		{Key: model.BlogStepResearching, Label: "Researching sources", Agent: researcher, Status: model.StepStatusPending},
		{Key: model.BlogStepOutlining, Label: "Choosing a title and outline", Agent: writer, Status: model.StepStatusPending},
		{Key: model.BlogStepGenerating, Label: "Writing articles", Agent: writer, Status: model.StepStatusPending},
		{Key: model.BlogStepReviewing, Label: "Reviewing the draft", Agent: writer, Status: model.StepStatusPending},
		{Key: model.BlogStepRevising, Label: "Revising", Agent: writer, Status: model.StepStatusPending},
		{Key: model.BlogStepExpanding, Label: "Expanding to full length", Agent: writer, Status: model.StepStatusPending},
		{Key: model.BlogStepIllustrating, Label: "Illustrating the article", Agent: writer, Status: model.StepStatusPending},
		{Key: model.BlogStepConverting, Label: "Converting to HTML", Agent: writer, Status: model.StepStatusPending},
		{Key: model.BlogStepGenerated, Label: "Articles ready", Agent: writer, Status: model.StepStatusPending},
	}
}

// insightsSteps are appended when a run is sent to Insights.
func insightsSteps() []model.BlogStep {
	return []model.BlogStep{
		{Key: model.BlogStepInsightsSending, Label: "Filing in JobShout.com Insights", Status: model.StepStatusPending},
		{Key: model.BlogStepInsightsSent, Label: "Filed for editor review", Status: model.StepStatusPending},
	}
}

// publishSteps are appended when a publish is requested, so a run that is only
// ever generated does not show phases it will never reach.
func publishSteps() []model.BlogStep {
	return []model.BlogStep{
		{Key: model.BlogStepPublishing, Label: "Posting drafts to the CMS", Status: model.StepStatusPending},
		{Key: model.BlogStepPublished, Label: "Drafts created", Status: model.StepStatusPending},
	}
}

// stepTracker owns a run's trace and persists it on every transition. Advancing
// to a step closes the previous one, which keeps "exactly one running step" true
// — the agent board's LATERAL lookup relies on that.
type stepTracker struct {
	runID uuid.UUID
	// attempt is the run attempt this trace belongs to; writes to any other
	// attempt are dropped by the repository.
	attempt int
	steps   []model.BlogStep
	repo    repository.BlogRepository
	logger  *zap.Logger
	// writer is the agent the run belongs to. The pipeline attributes its
	// writing steps to the Article Writer by name; a run of another writer
	// shows that writer instead. Empty keeps the pipeline's name.
	writer string
}

// newTracker is a stepTracker for run, attributed to the run's writer.
func (s *blogService) newTracker(run *model.BlogRun) *stepTracker {
	return &stepTracker{runID: run.ID, attempt: run.Attempt, steps: run.Steps, repo: s.repo, logger: s.logger, writer: runWriterName(run)}
}

// runWriterName is the display name of the agent a run belongs to.
func runWriterName(run *model.BlogRun) string {
	if run == nil {
		return model.AgentNameArticleWriter
	}
	if name, ok := model.BlogWriters[model.BlogWriterBuiltin(run.Options.Writer)]; ok {
		return name
	}
	return model.AgentNameArticleWriter
}

// attributeSteps renames the Article Writer on seeded steps to writer.
func attributeSteps(steps []model.BlogStep, writer string) []model.BlogStep {
	if writer == "" || writer == model.AgentNameArticleWriter {
		return steps
	}
	for i := range steps {
		if steps[i].Agent == model.AgentNameArticleWriter {
			steps[i].Agent = writer
		}
	}
	return steps
}

func (t *stepTracker) advance(key, label, agent string) {
	if agent == model.AgentNameArticleWriter && t.writer != "" {
		agent = t.writer
	}
	now := time.Now()
	for i := range t.steps {
		if t.steps[i].Status == model.StepStatusRunning {
			t.steps[i].Status = model.StepStatusDone
			t.steps[i].CompletedAt = &now
		}
	}
	found := false
	for i := range t.steps {
		if t.steps[i].Key == key {
			t.steps[i].Status = model.StepStatusRunning
			if agent != "" {
				t.steps[i].Agent = agent
			}
			// A step can be re-entered: "generating" fires once per topic,
			// relabelling itself each time. Keep the original start so the
			// duration covers the whole phase rather than the last topic, and
			// clear the completion the loop above just stamped — otherwise the
			// step reads as finished-in-0ms while it is still running.
			if t.steps[i].StartedAt == nil {
				t.steps[i].StartedAt = &now
			}
			t.steps[i].CompletedAt = nil
			if label != "" {
				t.steps[i].Label = label
			}
			found = true
			break
		}
	}
	if !found {
		t.steps = append(t.steps, model.BlogStep{
			Key: key, Label: label, Agent: agent, Status: model.StepStatusRunning, StartedAt: &now,
		})
	}
	t.persist()
}

// finish closes the currently running step as done, and marks anything that
// never started as skipped.
//
// The skip pass matters because the trace is pre-seeded with the whole
// pipeline: a run where the reviewer found nothing to fix never enters the
// revising step, and leaving it pending on a completed run makes finished work
// look stalled.
func (t *stepTracker) finish() {
	now := time.Now()
	for i := range t.steps {
		switch t.steps[i].Status {
		case model.StepStatusRunning:
			t.steps[i].Status = model.StepStatusDone
			t.steps[i].CompletedAt = &now
		case model.StepStatusPending:
			t.steps[i].Status = model.StepStatusSkipped
		}
	}
	t.persist()
}

// fail marks the running step failed and records why. Steps that never started
// stay pending, so the trace shows how far the run got.
func (t *stepTracker) fail(err error) {
	now := time.Now()
	msg := readableRunError(err)
	for i := range t.steps {
		if t.steps[i].Status == model.StepStatusRunning {
			t.steps[i].Status = model.StepStatusFailed
			t.steps[i].CompletedAt = &now
			t.steps[i].Error = &msg
		}
	}
	t.persist()
}

func (t *stepTracker) persist() {
	// Best-effort: losing a progress write must never abort the run itself.
	if err := t.repo.UpdateSteps(context.Background(), t.runID, t.attempt, t.steps); err != nil {
		t.logger.Warn("blog: failed to persist step trace", zap.Error(err))
	}
}

func (s *blogService) Generate(
	ctx context.Context,
	orgID uuid.UUID,
	triggeredBy *uuid.UUID,
	source string,
	req model.GenerateBlogRequest,
) (*model.BlogRun, error) {
	if s.runner == nil {
		return nil, fmt.Errorf("blog_svc: generator not configured")
	}

	// Normalize is idempotent, so calling it here costs nothing when the
	// handler already did — and guarantees the briefs are populated for callers
	// that build the request directly, like the scheduler.
	req.Normalize()
	agent, err := s.writerAgent(ctx, orgID, model.BlogWriterBuiltin(req.Writer), req.AgentID)
	if err != nil {
		return nil, err
	}
	// A website picked at launch is checked now, before an hour of writing,
	// so a typo or a half-configured integration is a 400 the caller can fix
	// rather than a finished run that cannot be filed. The agent's own
	// destination is left to Publish, as before.
	if req.Destination != "" {
		if _, err := s.resolveDestination(ctx, orgID, req.Destination); err != nil {
			return nil, fmt.Errorf("%w: %s", ErrBlogDestination, strings.TrimPrefix(err.Error(), "blog_svc: "))
		}
	}
	// The agent's own settings fill whatever the launch or schedule left
	// unset, then the request is normalized again so its briefs inherit them.
	req.ApplyWriterSettings(model.WriterSettingsOf(agent))
	req.Normalize()
	if err := req.Validate(); err != nil {
		return nil, fmt.Errorf("blog_svc: %w", err)
	}

	startedAt := time.Now()
	run := &model.BlogRun{
		ID:          uuid.New(),
		OrgID:       orgID,
		AgentID:     &agent.ID,
		TriggeredBy: triggeredBy,
		Source:      source,
		Status:      model.BlogRunStatusRunning,
		Briefs:      req.Briefs,
		Topics:      req.Topics,
		Options:     req.RunOptions(),
		Steps:       attributeSteps(initialSteps(req.Trending), agent.Name),
		Articles:    []model.BlogRunArticle{},
		StartedAt:   &startedAt,
	}
	if req.Model != "" {
		m := req.Model
		run.Model = &m
	}

	if err := s.repo.Create(ctx, run); err != nil {
		return nil, fmt.Errorf("blog_svc: persist run: %w", err)
	}

	// Run in the background. Generation is 10-30s per topic on a warm host and
	// the request budget is 120s, so a full batch cannot fit in the response
	// — the caller polls the run instead.
	if err := s.beginGeneration(run, agent, req); err != nil {
		s.failCreatedRun(run, errRunInterrupted)
		s.notifyBoard(req.TaskID, "Article run failed to start.", "")
		return nil, err
	}

	return run, nil
}

// recentTopicWindow is how far back a run looks to avoid repeating itself.
//
// Two weeks rather than a few days: a story stays on the front page for the
// better part of a week, and the failure this prevents — a daily schedule
// publishing the same article five times — is far more damaging than
// occasionally skipping a subject that deserved a second look.
const recentTopicWindow = 14 * 24 * time.Hour

// writerTopicWindow and writerTopicLimit bound what a writer agent's own run
// avoids on top of the org's fortnight: a year of its own subjects, so a
// website's daily writer does not cover the same thing twice on that site,
// capped so the list stays a small part of the discovery prompt.
const (
	writerTopicWindow = 365 * 24 * time.Hour
	writerTopicLimit  = 120
)

// discoverBriefs finds subjects for a run that was not given any.
func (s *blogService) discoverBriefs(
	ctx context.Context,
	run *model.BlogRun,
	req model.GenerateBlogRequest,
	tracker *stepTracker,
) ([]model.BlogBrief, error) {
	if s.research == nil {
		return nil, fmt.Errorf("blog_svc: topic discovery is not configured")
	}
	tracker.advance(model.BlogStepDiscovering, "Finding what is trending", model.AgentNameResearcher)

	// What this org has published recently is what discovery must not repeat.
	// A failure here degrades the run to "might repeat itself" rather than
	// stopping it — losing an article to a database hiccup is the worse trade.
	// Scoped to this run's reader. A developer deep dive and a plain-English
	// briefing on the same subject are two different articles, and an org
	// running both schedules wants both — an org-wide list would let whichever
	// schedule fired first lock the other out for a fortnight.
	avoid, err := s.repo.RecentTopics(ctx, run.OrgID, time.Now().Add(-recentTopicWindow), req.Audience)
	if err != nil {
		s.logger.Warn("blog_svc: could not load recent topics, discovery may repeat itself",
			zap.Error(err))
		avoid = nil
	}
	if run.AgentID != nil {
		own, err := s.repo.WriterTopics(ctx, run.OrgID, *run.AgentID, time.Now().Add(-writerTopicWindow), writerTopicLimit)
		if err != nil {
			s.logger.Warn("blog_svc: could not load the writer's past topics, it may repeat one from more than a fortnight ago",
				zap.Error(err))
		}
		avoid = mergeAvoid(avoid, own)
	}

	count := req.ResolvedTrendingCount(blog.HardMaxArticles)
	topics, err := s.research.Discover(llm.WithStage(ctx, "discovery"), run.OrgID, research.DiscoverRequest{
		Count:    count,
		Avoid:    avoid,
		Focus:    req.Focus,
		Audience: req.Audience,
		Industry: req.Industry,
		Model:    req.Model,
	}, func(_, detail string) {
		tracker.advance(model.BlogStepDiscovering, detail, model.AgentNameResearcher)
	})
	if err != nil {
		return nil, err
	}

	// Discovered briefs inherit the run's reader and sector. Without this the
	// discovery pass would choose topics for managers and the writing pass
	// would write them up for engineers.
	briefs := make([]model.BlogBrief, 0, len(topics))
	for _, t := range topics {
		briefs = append(briefs, model.BlogBrief{
			Topic:    t.Topic,
			Context:  t.Context,
			Audience: req.Audience,
			Industry: req.Industry,
		})
	}
	if len(briefs) == 0 {
		return nil, fmt.Errorf("blog_svc: discovery returned no topics")
	}
	// The pages a topic came from, and the run's focus areas, go to research
	// with it. Without them research starts from the topic's wording alone,
	// and wording drifts: an observability brief came back as an article on
	// efficient inference.
	for i, t := range topics {
		briefs[i].Seeds, briefs[i].Focus = t.Seeds, req.Focus
	}

	// Say so when a focused run had to settle. The articles still get written —
	// that is the requested behaviour — but "nothing you asked about was
	// trending tonight" is the kind of thing someone reading the run the next
	// morning needs to see, rather than wondering why the subject drifted.
	offTarget := 0
	for _, t := range topics {
		if !t.InFocus {
			offTarget++
		}
	}
	detail := fmt.Sprintf("Chose %d topic(s)", len(briefs))
	if len(req.Focus) > 0 && offTarget > 0 {
		detail = fmt.Sprintf(
			"Chose %d topic(s) — %d outside %s, which had nothing trending tonight",
			len(briefs), offTarget, strings.Join(req.Focus, ", "))
	}

	tracker.advance(model.BlogStepDiscovering, detail, model.AgentNameResearcher)
	s.logger.Info("blog: discovered topics for a trending run",
		zap.String("blog_run_id", run.ID.String()),
		zap.Int("count", len(briefs)), zap.Int("avoided", len(avoid)),
		zap.Strings("focus", req.Focus), zap.Int("off_target", offTarget),
		zap.String("audience", audience.Label(req.Audience)),
		zap.String("industry", req.Industry))

	return briefs, nil
}

// failRun records a terminal failure on a run. Shared by the discovery and
// generation paths so the two cannot record it differently.
func (s *blogService) failRun(
	run *model.BlogRun,
	tracker *stepTracker,
	cause error,
	log *zap.Logger,
	agent *model.Agent,
) (paused bool) {
	s.settleWhen(run, unsettled, func(current string) {
		// A pause was asked for and the writer is gone before it could take
		// it — a deploy, the reaper, the budget. The articles it wrote are
		// intact, so the run is what the person asked for: paused.
		if current == model.BlogRunStatusPausing && len(run.Briefs) > 0 && pausesInstead(cause) {
			paused = s.writePaused(run, tracker, log)
			if paused {
				return
			}
		}
		tracker.fail(cause)
		run.Steps = tracker.steps
		completedAt := time.Now()
		run.CompletedAt = &completedAt
		msg := readableRunError(cause)
		if errors.Is(cause, errRunCancelled) {
			run.Status = model.BlogRunStatusCancelled
		} else {
			run.Status = model.BlogRunStatusFailed
		}
		run.ErrorMessage = &msg
		if uerr := s.repo.Update(persistCtx(), run); uerr != nil {
			log.Error("blog_svc: failed to record failure", zap.Error(uerr))
		}
	})
	// Leave the agent active — 'failed' is a property of the run, and the
	// board reads the run, not the agent row.
	if agent != nil {
		s.setAgentStatus(persistCtx(), agent.ID, "active")
	}
	if paused {
		log.Info("blog: run paused as it stopped", zap.Error(cause))
		return true
	}
	if errors.Is(cause, errRunCancelled) || errors.Is(cause, errRunInterrupted) ||
		errors.Is(cause, errRunOrphaned) || errors.Is(cause, errRunTimedOut) {
		log.Info("blog: run interrupted", zap.Error(cause))
		return false
	}
	log.Error("blog: run failed", zap.Error(cause))
	return false
}

func (s *blogService) persistArticle(run *model.BlogRun, a blog.GeneratedArticle) error {
	id := uuid.New()
	refs := a.References
	if refs == nil {
		refs = []model.BlogReference{}
	}
	row := model.BlogArticle{
		ID: id, RunID: run.ID, OrgID: run.OrgID,
		Topic: a.Topic, Title: a.Title, Slug: a.Slug, Path: a.Path,
		References: refs,
		Markdown:   a.Markdown, HTML: a.HTML, WordCount: a.WordCount,
		Audience: a.Audience, Industry: a.Industry,
		CoverImageURL:    a.CoverImageURL,
		CoverImagePrompt: a.CoverImagePrompt,
		CoverImageMeta: model.CoverImageMeta{
			Provider: a.CoverImageProvider,
			Model:    a.CoverImageModel,
			Seed:     a.CoverImageSeed,
			Width:    a.CoverImageWidth,
			Height:   a.CoverImageHeight,
			Alt:      a.CoverImageAlt,
		},
		Blocks:           a.Blocks,
		UncheckedFigures: a.UncheckedFigures,
		SEO:              a.SEO,
	}
	// An article from an attempt that has been cancelled or retried must not
	// land on the run: the retry would inherit it, or write the topic twice.
	if owns, err := s.repo.TouchHeartbeat(persistCtx(), run.ID, run.Attempt); err == nil && !owns {
		return errRunSuperseded
	}
	if err := s.repo.CreateArticles(persistCtx(), []model.BlogArticle{row}); err != nil {
		return err
	}
	run.Articles = append(run.Articles, model.BlogRunArticle{
		ID: id, Topic: a.Topic, Title: a.Title, Slug: a.Slug, Path: a.Path,
		WordCount: a.WordCount, ReferenceCount: len(refs),
	})
	return s.repo.UpdateArticles(persistCtx(), run.ID, run.Attempt, run.Articles)
}

func (s *blogService) failCreatedRun(run *model.BlogRun, cause error) {
	tracker := s.newTracker(run)
	s.failRun(run, tracker, cause, s.logger, nil)
}

func (s *blogService) runGeneration(ctx context.Context, run *model.BlogRun, agent *model.Agent, req model.GenerateBlogRequest) {
	taskID := s.resolveLaunchTaskID(persistCtx(), req.TaskID, run.ID)

	// Label the run's LLM calls for Langfuse and the LLM benchmark: the blog
	// run is the session, so every drafting/planning call (and the research
	// nested inside) groups under it, linked to the board task it serves.
	trace := llmtrace.TraceInfo{
		TraceName: "go-blog-run",
		SessionID: run.ID.String(),
		AgentID:   agent.ID.String(),
		OrgID:     run.OrgID.String(),
	}
	if taskID != nil {
		trace.TaskID = taskID.String()
	}
	ctx = llmtrace.WithTrace(ctx, trace)
	// The provider set on the agent applies to the whole run — topic
	// discovery and research as well as writing — via the routed LLM client.
	ctx = llm.WithProvider(ctx, agentProvider(agent))
	log := s.logger.With(zap.String("blog_run_id", run.ID.String()))

	// The heartbeat doubles as the ownership check. When it reports the run is
	// no longer this attempt's — cancelled or retried from another replica,
	// where signalCancel cannot reach this goroutine — the work is abandoned.
	ctx, abandon := context.WithCancel(ctx)
	defer abandon()
	var superseded atomic.Bool
	stopHB := make(chan struct{})
	defer close(stopHB)
	go s.heartbeatLoop(run, stopHB, func() {
		superseded.Store(true)
		abandon()
	})

	tracker := s.newTracker(run)
	s.setAgentStatus(persistCtx(), agent.ID, "active")

	if ctx.Err() != nil {
		s.failRun(run, tracker, s.interruptCause(run.ID, ctx.Err()), log, agent)
		s.notifyBoard(taskID, "Article run was interrupted.", "")
		return
	}

	// A trending run has no subject yet — find one before anything else, and
	// record it on the run so what it chose is visible while it writes rather
	// than only once it finishes.
	// The run's provider and models, settled once: discovery and writing must
	// call the same provider, or a Claude model name reaches Ollama.
	provider, agentProse, agentStructured := runModels(agent, req)

	if req.Trending {
		dctx := ctx
		if provider != "" {
			dctx = llm.WithProvider(ctx, provider)
		}
		briefs, derr := s.discoverBriefs(dctx, run, req, tracker)
		if superseded.Load() {
			log.Info("blog: attempt superseded, abandoning it", zap.Int("attempt", run.Attempt))
			return
		}
		if derr != nil {
			s.failRun(run, tracker, s.interruptCause(run.ID, derr), log, agent)
			s.notifyBoard(taskID, "Article run failed while discovering a topic.", "")
			return
		}
		req.Briefs = briefs
		req.Normalize()
		run.Briefs, run.Topics = req.Briefs, req.Topics
		// Update does not write briefs — it is the terminal write — so the
		// discovered subject needs its own narrow one. Without it the run
		// finishes with an empty topic list, which leaves the page headerless
		// and makes Retry refuse the run for having nothing to retry.
		if uerr := s.repo.UpdateBriefs(persistCtx(), run.ID, run.Attempt, run.Briefs, run.Topics); uerr != nil {
			log.Warn("blog_svc: failed to record discovered topics", zap.Error(uerr))
		}
	}

	// Pause is cooperative: before each article starts, a pause that was
	// asked for (on any replica) is taken — the row moves to paused and this
	// attempt stops, keeping every article already stored. Progress after
	// that point is dropped so the paused trace stays as it was left.
	var paused atomic.Bool
	takePause := func() bool {
		if s.takePause(run, tracker, log) {
			paused.Store(true)
		}
		return paused.Load()
	}
	progress := func(key, label, agentName string) {
		if !paused.Load() {
			tracker.advance(key, label, agentName)
		}
	}

	// Interactive blocks are made on the run's website: when the writer adds
	// its own, or a brief asks for one (then it is built, or listed as not
	// built with why).
	ws := model.WriterSettingsOf(agent)
	var forms blog.FormsAuthor
	if ws.Blocks.Mode != model.BlocksOff || briefsWantBlocks(req.Briefs) {
		forms = s.runForms(ctx, run, log)
	}

	write := s.write
	if write == nil {
		write = s.runner.Generate
	}
	_, err := write(ctx, blog.GenerateRequest{
		OrgID:                run.OrgID,
		RunID:                &run.ID,
		Briefs:               req.Briefs,
		Model:                req.Model,
		MaxArticles:          req.MaxArticles,
		AgentProseModel:      agentProse,
		AgentStructuredModel: agentStructured,
		AgentProvider:        provider,
		OnArticle:            func(a blog.GeneratedArticle) error { return s.persistArticle(run, a) },
		Paused:               takePause,
		Forms:                forms,
		Blocks:               ws.Blocks,
		TrustedSources:       ws.Sources,
		CoverStyle:           ws.Post.CoverStyle,
	}, progress)

	if paused.Load() {
		log.Info("blog: run paused between articles",
			zap.Int("articles", len(run.Articles)), zap.Int("attempt", run.Attempt))
		s.setAgentStatus(persistCtx(), agent.ID, "active")
		return
	}

	// Nothing here belongs to this goroutine any more: the row is another
	// attempt's, or already cancelled. No terminal write, no board note.
	if superseded.Load() {
		log.Info("blog: attempt superseded, abandoning it", zap.Int("attempt", run.Attempt))
		return
	}

	if ctx.Err() != nil {
		cause := s.interruptCause(run.ID, ctx.Err())
		// Running out of budget after an article was stored is a partial
		// success, not a failure: failing it stranded finished articles on a
		// run nothing could publish. A cancel or shutdown still stops here.
		if !errors.Is(cause, errRunTimedOut) || len(run.Articles) == 0 {
			if !s.failRun(run, tracker, cause, log, agent) {
				s.notifyBoard(taskID, "Article run was interrupted.", "")
			}
			return
		}
		err = errors.Join(err, cause)
	}

	if len(run.Articles) == 0 {
		if err == nil {
			err = fmt.Errorf("blog: no articles produced")
		}
		s.failRun(run, tracker, err, log, agent)
		s.notifyBoard(taskID, "Article run failed: "+err.Error(), "")
		return
	}

	if !s.finishSuccessfulRun(run, tracker, err, log, agent) {
		return
	}
	title := run.ID.String()
	if len(run.Articles) > 0 && run.Articles[0].Title != "" {
		title = run.Articles[0].Title
	}
	s.notifyBoard(taskID, "Article ready: "+title+"\n\nOpen /articles/"+run.ID.String(), "done")

	// Filing happens after the run is recorded as completed, never instead of
	// it. A CMS that is down or misconfigured must not turn articles that were
	// written, stored and are readable in the UI into a failed run — the work
	// survives and someone can press the button later.
	//
	if ferr := s.fileCompletedRun(run, req, log); ferr != nil {
		s.notifyBoard(taskID, ferr.Error(), "")
	}
}

// fileCompletedRun sends a completed run's articles to the destinations it
// should reach without anyone pressing a button. Every configured destination
// gets them, each independently: one being down does not stop the other.
//
// The CMS gets them when the run asked (auto_publish) or the ring files every
// run (BLOG_AUTO_FILE_CMS). Insights only ever on the run's own auto_publish:
// the ring setting is about the CMS, and must not start filling the Insights
// review queue on rings that never asked for it.
//
// What could not be filed is recorded on the run, which stays completed, and
// returned for the caller to put on the board: nobody is watching an automatic
// publish, so a log line alone leaves a missing post as the only sign.
func (s *blogService) fileCompletedRun(run *model.BlogRun, req model.GenerateBlogRequest, log *zap.Logger) error {
	var failed error
	// A writer with a website of its own files there, and only there.
	ownSite := s.hasDestination(persistCtx(), run)
	if (req.AutoPublish || s.autoFileCMS) && (ownSite || s.CanPublish()) {
		if _, perr := s.Publish(persistCtx(), run.OrgID, run.ID); perr != nil {
			log.Warn("blog: automatic filing to the CMS failed, the articles are still here",
				zap.Error(perr))
			failed = errors.Join(failed, fmt.Errorf(notPublishedPrefix+"%w", perr))
			s.schedulePublishRetry(run, 0, log)
		} else {
			log.Info("blog: filed articles in the CMS as drafts automatically",
				zap.Int("articles", len(run.Articles)))
		}
	}
	if !req.AutoPublish {
		s.recordFilingFailure(run.ID, failed, log)
		return failed
	}
	// Other writers reach jobshout.com only when someone publishes live, so
	// their drafts are not filed for review here.
	if s.CanPublishInsights() && req.Writer == "" && !ownSite {
		if _, perr := s.PublishInsights(persistCtx(), run.OrgID, run.ID); perr != nil {
			log.Warn("blog: automatic filing to Insights failed, the articles are still here",
				zap.Error(perr))
			failed = errors.Join(failed, fmt.Errorf(notInsightsPrefix+"%w", perr))
		} else {
			log.Info("blog: filed articles for review in Insights automatically",
				zap.Int("articles", len(run.Articles)))
		}
	}
	if !ownSite && !s.CanPublish() && !s.CanPublishInsights() {
		log.Warn("blog: auto-publish was requested but no destination is configured")
		failed = errors.Join(failed, errors.New("Not published: no website is configured for this writer"))
	}
	s.recordFilingFailure(run.ID, failed, log)
	return failed
}

// recordFilingFailure writes why a completed run was not filed onto the run.
// Written last, after every destination was tried: Publish can fail before it
// records anything (a website that no longer resolves), and filing in Insights
// clears the message a CMS failure left.
func (s *blogService) recordFilingFailure(runID uuid.UUID, failed error, log *zap.Logger) {
	if failed == nil {
		return
	}
	run, err := s.repo.GetByID(persistCtx(), runID)
	if err == nil && run != nil {
		msg := failed.Error()
		run.ErrorMessage = &msg
		err = s.repo.Update(persistCtx(), run)
	}
	if err != nil {
		log.Error("blog_svc: failed to record that the run was not filed", zap.Error(err))
	}
}

func (s *blogService) finishSuccessfulRun(
	run *model.BlogRun,
	tracker *stepTracker,
	partialErr error,
	log *zap.Logger,
	agent *model.Agent,
) bool {
	wrote := false
	s.settle(run, func() {
		tracker.finish()
		run.Steps = tracker.steps
		completedAt := time.Now()
		run.CompletedAt = &completedAt
		run.Status = model.BlogRunStatusCompleted
		if partialErr != nil {
			msg := partialErr.Error()
			run.ErrorMessage = &msg
		}
		if uerr := s.repo.Update(persistCtx(), run); uerr != nil {
			log.Error("blog_svc: failed to persist success", zap.Error(uerr))
			return
		}
		wrote = true
	})
	if !wrote {
		return false
	}
	if agent != nil {
		s.setAgentStatus(persistCtx(), agent.ID, "active")
	}
	log.Info("blog: generation complete", zap.Int("articles", len(run.Articles)))
	return true
}

func (s *blogService) resolveLaunchTaskID(ctx context.Context, known *uuid.UUID, runID uuid.UUID) *uuid.UUID {
	if known != nil {
		return known
	}
	if s == nil || s.tasks == nil || runID == uuid.Nil {
		return nil
	}
	t, err := s.tasks.FindByLaunchRunID(ctx, runID)
	if err != nil || t == nil {
		return nil
	}
	return &t.ID
}

func (s *blogService) notifyBoard(taskID *uuid.UUID, note, status string) {
	if s == nil || s.tasks == nil || taskID == nil {
		return
	}
	ctx := persistCtx()
	if strings.TrimSpace(note) != "" {
		n := note
		if task, err := s.tasks.GetByID(ctx, *taskID); err == nil && task != nil && task.Description != nil && strings.TrimSpace(*task.Description) != "" {
			n = strings.TrimSpace(*task.Description) + "\n\n" + note
		}
		if _, err := s.tasks.Update(ctx, *taskID, model.UpdateTaskRequest{Description: &n}); err != nil {
			s.logger.Warn("blog: board note not saved", zap.String("task_id", taskID.String()), zap.Error(err))
		}
	}
	if status != "" {
		// If this is lost (an error, a restart), the board sync sweep moves
		// the card from the run's job; logged so a failure is visible.
		if err := s.tasks.Transition(ctx, *taskID, status, nil); err != nil {
			s.logger.Warn("blog: board task not moved", zap.String("task_id", taskID.String()), zap.String("to", status), zap.Error(err))
		}
	}
}

func (s *blogService) interruptCause(runID uuid.UUID, err error) error {
	if reason := s.consumeReason(runID); reason != nil {
		return reason
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errRunTimedOut
	}
	if errors.Is(err, context.Canceled) {
		return errRunCancelled
	}
	return err
}

func (s *blogService) Publish(ctx context.Context, orgID uuid.UUID, runID uuid.UUID) (*model.BlogRun, error) {
	if s.runner == nil {
		return nil, fmt.Errorf("blog_svc: generator not configured")
	}
	run, err := s.repo.GetByID(ctx, runID)
	if err != nil {
		return nil, err
	}
	if run.OrgID != orgID {
		return nil, fmt.Errorf("blog_svc: run does not belong to this organization")
	}
	// The writer's own website when it names one, else the ring's CMS.
	dest, err := s.destination(ctx, run)
	if err != nil {
		return nil, err
	}
	if dest == nil && !s.CanPublish() {
		return nil, fmt.Errorf("blog_svc: publishing is not configured (OPSAPI_BASE_URL, OPSAPI_API_KEY and OPSAPI_NAMESPACE must all be set, or pick a website for the run)")
	}
	namespace := s.runner.CMSNamespace()
	if dest != nil {
		namespace = dest.Namespace()
	}
	if run.Status != model.BlogRunStatusCompleted {
		return nil, fmt.Errorf("blog_svc: only a completed run can be published (status is %q)", run.Status)
	}
	if run.PublishedAt != nil {
		return nil, fmt.Errorf("blog_svc: run has already been published")
	}

	stored, err := s.repo.ListArticlesByRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	if len(stored) == 0 {
		return nil, fmt.Errorf("blog_svc: run has no articles to publish")
	}

	// articleIDs maps slug back to the stored row, so the publish result — which
	// travels through the blog package and knows nothing of our IDs — can be
	// written back to the right articles. Slugs are de-duplicated within a run
	// at generation time, so they are unique here.
	//
	// Articles that already carry a post UUID are skipped. Publishing is not
	// atomic — a batch can fail on its fourth article with three drafts already
	// in the CMS — and the run stays unpublished so the user can retry. Without
	// this filter that retry would post the first three a second time, and the
	// CMS has no way to know they are the same article.
	articleIDs := make(map[string]uuid.UUID, len(stored))
	articles := make([]blog.GeneratedArticle, 0, len(stored))
	alreadyPosted := 0
	for _, a := range stored {
		if a.PostUUID != nil && *a.PostUUID != "" {
			alreadyPosted++
			continue
		}
		articleIDs[a.Slug] = a.ID
		articles = append(articles, blog.GeneratedArticle{
			Topic: a.Topic, Slug: a.Slug, Path: a.Path,
			Markdown: a.Markdown, HTML: a.HTML, WordCount: a.WordCount,
			// Cover must travel with the article or Publish cannot fill
			// opsapi's featured_image_url and the CMS draft has no cover.
			CoverImageURL: a.CoverImageURL,
			// A cover backfilled at publish time is linked to this run.
			RunID:  &run.ID,
			Blocks: a.Blocks,
			SEO:    a.SEO,
		})
	}

	// Everything already reached the CMS on an earlier attempt and only the
	// run's own bookkeeping was left undone. Finish that rather than reporting
	// "nothing to publish", which would read as a failure.
	if len(articles) == 0 {
		s.logger.Info("blog_svc: all articles already posted, finalising run",
			zap.String("blog_run_id", run.ID.String()), zap.Int("articles", alreadyPosted))
		return s.finalizePublished(ctx, run, namespace, time.Now())
	}

	// A publish tried again replaces the steps of the try before it.
	run.Steps = slices.DeleteFunc(run.Steps, func(st model.BlogStep) bool {
		return st.Key == model.BlogStepPublishing || st.Key == model.BlogStepPublished
	})
	run.Steps = append(run.Steps, publishSteps()...)
	tracker := s.newTracker(run)

	post, err := s.postSettings(ctx, run)
	if err != nil {
		return nil, err
	}
	var result *blog.PublishResult
	if dest != nil {
		result, err = s.runner.PublishTo(ctx, orgID, dest, articles, post, tracker.advance)
	} else {
		result, err = s.runner.Publish(ctx, orgID, articles, post, tracker.advance)
	}
	if err != nil {
		// Drafts posted before the failure are recorded, so a retry skips
		// them instead of posting them twice.
		if result != nil {
			s.markPosted(persistCtx(), articleIDs, result.Posts)
		}
		tracker.fail(err)
		run.Steps = tracker.steps
		msg := err.Error()
		run.ErrorMessage = &msg
		if uerr := s.repo.Update(ctx, run); uerr != nil {
			s.logger.Error("blog_svc: failed to record publish failure", zap.Error(uerr))
		}
		return nil, err
	}

	tracker.finish()
	run.Steps = tracker.steps

	s.markPosted(ctx, articleIDs, result.Posts)

	return s.finalizePublished(ctx, run, result.Namespace, result.PublishedAt)
}

// markPosted records which stored articles now have a CMS draft.
func (s *blogService) markPosted(ctx context.Context, articleIDs map[string]uuid.UUID, posts []blog.PostedArticle) {
	posted := make([]model.BlogArticlePost, 0, len(posts))
	for _, p := range posts {
		id, ok := articleIDs[p.Slug]
		if !ok {
			// Only reachable if the runner invented a slug we never sent. The
			// draft exists either way, so log it rather than failing a publish
			// that already happened.
			s.logger.Warn("blog_svc: published post has no matching article",
				zap.String("slug", p.Slug), zap.String("post_uuid", p.PostUUID))
			continue
		}
		posted = append(posted, model.BlogArticlePost{
			ArticleID: id, PostUUID: p.PostUUID, Status: p.Status,
			CoverImageURL: p.CoverImageURL,
		})
	}
	if len(posted) == 0 {
		return
	}
	if err := s.repo.MarkArticlesPosted(ctx, posted); err != nil {
		// The drafts are in the CMS; losing our record of where is worth a loud
		// log but not an error that suggests the publish did not happen. It does
		// mean a later retry cannot tell these were already sent, so say so.
		s.logger.Error("blog_svc: failed to record posted articles — a retry would duplicate them",
			zap.Error(err))
	}
}

func (s *blogService) PublishInsights(ctx context.Context, orgID uuid.UUID, runID uuid.UUID) (*model.BlogRun, error) {
	if !s.CanPublishInsights() {
		return nil, fmt.Errorf("blog_svc: Insights is not configured (JOBSHOUT_COM_API_URL and JOBSHOUT_INTERNAL_TOKEN must be set)")
	}

	run, err := s.repo.GetByID(ctx, runID)
	if err != nil {
		return nil, err
	}
	if run.OrgID != orgID {
		return nil, fmt.Errorf("blog_svc: run does not belong to this organization")
	}
	if run.Status != model.BlogRunStatusCompleted {
		return nil, fmt.Errorf("blog_svc: only a completed run can be sent to Insights (status is %q)", run.Status)
	}
	if run.InsightsPublishedAt != nil {
		return nil, fmt.Errorf("blog_svc: run has already been sent to Insights")
	}

	stored, err := s.repo.ListArticlesByRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	if len(stored) == 0 {
		return nil, fmt.Errorf("blog_svc: run has no articles to send")
	}

	// Same retry rule as Publish: an article that already has an Insights item
	// is skipped, so a batch that failed part-way can be retried without
	// filing the earlier articles twice.
	articleIDs := make(map[string]uuid.UUID, len(stored))
	articles := make([]blog.GeneratedArticle, 0, len(stored))
	for _, a := range stored {
		if a.InsightsItemID != nil && *a.InsightsItemID != "" {
			continue
		}
		articleIDs[a.Slug] = a.ID
		articles = append(articles, blog.GeneratedArticle{
			Topic: a.Topic, Slug: a.Slug, Path: a.Path, Title: a.Title,
			Markdown: a.Markdown, HTML: a.HTML, WordCount: a.WordCount,
			CoverImageURL: a.CoverImageURL, Blocks: a.Blocks,
		})
	}
	if len(articles) == 0 {
		return s.finalizeInsights(ctx, run, time.Now())
	}

	run.Steps = append(run.Steps, insightsSteps()...)
	tracker := s.newTracker(run)

	result, perr := s.runner.PublishInsights(ctx, articles, tracker.advance)

	// Record what was filed before looking at the error: a batch that failed
	// on its third article still filed the first two.
	if result != nil {
		filed := make([]model.BlogArticleInsights, 0, len(result.Posts))
		for _, p := range result.Posts {
			id, ok := articleIDs[p.Slug]
			if !ok {
				s.logger.Warn("blog_svc: Insights item has no matching article",
					zap.String("slug", p.Slug), zap.String("item_id", p.ItemID))
				continue
			}
			filed = append(filed, model.BlogArticleInsights{
				ArticleID: id, ItemID: p.ItemID, Slug: p.ItemSlug, Status: p.Status,
			})
		}
		if err := s.repo.MarkArticlesInInsights(ctx, filed); err != nil {
			s.logger.Error("blog_svc: failed to record Insights items — a retry would duplicate them",
				zap.Error(err))
		}
	}

	if perr != nil {
		tracker.fail(perr)
		run.Steps = tracker.steps
		msg := perr.Error()
		run.ErrorMessage = &msg
		if uerr := s.repo.Update(ctx, run); uerr != nil {
			s.logger.Error("blog_svc: failed to record Insights failure", zap.Error(uerr))
		}
		return nil, perr
	}

	tracker.finish()
	run.Steps = tracker.steps
	return s.finalizeInsights(ctx, run, result.PublishedAt)
}

// finalizeInsights stamps a run as sent to Insights and persists it.
func (s *blogService) finalizeInsights(ctx context.Context, run *model.BlogRun, at time.Time) (*model.BlogRun, error) {
	run.InsightsPublishedAt = &at
	run.ErrorMessage = nil
	if err := s.repo.Update(ctx, run); err != nil {
		return nil, fmt.Errorf("blog_svc: persist Insights publish: %w", err)
	}
	return run, nil
}

// finalizePublished stamps a run as published and persists it. Shared by the
// normal path and the already-posted path so the two cannot drift.
func (s *blogService) finalizePublished(
	ctx context.Context, run *model.BlogRun, namespace string, at time.Time,
) (*model.BlogRun, error) {
	run.CMSNamespace = &namespace
	run.PublishedAt = &at
	run.ErrorMessage = nil
	if err := s.repo.Update(ctx, run); err != nil {
		return nil, fmt.Errorf("blog_svc: persist publish: %w", err)
	}
	return run, nil
}

// Delete removes a run. Drafts already sent to the CMS are deliberately left
// alone: they live in another system that has its own notion of ownership, and
// silently deleting someone's CMS content because they tidied up a list here
// would be a surprise. Forgetting the run is the local action.
func (s *blogService) Delete(ctx context.Context, orgID uuid.UUID, runID uuid.UUID) error {
	run, err := s.repo.GetByID(ctx, runID)
	if err != nil {
		return err
	}
	if run.OrgID != orgID {
		return fmt.Errorf("blog_svc: run does not belong to this organization")
	}
	if run.Status == model.BlogRunStatusRunning || run.Status == model.BlogRunStatusPausing {
		return fmt.Errorf("blog_svc: cannot delete a run while it is still writing")
	}
	return s.repo.Delete(ctx, runID)
}

// Retry restarts a failed run using the topics it was created with.
//
// It reuses the same run rather than creating a second one: a retry is another
// attempt at the same request, and spawning a new card per attempt would leave
// the failures behind as litter — which is what made deletion necessary in the
// first place.
//
// A trending run that failed before it chose a topic has no briefs to replay,
// so it discovers again, with the focus areas it was created with.
func (s *blogService) Retry(ctx context.Context, orgID uuid.UUID, runID uuid.UUID) (*model.BlogRun, error) {
	if s.runner == nil {
		return nil, fmt.Errorf("blog_svc: generator not configured")
	}

	run, err := s.repo.GetByID(ctx, runID)
	if err != nil {
		return nil, err
	}
	if run.OrgID != orgID {
		return nil, fmt.Errorf("blog_svc: run does not belong to this organization")
	}
	if run.Status != model.BlogRunStatusFailed && run.Status != model.BlogRunStatusCancelled {
		return nil, fmt.Errorf("blog_svc: only a failed or cancelled run can be retried (status is %q)", run.Status)
	}
	if len(run.Briefs) == 0 {
		if !run.Discovers() {
			return nil, fmt.Errorf("blog_svc: run has no topics to retry")
		}
		return s.retryDiscovery(ctx, run)
	}

	missing, summaries, err := s.missingBriefs(ctx, run)
	if err != nil {
		return nil, err
	}
	if len(missing) == 0 {
		return nil, fmt.Errorf("blog_svc: every topic already has an article")
	}

	agent, err := s.runAgent(ctx, run)
	if err != nil {
		return nil, err
	}

	if err := s.claimRetry(ctx, run); err != nil {
		return nil, err
	}
	startedAt := time.Now()
	run.Status = model.BlogRunStatusRunning
	run.AgentID = &agent.ID
	run.Steps = attributeSteps(initialSteps(false), runWriterName(run))
	run.Articles = summaries
	run.ErrorMessage = nil
	run.StartedAt = &startedAt
	run.CompletedAt = nil

	if err := s.repo.Update(ctx, run); err != nil {
		return nil, fmt.Errorf("blog_svc: reset run for retry: %w", err)
	}
	// Update does not write steps back to their reset state on its own path for
	// a fresh run, so stamp the trace explicitly before work starts.
	if err := s.repo.UpdateSteps(ctx, run.ID, run.Attempt, run.Steps); err != nil {
		return nil, fmt.Errorf("blog_svc: reset steps for retry: %w", err)
	}

	if err := s.restart(ctx, run, agent, replayRequest(run, missing)); err != nil {
		return nil, err
	}
	return run, nil
}

// missingBriefs is what is left of run to write: the briefs with no stored
// article, and summaries of the articles that are stored.
func (s *blogService) missingBriefs(ctx context.Context, run *model.BlogRun) ([]model.BlogBrief, []model.BlogRunArticle, error) {
	existing, err := s.repo.ListArticlesByRun(ctx, run.ID)
	if err != nil {
		return nil, nil, err
	}
	have := make(map[string]struct{}, len(existing))
	summaries := make([]model.BlogRunArticle, 0, len(existing))
	for _, a := range existing {
		have[strings.ToLower(strings.TrimSpace(a.Topic))] = struct{}{}
		refs := len(a.References)
		summaries = append(summaries, model.BlogRunArticle{
			ID: a.ID, Topic: a.Topic, Title: a.Title, Slug: a.Slug, Path: a.Path,
			WordCount: a.WordCount, ReferenceCount: refs,
		})
	}
	missing := make([]model.BlogBrief, 0, len(run.Briefs))
	for _, b := range run.Briefs {
		if _, ok := have[strings.ToLower(strings.TrimSpace(b.Topic))]; ok {
			continue
		}
		missing = append(missing, b)
	}
	return missing, summaries, nil
}

// replayRequest is the request that writes briefs for run as it was asked
// for. Retry and Resume both use it.
//
// It replays the briefs, not just the topics: the context is half the
// instruction, and a retry that dropped it would write a different article
// than the one that was asked for.
func replayRequest(run *model.BlogRun, briefs []model.BlogBrief) model.GenerateBlogRequest {
	req := model.GenerateBlogRequest{
		Briefs:      briefs,
		MaxArticles: run.Options.MaxArticles,
		AutoPublish: run.Options.AutoPublish,
		// The reader is replayed with the briefs. Each brief already carries
		// its own, so this only matters for runs stored before briefs did — but
		// a retry that quietly rewrote a business briefing as a developer
		// article would be a nasty way to find that out.
		Audience: run.Options.Audience,
		Industry: run.Options.Industry,
		Writer:   run.Options.Writer,
		Style:    run.Options.Style,
		Rules:    run.Options.Rules,
		Provider: run.Options.Provider,
		// The same website, so the retried articles file where the rest did.
		Destination: run.Options.Destination,
		AgentID:     run.AgentID,
	}
	req.Normalize()
	if run.Model != nil {
		req.Model = *run.Model
	}
	return req
}

// retryDiscovery restarts a trending run that never got as far as choosing a
// topic. Nothing was written, so the run starts over from discovery.
func (s *blogService) retryDiscovery(ctx context.Context, run *model.BlogRun) (*model.BlogRun, error) {
	agent, err := s.runAgent(ctx, run)
	if err != nil {
		return nil, err
	}

	if err := s.claimRetry(ctx, run); err != nil {
		return nil, err
	}
	startedAt := time.Now()
	run.Status = model.BlogRunStatusRunning
	run.AgentID = &agent.ID
	run.Steps = attributeSteps(initialSteps(true), runWriterName(run))
	run.Articles = []model.BlogRunArticle{}
	run.ErrorMessage = nil
	run.StartedAt = &startedAt
	run.CompletedAt = nil
	if err := s.repo.Update(ctx, run); err != nil {
		return nil, fmt.Errorf("blog_svc: reset run for retry: %w", err)
	}
	if err := s.repo.UpdateSteps(ctx, run.ID, run.Attempt, run.Steps); err != nil {
		return nil, fmt.Errorf("blog_svc: reset steps for retry: %w", err)
	}

	if err := s.restart(ctx, run, agent, discoveryRetryRequest(run)); err != nil {
		return nil, err
	}
	return run, nil
}

// claimRetry moves run to its next attempt. Only one caller wins: a second
// Retry of the same run — a double click, or the same request landing on the
// other replica — is refused rather than starting a second writer.
func (s *blogService) claimRetry(ctx context.Context, run *model.BlogRun) error {
	won, err := s.repo.BeginRetry(ctx, run.ID, run.Attempt)
	if err != nil {
		return fmt.Errorf("blog_svc: reset run for retry: %w", err)
	}
	if !won {
		return fmt.Errorf("blog_svc: run is already being retried")
	}
	run.Attempt++
	return nil
}

// discoveryRetryRequest rebuilds the request a trending run was created with.
//
// Runs from before options were recorded fall back to the defaults — one
// article on anything trending — which is better than refusing the retry.
func discoveryRetryRequest(run *model.BlogRun) model.GenerateBlogRequest {
	req := model.GenerateBlogRequest{
		Trending:      true,
		TrendingCount: run.Options.TrendingCount,
		Focus:         run.Options.Focus,
		MaxArticles:   run.Options.MaxArticles,
		AutoPublish:   run.Options.AutoPublish,
		Audience:      run.Options.Audience,
		Industry:      run.Options.Industry,
		Writer:        run.Options.Writer,
		Style:         run.Options.Style,
		Rules:         run.Options.Rules,
		Provider:      run.Options.Provider,
		Destination:   run.Options.Destination,
		AgentID:       run.AgentID,
	}
	req.Normalize()
	if run.Model != nil {
		req.Model = *run.Model
	}
	return req
}

// restart links the retried run back to its board card and starts generation.
func (s *blogService) restart(ctx context.Context, run *model.BlogRun, agent *model.Agent, req model.GenerateBlogRequest) error {
	if tid := s.resolveLaunchTaskID(ctx, nil, run.ID); tid != nil {
		req.TaskID = tid
		_ = s.tasks.Transition(ctx, *tid, "in_progress", nil)
	}
	if err := s.beginGeneration(run, agent, req); err != nil {
		s.failCreatedRun(run, errRunInterrupted)
		return err
	}
	return nil
}

// Cancel stops an in-flight run. The row is marked cancelled immediately so the
// UI stops polling; the generation goroutine is then aborted if this process
// is the one writing it. A run stuck at running after a deploy has no
// goroutine here — it is still marked cancelled, which is what unlocks Retry.
func (s *blogService) Cancel(ctx context.Context, orgID uuid.UUID, runID uuid.UUID) (*model.BlogRun, error) {
	run, err := s.repo.GetByID(ctx, runID)
	if err != nil {
		return nil, err
	}
	if run.OrgID != orgID {
		return nil, fmt.Errorf("blog_svc: run does not belong to this organization")
	}
	switch run.Status {
	case model.BlogRunStatusRunning, model.BlogRunStatusPending, model.BlogRunStatusPausing:
		s.signalCancel(runID, errRunCancelled)
		s.failCreatedRun(run, errRunCancelled)
		// The writer may have taken a pause between our read and the
		// cancel: the row is paused now, which settle will not overwrite.
		if cur, gerr := s.repo.GetByID(persistCtx(), runID); gerr == nil && cur != nil &&
			cur.Status == model.BlogRunStatusPaused {
			s.cancelPaused(cur)
		}
	case model.BlogRunStatusPaused:
		s.cancelPaused(run)
	default:
		return nil, fmt.Errorf("blog_svc: only a running run can be cancelled (status is %q)", run.Status)
	}

	updated, err := s.repo.GetByID(persistCtx(), runID)
	if err != nil {
		return run, nil
	}
	return updated, nil
}

// InterruptAll is the deploy path: refuse new generations, abort the ones this
// process is writing, and persist them as failed before the process exits.
func (s *blogService) InterruptAll(reason error) {
	if reason == nil {
		reason = errRunInterrupted
	}
	s.mu.Lock()
	s.stopping = true
	ids := make([]uuid.UUID, 0, len(s.active))
	for id, t := range s.active {
		t.reason = reason
		t.cancel()
		ids = append(ids, id)
	}
	s.mu.Unlock()

	for _, id := range ids {
		run, err := s.repo.GetByID(persistCtx(), id)
		if err != nil || run == nil {
			continue
		}
		if !inFlight(run.Status) {
			continue
		}
		s.failCreatedRun(run, reason)
	}
}

// heartbeatInterval is also how long an attempt cancelled or retried from
// another replica keeps working before it notices. A var so tests can shorten it.
var heartbeatInterval = 30 * time.Second

// heartbeatLoop keeps the run's heartbeat fresh, and calls lost once if the
// run stops being this attempt's.
func (s *blogService) heartbeatLoop(run *model.BlogRun, stop <-chan struct{}, lost func()) {
	if s.repo == nil {
		return
	}
	beat := func() bool {
		owns, err := s.repo.TouchHeartbeat(persistCtx(), run.ID, run.Attempt)
		if err != nil {
			// A database blip is not evidence the run was taken away.
			s.logger.Warn("blog: heartbeat failed", zap.String("blog_run_id", run.ID.String()), zap.Error(err))
			return true
		}
		return owns
	}
	if !beat() {
		lost()
		return
	}
	t := time.NewTicker(heartbeatInterval)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			if !beat() {
				lost()
				return
			}
		}
	}
}

func (s *blogService) isActive(id uuid.UUID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.active[id]
	return ok
}

// ReapOrphans fails running rows whose writer is gone, and retries a scheduled
// one once. Live goroutines in
// this process are skipped — their heartbeat may have just missed a tick.
func (s *blogService) ReapOrphans(ctx context.Context) (int, error) {
	if s.repo == nil {
		return 0, nil
	}
	olderThan := s.orphanTimeout
	if olderThan <= 0 {
		olderThan = 45 * time.Minute
	}
	stale, err := s.repo.ListStaleRunning(ctx, time.Now().Add(-olderThan))
	if err != nil {
		return 0, err
	}
	n := 0
	for _, run := range stale {
		if run == nil {
			continue
		}
		if !inFlight(run.Status) {
			continue
		}
		if s.isActive(run.ID) {
			continue
		}
		s.failCreatedRun(run, errRunOrphaned)
		n++
		s.retryOrphan(ctx, run)
	}
	return n, nil
}

// retryOrphan starts a scheduled run again after its server died: nobody is
// watching a schedule to press Retry, so the day's article was simply lost.
// Only the first attempt is retried, so a run that kills its server cannot do
// it over and over. Retry claims the attempt, so one replica wins.
func (s *blogService) retryOrphan(ctx context.Context, run *model.BlogRun) {
	if run.Source != blogSourceSchedule || run.Attempt > 1 || run.Status != model.BlogRunStatusFailed {
		return
	}
	log := s.logger.With(zap.String("blog_run_id", run.ID.String()))
	if _, err := s.Retry(ctx, run.OrgID, run.ID); err != nil {
		log.Warn("blog: could not retry an interrupted scheduled run", zap.Error(err))
		return
	}
	log.Info("blog: retrying an interrupted scheduled run")
}

// setAgentStatus is best-effort: a status write failing must not fail the run.
func (s *blogService) setAgentStatus(ctx context.Context, agentID uuid.UUID, status string) {
	if s.agentRepo == nil {
		return
	}
	if err := s.agentRepo.UpdateStatus(ctx, agentID, status); err != nil {
		s.logger.Warn("blog: failed to update agent status", zap.Error(err))
	}
}

func (s *blogService) GetByID(ctx context.Context, id uuid.UUID) (*model.BlogRun, error) {
	return s.repo.GetByID(ctx, id)
}

func (s *blogService) ListByOrg(ctx context.Context, orgID uuid.UUID, params model.PaginationParams) (*model.PaginatedResponse[model.BlogRun], error) {
	return s.ListByWriter(ctx, orgID, model.BuiltinArticleWriter, params)
}

// ListByWriter lists the runs of one writer. The Article Writer's list also
// holds runs stored before runs were attributed to an agent.
func (s *blogService) ListByWriter(ctx context.Context, orgID uuid.UUID, builtin string, params model.PaginationParams) (*model.PaginatedResponse[model.BlogRun], error) {
	if _, ok := model.BlogWriters[builtin]; !ok {
		return nil, fmt.Errorf("blog_svc: unknown writer %q", builtin)
	}
	agent, err := s.agentRepo.FindBuiltin(ctx, orgID, builtin)
	if err != nil {
		return nil, err
	}
	var agentID *uuid.UUID
	if agent != nil {
		agentID = &agent.ID
	} else if builtin != model.BuiltinArticleWriter {
		// No agent yet means no runs yet.
		params.Normalize()
		return &model.PaginatedResponse[model.BlogRun]{Data: []model.BlogRun{}, Page: params.Page, PerPage: params.PerPage}, nil
	}
	return s.repo.ListByAgent(ctx, orgID, agentID, builtin == model.BuiltinArticleWriter, params)
}

func (s *blogService) ListByAgentID(ctx context.Context, orgID, agentID uuid.UUID, params model.PaginationParams) (*model.PaginatedResponse[model.BlogRun], error) {
	a, err := s.agentRepo.FindByID(ctx, agentID)
	if err != nil {
		return nil, err
	}
	if a == nil || a.OrgID != orgID {
		return nil, fmt.Errorf("blog_svc: agent not found")
	}
	builtin, _ := a.Metadata[model.MetadataKeyBuiltin].(string)
	if _, ok := model.BlogWriters[builtin]; !ok {
		return nil, fmt.Errorf("blog_svc: agent %q is not a writer", a.Name)
	}
	// The original agent's list also holds runs stored before runs were
	// attributed; a clone's never does.
	original, err := s.agentRepo.FindBuiltin(ctx, orgID, builtin)
	if err != nil {
		return nil, err
	}
	legacy := builtin == model.BuiltinArticleWriter && original != nil && original.ID == a.ID
	return s.repo.ListByAgent(ctx, orgID, &a.ID, legacy, params)
}

func (s *blogService) ListDestinations(ctx context.Context, orgID uuid.UUID) ([]model.BlogDestination, error) {
	out := []model.BlogDestination{}
	if s.integrations == nil {
		return out, nil
	}
	list, err := s.integrations.ListByOrg(ctx, orgID)
	if err != nil {
		return nil, err
	}
	for _, in := range list {
		if in.Provider != model.ProviderOpsAPI {
			continue
		}
		ns, _ := in.Config["namespace_slug"].(string)
		_, derr := opsapiDestination(in)
		out = append(out, model.BlogDestination{
			Name: in.Name, BaseURL: in.BaseURL, Namespace: ns, Ready: derr == nil,
		})
	}
	return out, nil
}

func (s *blogService) WebsiteForms(ctx context.Context, orgID uuid.UUID, destination string) ([]model.WebsiteForm, error) {
	out := []model.WebsiteForm{}
	var dest CMSDestination
	if name := strings.TrimSpace(destination); name != "" {
		var err error
		if dest, err = s.resolveDestination(ctx, orgID, name); err != nil {
			return nil, fmt.Errorf("%w: %s", ErrBlogDestination, strings.TrimPrefix(err.Error(), "blog_svc: "))
		}
	}
	if dest == nil && s.runner.CanPublish() {
		dest = s.runner.RingCMS()
	}
	c, ok := dest.(*opsapi.Client)
	if !ok || c == nil {
		return out, nil // not an OpsAPI website: no forms to choose
	}
	forms, err := c.ListForms(ctx, url.Values{"status": {"published"}}, 100)
	if err != nil {
		return nil, err
	}
	// Templates only on an OpsAPI that has them; an older one is never asked.
	if caps, cerr := c.Capabilities(ctx); cerr == nil && caps.Has("template") {
		templates, terr := c.ListForms(ctx, url.Values{"template": {"1"}}, 100)
		if terr != nil {
			return nil, terr
		}
		forms = append(forms, templates...)
	}
	seen := map[string]bool{}
	for _, f := range forms {
		if f.UUID == "" || seen[f.UUID] {
			continue
		}
		seen[f.UUID] = true
		out = append(out, model.WebsiteForm{UUID: f.UUID, Title: f.Title, Kind: f.Kind, Status: f.Status, Template: f.Template})
	}
	return out, nil
}

func (s *blogService) CheckWebsite(ctx context.Context, orgID uuid.UUID, namespace, baseURL string) (*model.WebsiteCheck, error) {
	ns := strings.ToLower(strings.TrimSpace(namespace))
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if err := validateOpsAPI(&base, map[string]any{"namespace_slug": ns}, nil, false); err != nil {
		return nil, err
	}
	out := &model.WebsiteCheck{Namespace: ns, BaseURL: base}
	if s.integrations != nil {
		list, err := s.integrations.ListByOrg(ctx, orgID)
		if err != nil {
			return nil, err
		}
		for _, in := range list {
			if !sameWebsite(in, ns, base) {
				continue
			}
			id := in.ID
			_, derr := opsapiDestination(in)
			out.Exists, out.Name, out.IntegrationID, out.Ready = true, in.Name, &id, derr == nil
			return out, nil
		}
	}
	// The ring's own CMS namespace is already connected, with the ring's key.
	if s.isRingNamespace(ns) && normalBaseURL(base) == normalBaseURL(s.opsapiBaseURL) {
		out.Exists, out.Ready, out.Ring = true, true, true
	}
	return out, nil
}

func (s *blogService) ListArticles(ctx context.Context, runID uuid.UUID) ([]model.BlogArticle, error) {
	return s.repo.ListArticlesByRun(ctx, runID)
}

func (s *blogService) GetArticle(ctx context.Context, id uuid.UUID) (*model.BlogArticle, error) {
	return s.repo.GetArticle(ctx, id)
}

// featuredImageUpdater is implemented by the opsapi client. Declared here so
// a regenerated cover can update an existing CMS post without widening
// CMSPublisher (which only creates drafts).
type featuredImageUpdater interface {
	UpdateFeaturedImage(ctx context.Context, postUUID, imageURL string) (*opsapi.Post, error)
}

func (s *blogService) RegenerateCover(ctx context.Context, orgID, articleID uuid.UUID, syncCMS bool, choice blog.ImageChoice) (*model.BlogArticle, error) {
	if s.runner == nil {
		return nil, fmt.Errorf("blog_svc: generator not configured")
	}
	a, err := s.repo.GetArticle(ctx, articleID)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return nil, fmt.Errorf("blog_svc: article not found")
	}
	if a.OrgID != orgID {
		return nil, fmt.Errorf("blog_svc: article does not belong to this organization")
	}
	// Drawing takes a minute or more on the workstation GPU. A client or edge
	// that gives up first must not cancel the redraw and leave the CMS post
	// pointing at the old (often missing) image.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Minute)
	defer cancel()
	ctx = blog.WithImageChoice(ctx, choice)

	runID := a.RunID
	gen := &blog.GeneratedArticle{
		Topic:         a.Topic,
		Title:         a.Title,
		Slug:          a.Slug,
		Markdown:      a.Markdown,
		HTML:          a.HTML,
		Excerpt:       articleExcerpt(a),
		CoverImageURL: a.CoverImageURL,
		Audience:      a.Audience,
		Industry:      a.Industry,
		RunID:         &runID,
		Blocks:        a.Blocks,
	}
	if post, perr := s.articlePostSettings(ctx, a); perr != nil {
		return nil, fmt.Errorf("blog_svc: read the writer's cover style: %w", perr)
	} else {
		gen.CoverStyle = post.CoverStyle
	}
	if err := s.runner.RegenerateCover(ctx, orgID, gen); err != nil {
		return nil, err
	}

	meta := model.CoverImageMeta{
		Provider: gen.CoverImageProvider,
		Model:    gen.CoverImageModel,
		Seed:     gen.CoverImageSeed,
		Width:    gen.CoverImageWidth,
		Height:   gen.CoverImageHeight,
		Alt:      gen.CoverImageAlt,
	}
	if err := s.repo.UpdateArticleCover(ctx, a.ID, gen.CoverImageURL, gen.CoverImagePrompt, meta); err != nil {
		return nil, err
	}
	a.CoverImageURL = gen.CoverImageURL
	a.CoverImagePrompt = gen.CoverImagePrompt
	a.CoverImageMeta = meta

	if syncCMS && a.PostUUID != nil && *a.PostUUID != "" {
		abs := blog.PublicImageURL(s.runner.PublicBaseURL(), gen.CoverImageURL)
		if abs == "" {
			s.logger.Warn("blog_svc: regenerated cover has no public URL; CMS not updated",
				zap.String("article_id", a.ID.String()))
			return a, nil
		}
		cms, cerr := s.articleCMS(ctx, a)
		if cerr != nil {
			return a, fmt.Errorf("blog_svc: cover saved but CMS sync failed: %w", cerr)
		}
		updater, ok := cms.(featuredImageUpdater)
		if !ok || updater == nil {
			return a, fmt.Errorf("blog_svc: cover saved but the CMS client cannot update featured images")
		}
		// A writer whose images live on its website gets the new cover
		// copied there too, not pointed back at this ring.
		if post, perr := s.articlePostSettings(ctx, a); perr != nil {
			return a, fmt.Errorf("blog_svc: cover saved but CMS sync failed: %w", perr)
		} else if post.CMSImages {
			if _, abs, err = s.runner.HostImages(ctx, cms, a.Title, "", abs); err != nil {
				return a, fmt.Errorf("blog_svc: cover saved but copying it to the website failed: %w", err)
			}
		}
		if _, err := updater.UpdateFeaturedImage(ctx, *a.PostUUID, abs); err != nil {
			return a, fmt.Errorf("blog_svc: cover saved but CMS featured image update failed: %w", err)
		}
	}
	return a, nil
}

// briefsWantBlocks reports whether a brief asks for an interactive block or
// names one of the website's forms.
func briefsWantBlocks(briefs []model.BlogBrief) bool {
	for _, b := range briefs {
		if len(b.Blocks) > 0 || b.FormUUID != "" {
			return true
		}
	}
	return false
}

// runForms is the website a run's interactive blocks are made on: the one its posts
// are filed on, since a post can only embed its own workspace's forms. Nil,
// so the run writes without calculators, when that is not an OpsAPI website
// this ring can reach.
func (s *blogService) runForms(ctx context.Context, run *model.BlogRun, log *zap.Logger) blog.FormsAuthor {
	dest, err := s.destination(ctx, run)
	if err != nil {
		log.Warn("blog: writing without calculators, the run's website is unavailable", zap.Error(err))
		return nil
	}
	if dest == nil && s.runner.CanPublish() {
		dest = s.runner.RingCMS()
	}
	if c, ok := dest.(*opsapi.Client); ok && c != nil {
		return c
	}
	return nil
}

// articleCMS is the CMS an article was filed to: its run's website, or the ring's.
func (s *blogService) articleCMS(ctx context.Context, a *model.BlogArticle) (blog.CMSPublisher, error) {
	run, err := s.repo.GetByID(ctx, a.RunID)
	if err != nil {
		return nil, fmt.Errorf("looking up run: %w", err)
	}
	dest, err := s.destination(ctx, run)
	if err != nil {
		return nil, err
	}
	if dest != nil {
		return dest, nil
	}
	return s.runner.RingCMS(), nil
}

// articlePostSettings is how the article's run files on its website.
func (s *blogService) articlePostSettings(ctx context.Context, a *model.BlogArticle) (model.PostSettings, error) {
	run, err := s.repo.GetByID(ctx, a.RunID)
	if err != nil {
		return model.PostSettings{}, fmt.Errorf("looking up run: %w", err)
	}
	if run == nil {
		return model.PostSettings{}, nil
	}
	return s.postSettings(ctx, run)
}

// postImagesUpdater is implemented by the opsapi client: a redrawn article
// replaces its post's body and featured image.
type postImagesUpdater interface {
	UpdatePostImages(ctx context.Context, postUUID, contentHTML, imageURL string) (*opsapi.Post, error)
}

// redrawBudget bounds the drawing in one Redraw images: a plan call and up to
// four pictures. ERNIE-Image on the shared workstation takes about 5 minutes
// a picture, and one whose lettering reads back wrong is drawn twice; at 15
// minutes the budget ran out at the cover on int.
var redrawBudget = 60 * time.Minute

// RedrawImages redraws an article's cover and figures. choice, when set, draws the cover and the figures with that provider/model
// instead of the org's routing.
func (s *blogService) RedrawImages(ctx context.Context, orgID, articleID uuid.UUID, syncCMS bool, choice blog.ImageChoice) (out *model.BlogArticle, res blog.RedrawResult, err error) {
	if s.runner == nil {
		return nil, res, fmt.Errorf("blog_svc: generator not configured")
	}
	a, err := s.repo.GetArticle(ctx, articleID)
	if err != nil {
		return nil, res, err
	}
	if a == nil {
		return nil, res, fmt.Errorf("blog_svc: article not found")
	}
	if a.OrgID != orgID {
		return nil, res, fmt.Errorf("blog_svc: article does not belong to this organization")
	}
	// The client gives up long before the drawing is done (the edge closes a
	// request after about 100 s). Neither that nor the drawing budget may
	// leave the article half redrawn: the saves below use ctx, which has no
	// deadline, so what was drawn in time is kept.
	ctx = context.WithoutCancel(ctx)
	choice.Figures = true
	drawCtx, cancel := context.WithTimeout(blog.WithImageChoice(ctx, choice), redrawBudget)
	defer cancel()
	// Whatever happens is kept on the article: the page has usually stopped
	// waiting, and these notes say why a figure or the cover picture is missing.
	defer func() {
		rec := model.ImageRedraw{At: time.Now().UTC(), Notes: append([]string{}, res.Notes...), FiguresDrawn: res.Figures, CoverRedrawn: res.Cover}
		if err != nil {
			rec.Notes = append(rec.Notes, err.Error())
		}
		if werr := s.repo.UpdateArticleImageRedraw(ctx, articleID, rec); werr != nil {
			s.logger.Warn("blog_svc: record image redraw", zap.String("article_id", articleID.String()), zap.Error(werr))
		}
		if out != nil {
			out.ImageRedraw = &rec
		}
	}()

	runID := a.RunID
	gen := &blog.GeneratedArticle{
		Topic: a.Topic, Title: a.Title, Slug: a.Slug, Markdown: a.Markdown, HTML: a.HTML,
		Excerpt: articleExcerpt(a), CoverImageURL: a.CoverImageURL,
		Audience: a.Audience, Industry: a.Industry, RunID: &runID, Blocks: a.Blocks,
	}
	if post, perr := s.articlePostSettings(ctx, a); perr != nil {
		return nil, res, fmt.Errorf("blog_svc: read the writer's cover style: %w", perr)
	} else {
		gen.CoverStyle = post.CoverStyle
	}
	res, err = s.runner.RedrawImages(drawCtx, orgID, gen, s.redrawModels(ctx, a))
	if err != nil {
		return nil, res, err
	}
	if gen.Markdown != a.Markdown {
		if err := s.repo.UpdateArticleBody(ctx, a.ID, gen.Markdown, gen.HTML); err != nil {
			return nil, res, err
		}
		a.Markdown, a.HTML = gen.Markdown, gen.HTML
	}
	if res.Cover {
		meta := model.CoverImageMeta{
			Provider: gen.CoverImageProvider, Model: gen.CoverImageModel, Seed: gen.CoverImageSeed,
			Width: gen.CoverImageWidth, Height: gen.CoverImageHeight, Alt: gen.CoverImageAlt,
		}
		if err := s.repo.UpdateArticleCover(ctx, a.ID, gen.CoverImageURL, gen.CoverImagePrompt, meta); err != nil {
			return a, res, err
		}
		a.CoverImageURL, a.CoverImagePrompt, a.CoverImageMeta = gen.CoverImageURL, gen.CoverImagePrompt, meta
	}

	if !syncCMS || a.PostUUID == nil || *a.PostUUID == "" || (res.Figures == 0 && !res.Cover) {
		return a, res, nil
	}
	cms, err := s.articleCMS(ctx, a)
	if err != nil {
		return a, res, fmt.Errorf("blog_svc: images redrawn but CMS sync failed: %w", err)
	}
	updater, ok := cms.(postImagesUpdater)
	if !ok || updater == nil {
		return a, res, fmt.Errorf("blog_svc: images redrawn but the CMS client cannot update posts")
	}
	body, cover := a.HTML, blog.PublicImageURL(s.runner.PublicBaseURL(), a.CoverImageURL)
	post, err := s.articlePostSettings(ctx, a)
	if err != nil {
		return a, res, fmt.Errorf("blog_svc: images redrawn but CMS sync failed: %w", err)
	}
	if post.CMSImages {
		if body, cover, err = s.runner.HostImages(ctx, cms, a.Title, body, cover); err != nil {
			return a, res, fmt.Errorf("blog_svc: images redrawn but copying them to the website failed: %w", err)
		}
	}
	if _, err := updater.UpdatePostImages(ctx, *a.PostUUID, body, cover); err != nil {
		return a, res, fmt.Errorf("blog_svc: images redrawn but CMS post update failed: %w", err)
	}
	return a, res, nil
}

// articleExcerpt prefers the stored HTML excerpt path used at publish time.
func articleExcerpt(a *model.BlogArticle) string {
	if a == nil {
		return ""
	}
	// HTML excerpt derivation lives in the blog package; a short plain-text
	// fallback from markdown is enough to steer cover regeneration.
	if strings.TrimSpace(a.HTML) != "" {
		plain := stripHTMLTags(a.HTML)
		if plain != "" {
			return plain
		}
	}
	return firstProseLine(a.Markdown)
}

func firstProseLine(md string) string {
	for _, line := range strings.Split(md, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		return t
	}
	return ""
}

func stripHTMLTags(html string) string {
	// Local, dependency-free strip for cover-brief steering only.
	var b strings.Builder
	inTag := false
	for _, r := range html {
		switch {
		case r == '<':
			inTag = true
		case r == '>':
			inTag = false
		case !inTag:
			b.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// mergeAvoid appends extra to avoid, skipping any already listed (case
// ignored), so a subject in both lists is sent to discovery once.
func mergeAvoid(avoid, extra []string) []string {
	seen := make(map[string]bool, len(avoid)+len(extra))
	for _, a := range avoid {
		seen[strings.ToLower(strings.TrimSpace(a))] = true
	}
	for _, e := range extra {
		k := strings.ToLower(strings.TrimSpace(e))
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		avoid = append(avoid, e)
	}
	return avoid
}
