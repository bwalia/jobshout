package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	chimiddleware "github.com/go-chi/chi/v5/middleware"
	miniogo "github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/rs/cors"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/abtest"
	"github.com/jobshout/server/internal/agentcost"
	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/agentmodules"
	"github.com/jobshout/server/internal/agentschema"
	"github.com/jobshout/server/internal/apikey"
	"github.com/jobshout/server/internal/appleauth"
	"github.com/jobshout/server/internal/billing"
	"github.com/jobshout/server/internal/blog"
	"github.com/jobshout/server/internal/bridge"
	"github.com/jobshout/server/internal/chatagent"
	"github.com/jobshout/server/internal/chatsvc"
	"github.com/jobshout/server/internal/companyweb"
	"github.com/jobshout/server/internal/config"
	"github.com/jobshout/server/internal/costengine"
	"github.com/jobshout/server/internal/course"
	"github.com/jobshout/server/internal/creditcontroller"
	"github.com/jobshout/server/internal/entitlement"
	"github.com/jobshout/server/internal/facebook"
	"github.com/jobshout/server/internal/linkedin"
	"github.com/jobshout/server/internal/linuxpatch"
	"github.com/jobshout/server/internal/liveevents"
	"github.com/jobshout/server/internal/marketingmanager"
	mmchattools "github.com/jobshout/server/internal/marketingmanager/chattools"
	"github.com/jobshout/server/internal/scheduler"
	"github.com/jobshout/server/internal/secretsrot"
	"github.com/jobshout/server/internal/seo"
	"github.com/jobshout/server/internal/simpro"
	"github.com/jobshout/server/internal/video"
	"github.com/jobshout/server/internal/waflab"
	"github.com/jobshout/server/internal/webhook"
	"github.com/jobshout/server/internal/wslproxymcp"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/jobshout/server/internal/database"
	"github.com/jobshout/server/internal/engine"
	"github.com/jobshout/server/internal/executor"
	"github.com/jobshout/server/internal/freelancerassist"
	"github.com/jobshout/server/internal/googleauth"
	"github.com/jobshout/server/internal/gpuprice"
	"github.com/jobshout/server/internal/handler"
	"github.com/jobshout/server/internal/hiringassist"
	"github.com/jobshout/server/internal/imagegen"
	"github.com/jobshout/server/internal/imagestore"
	integ "github.com/jobshout/server/internal/integration"
	emailAdapter "github.com/jobshout/server/internal/integration/adapters/email"
	githubAdapter "github.com/jobshout/server/internal/integration/adapters/github"
	jiraAdapter "github.com/jobshout/server/internal/integration/adapters/jira"
	"github.com/jobshout/server/internal/integration/adapters/jobshoutcom"
	"github.com/jobshout/server/internal/integration/adapters/opsapi"
	slackAdapter "github.com/jobshout/server/internal/integration/adapters/slack"
	teamsAdapter "github.com/jobshout/server/internal/integration/adapters/teams"
	telegramBot "github.com/jobshout/server/internal/integration/adapters/telegram"
	"github.com/jobshout/server/internal/interviewprep"
	"github.com/jobshout/server/internal/jobdrivers"
	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/langchain"
	"github.com/jobshout/server/internal/langfuse"
	"github.com/jobshout/server/internal/langgraph"
	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/llmbench"
	"github.com/jobshout/server/internal/llmtrace"
	"github.com/jobshout/server/internal/mail"
	"github.com/jobshout/server/internal/marketingemail"
	"github.com/jobshout/server/internal/metalead"
	"github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/modelerr"
	"github.com/jobshout/server/internal/modelselect"
	"github.com/jobshout/server/internal/orgroute"
	"github.com/jobshout/server/internal/phone"
	"github.com/jobshout/server/internal/platformtools"
	"github.com/jobshout/server/internal/projectbreakdown"
	"github.com/jobshout/server/internal/propertypa"
	"github.com/jobshout/server/internal/proposalgen"
	"github.com/jobshout/server/internal/receptionist"
	"github.com/jobshout/server/internal/repository"
	"github.com/jobshout/server/internal/research"
	"github.com/jobshout/server/internal/reviewbot"
	"github.com/jobshout/server/internal/secretbox"
	"github.com/jobshout/server/internal/selector"
	"github.com/jobshout/server/internal/service"
	"github.com/jobshout/server/internal/skillgap"
	"github.com/jobshout/server/internal/socialauth"
	"github.com/jobshout/server/internal/strix"
	"github.com/jobshout/server/internal/talentmatch"
	"github.com/jobshout/server/internal/tasklaunch"
	"github.com/jobshout/server/internal/teambuilder"
	"github.com/jobshout/server/internal/tools"
	"github.com/jobshout/server/internal/usage"
	ws "github.com/jobshout/server/internal/websocket"
	wfengine "github.com/jobshout/server/internal/workflow"

	"github.com/google/uuid"
)

// version is the release this binary was built as (CI: -ldflags -X main.version=v1.0.8).
// Runtime APP_VERSION (Helm image.tag) wins so the sidebar shows what is actually deployed.
var version = "dev"

// gitSHA and buildID are baked at image build (CI: GITHUB_SHA / GITHUB_RUN_ID).
// Runtime APP_GIT_SHA / APP_BUILD_ID win when set (e.g. local override).
var gitSHA = ""
var buildID = ""

var startedAt = time.Now()

// researchRequestTimeout bounds the synchronous research endpoint.
//
// It is deliberately far above the global request timeout: one research call
// plans searches, retrieves several pages and makes a model call per source,
// which is minutes of legitimate work rather than a stuck request. The
// server's WriteTimeout is raised to match, or the response would be cut off
// even when the handler finished in time.
const researchRequestTimeout = 10 * time.Minute

// imageRequestTimeout bounds a synchronous image generation.
//
// Drawing one 1024x576 cover is around forty seconds of GPU time on a warm
// model and minutes on a cold one, and generation is serialised behind a single
// lock because two of these models do not fit in memory at once — so a request
// may also be queueing behind the one in front of it. Under the default
// timeout every generation failed at thirty seconds with "context deadline
// exceeded", which reads as an unreachable image service rather than a request
// that was cut off while it was working. IMAGE_TIMEOUT still bounds the call
// downstream; this only stops the ceiling being lower than the floor.
const imageRequestTimeout = 30 * time.Minute

// chatRequestTimeout bounds a chat turn while the client is still connected.
// The agent run itself is detached from this context (see chatsvc.SendTurn);
// this only keeps the SSE response open long enough to stream the reply.
const chatRequestTimeout = 10 * time.Minute

// defaultRequestTimeout bounds every route that is not doing something
// legitimately slow. Thirty seconds is generous for a database round trip and
// short enough that a stuck handler is not held open.
const defaultRequestTimeout = 30 * time.Second

// firstNonEmptyStr returns the first non-empty value, for logging what a
// setting actually resolved to rather than what was configured.
func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// agentLLM resolves an agent's provider and model from the environment, so any
// agent can be repointed at a different model by setting a variable and
// restarting — no code change. See config.AgentModel for the naming scheme and
// precedence. The returned provider is always concrete (falls back to
// LLM_PROVIDER) so the router gets a real name; the model may be empty, meaning
// "the provider's own default".
func agentLLM(cfg *config.Config, builtin string) (provider, modelName string) {
	al := config.AgentModel(builtin)
	return firstNonEmptyStr(al.Provider, cfg.LLMProvider), al.Model
}

// providerDefaultModel names the model LLM_PROVIDER uses when a call names
// none. It is for startup logs only; the client applies its own default.
func providerDefaultModel(cfg *config.Config) string {
	switch cfg.LLMProvider {
	case "gemini":
		return firstNonEmptyStr(cfg.GeminiDefaultModel, llm.GeminiDefaultModel)
	case "openai":
		return cfg.OpenAIDefaultModel
	case "claude":
		return cfg.ClaudeDefaultModel
	}
	return cfg.OllamaDefaultModel
}

// requestTimeout applies a per-route deadline.
//
// It replaces a single global chi Timeout because that cannot be relaxed for
// one route: chi middleware nests, so a longer Timeout mounted inside a
// shorter one never takes effect — the outer deadline has already been set on
// the context and the inner one cannot extend it.
//
// The symptom that produced this was subtle. Synchronous research would return
// after exactly thirty seconds reporting that it had read several sources and
// extracted nothing from any of them, while each model call logged "context
// deadline exceeded" — which reads as the model being slow, when in fact the
// request context underneath it had been cancelled.
func requestTimeout(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		timeout := defaultRequestTimeout
		// Research answers synchronously: it plans searches, retrieves several
		// pages and makes a model call per source. Minutes of real work, not a
		// stuck request. Trending under the same prefix is only HTTP calls, so
		// it keeps the default.
		if r.Method == http.MethodPost && (strings.HasSuffix(r.URL.Path, "/research") ||
			strings.HasSuffix(r.URL.Path, "/tasks/launch") ||
			strings.Contains(r.URL.Path, "/career/")) {
			timeout = researchRequestTimeout
		}
		// Running an agent directly answers when the run ends: a model call
		// with tools is minutes, not a stuck request. It was cut off at 30s.
		// (Run now on a schedule no longer waits for the run at all.)
		if r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/agents/") &&
			strings.HasSuffix(r.URL.Path, "/execute") {
			timeout = researchRequestTimeout
		}
		// One call to a single GPU, which draws for tens of seconds and may
		// queue behind another generation first. Listing models is only an
		// HTTP call to that service, so it keeps the default.
		if r.Method == http.MethodPost && (strings.HasSuffix(r.URL.Path, "/images/generate") ||
			strings.HasSuffix(r.URL.Path, "/regenerate-cover") || strings.HasSuffix(r.URL.Path, "/redraw-images")) {
			timeout = imageRequestTimeout
		}
		// A resent article with no cover has one drawn before it is filed.
		if r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/blogs/articles/") &&
			strings.HasSuffix(r.URL.Path, "/resend") {
			timeout = imageRequestTimeout
		}
		if r.Method == http.MethodPost && (strings.HasSuffix(r.URL.Path, "/messages") ||
			strings.HasSuffix(r.URL.Path, "/messages/stream") ||
			strings.HasSuffix(r.URL.Path, "/chat/route")) {
			timeout = chatRequestTimeout
		}

		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func main() {
	logger, _ := zap.NewProduction()
	defer logger.Sync()

	cfg, err := config.Load()
	if err != nil {
		logger.Fatal("failed to load config", zap.Error(err))
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	pool, err := database.NewPoolWithRetry(ctx, cfg.DatabaseURL, logger, cfg.DatabaseConnectTimeout)
	if err != nil {
		logger.Fatal("failed to connect to database", zap.Error(err))
	}
	defer pool.Close()

	// Run migrations
	if err := database.RunMigrations(ctx, pool, "migrations", logger); err != nil {
		logger.Fatal("failed to run migrations", zap.Error(err))
	}

	// ─── Repositories ────────────────────────────────────────────────────────
	userRepo := repository.NewUserRepository(pool)
	tokenRepo := repository.NewTokenRepository(pool)
	orgRepo := repository.NewOrganizationRepository(pool)
	agentRepo := repository.NewAgentRepository(pool)
	projectRepo := repository.NewProjectRepository(pool)
	taskRepo := repository.NewTaskRepository(pool)
	workflowRepo := repository.NewWorkflowRepository(pool)
	execRepo := repository.NewExecutionRepository(pool)
	toolPermRepo := repository.NewAgentToolRepository(pool)
	approvalRepo := repository.NewApprovalRepository(pool)
	// Tenant secrets (org LLM provider keys, webhook signing secrets,
	// integration and MCP credentials) are sealed at rest when SECRETS_ENCRYPTION_KEY
	// is set.
	secretBox, err := secretbox.New(cfg.SecretsEncryptionKey)
	if err != nil {
		logger.Fatal("invalid SECRETS_ENCRYPTION_KEY", zap.Error(err))
	}
	if !secretBox.Enabled() {
		logger.Warn("SECRETS_ENCRYPTION_KEY not set: org LLM provider keys and webhook secrets are stored in plaintext, and new integration and MCP credentials are refused")
	}
	llmProviderRepo := repository.NewLLMProviderRepositoryWithBox(pool, secretBox)
	schedulerRepo := repository.NewSchedulerRepository(pool)
	sessionRepo := repository.NewSessionRepository(pool)
	pluginRepo := repository.NewPluginRepository(pool)
	integRepo := repository.NewIntegrationRepository(pool, secretBox)
	linkRepo := repository.NewTaskLinkRepository(pool)

	// ─── WebSocket hub ───────────────────────────────────────────────────────
	// Built before the services so task, execution and approval writes can
	// publish live events; the decorated repos are what every service gets.
	hub := ws.NewHub(logger)
	go hub.Run()
	// Push notifications to the native apps ride on the same events: an
	// approval request notifies the org's devices, a finished task its
	// creator's. Off unless a provider is configured.
	var live liveevents.Broadcaster = hub
	if notifier := newPushNotifier(pool, agentRepo, taskRepo, logger); notifier.Enabled() {
		live = notifier.Wrap(hub)
	}
	taskRepo = liveevents.NewTasks(taskRepo, projectRepo, live, logger)
	execRepo = liveevents.NewExecutions(execRepo, live, logger)
	approvalRepo = liveevents.NewApprovals(approvalRepo, live, logger)
	syncLogRepo := repository.NewSyncLogRepository(pool)
	notifConfigRepo := repository.NewNotificationConfigRepository(pool)
	mcpRepo := repository.NewMCPRepository(pool, secretBox)
	// MCP credentials saved before they were encrypted. They stay readable if
	// this fails, and the next start tries again.
	if n, err := mcpRepo.SealExisting(ctx); err != nil {
		logger.Error("could not encrypt all stored MCP credentials", zap.Int("encrypted", n), zap.Error(err))
	} else if n > 0 {
		logger.Info("encrypted stored MCP credentials", zap.Int("servers", n))
	}
	usageRepo := repository.NewUsageRepository(pool)
	budgetRepo := repository.NewBudgetRepository(pool)
	policyRepo := repository.NewPolicyRepository(pool)
	rbacRepo := repository.NewRBACRepository(pool)
	ssoRepo := repository.NewSSORepository(pool)
	auditRepo := repository.NewAuditRepository(pool)
	pricingRepo := repository.NewPricingRepository(pool)
	blogRepo := repository.NewBlogRepository(pool)
	pentestRunRepo := repository.NewPentestRunRepository(pool)
	pentestFindingRepo := repository.NewPentestFindingRepository(pool)
	wafLabRunRepo := repository.NewWAFLabRunRepository(pool)
	seoRunRepo := repository.NewSEORunRepository(pool)
	courseRepo := repository.NewCourseRepository(pool)
	secretsRotRunRepo := repository.NewSecretsRotationRunRepository(pool)
	linuxPatchRunRepo := repository.NewLinuxPatchRunRepository(pool)
	reviewRunRepo := repository.NewReviewRunRepository(pool)
	taskRunRepo := repository.NewTaskRunRepository(pool)
	// Role context (role, user_ref, workspace_ref) stored beside each run.
	taskRunRepo = &repository.TaskRunContexts{TaskRunRepository: taskRunRepo, Pool: pool}

	// Outbound webhooks: org endpoints get run.completed / run.failed /
	// approval.requested / approval.decided, signed and retried with backoff.
	// Emitted from the repositories where those state changes are recorded,
	// so every path (fresh runs, resumes after a decision) is covered.
	webhookRepo := repository.NewWebhookRepository(pool, secretBox)
	webhookDisp := webhook.NewDispatcher(webhookRepo, webhook.Options{Logger: logger})
	go webhookDisp.Run(ctx, 5*time.Second)
	approvalRepo = &webhook.Approvals{ApprovalRepository: approvalRepo, Emitter: webhookDisp, Runs: taskRunRepo}
	taskRunRepo = &webhook.TaskRuns{TaskRunRepository: taskRunRepo, Emitter: webhookDisp, Agents: agentRepo}
	mailRepo := repository.NewMailRepository(pool)
	careerRepo := repository.NewCareerRepository(pool)

	// Autonomous agents + chat + Telegram repositories
	memoryRepo := repository.NewMemoryRepository(pool)
	goalRepo := repository.NewGoalRepository(pool)
	multiAgentRepo := repository.NewMultiAgentRepository(pool)
	sprintRepo := repository.NewSprintRepository(pool)
	skillRepo := repository.NewSkillRepository(pool)
	chatRepo := repository.NewChatRepository(pool)
	telegramRepo := repository.NewTelegramRepository(pool)

	// ─── LLM layer ───────────────────────────────────────────────────────────
	// Ollama running locally is the default; OpenAI is used when configured.
	llmRouter := llm.NewRouter(cfg)
	logger.Info("LLM router initialised",
		zap.String("default_provider", cfg.LLMProvider),
		zap.String("ollama_url", cfg.OllamaBaseURL),
		zap.String("ollama_model", cfg.OllamaDefaultModel),
		// Whether the secret is set, never the secret itself.
		zap.Bool("ollama_gateway_auth", cfg.OllamaJWTSecret != ""),
		zap.Duration("ollama_timeout", cfg.OllamaTimeout),
		zap.Int("ollama_num_ctx", cfg.OllamaNumCtx),
		// Whether Gemini has a key — never the key itself.
		zap.Bool("gemini", cfg.GeminiAPIKey != ""),
	)

	// Langfuse tracing wraps every registered client before anything resolves
	// one, so a single call here covers the executor, blog, research and intent
	// paths. Chat uses a dedicated client (CHAT_MODEL), wrapped separately so
	// its DefaultModel is not the worker OLLAMA_DEFAULT_MODEL.
	chatInner := llm.NewChatInner(cfg, llmRouter)
	tracing := llmtrace.Init(cfg, logger)
	if tracing.Enabled() {
		llmRouter.WrapClients(tracing.Wrap)
		chatInner = tracing.Wrap(chatInner)
		logger.Info("LLM tracing enabled", zap.String("langfuse_host", cfg.LangfuseHost))
	}
	// The LLM benchmark records one usage_records row per text LLM call. It is
	// always on and independent of Langfuse, and like tracing it wraps every
	// registered client plus chat's separately built one.
	llmBenchRepo := repository.NewLLMBenchmarkRepository(pool)
	// Usage tracking: the price list, USD→GBP rate and the usage-event
	// tracker. Each recorded call is priced as it is written.
	usageKit := setupUsage(ctx, pool, cfg, logger)
	jobsKit := setupJobs(ctx, pool, cfg, logger)
	llmBench := llmbench.New(llmBenchRepo, logger, llmbench.Options{Prices: usageKit.book, FX: usageKit.fx})
	llmbench.SetDefault(llmBench)
	llmRouter.WrapClients(llmBench.Wrap)
	chatInner = llmBench.Wrap(chatInner)
	// Per-org model routing: an org with active llm_provider_configs has its
	// calls sent down its own ordered chain instead of the env providers.
	// Installed last so it is the outermost wrapper; the org's own clients
	// get the same tracing + benchmark decorators.
	orgRoutingRepo := repository.NewOrgLLMRoutingRepository(pool)
	// Access to built-in models (subscription or the org's own key, per
	// provider). MODEL_ACCESS_ENFORCE: off | log | on.
	modelAccessRepo := repository.NewModelAccessRepository(pool, secretBox)
	accessSvc := entitlement.NewService(modelAccessRepo,
		entitlement.ParseMode(cfg.ModelAccessEnforce), cfg.PlatformAdminEmails, logger).
		WithLogContext(cfg.LangfuseEnvironment, middleware.GetUserID)
	logger.Info("model access", zap.String("enforce", string(accessSvc.Mode())),
		zap.Int("platform_admins", len(cfg.PlatformAdminEmails)))
	decorate := func(c llm.Client) llm.Client { return llmBench.Wrap(tracing.Wrap(c)) }
	orgResolver := orgroute.NewResolver(orgroute.Stores{Providers: llmProviderRepo, Routing: orgRoutingRepo}, orgroute.Options{
		Decorate: decorate,
		// Taken before the org wrap below, so a chain hop to a server
		// provider does not route back through the org's chain.
		Builtin: llmRouter.Clients(),
		Logger:  logger,
		Access:  textAccess(accessSvc, decorate),
	})
	llmRouter.WrapClients(orgResolver.Wrap)
	// Self-hosted Ollama is the fallback when a cloud provider is over quota or
	// unavailable: enabled after the benchmark/tracing wraps so the Ollama retry
	// is recorded too. Set up last so For("ollama") resolves the wrapped client.
	if cfg.OllamaFallback {
		llmRouter.EnableOllamaFallback(cfg.OllamaFallbackModel, logger)
		logger.Info("llm: ollama fallback enabled for cloud providers",
			zap.String("fallback_model", firstNonEmptyStr(cfg.OllamaFallbackModel, cfg.OllamaDefaultModel)))
	}
	// WithRouter: a model chosen for one turn (Ask AI) runs through the
	// router's access-checked clients.
	// The chat's own model needs access too (self-hosted is a subscription).
	chatInner = gateChat(chatInner, accessSvc)
	chatClient := llm.NewChatClient(chatInner, cfg.ChatModel, cfg.ChatModelFallback, logger).WithRouter(llmRouter)
	logger.Info("chat LLM client",
		zap.String("model", llm.SanitizeChatModel(cfg.ChatModel)),
		zap.String("fallback", llm.SanitizeChatFallback(cfg.ChatModelFallback)),
		zap.Int("num_ctx", cfg.ChatNumCtx),
	)

	// Warm the model-discovery cache so the picker and auto-selection have a
	// live answer from the first request, then keep it fresh in the background.
	// Best-effort throughout: a provider that cannot be probed degrades to its
	// static list rather than failing startup.
	startModelDiscovery(llmRouter, logger)

	// ─── Embedding + knowledge ingestion (RAG foundation) ────────────────────
	knowledgeChunkRepo := repository.NewKnowledgeChunkRepository(pool)
	var embedder llm.Embedder
	if e, err := llmRouter.Embedder(); err != nil {
		logger.Info("embeddings not configured — knowledge ingestion will be skipped",
			zap.String("embedding_provider", cfg.EmbeddingProvider), zap.Error(err))
	} else {
		// Recorded outermost: the access check type-asserts the inner one.
		embedder = llmbench.WrapEmbedder(&accessEmbedder{Embedder: e, svc: accessSvc, provider: cfg.EmbeddingProvider},
			embedderModel(e))
		logger.Info("embedder initialised",
			zap.String("provider", e.EmbedderName()), zap.Int("dimensions", e.Dimensions()))
	}
	knowledgeIngestSvc := service.NewKnowledgeIngestService(knowledgeChunkRepo, embedder, logger)
	// Enable semantic long-term memory (embed-on-write + cosine recall); falls
	// back to ILIKE when embedder is nil.
	memoryRepo = memoryRepo.WithEmbedder(embedder)

	// ─── Object storage ─────────────────────────────────────────────────────
	// Built here rather than alongside the upload handler further down because
	// generated images need somewhere to live, and both the tool registry below
	// and the article generator after it need to know whether image generation
	// is available before they are assembled.
	var minioClient *miniogo.Client
	if cfg.MinIOEndpoint != "" {
		client, err := miniogo.New(cfg.MinIOEndpoint, &miniogo.Options{
			Creds:  credentials.NewStaticV4(cfg.MinIOAccessKey, cfg.MinIOSecretKey, ""),
			Secure: cfg.MinIOUseSSL,
		})
		if err != nil {
			logger.Warn("failed to create minio client — uploads and image storage disabled", zap.Error(err))
		} else {
			minioClient = client
		}
	}

	// ─── Image generation ───────────────────────────────────────────────────
	// The local provider runs on the workstation (see image-service/), outside
	// the cluster, because Apple MLX cannot be scheduled onto amd64 nodes —
	// the same arrangement Ollama already uses.
	imageRouter := imagegen.NewRouter(cfg).WithLogger(logger)
	var imgStore imagestore.Store
	switch dir := strings.TrimSpace(os.Getenv("IMAGE_STORE_DIR")); {
	case minioClient != nil:
		imgStore = imagestore.NewMinIOStore(minioClient, cfg.MinIOBucketImages)
	case dir != "":
		// Only when asked for, on a single-process laptop: with two replicas
		// each pod would serve only the images it wrote itself.
		imgStore = imagestore.NewDirStore(dir)
		logger.Info("image storage using local directory (IMAGE_STORE_DIR)", zap.String("dir", dir))
	default:
		// No MinIO: Postgres, which every replica shares and which outlives
		// deploys. Blog covers are the public website's featured images, so
		// they must never live on one pod's disk (prod did until 2026-10).
		imgStore = imagestore.NewPGStore(pool)
		logger.Info("image storage using Postgres (MinIO unset)")
	}
	imageSvc := service.NewImageService(imageRouter, imgStore, repository.NewImageRepository(pool), logger).
		WithAccess(imageAccess{svc: accessSvc, router: imageRouter}).
		WithTaskDefaults(imageTaskDefaults(cfg.ImageTaskDefaults))
	if imageSvc.Enabled() {
		logger.Info("image generation initialised",
			zap.Strings("providers", imageRouter.Providers()),
			zap.String("default_provider", imageRouter.DefaultProvider()),
			zap.Bool("storage", imgStore != nil),
			zap.Bool("blog_covers", cfg.BlogCoverImages))
		// Warm the model list so the first person to open the picker does not
		// wait on discovery. Bounded and best-effort: a workstation that is
		// asleep at boot must not hold up the server.
		warmCtx, cancelWarm := context.WithTimeout(ctx, 10*time.Second)
		go func() {
			defer cancelWarm()
			imageRouter.Warm(warmCtx)
		}()
	} else {
		logger.Info("image generation not configured — set GEMINI_API_KEY, IMAGE_BASE_URL or OPENAI_API_KEY to enable it")
	}

	// ─── Tool registry ───────────────────────────────────────────────────────
	toolRegistry := tools.NewRegistry()
	toolRegistry.Register(tools.NewHTTPTool())
	// shell_command runs commands inside this API process, so it is registered
	// only when an operator opts in (SHELL_TOOL_ENABLED). Off by default: an
	// agent cannot be granted a tool the registry does not hold, which closes
	// the path where an imported agent could run shell commands to read secrets.
	if cfg.ShellToolEnabled {
		toolRegistry.Register(tools.NewShellTool(nil))
		logger.Warn("shell_command tool ENABLED (SHELL_TOOL_ENABLED): agents granted it can run commands in the API process")
	} else {
		logger.Info("shell_command tool disabled (set SHELL_TOOL_ENABLED=true to allow it)")
	}
	// knowledge_search performs semantic retrieval over an agent's knowledge
	// base; it only works with a configured embedder, so register it only then.
	if embedder != nil {
		toolRegistry.Register(tools.NewKnowledgeTool(embedder, knowledgeChunkRepo))
	}
	// web_search / web_fetch / trending_topics give agents grounded internet
	// access. They need no credentials, so they register unconditionally — any
	// agent can be granted them through its tool permissions, and the Article
	// Writer is built on them. A Brave key adds the general web to what
	// web_search covers.
	researchClient := research.New(logger, cfg.GitHubToken).WithWebSearch(cfg.BraveSearchAPIKey)
	logger.Info("research: search backends", zap.Strings("backends", researchClient.SearchBackends()))
	for _, rt := range tools.NewResearchTools(researchClient) {
		toolRegistry.Register(rt)
	}
	// generate_image is registered whenever a provider is configured. An agent
	// granted a tool that always answers "not configured" learns nothing useful,
	// so the tool is absent rather than present-and-broken.
	if imageSvc.Enabled() {
		toolRegistry.Register(tools.NewGenerateImageTool(&toolImageGenerator{images: imageSvc}))
	}
	logger.Info("tool registry initialised", zap.Int("tools", len(toolRegistry.All())))

	// ─── Engine Router (multi-runtime) ──────────────────────────────────────
	// WithSkills folds each agent's enabled skills into its runs (prompt
	// patches + extra tools) via the skills registry.
	// WithKnowledge augments each run with the agent's most relevant stored
	// knowledge before the loop starts (best-effort; skipped when no embedder).
	goNativeExec := executor.New(llmRouter, toolRegistry, logger).
		WithSkills(skillRepo).
		WithKnowledge(knowledgeChunkRepo, embedder)

	// Python sidecar clients for LangChain/LangGraph (nil-safe if not configured).
	var lcClient *langchain.Client
	var lgClient *langgraph.Client
	if cfg.PythonSidecarURL != "" {
		lcClient = langchain.NewClient(cfg.PythonSidecarURL, cfg.PythonSidecarSecret, logger)
		lgClient = langgraph.NewClient(cfg.PythonSidecarURL, cfg.PythonSidecarSecret, logger)
		logger.Info("Python sidecar clients initialised",
			zap.String("sidecar_url", cfg.PythonSidecarURL),
		)
	}

	var lcRunner engine.Runner
	var lgRunner engine.Runner
	if lcClient != nil {
		lcRunner = lcClient
	}
	if lgClient != nil {
		lgRunner = lgClient
	}
	engineRouter := engine.NewRouter(goNativeExec, lcRunner, lgRunner, logger)

	// ─── Workflow DAG engine ─────────────────────────────────────────────────
	agentResolver := func(ctx context.Context, agentID uuid.UUID) (*model.Agent, error) {
		return agentRepo.FindByID(ctx, agentID)
	}
	toolPermResolver := func(ctx context.Context, agentID uuid.UUID) ([]string, error) {
		return toolPermRepo.ListByAgent(ctx, agentID)
	}
	dagPersister := service.NewDagPersister(execRepo)

	dagEngine := wfengine.NewEngine(
		engineRouter,
		agentResolver,
		toolPermResolver,
		dagPersister,
		logger,
	)

	// ─── Cost Engine ─────────────────────────────────────────────────────────
	costEng := costengine.New().WithLookup(usageKit.costLookup())
	logger.Info("cost engine initialised", zap.Int("known_models", len(costEng.KnownModels())))

	// Enforce agent_policies.max_cost_per_exec with the same pricing that later
	// produces the bill, so a run's cap and its invoice can never disagree.
	goNativeExec.WithCostEstimator(costEng)

	// ─── Auto model selection ────────────────────────────────────────────────
	// Wired here rather than at executor construction because selection is
	// cost-aware and the cost engine does not exist until now. Agents pinned to
	// a provider ignore this entirely; only ModelProvider="auto" consults it.
	var autoSelector *modelselect.Selector
	if cfg.AutoModelSelection {
		// The dynamic catalog reads the router's discovery cache, so Auto can
		// reach the models actually installed rather than the single hardcoded
		// entry the static catalog carries. It uses the non-blocking accessor:
		// selection runs on the execution path and must never make a network
		// call. OllamaNumCtx is passed as the context ceiling so the selector
		// believes exactly what the client will request.
		autoSelector = modelselect.New(llmRouter, costEng, nil).
			WithDynamicCatalog(modelselect.LiveCatalog(llmRouter, cfg.OllamaNumCtx))
		goNativeExec.WithAutoSelect(autoSelector)
		logger.Info("auto model selection enabled")
	} else {
		logger.Info("auto model selection disabled; agents set to \"auto\" use the default provider")
	}

	// ─── Services ────────────────────────────────────────────────────────────
	jwtSvc := service.NewJWTService(cfg)
	googleCfg := googleauth.LoadConfig()
	var googleID googleauth.Identity
	if googleCfg.Configured() {
		googleID = googleauth.NewClient(googleCfg, nil)
		logger.Info("google login oauth configured",
			zap.String("redirect_url", googleCfg.RedirectURL))
	} else {
		logger.Info("google login oauth not configured (set GOOGLE_OAUTH_CLIENT_ID, GOOGLE_OAUTH_CLIENT_SECRET)")
	}
	appleCfg := appleauth.LoadConfig()
	mobileAuth := service.MobileAuth{
		Devices:    repository.NewDeviceRepository(pool),
		Identities: repository.NewIdentityRepository(pool),
	}
	if appleCfg.Configured() {
		mobileAuth.Apple = appleauth.NewVerifier(appleCfg, nil)
		logger.Info("sign in with apple configured", zap.Strings("client_ids", appleCfg.ClientIDs))
	} else {
		logger.Info("sign in with apple not configured (set APPLE_CLIENT_IDS)")
	}
	mobileAuth.Social = map[string]socialauth.Provider{}
	if cfg := socialauth.LoadLinkedInConfig(); cfg.Configured() {
		mobileAuth.Social[socialauth.LinkedIn] = socialauth.NewLinkedIn(cfg, nil)
		logger.Info("linkedin sign-in configured", zap.String("redirect_url", cfg.RedirectURL))
	} else {
		logger.Info("linkedin sign-in off (set LINKEDIN_LOGIN_ENABLED=true and LINKEDIN_CLIENT_ID / LINKEDIN_CLIENT_SECRET)")
	}
	if cfg := socialauth.LoadAppleConfig(); cfg.Configured() {
		p, err := socialauth.NewApple(cfg, nil, nil)
		if err != nil {
			// Bad key material: keep the API up with web Apple sign-in off.
			logger.Error("web sign in with apple disabled", zap.Error(err))
		} else {
			mobileAuth.Social[socialauth.Apple] = p
			logger.Info("web sign in with apple configured",
				zap.String("services_id", cfg.ServicesID), zap.String("redirect_url", cfg.RedirectURL))
		}
	} else {
		logger.Info("web sign in with apple off (set APPLE_WEB_SIGNIN_ENABLED=true, APPLE_SERVICES_ID, APPLE_TEAM_ID, APPLE_KEY_ID, APPLE_PRIVATE_KEY)")
	}
	if cfg := socialauth.LoadOpsAPIConfig(); cfg.Configured() {
		mobileAuth.Social[socialauth.OpsAPI] = socialauth.NewOpsAPI(cfg, nil)
		logger.Info("opsapi sign-in configured", zap.String("opsapi", cfg.URL), zap.String("frontend", cfg.FrontendURL))
	} else {
		logger.Info("opsapi sign-in off (set OPSAPI_LOGIN_URL; OpsAPI must trust FRONTEND_BASE_URL)")
	}
	authSvc := service.NewAuthService(userRepo, tokenRepo, orgRepo, agentRepo, rbacRepo, jwtSvc, googleID, googleCfg, mobileAuth, logger)
	agentSvc := service.NewAgentService(agentRepo, logger)
	agentPackStore := repository.NewAgentPackStore(pool)
	agentPackSvc := service.NewAgentPackService(
		agentPackStore, agentRepo, skillRepo, toolRegistry, llmRouter,
		knowledgeIngestSvc, auditRepo, cfg.AutoModelSelection, logger,
	)
	projectSvc := service.NewProjectService(projectRepo, logger)
	taskSvc := service.NewTaskService(taskRepo, logger)
	// Langfuse tracing for executions the Python sidecar does not see. Nil when
	// unconfigured, which disables tracing without any other code path caring.
	// Closed in the shutdown path below rather than deferred: the Fatal calls
	// on the way there use os.Exit, which would skip a defer anyway.
	tracer := langfuse.New(cfg.LangfuseHost, cfg.LangfusePublicKey, cfg.LangfuseSecretKey,
		cfg.LangfuseEnvironment, logger)

	govSvc := service.NewGovernanceService(budgetRepo, policyRepo, usageRepo, execRepo, costEng, tracer, logger)
	analyticsSvc := service.NewAnalyticsService(usageRepo, logger)
	rbacSvc := service.NewRBACService(rbacRepo, logger)
	ssoSvc := service.NewSSOService(ssoRepo, userRepo, rbacRepo, auditRepo, logger)
	leaderboardSvc := service.NewLeaderboardService(usageRepo, logger)
	execSvc := service.NewExecutionService(agentRepo, execRepo, toolPermRepo, engineRouter, govSvc, logger)
	taskRunSvc := service.NewTaskRunService(taskRunRepo, taskRepo, projectRepo, agentRepo, execSvc, logger)
	workflowSvc := service.NewWorkflowService(workflowRepo, agentRepo, execRepo, toolPermRepo, dagEngine, logger)
	pluginSvc := service.NewPluginService(pluginRepo, agentRepo, engineRouter, logger)

	// ─── Article generator (LLM → markdown → HTML → CMS draft) ──────────────
	// Built unconditionally: generation needs no opsapi credentials and its
	// output is read in the product. Only publishing is credential-gated, and
	// the runner reports that through CanPublish() so the UI can disable it.
	//
	// NewClient returns nil when the opsapi config is incomplete, which the
	// runner reads as "publishing is not configured".
	cmsClient := opsapi.NewClient(opsapi.Config{
		BaseURL:   cfg.OpsAPIBaseURL,
		APIKey:    cfg.OpsAPIKey,
		Namespace: cfg.OpsAPINamespace,
		Timeout:   cfg.OpsAPITimeout,
	})
	// The Research Agent shares the article generator's LLM but is wired
	// independently: it is a platform capability in its own right, and anything
	// that needs current, cited material about a subject consumes it.
	//
	// Research, the Article Writer and the Course Generator are each handed a
	// routed client: LLM_PROVIDER by default, or the provider a run selects
	// (llm.WithProvider) — so an agent set to Gemini uses it with no
	// provider code of its own. The server's own provider must still resolve.
	var researchAgent *research.Agent
	researchProvider, researchModel := agentLLM(cfg, model.BuiltinResearcher)
	if _, err := llmRouter.For(researchProvider); err != nil {
		logger.Warn("research: llm router returned error — research agent disabled", zap.Error(err))
	} else {
		researchAgentCfg := research.DefaultAgentConfig()
		researchAgentCfg.DefaultModel = researchModel
		researchAgent = research.NewAgent(researchClient, llmRouter.Routed(researchProvider), researchAgentCfg, logger)
		logger.Info("research agent initialised",
			zap.String("provider", researchProvider),
			zap.String("model", firstNonEmptyStr(researchModel, providerDefaultModel(cfg))),
			zap.Int("max_sources", research.DefaultAgentConfig().MaxSources))
	}
	researchSvc := service.NewResearchService(researchAgent, researchClient, agentRepo, logger)

	var blogRunner *blog.Runner
	// article_writer sets the Article Writer's defaults; jobshout_com_writer
	// reuses this pipeline and still routes per run via the agent's own model.
	blogProvider, blogModel := agentLLM(cfg, model.BuiltinArticleWriter)
	if _, err := llmRouter.For(blogProvider); err != nil {
		logger.Warn("blog: llm router returned error — article generator disabled",
			zap.Error(err))
	} else {
		blogRunner = blog.NewRunner(blog.Config{
			ContentDir:       cfg.BlogContentDir,
			AuthorName:       cfg.BlogAuthorName,
			PublicBaseURL:    cfg.FrontendBaseURL,
			CoverStyle:       cfg.BlogCoverStyle,
			CoverStylePreset: cfg.CoverStylePreset,
			Model:            firstNonEmptyStr(blogModel, cfg.BlogModel),
			ProseModel:       cfg.BlogProseModel,
			StructuredModel:  cfg.BlogStructuredModel,
			ProseNumCtx:      cfg.BlogProseNumCtx,
			Provider:         blogProvider,
		}, llmRouter.Routed(blogProvider), cmsClient, researchSvc, logger)
		// Cover images and in-article illustrations are opt-in per environment:
		// each costs tens of seconds on a single shared GPU, so an operator
		// decides whether every article pays for one.
		if cfg.BlogCoverImages && imageSvc.Enabled() {
			blogRunner = blogRunner.WithIllustrator(&blogIllustrator{images: imageSvc})
		}
		// Always, whether or not covers are drawn: publishing checks the cover
		// exists in this store and, when none could be drawn, stores a branded
		// fallback here — so no post reaches the CMS without a featured image.
		blogRunner = blogRunner.WithCoverStore(imgStore)
		// Alt text from the Ollama vision model, when IMAGE_ALT_MODEL names one.
		if cfg.ImageAltModel != "" {
			blogRunner = blogRunner.WithCoverDescriber(&coverDescriber{
				client: llm.NewOllamaClientWithAuth(cfg.OllamaBaseURL, cfg.ImageAltModel, cfg.OllamaJWTSecret, cfg.OllamaTimeout),
				model:  cfg.ImageAltModel,
			})
		}
		// JobShout.com Insights, beside the CMS. NewClient returns nil when the
		// URL or token is missing, which the runner reads as "not configured".
		blogRunner = blogRunner.WithInsights(jobshoutcom.NewClient(jobshoutcom.Config{
			BaseURL: cfg.JobshoutComAPIURL,
			Token:   cfg.JobshoutComAPIToken,
			Agent:   model.AgentNameArticleWriter,
		}))
		// The Content Writer's articles are published straight to readers:
		// jobshout.com trusts this agent (INSIGHTS_TRUSTED_AGENTS there) because
		// a person has already approved the article by publishing it live.
		blogRunner = blogRunner.WithLiveInsights(jobshoutcom.NewClient(jobshoutcom.Config{
			BaseURL: cfg.JobshoutComAPIURL,
			Token:   cfg.JobshoutComAPIToken,
			Agent:   model.AgentNameJobShoutComWriter,
		}))
		writingModel := firstNonEmptyStr(blogModel, cfg.BlogModel, providerDefaultModel(cfg))
		logger.Info("article generator initialised",
			zap.String("provider", blogProvider),
			zap.String("prose_model", firstNonEmptyStr(cfg.BlogProseModel, writingModel)),
			zap.String("structured_model", firstNonEmptyStr(cfg.BlogStructuredModel, writingModel)),
			zap.String("cms_namespace", cfg.OpsAPINamespace),
			zap.Bool("can_publish", blogRunner.CanPublish()),
			zap.Bool("can_publish_insights", blogRunner.CanPublishInsights()),
		)
		if !blogRunner.CanPublish() {
			logger.Info("blog: opsapi CMS not configured — articles can be generated and read, but not published " +
				"(set OPSAPI_BASE_URL, OPSAPI_API_KEY and OPSAPI_NAMESPACE)")
		}
	}
	if cfg.BlogAutoFileCMS && !blogRunner.CanPublish() {
		logger.Warn("blog: BLOG_AUTO_FILE_CMS is on but the opsapi CMS is not configured — " +
			"finished articles will not be filed (set OPSAPI_BASE_URL, OPSAPI_API_KEY and OPSAPI_NAMESPACE)")
	}
	blogSvc := service.NewBlogService(
		blogRunner, blogRepo, researchSvc, agentRepo, logger,
		cfg.BlogOrphanTimeout, cfg.BlogMaxRuntime, cfg.BlogAutoFileCMS,
	)
	blogReconciler := service.NewBlogReconciler(blogSvc, 0, logger)

	// ─── Penetration Testing (Strix on the workstation) ──────────────────────
	// The scanner runs on the Mac Studio behind the same JWT-gated HTTP endpoint
	// as Ollama and the image service. CreateRun only queues a row; the
	// reconciler below claims queued runs off Postgres and drives them, so a
	// scan survives any deploy and multiple replicas share the work safely.
	strixConfig := strix.LoadConfig(logger)
	strixClient := strix.NewClient(strixConfig.BaseURL, strixConfig.JWTSecret, strixConfig.Timeout, logger)
	securityFindingEventRepo := repository.NewSecurityFindingEventRepository(pool)
	pentestSvc := service.NewPentestServiceWithEvents(pentestRunRepo, pentestFindingRepo, securityFindingEventRepo, agentRepo, strixClient, logger)
	pentestReconciler := service.NewPentestReconciler(pentestRunRepo, strixClient, strixConfig, logger)
	pentestReconciler.BindVersioning(pentestFindingRepo, securityFindingEventRepo)
	if strixConfig.Configured() {
		logger.Info("penetration testing enabled",
			zap.String("base_url", strixConfig.BaseURL),
			zap.Bool("gateway_auth", strixClient.UsesGateway()),
			zap.Int("allowlist_size", len(strixConfig.TargetAllowlist)),
			zap.Duration("poll_interval", strixConfig.PollInterval),
		)
	} else {
		logger.Info("penetration testing disabled (STRIX_BASE_URL empty)")
	}

	reviewCfg := reviewbot.LoadConfig(logger)
	reviewClient := reviewbot.NewClient(reviewCfg.BaseURL, reviewCfg.Token, reviewCfg.Timeout, logger)
	reviewSvc := service.NewReviewService(reviewRunRepo, reviewCfg, logger)
	reviewReconciler := service.NewReviewReconciler(reviewRunRepo, reviewClient, reviewCfg, logger)
	if reviewCfg.Configured() {
		toolRegistry.Register(tools.NewReviewPullRequestTool(reviewSvc))
		logger.Info("PR review enabled",
			zap.String("base_url", reviewCfg.BaseURL),
			zap.Int("allowlist_size", len(reviewCfg.AllowedRepos)),
			zap.Duration("poll_interval", reviewCfg.PollInterval),
		)
	} else {
		logger.Info("PR review disabled (REVIEW_BOT_BASE_URL empty)")
	}

	mailCfg := mail.LoadConfig()
	// Resolve mail's provider and draft model from the environment (generic
	// AGENT_*__MAIL, falling back to MAIL_PROVIDER / MAIL_MODEL). The model
	// names a model on one provider, so mail resolves the provider that serves
	// it rather than whatever the default is.
	mailProvider, mailModel := agentLLM(cfg, model.BuiltinMail)
	mailCfg.Provider = mailProvider
	mailCfg.DraftModel = firstNonEmptyStr(mailModel, mailCfg.DraftModel)
	var mailLLM llm.Client
	if _, err := llmRouter.For(mailProvider); err != nil {
		logger.Warn("mail: llm router returned error — classify/draft will use heuristics", zap.Error(err))
	} else {
		// Routed, not the raw client, so mail inherits the Ollama fallback when
		// its provider is over quota.
		mailLLM = llmRouter.Routed(mailProvider)
	}
	var gmailAPI mail.GmailAPI
	if mailCfg.Simulate {
		gmailAPI = mail.NewSimulatedGmail()
		logger.Warn("mail: MAIL_SIMULATE is on — inbox is fake, Google is not called")
	} else {
		gmailAPI = mail.NewGmailAPI(nil, logger)
	}
	mailSvc := service.NewMailService(
		mailRepo, agentRepo, gmailAPI,
		mail.NewClassifier(mailLLM, logger), mail.NewDrafter(mailLLM, mailCfg.DraftModel, logger),
		researchSvc, mailCfg, logger,
	)
	blogSvc.BindTasks(taskSvc)
	blogSvc.BindIntegrations(integRepo, cfg.OpsAPIBaseURL)
	mailSvc.BindTasks(taskSvc)
	pentestReconciler.BindTasks(taskSvc)
	reviewReconciler.BindTasks(taskSvc)
	launchSvc := &tasklaunch.Service{
		Agents:   agentSvc,
		Tasks:    taskSvc,
		Projects: projectSvc,
		TaskRuns: taskRunSvc,
	}
	// Workflow steps for go_native builtins call specialist Launch (Vault → Patch chains).
	dagEngine.WithBuiltinLauncher(func(ctx context.Context, orgID, userID uuid.UUID, agent *model.Agent, prompt string, globalInput map[string]any) (string, bool, error) {
		builtin := agentschema.BuiltinOf(agent)
		if builtin == "" {
			return "", false, nil
		}
		mod, ok := agentmodule.Lookup(builtin)
		if !ok || mod.Launch == nil {
			return "", false, nil
		}
		vals := wfengine.ParseLaunchValues(prompt, globalInput)
		if mod.AbsorbPrompt != nil {
			mod.AbsorbPrompt(prompt, vals)
		}
		dec, err := launchSvc.ResolveProject(ctx, orgID, userID, vals["project"], "")
		if err != nil {
			return "", true, err
		}
		if dec.Missing != "" {
			return "", true, fmt.Errorf("workflow specialist launch needs a project: %s", dec.Missing)
		}
		res, err := launchSvc.Launch(ctx, tasklaunch.Request{
			OrgID: orgID, UserID: userID, AgentID: agent.ID, ProjectID: dec.ProjectID,
			Values: vals, Source: "workflow",
		})
		if err != nil {
			return "", true, err
		}
		msg := res.Message
		if msg == "" {
			msg = "specialist launched"
		}
		if res.RunID != nil {
			msg = msg + " run_id=" + res.RunID.String()
		}
		if res.Task != nil {
			msg = msg + " task_id=" + res.Task.ID.String()
		}
		return msg, true, nil
	})
	mailReconciler := service.NewMailReconciler(mailSvc, mailCfg.ReconcileInterval, logger)
	if mailCfg.Configured() {
		logger.Info("mail agent oauth configured",
			zap.String("redirect_url", mailCfg.RedirectURL),
			zap.Duration("poll_interval", mailCfg.PollInterval),
		)
	} else {
		logger.Info("mail agent oauth not configured (set GMAIL_CLIENT_ID, GMAIL_CLIENT_SECRET, GMAIL_TOKEN_KEY)")
	}

	var careerLLM llm.Client
	careerProvider, careerModel := agentLLM(cfg, model.BuiltinCareerOps)
	if _, err := llmRouter.For(careerProvider); err != nil {
		logger.Warn("career: llm router returned error — evaluations use the deterministic scorer", zap.Error(err))
	} else {
		// Routed, not the raw client, so career inherits the Ollama fallback
		// when its provider is over quota.
		careerLLM = llmRouter.Routed(careerProvider)
	}
	careerSvc := service.NewCareerService(careerRepo, agentRepo, researchClient, careerLLM, careerModel, researchSvc, logger)
	logger.Info("career ops agent initialised",
		zap.String("provider", careerProvider),
		zap.String("model", firstNonEmptyStr(careerModel, providerDefaultModel(cfg))))

	aivcCfg := creditcontroller.LoadConfig()
	aivcClient := creditcontroller.NewClient(aivcCfg, logger)
	creditControllerSvc := service.NewCreditControllerService(aivcClient)
	logger.Info("credit controller agent initialised",
		zap.String("mode", aivcClient.Mode()),
		zap.String("aivc_base_url", aivcCfg.BaseURL),
	)

	simproCfg := simpro.LoadConfig()
	simproClient := simpro.NewClient(simproCfg, logger)
	simproPaymentsSvc := service.NewSimproPaymentsService(simproClient)
	logger.Info("simpro payments agent initialised",
		zap.String("mode", simproClient.Mode()),
		zap.Bool("live_configured", simproClient.LiveConfigured()),
	)

	wafLabCfg := waflab.LoadConfig()
	wafLabClient := waflab.NewClient(wafLabCfg, logger)
	wafLabSvc := service.NewWAFLabServiceWithEvents(wafLabRunRepo, securityFindingEventRepo, agentRepo, wafLabCfg, wafLabClient, logger)
	seoCfg := seo.LoadConfig()
	seoSvc := service.NewSEOServiceFull(seoRunRepo, agentRepo, pool, seoCfg, logger)
	logger.Info("seo analyst initialised", zap.Bool("can_seal_tokens", seoCfg.CanSealTokens()))
	courseCfg := course.LoadConfig()
	courseProvider, courseModel := agentLLM(cfg, model.BuiltinCourseGenerator)
	courseCfg.Provider = courseProvider
	courseCfg.Model = firstNonEmptyStr(courseModel, courseCfg.Model)
	var courseLLM llm.Client
	if _, err := llmRouter.For(courseProvider); err == nil {
		courseLLM = llmRouter.Routed(courseProvider)
	}
	var courseResearcher course.Researcher
	if researchAgent != nil {
		courseResearcher = researchAgent
	}
	var courseIllus course.Illustrator
	if imageSvc.Enabled() {
		courseIllus = &courseIllustrator{images: imageSvc}
	}
	courseSvc := service.NewCourseService(courseRepo, agentRepo,
		course.NewGenerator(courseLLM, courseResearcher, courseIllus, courseCfg, logger),
		courseCfg, logger)
	courseSvc.BindTasks(taskSvc)
	logger.Info("course generator initialised",
		zap.Bool("llm", courseLLM != nil),
		zap.Bool("research", courseResearcher != nil),
		zap.Bool("images", courseCfg.Images && courseIllus != nil),
		zap.Int("max_chapters", courseCfg.MaxChapters),
		zap.Duration("chapter_budget", courseCfg.ChapterBudget),
	)
	// ─── LinkedIn Poster ────────────────────────────────────────────────────
	linkedInCfg := linkedin.LoadConfig()
	linkedInProvider, linkedInModel := agentLLM(cfg, model.BuiltinLinkedIn)
	linkedInCfg.Provider = linkedInProvider
	linkedInCfg.Model = firstNonEmptyStr(linkedInModel, linkedInCfg.Model)
	linkedInCfg.InsightsSiteURL = cfg.JobshoutComSiteURL
	var linkedInDrafter *linkedin.Drafter
	if _, err := llmRouter.For(linkedInProvider); err == nil {
		linkedInDrafter = &linkedin.Drafter{LLM: llmRouter.Routed(linkedInProvider), Cfg: linkedInCfg}
	}
	linkedInSvc := service.NewLinkedInService(repository.NewLinkedInRepository(pool), agentRepo,
		linkedin.NewClient(linkedInCfg.APIVersion), linkedInDrafter, linkedInCfg, logger)
	linkedInSvc.BindTasks(taskSvc)
	logger.Info("linkedin poster initialised",
		zap.Bool("configured", linkedInCfg.Configured()),
		zap.Bool("llm", linkedInDrafter != nil),
		zap.Bool("auto_draft", linkedInCfg.AutoDraft),
		zap.String("api_version", linkedInCfg.APIVersion),
	)

	// ─── Facebook Page Manager ──────────────────────────────────────────────
	facebookCfg := facebook.LoadConfig()
	facebookProvider, facebookModel := agentLLM(cfg, facebook.Builtin)
	facebookCfg.Provider = facebookProvider
	facebookCfg.Model = firstNonEmptyStr(facebookModel, facebookCfg.Model)
	var facebookDrafter *facebook.Drafter
	if _, err := llmRouter.For(facebookProvider); err == nil {
		facebookDrafter = &facebook.Drafter{LLM: llmRouter.Routed(facebookProvider), Cfg: facebookCfg}
	}
	facebookSvc := facebook.NewService(facebook.NewStore(pool), agentRepo, facebook.NewClient(facebookCfg.GraphVersion),
		facebookDrafter, facebookImages{images: imageSvc}, facebookCfg, logger)
	facebookSvc.BindTasks(taskSvc)
	logger.Info("facebook page manager initialised",
		zap.Bool("configured", facebookCfg.Configured()),
		zap.Bool("llm", facebookDrafter != nil),
		zap.Bool("images", imageSvc.Enabled()),
		zap.String("graph_version", facebookCfg.GraphVersion),
	)

	// ─── Video Producer ─────────────────────────────────────────────────────
	// Renders on the workstation image service (same host, gateway and secret
	// as images); the script is written here with the platform LLM.
	videoCfg := video.LoadConfig()
	videoProvider, videoModel := agentLLM(cfg, model.BuiltinVideoProducer)
	videoCfg.Provider = videoProvider
	videoCfg.Model = firstNonEmptyStr(videoModel, videoCfg.Model)
	videoCfg.BaseURL = cfg.ImageBaseURL
	videoCfg.JWTSecret = cfg.ImageJWTSecret
	videoCfg.PublicBaseURL = cfg.FrontendBaseURL
	// Gemini Omni Flash, when a launch picks it, bills this key.
	videoCfg.OmniAPIKey = cfg.GeminiAPIKey
	var videoWriter *video.Writer
	if _, err := llmRouter.For(videoProvider); err == nil {
		videoWriter = &video.Writer{LLM: llmRouter.Routed(videoProvider), Model: videoCfg.Model}
		// When the hosted provider (e.g. Gemini) blocks a benign prompt with a
		// filter no setting can disable, write the script on the local model,
		// which has none. Only reached on a block, so it loosens nothing else.
		if videoProvider != "ollama" {
			if ollama, err := llmRouter.For("ollama"); err == nil {
				videoWriter.Fallback = ollama
			}
		}
	}
	videoSvc := video.NewService(videoWriter, video.NewClient(videoCfg.BaseURL, videoCfg.JWTSecret), imgStore, videoCfg, logger)
	videoSvc.BindTasks(taskSvc)
	videoSvc.BindRuns(repository.NewVideoRunRepository(pool))
	logger.Info("video producer initialised",
		zap.Bool("configured", videoSvc.Configured()),
		zap.String("workstation", videoCfg.BaseURL),
		zap.Duration("max_runtime", videoCfg.MaxRuntime),
	)

	// ─── Marketing Email Writer ─────────────────────────────────────────────
	emailProvider, emailModel := agentLLM(cfg, model.BuiltinMarketingEmailWriter)
	var emailWriter *marketingemail.Writer
	if _, err := llmRouter.For(emailProvider); err == nil {
		emailWriter = &marketingemail.Writer{
			LLM:   marketingemail.NewClientCompleter(llmRouter.Routed(emailProvider), emailModel),
			Model: emailModel,
		}
	}
	emailDest := &marketingemail.Destinations{Integrations: integRepo, Ring: cmsClient}
	emailSvc := marketingemail.NewService(emailWriter, emailDest, logger)
	emailSvc.BindTasks(taskSvc)
	emailSvc.BindRuns(repository.NewMarketingEmailRunRepository(pool))
	if cfg.BlogCoverImages && imageSvc.Enabled() {
		emailSvc = emailSvc.WithIllustrator(&emailIllustrator{images: imageSvc})
	}
	logger.Info("marketing email writer initialised",
		zap.Bool("configured", emailSvc.Configured()),
		zap.String("provider", emailProvider),
		zap.Bool("illustrator", cfg.BlogCoverImages && imageSvc.Enabled()),
		zap.Bool("save_mail_merge_template", marketingemail.SaveTemplatesFromEnv()),
	)

	// ─── Meta Lead Analyst ──────────────────────────────────────────────────
	metaLeadCfg := metalead.LoadConfig()
	metaLeadProvider, metaLeadModel := agentLLM(cfg, model.BuiltinMetaLead)
	metaLeadCfg.Provider = metaLeadProvider
	metaLeadCfg.Model = firstNonEmptyStr(metaLeadModel, metaLeadCfg.Model)
	var metaLeadAnalyser *metalead.Analyser
	if _, err := llmRouter.For(metaLeadProvider); err == nil {
		metaLeadAnalyser = &metalead.Analyser{
			LLM:   metalead.NewClientCompleter(llmRouter.Routed(metaLeadProvider), metaLeadCfg.Model),
			Model: metaLeadCfg.Model,
		}
	}
	metaLeadSvc := metalead.NewService(
		metalead.NewRepo(pool),
		metalead.NewClient(metaLeadCfg.GraphVersion),
		metaLeadAnalyser,
		metaLeadCfg,
		logger,
	)
	metaLeadSvc.BindTasks(taskSvc)
	// Comparisons call the named provider directly: no Ollama fallback, so a
	// score is the model's own.
	metaLeadSvc.BindModels(func(provider, name string) (metalead.Completer, error) {
		c, err := llmRouter.For(provider)
		if err != nil {
			return nil, err
		}
		return metalead.NewClientCompleter(c, name), nil
	})
	logger.Info("meta lead analyst initialised",
		zap.Bool("configured", metaLeadSvc.Configured()),
		zap.Bool("can_seal_tokens", metaLeadCfg.CanSealTokens()),
		zap.Bool("llm", metaLeadAnalyser != nil),
		zap.String("graph_version", metaLeadCfg.GraphVersion),
	)

	// ─── Internet phone ─────────────────────────────────────────────────────
	// Off unless PHONE_ENABLED is true.
	phoneStore := phone.NewRepo(pool)
	phoneOn := strings.EqualFold(os.Getenv("PHONE_ENABLED"), "true")
	phoneHub := phone.NewHub(phoneStore, 25*time.Second, logger)
	// PHONE_RECONNECT_ENABLED: a call survives a change of network.
	if strings.EqualFold(os.Getenv("PHONE_RECONNECT_ENABLED"), "true") {
		phoneHub.Keep(30 * time.Second)
	}
	// PHONE_TURN_ENABLED: calls between networks, through deploy/turn.
	if turn, err := phone.LoadTURN(); err != nil {
		logger.Error("phone: TURN is misconfigured and stays off", zap.Error(err))
	} else {
		phoneHub.UseTURN(turn)
	}
	phoneHandler := phone.NewHandler(phoneOn, phoneStore, phoneHub, logger)
	// PHONE_WEB_PUSH_ENABLED: calls also ring browsers in which JobShout is closed.
	if push, err := phone.LoadWebPush(pool, logger); err != nil {
		logger.Error("phone: ringing closed browsers is misconfigured and stays off", zap.Error(err))
	} else {
		phoneHandler.UseWebPush(push)
	}
	if phoneOn {
		if err := phoneStore.CloseLost(ctx); err != nil {
			logger.Warn("phone: closing calls left open", zap.Error(err))
		}
	}

	// ─── AI Receptionist ────────────────────────────────────────────────────
	// Off unless RECEPTIONIST_ENABLED is true and RECEPTIONIST_VOICE_SECRET is
	// set, and then only in the workspaces RECEPTIONIST_ORGS names ("*" is all). Only our own Ollama may answer callers, whatever the org routes to.
	receptionistCfg := receptionist.LoadConfig()
	var receptionistLLM receptionist.Completer
	if c, err := llmRouter.For("ollama"); err == nil && !receptionist.HostedOllama(cfg.OllamaBaseURL) {
		receptionistLLM = receptionist.ModelClient{Client: c, Model: receptionistCfg.Model}
	}
	receptionistSvc := receptionist.NewService(receptionist.NewRepo(pool), receptionistLLM, receptionistCfg, logger)
	if receptionistLLM != nil {
		receptionistSvc.UseEmbedder(llm.NewOllamaEmbedderWithAuth(cfg.OllamaBaseURL, receptionist.EmbedModel, 768, cfg.OllamaJWTSecret))
	}
	if phoneOn {
		receptionistSvc.UsePhone(phoneHandler)
	}
	receptionistHandler := receptionist.NewHandler(receptionistSvc)

	// ─── GPU Price Agent ────────────────────────────────────────────────────
	gpuPriceSvc := gpuprice.NewService(gpuprice.NewRepo(pool), gpuprice.NewOpsAPI(integRepo), gpuprice.OrgsFromEnv(), logger)
	gpuPriceHandler := gpuprice.NewHandler(gpuPriceSvc)

	go receptionistSvc.KeepWarm(ctx)
	logger.Info("ai receptionist initialised",
		zap.Bool("enabled", receptionistCfg.Enabled()),
		zap.Bool("llm", receptionistLLM != nil),
		zap.String("model", receptionistCfg.Model),
	)

	secretsRotCfg := secretsrot.LoadConfig()
	secretsRotSvc := service.NewSecretsRotationService(secretsRotRunRepo, agentRepo, secretsRotCfg, logger)
	logger.Info("secrets rotation agent initialised",
		zap.Bool("enabled", secretsRotCfg.Enabled()),
		zap.String("vault_addr", secretsRotCfg.Addr),
	)
	linuxPatchCfg := linuxpatch.LoadConfig()
	linuxPatchProvider, linuxPatchModel := agentLLM(cfg, model.BuiltinLinuxPatch)
	linuxPatchCfg.Model = linuxPatchModel
	var patchLLM llm.Client
	if c, err := llmRouter.For(linuxPatchProvider); err == nil {
		patchLLM = c
	}
	linuxPatchSvc := service.NewLinuxPatchService(linuxPatchRunRepo, agentRepo, linuxPatchCfg, secretsRotCfg, patchLLM, logger)
	logger.Info("linux patch agent initialised",
		zap.Bool("ssh_auth", linuxPatchCfg.HasAuth()),
		zap.Bool("vault", secretsRotCfg.Enabled()),
		zap.Bool("llm", patchLLM != nil),
	)
	logger.Info("waf efficacy lab initialised",
		zap.Bool("enabled", wafLabClient.Enabled()),
		zap.String("base_url", wafLabCfg.BaseURL),
		zap.Bool("cloudflare", waflab.CloudflareConfigured()),
	)

	wslMCPCfg := wslproxymcp.LoadConfig()
	wslMCPClient := wslproxymcp.NewClient(wslMCPCfg)
	// Rules are read (and, with MCP tools off, written) over the admin API
	// with the WAF lab's wslproxy credentials.
	abTestClient := abtest.NewClient(wslMCPClient, wafLabClient)
	abTestSvc := service.NewABTestService(abTestClient)
	logger.Info("ab testing agent initialised",
		zap.Bool("mcp_enabled", wslMCPClient.Enabled()),
		zap.String("mcp_base_url", wslMCPCfg.BaseURL),
		zap.Bool("admin_api_enabled", wafLabClient.Enabled()),
		zap.Bool("live_configured", abTestClient.LiveConfigured()),
	)

	marketingSvc := marketingmanager.NewFromEnv(integRepo)
	logger.Info("marketing manager initialised",
		zap.Bool("ring_workspace", marketingSvc.RingConfigured()),
		zap.Bool("live_send_allowed", marketingSvc.AllowLiveSend),
		zap.Int("ring_test_recipients", len(marketingSvc.Ring.TestRecipients)),
		zap.Int("ring_orgs", len(marketingSvc.Ring.Orgs)),
	)
	// Its chat tools live with the agent (marketingmanager/chattools).
	agentmodule.SetToolInstaller(model.BuiltinMarketingManager, mmchattools.Installer(marketingSvc))
	// Meta Lead Analyst reuses the same OpsAPI marketing/CRM workspace for contact sync.
	metaLeadSvc.BindCRM(&metalead.MarketingCRM{MM: marketingSvc})
	logger.Info("meta lead CRM sync wired to OpsAPI marketing workspace")

	// All specialists are wired this way: own package, then one Register call.
	// A new agent does not need significant platform changes — register it.
	agentmodules.Register(agentmodules.Deps{
		Career:           careerSvc,
		Research:         researchSvc,
		Blog:             blogSvc,
		Mail:             mailSvc,
		Pentest:          pentestSvc,
		Reviews:          reviewSvc,
		Images:           imageSvc,
		CreditController: aivcClient,
		Simpro:           simproClient,
		WAFLab:           wafLabSvc,
		ABTest:           abTestClient,
		SEO:              seoSvc,
		SecretsRotation:  secretsRotSvc,
		LinuxPatch:       linuxPatchSvc,
		Course:           courseSvc,
		LinkedIn:         linkedInSvc,
		Facebook:         facebookSvc,
		CompanyWeb:       companyweb.ClientRunner{Client: researchClient},
		Video:            videoSvc,
		MarketingEmail:   emailSvc,
		Marketing:        marketingSvc,
		MetaLead:         metaLeadSvc,
		Receptionist:     receptionistSvc,
		GPUPrice:         gpuPriceSvc,
		// JobShout.com marketplace AI — heuristic always works; LLM wrap later.
		ProposalGen:      proposalgen.Heuristic{},
		ProjectBreakdown: projectbreakdown.Heuristic{},
		TalentMatch:      talentmatch.Heuristic{},
		FreelancerAssist: freelancerassist.Heuristic{},
		HiringAssist:     hiringassist.Heuristic{},
		TeamBuilder:      teambuilder.Heuristic{},
		SkillGap:         skillgap.Heuristic{},
		InterviewPrep:    interviewprep.Heuristic{},
	})
	receptionistSvc.EnsureAgents(ctx, agentRepo)
	gpuPriceSvc.EnsureAgents(ctx, agentRepo)

	// ─── Autonomous agent engine ────────────────────────────────────────────
	autonomousExec := executor.NewAutonomousExecutor(goNativeExec, llmRouter, memoryRepo, goalRepo, logger).WithAutoSelect(autoSelector)
	memorySvc := service.NewMemoryService(memoryRepo, logger)
	goalSvc := service.NewGoalService(goalRepo, agentRepo, toolPermRepo, autonomousExec, logger)
	multiAgentSvc := service.NewMultiAgentService(multiAgentRepo, agentRepo, toolPermRepo, goalRepo, autonomousExec, logger)
	sprintSvc := service.NewSprintService(sprintRepo)

	// ─── Integration framework ──────────────────────────────────────────────
	adapterRegistry := integ.NewRegistry()
	adapterRegistry.RegisterTask("jira", jiraAdapter.NewAdapter)
	adapterRegistry.RegisterTask("github", githubAdapter.NewAdapter)
	adapterRegistry.RegisterNotification("slack", slackAdapter.NewAdapter)
	adapterRegistry.RegisterNotification("teams", teamsAdapter.NewAdapter)
	adapterRegistry.RegisterNotification("email", emailAdapter.NewAdapter)

	eventBus := integ.NewBus()
	integSvc := service.NewIntegrationService(integRepo, linkRepo, syncLogRepo, adapterRegistry, logger, secretBox.Enabled())
	notifSvc := service.NewNotificationService(notifConfigRepo, adapterRegistry, logger)
	receptionistSvc.UseCRM(&receptionist.OpsCRM{MM: marketingSvc})
	receptionistSvc.UseAlerts(notifConfigRepo, adapterRegistry.GetNotification)
	receptionistSvc.RunJobs(ctx)

	// Phase 1: make the org's configured integrations agent-callable. These
	// tools resolve the calling org (from the execution context) to its own
	// Jira/GitHub/Slack/Teams/Email credentials at call time, so agents can act
	// on external systems inside the ReAct loop — not just background sync.
	for _, it := range tools.NewIntegrationTools(integRepo, notifConfigRepo, adapterRegistry) {
		toolRegistry.Register(it)
	}
	logger.Info("integration tools registered", zap.Int("count", 7))

	// Property PA: opsapi_get / opsapi_post read and write the org's OpsAPI
	// workspace (the system of record) with the org's own "opsapi"
	// integration credentials. The model supplies only an allow-listed path.
	for _, it := range tools.NewOpsAPITools(integRepo, agentRepo) {
		toolRegistry.Register(it)
	}

	// Phase 1.2: make the org's configured MCP (Model Context Protocol) servers
	// agent-callable. mcp_list_tools and mcp_call resolve the calling org (from
	// the execution context) to its own enabled MCP servers at call time, so
	// agents can discover and invoke any MCP tool inside the ReAct loop.
	mcpSvc := service.NewMCPService(mcpRepo, logger, secretBox.Enabled())
	for _, it := range tools.NewMCPTools(mcpRepo) {
		toolRegistry.Register(it)
	}
	logger.Info("mcp tools registered", zap.Int("count", 2))

	budgetAlertDispatcher := service.NewBudgetAlertDispatcher(notifSvc, logger)
	_ = budgetAlertDispatcher // available for governance service to dispatch budget alerts
	go notifSvc.StartSubscriber(ctx, eventBus)

	// Phase 3: human-in-the-loop approvals. The approval service is both the
	// executor's approval gate (it decides which tool calls pause and records the
	// pending approval + manager notification) and the resume driver for
	// approve/reject decisions. Wire it as the go-native executor's gate now that
	// notifSvc exists; the gate is read at run time, so setting it post-construction
	// is safe and keeps runs default-off when no rule is configured.
	// Decisions resume the paused run in the background and write the outcome
	// to the execution and its task run; RunRecovery picks up resumes a restart
	// interrupted. The sidecar engines (LangChain/LangGraph) cannot pause, so
	// they refuse agents that have gated tools instead of bypassing the gate.
	approvalSvc := service.NewApprovalService(approvalRepo, execSvc, agentRepo, userRepo, goNativeExec, notifSvc, taskRunSvc, logger)
	goNativeExec.WithApprovalGate(approvalSvc)
	engineRouter.WithApprovalGate(approvalSvc)
	go approvalSvc.RunRecovery(ctx, 5*time.Minute)
	logger.Info("human-in-the-loop approvals initialised")
	logger.Info("integration framework initialised",
		zap.Int("task_adapters", 2),
		zap.Int("notification_adapters", 3),
	)

	// ─── Chat agent (tool-calling loop over platform tools) ─────────────────
	var knowledgeSearch tools.KnowledgeSearcher
	if knowledgeChunkRepo != nil {
		knowledgeSearch = knowledgeChunkRepo
	}
	var toolEmbedder tools.Embedder
	if embedder != nil {
		toolEmbedder = embedder
	}
	platformReg := platformtools.NewRegistryWithTools(platformtools.Deps{
		Agents:          agentSvc,
		Exec:            execSvc,
		Workflows:       workflowSvc,
		Tasks:           taskSvc,
		Projects:        projectSvc,
		Goals:           goalSvc,
		Research:        researchSvc,
		Blog:            blogSvc,
		Pentest:         pentestSvc,
		Images:          imageSvc,
		Reviews:         reviewSvc,
		Mail:            mailSvc,
		Career:          careerSvc,
		MultiAgent:      multiAgentSvc,
		Sprints:         sprintSvc,
		Plugins:         pluginSvc,
		MCP:             mcpSvc,
		Integrations:    integSvc,
		Notifications:   notifSvc,
		Approvals:       approvalSvc,
		Analytics:       analyticsSvc,
		Leaderboard:     leaderboardSvc,
		Governance:      govSvc,
		RBAC:            rbacSvc,
		Scheduler:       schedulerRepo,
		Skills:          skillRepo,
		LLMProviders:    llmProviderRepo,
		Audit:           auditRepo,
		Sessions:        sessionRepo,
		Knowledge:       knowledgeIngestSvc,
		KnowledgeSearch: knowledgeSearch,
		Embedder:        toolEmbedder,
		Pool:            pool,
		Memory:          memorySvc,
		Launch:          launchSvc,
	})
	chatGuard := platformtools.NewGuard(rbacSvc, govSvc)
	chatAgent := chatagent.New(chatClient, platformReg, chatGuard, memorySvc, logger)
	chatSvc := chatsvc.NewChatService(chatRepo, chatAgent, logger)
	chatRouterSvc := chatsvc.NewChatRouterService(chatAgent, logger)
	logger.Info("chat agent initialised", zap.Int("platform_tools", len(platformReg.Names())))
	if chatClient != nil {
		if !chatClient.SupportsTools() {
			logger.Warn("chat agent: model has no native tool-calling — using ReAct fallback",
				zap.String("provider", chatClient.ProviderName()),
				zap.String("model", llm.SanitizeChatModel(cfg.ChatModel)))
		} else {
			logger.Info("chat agent: native tool-calling active",
				zap.String("provider", chatClient.ProviderName()),
				zap.String("model", llm.SanitizeChatModel(cfg.ChatModel)))
		}
	}

	// ─── Telegram bot (conditional on config) ───────────────────────────────
	// Telegram uses a deterministic session per chat ID, separate from web.
	var telegramSvc service.TelegramService
	var tgBot *telegramBot.BotClient
	if cfg.TelegramBotToken != "" {
		tgBot = telegramBot.NewBotClient(cfg.TelegramBotToken)
		telegramSvc = service.NewTelegramService(
			tgBot, telegramRepo, chatSvc,
			cfg.TelegramRatePerMin, cfg.FrontendBaseURL, logger,
		)
		if cfg.TelegramWebhookURL != "" {
			go func() {
				if err := tgBot.SetWebhook(ctx, cfg.TelegramWebhookURL, cfg.TelegramSecretToken); err != nil {
					logger.Warn("failed to register telegram webhook", zap.Error(err))
				} else {
					logger.Info("telegram webhook registered", zap.String("url", cfg.TelegramWebhookURL))
				}
			}()
		}
		logger.Info("Telegram bot initialised")
	}

	// ─── Bridge client (SSE streaming) ──────────────────────────────────────
	var bridgeClient *bridge.Client
	if cfg.PythonSidecarURL != "" {
		bridgeClient = bridge.NewClient(cfg.PythonSidecarURL, cfg.PythonSidecarSecret, logger)
	}

	// ─── Uploads ─────────────────────────────────────────────────────────────
	// The MinIO client itself is built earlier, where image storage needs it.
	var uploadHandler *handler.UploadHandler
	if minioClient != nil {
		uploadHandler = handler.NewUploadHandler(minioClient, cfg.MinIOBucketAvatars, logger)
	}

	// ─── Handlers ────────────────────────────────────────────────────────────
	authHandler := handler.NewAuthHandler(authSvc, cfg.FrontendBaseURL)
	imageHandler := handler.NewImageHandler(imageSvc)
	agentHandler := handler.NewAgentHandler(agentSvc)
	agentPackHandler := handler.NewAgentPackHandler(agentPackSvc, rbacSvc)
	projectHandler := handler.NewProjectHandler(projectSvc)
	taskHandler := handler.NewTaskHandler(taskSvc, launchSvc)
	taskControlHandler := handler.NewTaskControlHandler(taskSvc, projectRepo, taskRunSvc, auditRepo, logger)
	taskControlHandler.SetJobs(jobsKit.svc)
	taskHandler.SetControls(taskControlHandler)
	// Every specialist in the registry (filled above) and the generic agent
	// run get a driver, so their jobs can be stopped, paused and retried.
	jobdrivers.RegisterAgents(jobdrivers.Deps{Runs: taskRunSvc, Launcher: launchSvc, Board: taskSvc})
	jobdrivers.RegisterRuns(jobdrivers.RunDeps{Workflows: workflowSvc, Goals: goalSvc, MultiAgent: multiAgentSvc})
	jobHandler := handler.NewJobHandler(jobsKit.svc, auditRepo, logger)
	agentSchemaHandler := handler.NewAgentSchemaHandler()
	taskRunHandler := handler.NewTaskRunHandler(taskRunSvc)
	orgHandler := handler.NewOrganizationHandler(orgRepo)
	marketplaceHandler := handler.NewMarketplaceHandler(pool, agentSvc, logger)
	knowledgeHandler := handler.NewKnowledgeHandler(pool, knowledgeIngestSvc, logger)
	// Property PA: install/upgrade the Seller PA and Manager PA agents per org.
	propertyPAHandler := handler.NewPropertyPAHandler(&propertypa.Installer{
		Agents:    repository.NewPAAgentStore(pool, agentRepo),
		Tools:     toolPermRepo,
		Approvals: approvalRepo,
		Skills:    skillRepo,
		HasTool: func(name string) bool {
			_, ok := toolRegistry.Get(name)
			return ok
		},
	}, logger)
	metricsHandler := handler.NewMetricsHandler(pool, logger)
	wsHandler := handler.NewWSHandler(hub, logger)
	execHandler := handler.NewExecutionHandler(execSvc)
	workflowHandler := handler.NewWorkflowHandler(workflowSvc)
	engineHandler := handler.NewEngineHandler(lcClient, lgClient, logger)
	pluginHandler := handler.NewPluginHandler(pluginSvc)
	streamHandler := handler.NewStreamHandler(bridgeClient, logger)
	llmProviderHandler := handler.NewLLMProviderHandler(llmProviderRepo, llmRouter, cfg.AutoModelSelection)
	llmProviderHandler.SetInternalModels(cfg.LLMInternalModels)
	modelAccessHandler := handler.NewModelAccessHandler(accessSvc, modelAccessRepo,
		billing.NewStripe(cfg.StripeSecretKey, cfg.StripeWebhookSecret, billing.ParsePrices(cfg.StripePrices)),
		keyTester(cfg), cfg.FrontendBaseURL, logger).
		WithAlternatives(modelCatalog(llmRouter, imageRouter), modelerr.ParseTiers(cfg.ModelTiers))
	llmProviderHandler.OnChange(orgResolver.Invalidate)
	llmRoutingHandler := handler.NewLLMRoutingHandler(orgRoutingRepo, llmProviderRepo, orgResolver)
	schedulerHandler := handler.NewSchedulerHandler(schedulerRepo)
	sessionHandler := handler.NewSessionHandler(sessionRepo)
	integHandler := handler.NewIntegrationHandler(integSvc)
	mcpHandler := handler.NewMCPHandler(mcpSvc)
	notifHandler := handler.NewNotificationHandler(notifSvc)
	approvalHandler := handler.NewApprovalHandler(approvalSvc)
	webhookHandler := handler.NewWebhookHandler(integRepo, linkRepo, logger)
	governanceHandler := handler.NewGovernanceHandler(govSvc)
	analyticsHandler := handler.NewAnalyticsHandler(analyticsSvc)
	llmBenchHandler := handler.NewLLMBenchmarkHandler(llmBenchRepo)
	rbacHandler := handler.NewRBACHandler(rbacSvc)
	ssoHandler := handler.NewSSOHandler(ssoSvc, jwtSvc)
	auditHandler := handler.NewAuditHandler(auditRepo)
	pricingHandler := handler.NewPricingHandler(pricingRepo)
	usageHandler := handler.NewUsageHandler(usageKit.repo, usageKit.book, usageKit.fx,
		accessSvc.IsPlatformAdmin, cfg.UsageShowProviderCost, logger)
	agentCostHandler := handler.NewAgentCostHandler(&agentcost.Service{
		Store:      repository.NewAgentCostRepository(pool),
		Book:       usageKit.book,
		FX:         usageKit.fx,
		Resolve:    agentCostResolver(cfg, imageSvc, videoSvc),
		Catalog:    agentCostCatalog(llmRouter),
		Tier:       modelerr.ParseTiers(cfg.ModelTiers).Name,
		CreditGBP:  cfg.UsageCreditGBP,
		ConfirmGBP: cfg.AgentCostConfirmGBP,
	}, agentSvc.GetByID, usageHandler, logger)
	leaderboardHandler := handler.NewLeaderboardHandler(leaderboardSvc)
	blogHandler := handler.NewBlogHandler(blogSvc).WithInsightsSiteURL(cfg.JobshoutComSiteURL).
		WithWebsiteDefaults(cfg.OpsAPIBaseURL, secretBox.Enabled())
	researchHandler := handler.NewResearchHandler(researchSvc)
	pentestHandler := handler.NewPentestHandler(pentestSvc)
	reviewHandler := handler.NewReviewHandler(reviewSvc)
	mailHandler := handler.NewMailHandler(mailSvc, mailCfg.FrontendBaseURL)
	careerHandler := handler.NewCareerHandler(careerSvc)
	creditControllerHandler := handler.NewCreditControllerHandler(creditControllerSvc)
	simproPaymentsHandler := handler.NewSimproPaymentsHandler(simproPaymentsSvc)
	wafLabHandler := handler.NewWAFLabHandler(wafLabSvc)
	seoHandler := handler.NewSEOHandler(seoSvc)
	courseHandler := handler.NewCourseHandler(courseSvc)
	videoHandler := handler.NewVideoHandler(videoSvc)
	marketingEmailHandler := handler.NewMarketingEmailHandler(emailSvc)
	linkedInHandler := handler.NewLinkedInHandler(linkedInSvc, cfg.FrontendBaseURL)
	facebookHandler := facebook.NewHandler(facebookSvc, cfg.FrontendBaseURL)
	secretsRotHandler := handler.NewSecretsRotationHandler(secretsRotSvc)
	linuxPatchHandler := handler.NewLinuxPatchHandler(linuxPatchSvc)
	abTestHandler := handler.NewABTestHandler(abTestSvc)

	// Chat, goal, multi-agent, and Telegram handlers
	chatHandler := handler.NewChatHandler(chatSvc)
	chatRouterHandler := handler.NewChatRouterHandler(chatRouterSvc)
	goalHandler := handler.NewGoalHandler(goalSvc)
	multiAgentHandler := handler.NewMultiAgentHandler(multiAgentSvc)
	sprintHandler := handler.NewSprintHandler(sprintSvc)
	skillHandler := handler.NewSkillHandler(skillRepo)
	var telegramHandler *handler.TelegramHandler
	if telegramSvc != nil {
		telegramHandler = handler.NewTelegramHandler(telegramSvc, cfg.TelegramSecretToken, logger)
	}

	// Agent selector
	agentSelector := selector.New(pool, logger)
	selectorHandler := handler.NewSelectorHandler(agentSelector)

	// Org API keys (service principals, e.g. OpsAPI). The auth middleware
	// accepts "Bearer jsk_..." alongside JWTs; a key may only call the
	// allow-listed routes its scopes cover (middleware.APIKeyRouteScope).
	apiKeySvc := apikey.NewService(repository.NewAPIKeyRepository(pool))
	apiKeyHandler := handler.NewAPIKeyHandler(apiKeySvc)
	webhookEndpointHandler := handler.NewWebhookEndpointHandler(webhookRepo, webhookDisp)

	// Auth middleware
	requireAuth := middleware.RequireAuthOrAPIKey(jwtSvc, apiKeySvc)

	r := chi.NewRouter()
	root := r // the whole API, for matching a request's route early

	// Global middleware
	r.Use(chimiddleware.RequestID)
	r.Use(chimiddleware.RealIP)
	r.Use(chimiddleware.Recoverer)
	r.Use(requestTimeout)

	// CORS
	corsHandler := cors.New(cors.Options{
		AllowedOrigins:   cfg.CORSOrigins,
		AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "X-Request-ID"},
		ExposedHeaders:   []string{"X-Request-ID", "Content-Disposition", "X-Agent-Pack-Warnings"},
		AllowCredentials: true,
		MaxAge:           300,
	})
	r.Use(corsHandler.Handler)

	// Health check — version/env/git_sha/build_id/deployed_at feed the sidebar deploy identity.
	r.Get("/health", handler.Health(pool, handler.RuntimeInfo{
		Version:    resolveVersion(),
		Env:        strings.TrimSpace(os.Getenv("APP_ENV")),
		GitSHA:     resolveGitSHA(),
		BuildID:    resolveBuildID(),
		DeployedAt: resolveDeployedAt(),
	}))

	// Prometheus metrics endpoint
	r.Handle("/metrics", promhttp.Handler())

	metaLeadHandler := handler.NewMetaLeadHandler(metaLeadSvc)

	// Public webhook endpoints (no auth — verified by HMAC/secret token)
	r.Route("/webhooks", func(r chi.Router) {
		r.Post("/jira/{integrationID}", webhookHandler.Jira)
		r.Post("/github/{integrationID}", webhookHandler.GitHub)
		if telegramHandler != nil {
			r.Post("/telegram", telegramHandler.Webhook)
		}
		r.Get("/meta", metaLeadHandler.WebhookVerify)
		r.Post("/meta", metaLeadHandler.WebhookReceive)
	})

	// API v1 routes
	r.Route("/api/v1", func(r chi.Router) {
		// Live phone calls, from voice-service/ (its own signed tokens).
		r.Route("/receptionist-voice", receptionistHandler.VoiceRoutes)
		// A customer's page, with the link a business gave them.
		r.Route("/call-link", receptionistHandler.LinkRoutes)
		// A browser's phone line, with a single-use ticket.
		r.Get("/phone-line", phoneHandler.Socket)

		// Public auth routes
		r.Post("/auth/register", authHandler.Register)
		r.Post("/auth/login", authHandler.Login)
		r.Post("/auth/refresh", authHandler.Refresh)
		r.Get("/auth/google/status", authHandler.GoogleStatus)
		r.Get("/auth/google/start", authHandler.GoogleStart)
		r.Get("/auth/google/callback", authHandler.GoogleCallback)
		r.Post("/auth/google/complete", authHandler.GoogleComplete)
		r.Post("/auth/logout", authHandler.Logout)
		r.Get("/auth/apple/status", authHandler.AppleStatus)
		r.Post("/auth/apple/nonce", authHandler.AppleNonce)
		r.Post("/auth/apple", authHandler.AppleSignIn)
		// Other "Continue with …" providers (LinkedIn, …), web redirect flow.
		r.Get("/auth/providers", authHandler.SignInProviders)
		r.Get("/auth/linkedin/status", authHandler.SocialStatus(socialauth.LinkedIn))
		r.Get("/auth/linkedin/start", authHandler.SocialStart(socialauth.LinkedIn))
		r.Get("/auth/linkedin/callback", authHandler.SocialCallback(socialauth.LinkedIn))
		r.Post("/auth/linkedin/complete", authHandler.SocialComplete(socialauth.LinkedIn))
		// Web Sign in with Apple. Apple returns with a form POST. Its status
		// is in /auth/providers: /auth/apple/status is the native flow's.
		r.Get("/auth/apple/start", authHandler.SocialStart(socialauth.Apple))
		r.Post("/auth/apple/callback", authHandler.SocialCallback(socialauth.Apple))
		r.Post("/auth/apple/complete", authHandler.SocialComplete(socialauth.Apple))
		// Login with OpsAPI. OpsAPI returns to the web's /auth/callback, which
		// forwards here (next.config redirects).
		r.Get("/auth/opsapi/status", authHandler.SocialStatus(socialauth.OpsAPI))
		r.Get("/auth/opsapi/start", authHandler.SocialStart(socialauth.OpsAPI))
		r.Get("/auth/opsapi/callback", authHandler.SocialCallback(socialauth.OpsAPI))
		r.Post("/auth/opsapi/complete", authHandler.SocialComplete(socialauth.OpsAPI))
		// Google redirects the browser here with ?code=&state= — no JWT.
		r.Get("/mail/connection/oauth/callback", mailHandler.OAuthCallback)
		// LinkedIn redirects the browser here with ?code=&state= — no JWT.
		r.Get("/linkedin/oauth/callback", linkedInHandler.OAuthCallback)
		// Facebook redirects the browser here with ?code=&state= — no JWT.
		r.Get("/facebook/oauth/callback", facebookHandler.OAuthCallback)

		// Generated images are public. Keys embed UUIDs so they are not
		// enumerable, and Cache-Control already marks them immutable. Auth
		// would break opsapi's featured-image preview and any public site
		// that loads the cover with a plain <img> (no Authorization header).
		r.Get("/images/file/*", imageHandler.Serve)

		// A shared Video Producer video, for the public watch page /v/<id>.
		// The random share slug is the capability; the owner can turn it off.
		r.Get("/public/videos/{shareID}", videoHandler.PublicVideo)

		// Stripe calls this; the signature is its authentication. It is the
		// only way a paid subscription becomes active.
		r.Post("/billing/stripe/webhook", modelAccessHandler.StripeWebhook)

		// Protected routes
		r.Group(func(r chi.Router) {
			r.Use(requireAuth)
			// What GetRole answers: the roles held now, never the token's.
			r.Use(middleware.LiveRole(rbacSvc, logger))
			// Attributes the request (and its AI calls) to its user and records
			// one usage event per meaningful request (internal/usage).
			r.Use(usage.HTTPMiddleware(middleware.GetUserID, middleware.GetOrgID, middleware.IsAPIKey))
			// One-off actions that do work show in Tasks (jobs_wiring.go).
			r.Use(jobs.QuickActions(routeMatcher(root), quickActions))

			// Running an agent takes agents:execute, as it does in chat. Runs
			// guards a specialist's whole group and lets reading through.
			canRun := middleware.RequirePermission(rbacSvc, model.PermAgentsExecute)
			runs := middleware.RequireRunPermission(rbacSvc)
			// can is any other permission; owns keeps a route inside the
			// caller's workspace. access_test.go fails on a route with neither.
			can := func(perms ...string) func(http.Handler) http.Handler {
				return middleware.RequireAnyPermission(rbacSvc, perms...)
			}
			owns := middleware.NewOwnership(pool)
			// A specialist's run names its agent and board task in the body.
			ownRun := owns.Body("agent_id=agent", "task_id=task")

			r.Get("/auth/me", authHandler.GetMe)
			r.Patch("/auth/me", authHandler.UpdateProfile)
			r.Post("/auth/logout-all", authHandler.LogoutAll)
			r.Get("/devices", authHandler.ListDevices)
			r.Delete("/devices/{deviceID}", authHandler.RevokeDevice)
			r.Put("/devices/{deviceID}/push", authHandler.SetDevicePush)

			// Agents
			r.Route("/agents", func(r chi.Router) {
				r.Get("/", agentHandler.List)
				r.With(can(model.PermAgentsCreate), owns.Body("manager_id=agent")).Post("/", agentHandler.Create)
				r.Group(func(r chi.Router) {
					r.Use(middleware.RequireAnyPermission(rbacSvc, model.PermAgentsCreate, model.PermAgentsUpdate))
					r.Post("/import/preview", agentPackHandler.Preview)
					r.Post("/import", agentPackHandler.Import)
				})
				r.Route("/{agentID}", func(r chi.Router) {
					r.Use(owns.Path("agent", "agentID"))
					r.Get("/", agentHandler.GetByID)
					r.With(can(model.PermAgentsUpdate), owns.Body("manager_id=agent")).Put("/", agentHandler.Update)
					r.With(can(model.PermAgentsDelete)).Delete("/", agentHandler.Delete)
					r.With(can(model.PermAgentsUpdate)).Patch("/status", agentHandler.UpdateStatus)
					r.With(middleware.RequirePermission(rbacSvc, model.PermAgentsCreate)).Post("/clone", agentHandler.Clone)
					r.With(middleware.RequirePermission(rbacSvc, model.PermAgentsRead)).Get("/export", agentPackHandler.Export)
					r.With(middleware.RequireAnyPermission(rbacSvc, model.PermAgentsCreate, model.PermAgentsDelete)).Post("/import/undo", agentPackHandler.Undo)

					// Which models the agent runs on and what its runs cost.
					r.Get("/cost/models", agentCostHandler.Models)
					r.Post("/estimate", agentCostHandler.Estimate)
					r.Get("/usage", agentCostHandler.Usage)
					r.Get("/cost/runs/{taskID}", agentCostHandler.Run)

					// Agent LLM execution
					r.With(canRun).Post("/execute", execHandler.Execute)
					r.Get("/executions", execHandler.ListByAgent)

					// Autonomous agent goals
					r.Route("/goals", func(r chi.Router) {
						r.Get("/", goalHandler.ListGoals)
						r.With(canRun).Post("/", goalHandler.CreateGoal)
					})
				})
			})

			// Goal lookup by ID
			r.With(owns.Path("goal", "goalID")).Get("/goals/{goalID}", goalHandler.GetGoal)

			// Agent execution lookup by ID (standalone) + trace endpoints
			r.With(owns.Path("execution", "executionID")).Get("/executions/{executionID}", execHandler.GetExecution)
			r.With(owns.Path("execution", "executionID")).Get("/executions/{executionID}/langchain-traces", execHandler.ListLangChainTraces)
			r.With(owns.Path("execution", "executionID")).Get("/executions/{executionID}/langgraph-snapshots", execHandler.ListLangGraphSnapshots)

			// Execution engines
			r.Get("/engines", engineHandler.List)
			r.Get("/engines/health", engineHandler.Health)

			// Projects
			r.Route("/projects", func(r chi.Router) {
				r.Get("/", projectHandler.List)
				r.With(can(model.PermProjectsCreate)).Post("/", projectHandler.Create)
				r.Route("/{projectID}", func(r chi.Router) {
					r.Use(owns.Path("project", "projectID"))
					r.Get("/", projectHandler.GetByID)
					r.With(can(model.PermProjectsUpdate)).Put("/", projectHandler.Update)
					r.With(can(model.PermProjectsDelete)).Delete("/", projectHandler.Delete)
					// Nested tasks route: rewrites project_id from URL path to query param
					r.Get("/tasks", func(w http.ResponseWriter, r *http.Request) {
						projectID := chi.URLParam(r, "projectID")
						q := r.URL.Query()
						q.Set("project_id", projectID)
						r.URL.RawQuery = q.Encode()
						taskHandler.List(w, r)
					})
				})
			})

			// Tasks menu: every piece of work a user started (jobs).
			r.Route("/jobs", func(r chi.Router) {
				r.Get("/", jobHandler.List)
				r.Get("/summary", jobHandler.Summary)
				r.Get("/throughput", jobHandler.Throughput)
				r.Get("/agents", jobHandler.UsageByAgent)
				r.With(canRun).Post("/bulk", jobHandler.Bulk)
				r.Post("/clear-completed", jobHandler.ClearCompleted)
				r.Route("/{jobID}", func(r chi.Router) {
					r.Get("/", jobHandler.Get)
					r.Delete("/", jobHandler.Delete)
					r.Get("/events", jobHandler.Events)
					r.Post("/pause", jobHandler.Pause)
					r.With(canRun).Post("/resume", jobHandler.Resume)
					r.Post("/stop", jobHandler.Stop)
					r.With(canRun).Post("/retry", jobHandler.Retry)
				})
			})

			// Tasks
			r.Get("/agent-schemas", agentSchemaHandler.List)
			r.Get("/agent-schemas/generic", agentSchemaHandler.Generic)
			r.Route("/tasks", func(r chi.Router) {
				r.With(owns.Query("project", "project_id")).Get("/", taskHandler.List)
				r.With(can(model.PermTasksCreate), owns.Body("project_id=project", "parent_id=task", "assigned_agent_id=agent", "assigned_user_id=user")).Post("/", taskHandler.Create)
				r.With(canRun).Post("/launch", taskHandler.Launch)
				r.Route("/{taskID}", func(r chi.Router) {
					r.Use(owns.Path("task", "taskID"))
					r.Get("/", taskHandler.GetByID)
					r.With(can(model.PermTasksUpdate), owns.Body("assigned_agent_id=agent", "assigned_user_id=user")).Put("/", taskHandler.Update)
					// Stops an active run first. The handler lets admins delete any
					// task and others only their own.
					r.With(can(model.PermTasksDelete, model.PermTasksUpdate)).Delete("/", taskControlHandler.Delete)
					r.With(can(model.PermTasksUpdate)).Post("/pause", taskControlHandler.Pause)
					r.With(canRun).Post("/resume", taskControlHandler.Resume)
					r.With(can(model.PermTasksUpdate)).Post("/stop", taskControlHandler.Stop)
					// A stalled card: run its agent again, or send it back to todo.
					r.With(canRun).Post("/retry", taskControlHandler.Retry)
					r.With(can(model.PermTasksUpdate)).Post("/cancel", taskControlHandler.Cancel)
					r.With(can(model.PermTasksUpdate)).Patch("/transition", taskHandler.Transition)
					r.With(can(model.PermTasksUpdate)).Put("/position", taskHandler.Reorder)
					r.Get("/comments", taskHandler.ListComments)
					r.With(can(model.PermTasksUpdate)).Post("/comments", taskHandler.AddComment)
					r.Get("/history", taskHandler.History)
					// On-demand agent runs of this task.
					r.With(canRun).Post("/run", taskRunHandler.CreateRun)
					r.Get("/runs", taskRunHandler.ListRuns)
				})
			})

			// Org-wide task runs (newest first), plus a single run by ID.
			r.Get("/task-runs", taskRunHandler.ListOrgRuns)
			r.Get("/task-runs/{runID}", taskRunHandler.GetRun)

			// Organizations
			r.Route("/organizations/{orgID}", func(r chi.Router) {
				r.Get("/", orgHandler.GetByID)
				r.With(can(model.PermOrgManage)).Put("/", orgHandler.Update)
				r.With(can(model.PermAgentsUpdate), owns.Body("agents.agent_id=agent", "agents.manager_id=agent")).Put("/chart", orgHandler.UpdateChart)
			})

			// Knowledge files (nested under agents)
			r.With(owns.Path("agent", "agentID")).Route("/agents/{agentID}/knowledge", func(r chi.Router) {
				r.Get("/", knowledgeHandler.ListByAgent)
				r.With(can(model.PermAgentsUpdate)).Post("/", knowledgeHandler.CreateFile)
				// Externally keyed, versioned items (OpsAPI's approved rules).
				r.With(can(model.PermAgentsUpdate)).Put("/external/{key}", knowledgeHandler.PutExternal)
				r.With(can(model.PermAgentsUpdate)).Delete("/external/{key}", knowledgeHandler.DeleteExternal)
				r.Route("/{fileID}", func(r chi.Router) {
					r.Get("/", knowledgeHandler.GetFile)
					r.With(can(model.PermAgentsUpdate)).Put("/", knowledgeHandler.UpdateFile)
					r.With(can(model.PermAgentsUpdate)).Delete("/", knowledgeHandler.DeleteFile)
				})
			})

			// Marketplace
			r.Route("/marketplace", func(r chi.Router) {
				r.Get("/", marketplaceHandler.List)
				r.Route("/{agentID}", func(r chi.Router) {
					r.Get("/", marketplaceHandler.GetByID)
					r.With(can(model.PermAgentsCreate)).Post("/import", marketplaceHandler.Import)
				})
			})

			// Metrics
			r.Route("/metrics", func(r chi.Router) {
				r.Get("/summary", metricsHandler.Summary)
				r.With(owns.Path("agent", "agentID")).Get("/agents/{agentID}", metricsHandler.AgentMetrics)
				r.Get("/task-completion", metricsHandler.TaskCompletion)
			})

			// Workflows
			r.Route("/workflows", func(r chi.Router) {
				r.Get("/", workflowHandler.List)
				r.With(can(model.PermWorkflowsCreate), owns.Body("steps.agent_id=agent")).Post("/", workflowHandler.Create)
				r.Route("/{workflowID}", func(r chi.Router) {
					r.Use(owns.Path("workflow", "workflowID"))
					r.Get("/", workflowHandler.GetByID)
					r.With(can(model.PermWorkflowsUpdate), owns.Body("steps.agent_id=agent")).Put("/", workflowHandler.Update)
					r.With(can(model.PermWorkflowsDelete)).Delete("/", workflowHandler.Delete)
					r.With(middleware.RequirePermission(rbacSvc, model.PermWorkflowsExec)).Post("/execute", workflowHandler.ExecuteWorkflow)
					r.Get("/runs", workflowHandler.ListRuns)
				})
			})

			// Workflow run status polling
			r.Get("/workflow-runs/{runID}", workflowHandler.GetRun)

			// Article generator (LLM → markdown → optional git/PR). Generation
			// and publishing are separate so an article can be reviewed in the
			// UI before it reaches the content repository.
			r.Route("/blogs", func(r chi.Router) {
				r.Use(runs)
				r.Get("/config", blogHandler.Config)
				r.Get("/destinations", blogHandler.Destinations)
				r.Get("/destinations/check", blogHandler.CheckWebsite)
				r.Get("/forms", blogHandler.WebsiteForms)
				r.Post("/generate", blogHandler.Generate)
				r.Get("/runs", blogHandler.ListRuns)
				r.Route("/runs/{runID}", func(r chi.Router) {
					r.Use(owns.Path("blog run", "runID"))
					r.Get("/", blogHandler.GetRun)
					r.Get("/articles", blogHandler.ListArticles)
					r.Post("/publish", blogHandler.Publish)
					r.Post("/publish-insights", blogHandler.PublishInsights)
					r.Post("/publish-live", blogHandler.PublishLive)
					r.Post("/retry", blogHandler.Retry)
					r.Post("/cancel", blogHandler.Cancel)
					r.Delete("/", blogHandler.Delete)
				})
				r.With(owns.Path("article", "articleID")).Get("/articles/{articleID}", blogHandler.GetArticle)
				r.With(owns.Path("article", "articleID")).Post("/articles/{articleID}/regenerate-cover", blogHandler.RegenerateCover)
				r.With(owns.Path("article", "articleID")).Post("/articles/{articleID}/redraw-images", blogHandler.RedrawImages)
				r.With(owns.Path("article", "articleID")).Post("/articles/{articleID}/resend", blogHandler.ResendArticle)
			})

			// Research is exposed on its own, not only via the article
			// pipeline: "find out about X and come back with sources you have
			// actually read" is a capability other callers want too.
			r.Route("/research", func(r chi.Router) {
				r.Use(runs)
				// The long budget this route needs is applied by
				// requestTimeout below, not here — chi middleware nests rather
				// than overrides, so an inner Timeout cannot lengthen an outer
				// one that has already set a shorter deadline.
				r.Post("/", researchHandler.Research)
				r.Get("/trending", researchHandler.Trending)
			})

			// Penetration Testing (Strix)
			r.Route("/pentest", func(r chi.Router) {
				// Pre-flight: is the workstation ready to scan? Gates the Start button.
				r.Get("/capabilities", pentestHandler.GetCapabilities)
			})
			r.Route("/pentest-runs", func(r chi.Router) {
				r.Use(runs)
				r.Get("/", pentestHandler.ListRuns)
				r.With(ownRun).Post("/", pentestHandler.CreateRun)
				r.Route("/{runID}", func(r chi.Router) {
					r.Get("/", pentestHandler.GetRun)
					r.Get("/findings", pentestHandler.ListFindings)
					r.Get("/finding-events", pentestHandler.ListFindingEvents)
					r.Get("/report.pdf", pentestHandler.DownloadReport)
					r.Post("/cancel", pentestHandler.CancelRun)
				})
			})

			r.Route("/review-runs", func(r chi.Router) {
				r.Use(runs)
				r.Get("/repos", reviewHandler.ListRepos)
				r.Get("/", reviewHandler.ListRuns)
				r.With(ownRun).Post("/", reviewHandler.CreateRun)
				r.Get("/{runID}", reviewHandler.GetRun)
			})

			r.Route("/mail", func(r chi.Router) {
				r.Use(runs)
				r.Get("/connection", mailHandler.GetConnection)
				r.Patch("/connection", mailHandler.PatchConnection)
				r.Delete("/connection", mailHandler.Disconnect)
				r.Post("/connection/oauth/start", mailHandler.StartOAuth)
				r.Post("/sync", mailHandler.Sync)
				r.Get("/threads", mailHandler.ListThreads)
				r.Get("/threads/{id}", mailHandler.GetThread)
				r.Post("/threads/{id}/draft", mailHandler.DraftIgnored)
				r.Get("/drafts", mailHandler.ListDrafts)
				r.Patch("/drafts/{id}", mailHandler.PatchDraft)
				r.Post("/drafts/{id}/approve", mailHandler.ApproveDraft)
				r.Post("/drafts/{id}/reject", mailHandler.RejectDraft)
				if mailCfg.Simulate {
					r.Post("/simulate/connect", mailHandler.SimulateConnect)
					r.Post("/simulate/inbox", mailHandler.SimulateInbox)
					r.Post("/simulate/sync", mailHandler.SimulateSync)
				}
			})

			r.Route("/career", func(r chi.Router) {
				r.Use(runs)
				r.Get("/profile", careerHandler.GetProfile)
				r.Patch("/profile", careerHandler.PatchProfile)
				r.Post("/profile/cv", careerHandler.UploadCV)
				r.Post("/intake", careerHandler.Intake)
				r.Post("/evaluate", careerHandler.Evaluate)
				r.Get("/evaluations", careerHandler.ListEvaluations)
				r.Get("/evaluations/{id}", careerHandler.GetEvaluation)
				r.Post("/evaluations/{id}/cover", careerHandler.CoverLetter)
				r.Post("/evaluations/{id}/cv", careerHandler.TailorCV)
				r.Post("/evaluations/{id}/email", careerHandler.EmailDraft)
				r.Get("/pipeline", careerHandler.ListPipeline)
				r.Post("/pipeline/batch", careerHandler.BatchEvaluate)
				// Apply sequence over many jobs. Dry run only: it prepares a
				// tailored CV, cover letter and submission package per posting
				// and submits none of them (career.NeverSubmit).
				r.Post("/apply", careerHandler.Apply)
				r.Post("/listing", careerHandler.PreviewListing)
				r.Get("/applications", careerHandler.ListTracker)
				r.Post("/applications/{id}/status", careerHandler.SetStatus)
				r.Get("/applications/{id}/artifacts", careerHandler.ListArtifacts)
				r.Get("/artifacts/{id}/pdf", careerHandler.ArtifactPDF)
				r.Post("/applications/{id}/followup", careerHandler.Followup)
				r.Post("/applications/{id}/interview-prep", careerHandler.InterviewPrep)
				r.Post("/applications/{id}/offer-prep", careerHandler.OfferPrep)
				r.Post("/applications/{id}/salary-gap", careerHandler.SalaryGap)
				r.Get("/followups", careerHandler.ListFollowups)
				r.Get("/stories", careerHandler.ListStories)
				r.Post("/stories", careerHandler.UpsertStory)
				r.Get("/contacts", careerHandler.ListContacts)
				r.Post("/contacts", careerHandler.AddContact)
				r.Post("/scan", careerHandler.Scan)
				r.Get("/portals", careerHandler.ListPortals)
				r.Post("/portals", careerHandler.AddPortal)
				r.Get("/blacklist", careerHandler.ListBlacklist)
				r.Post("/blacklist", careerHandler.AddBlacklist)
				r.Get("/doctor", careerHandler.Doctor)
				r.Get("/patterns", careerHandler.Patterns)
				r.Get("/upskill", careerHandler.Upskill)
			})

			r.Route("/credit-controller", func(r chi.Router) {
				r.Use(runs)
				r.Get("/status", creditControllerHandler.Status)
				r.Get("/summary", creditControllerHandler.Summary)
				r.Get("/invoices", creditControllerHandler.ListInvoices)
				r.Get("/invoices/{invoiceID}", creditControllerHandler.GetInvoice)
				r.Post("/invoices/generate", creditControllerHandler.Generate)
				r.Post("/triage", creditControllerHandler.Triage)
				r.Post("/triage/batch", creditControllerHandler.TriageBatch)
				r.Get("/queue", creditControllerHandler.Queue)
				r.Post("/approve", creditControllerHandler.Approve)
			})

			r.Route("/simpro-payments", func(r chi.Router) {
				r.Get("/status", simproPaymentsHandler.Status)
				r.Get("/summary", simproPaymentsHandler.Summary)
				r.Get("/invoices", simproPaymentsHandler.ListInvoices)
				r.Get("/payments", simproPaymentsHandler.ListPayments)
				r.Get("/jobs", simproPaymentsHandler.ListJobs)
				r.Get("/aging", simproPaymentsHandler.Aging)
				r.Get("/reconcile-preview", simproPaymentsHandler.ReconcilePreview)
				r.Get("/month-end", simproPaymentsHandler.MonthEnd)
				r.Get("/fgas", simproPaymentsHandler.FGas)
				r.Get("/fgas/events", simproPaymentsHandler.ListFGas)
			})

			r.Route("/waf-lab", func(r chi.Router) {
				r.Use(runs)
				r.Get("/status", wafLabHandler.Status)
				r.Get("/runs", wafLabHandler.ListRuns)
				r.With(ownRun).Post("/runs", wafLabHandler.CreateRun)
				r.Get("/runs/{runID}", wafLabHandler.GetRun)
				r.Get("/runs/{runID}/steps", wafLabHandler.ListSteps)
				r.Get("/runs/{runID}/results", wafLabHandler.ListResults)
				r.Get("/runs/{runID}/finding-events", wafLabHandler.ListFindingEvents)
				r.Get("/runs/{runID}/report.pdf", wafLabHandler.DownloadReport)
				r.Post("/runs/{runID}/cancel", wafLabHandler.CancelRun)
			})

			r.Route("/seo", func(r chi.Router) {
				r.Use(runs)
				r.Get("/status", seoHandler.Status)
				r.Get("/connections", seoHandler.ListConnections)
				r.Put("/connections", seoHandler.UpsertConnection)
				r.Delete("/connections/{name}", seoHandler.DeleteConnection)
				r.Get("/runs", seoHandler.ListRuns)
				r.With(ownRun).Post("/runs", seoHandler.CreateRun)
				r.Get("/runs/{runID}", seoHandler.GetRun)
				r.Post("/runs/{runID}/cancel", seoHandler.CancelRun)
			})

			r.Route("/courses", func(r chi.Router) {
				r.Use(runs)
				r.Get("/runs", courseHandler.ListRuns)
				r.With(ownRun).Post("/runs", courseHandler.CreateRun)
				r.Get("/runs/{runID}", courseHandler.GetRun)
				r.Get("/runs/{runID}/chapters", courseHandler.ListChapters)
				r.Post("/runs/{runID}/cancel", courseHandler.CancelRun)
			})

			r.Route("/videos", func(r chi.Router) {
				r.Use(runs)
				r.Get("/runs", videoHandler.ListRuns)
				r.Get("/runs/{runID}", videoHandler.GetRun)
				r.Post("/runs/{runID}/cancel", videoHandler.CancelRun)
				r.Post("/runs/{runID}/share", videoHandler.ShareRun)
				r.Post("/runs/{runID}/unshare", videoHandler.UnshareRun)
				r.Get("/runs/{runID}/download", videoHandler.DownloadRun)
			})

			r.Route("/marketing-emails", func(r chi.Router) {
				r.Use(runs)
				r.Get("/runs", marketingEmailHandler.ListRuns)
				r.Get("/runs/{runID}", marketingEmailHandler.GetRun)
				r.Post("/runs/{runID}/regenerate", marketingEmailHandler.Regenerate)
				r.Post("/runs/{runID}/unpublish", marketingEmailHandler.Unpublish)
				r.Post("/runs/{runID}/template", marketingEmailHandler.SaveTemplate)
			})

			r.Route("/linkedin", func(r chi.Router) {
				r.Use(runs)
				r.Get("/connection", linkedInHandler.Status)
				r.Delete("/connection", linkedInHandler.Disconnect)
				r.Post("/connection/oauth/start", linkedInHandler.StartConnect)
				r.Get("/posts", linkedInHandler.ListPosts)
				r.Patch("/posts/{postID}", linkedInHandler.UpdatePost)
				r.Post("/posts/{postID}/redraft", linkedInHandler.Redraft)
				r.Post("/posts/{postID}/publish", linkedInHandler.Publish)
			})

			r.With(runs).Route("/facebook", facebookHandler.Routes)

			// Calls and transcripts are personal data: reading them takes the
			// permission to change the agent, which viewers do not have.
			r.Route("/receptionist", func(r chi.Router) {
				r.Use(middleware.RequirePermission(rbacSvc, model.PermAgentsUpdate))
				receptionistHandler.Routes(r)
			})

			// Approving sets a live shop price, so it takes a workspace admin.
			r.Route("/gpu-prices", func(r chi.Router) {
				r.Use(middleware.RequirePermission(rbacSvc, model.PermAgentsUpdate))
				gpuPriceHandler.Routes(r, middleware.RequirePermission(rbacSvc, model.PermOrgManage))
			})

			r.Route("/phone", func(r chi.Router) {
				r.Use(middleware.RequirePermission(rbacSvc, model.PermAgentsUpdate))
				phoneHandler.Routes(r)
			})

			r.Route("/meta-leads", func(r chi.Router) {
				r.Use(runs)
				r.Get("/status", metaLeadHandler.Status)
				r.Get("/connections", metaLeadHandler.ListConnections)
				r.Put("/connections", metaLeadHandler.UpsertConnection)
				r.Get("/runs", metaLeadHandler.ListRuns)
				r.Get("/runs/{runID}", metaLeadHandler.GetRun)
				r.Get("/runs/{runID}/leads", metaLeadHandler.ListRunLeads)
				r.Get("/leads", metaLeadHandler.ListLeads)
				r.Post("/leads/{leadID}/push-crm", metaLeadHandler.PushLeadCRM)
				r.Put("/leads/{leadID}/label", metaLeadHandler.LabelLead)
				r.Get("/evals", metaLeadHandler.ListEvals)
				r.Post("/evals", metaLeadHandler.StartEval)
			})

			r.Route("/secrets-rotation", func(r chi.Router) {
				r.Use(runs)
				r.Get("/status", secretsRotHandler.Status)
				r.Get("/runs", secretsRotHandler.ListRuns)
				r.With(ownRun).Post("/runs", secretsRotHandler.CreateRun)
				r.Get("/runs/{runID}", secretsRotHandler.GetRun)
				r.Post("/runs/{runID}/cancel", secretsRotHandler.CancelRun)
			})

			r.Route("/linux-patch", func(r chi.Router) {
				r.Use(runs)
				r.Get("/status", linuxPatchHandler.Status)
				r.Get("/runs", linuxPatchHandler.ListRuns)
				r.With(ownRun).Post("/runs", linuxPatchHandler.CreateRun)
				r.Get("/runs/{runID}", linuxPatchHandler.GetRun)
				r.Post("/runs/{runID}/cancel", linuxPatchHandler.CancelRun)
			})

			r.Route("/ab-testing", func(r chi.Router) {
				r.Use(runs)
				r.Get("/status", abTestHandler.Status)
				r.Get("/experiments", abTestHandler.ListExperiments)
				r.Get("/experiments/{id}", abTestHandler.GetExperiment)
				r.Post("/experiments/{id}/weights", abTestHandler.SetWeights)
				r.Post("/experiments/{id}/promote", abTestHandler.Promote)
				r.Post("/experiments/{id}/rollback", abTestHandler.Rollback)
				r.Get("/experiments/{id}/observe", abTestHandler.Observe)
			})

			// Plugins (user-defined LangGraph/LangChain workflows)
			r.Route("/plugins", func(r chi.Router) {
				r.Get("/", pluginHandler.List)
				r.With(can(model.PermAgentsUpdate)).Post("/", pluginHandler.Create)
				r.Route("/{pluginID}", func(r chi.Router) {
					r.Use(owns.Path("plugin", "pluginID"))
					r.Get("/", pluginHandler.GetByID)
					r.With(can(model.PermAgentsUpdate)).Put("/", pluginHandler.Update)
					r.With(can(model.PermAgentsDelete)).Delete("/", pluginHandler.Delete)
					r.With(canRun).Post("/execute", pluginHandler.Execute)
					r.Get("/executions", pluginHandler.ListExecutions)
				})
			})

			// SSE Streaming execution
			r.With(canRun, owns.Body("agent_id=agent")).Post("/stream/execute", streamHandler.StreamExecute)
			r.With(owns.Path("workflow", "workflowID")).Get("/workflows/{workflowID}/stream/{stepName}", streamHandler.StreamWorkflowStep)

			// LLM Provider Configs
			r.Route("/llm-providers", func(r chi.Router) {
				r.Get("/builtin", llmProviderHandler.ListBuiltin)
				// Models actually available to run, for the per-agent picker.
				r.Get("/models", llmProviderHandler.ListModels)
				r.Get("/", llmProviderHandler.List)
				r.With(can(model.PermOrgManage)).Post("/", llmProviderHandler.Create)
				r.Route("/{providerID}", func(r chi.Router) {
					r.Get("/", llmProviderHandler.GetByID)
					r.With(can(model.PermOrgManage)).Put("/", llmProviderHandler.Update)
					r.With(can(model.PermOrgManage)).Delete("/", llmProviderHandler.Delete)
					r.With(can(model.PermOrgManage)).Post("/test", llmProviderHandler.Test)
				})
			})

			// Access to built-in models: subscription or own key per provider.
			// Reading is for every member; changing modes and keys is an
			// org-admin action. Keys are never returned, only their last four.
			r.Route("/model-access", func(r chi.Router) {
				r.Get("/", modelAccessHandler.Get)
				r.Post("/check", modelAccessHandler.Check)
				r.Get("/usage", modelAccessHandler.Usage)
				r.Group(func(r chi.Router) {
					r.Use(middleware.RequirePermission(rbacSvc, model.PermOrgManage))
					r.Put("/providers/{provider}/mode", modelAccessHandler.SetMode)
					r.Put("/providers/{provider}/key", modelAccessHandler.SaveKey)
					r.Delete("/providers/{provider}/key", modelAccessHandler.DeleteKey)
					r.Post("/providers/{provider}/test", modelAccessHandler.TestKey)
				})
			})
			// Models of the same kind the org can use right now, after one failed.
			r.Get("/models/available-alternatives", modelAccessHandler.Alternatives)
			// Platform admins (PLATFORM_ADMIN_EMAILS) only; checked in the handler.
			r.Route("/admin/model-access", func(r chi.Router) {
				r.Put("/rules", modelAccessHandler.UpsertRule)
				r.Delete("/rules/{ruleID}", modelAccessHandler.DeleteRule)
				r.Put("/subscriptions/{orgID}", modelAccessHandler.SetSubscription)
			})
			r.Route("/billing", func(r chi.Router) {
				r.Use(middleware.RequirePermission(rbacSvc, model.PermOrgManage))
				r.Post("/checkout", modelAccessHandler.Checkout)
				r.Post("/portal", modelAccessHandler.Portal)
			})

			// Scheduled Tasks
			// Org API keys — org admins only. API keys themselves can never
			// reach these routes (not on the API-key allow-list).
			r.Route("/api-keys", func(r chi.Router) {
				r.Use(middleware.RequirePermission(rbacSvc, model.PermOrgManage))
				r.Get("/", apiKeyHandler.List)
				r.Post("/", apiKeyHandler.Create)
				r.Delete("/{keyID}", apiKeyHandler.Revoke)
			})

			// Property PA agents (docs/property-pa-agents.md).
			r.Route("/property-pa", func(r chi.Router) {
				r.Get("/agents", propertyPAHandler.List)
				r.With(middleware.RequirePermission(rbacSvc, model.PermOrgManage)).Post("/install", propertyPAHandler.Install)
			})

			// Outbound webhook endpoints — org admins only.
			r.Route("/webhook-endpoints", func(r chi.Router) {
				r.Use(middleware.RequirePermission(rbacSvc, model.PermOrgManage))
				r.Get("/", webhookEndpointHandler.List)
				r.Post("/", webhookEndpointHandler.Create)
				r.Route("/{endpointID}", func(r chi.Router) {
					r.Get("/", webhookEndpointHandler.Get)
					r.Put("/", webhookEndpointHandler.Update)
					r.Delete("/", webhookEndpointHandler.Delete)
					r.Get("/deliveries", webhookEndpointHandler.Deliveries)
					r.Post("/test", webhookEndpointHandler.Test)
				})
			})

			// Per-org model routing (ordered fallback chain over the org's
			// provider configs). Changing it is an org-admin action.
			r.Get("/llm-routing", llmRoutingHandler.Get)
			r.With(middleware.RequirePermission(rbacSvc, model.PermOrgManage)).Put("/llm-routing", llmRoutingHandler.Put)

			r.Route("/scheduled-tasks", func(r chi.Router) {
				r.Use(runs)
				r.Get("/", schedulerHandler.List)
				r.With(owns.Body("agent_id=agent", "workflow_id=workflow", "provider_config_id=provider", "planner_id=agent", "executor_id=agent", "reviewer_id=agent")).Post("/", schedulerHandler.Create)
				r.Route("/{taskID}", func(r chi.Router) {
					r.Get("/", schedulerHandler.GetByID)
					r.With(owns.Body("agent_id=agent", "workflow_id=workflow", "provider_config_id=provider", "planner_id=agent", "executor_id=agent", "reviewer_id=agent")).Put("/", schedulerHandler.Update)
					r.Delete("/", schedulerHandler.Delete)
					r.Get("/runs", schedulerHandler.ListRuns)
					r.Post("/run", schedulerHandler.RunOnce)
				})
			})

			// Sessions (context management across LLM switches)
			r.Route("/sessions", func(r chi.Router) {
				r.Use(runs)
				r.Get("/", sessionHandler.List)
				r.With(owns.Body("provider_config_id=provider")).Post("/", sessionHandler.Create)
				r.Route("/{sessionID}", func(r chi.Router) {
					r.Get("/", sessionHandler.GetByID)
					r.With(owns.Body("provider_config_id=provider")).Put("/", sessionHandler.Update)
					r.Delete("/", sessionHandler.Delete)
					r.Post("/copy-context", sessionHandler.CopyContext)
					r.Post("/snapshots", sessionHandler.CreateSnapshot)
					r.Get("/snapshots", sessionHandler.ListSnapshots)
					r.Post("/snapshots/{snapshotID}/restore", sessionHandler.RestoreSnapshot)
				})
			})

			// Integrations (OpsAPI, Jira, GitHub) — org admins only: even a
			// masked read shows where the org's agents file their work.
			r.Route("/integrations", func(r chi.Router) {
				r.Use(middleware.RequirePermission(rbacSvc, model.PermOrgManage))
				r.Get("/", integHandler.List)
				r.Post("/", integHandler.Create)
				r.Route("/{integrationID}", func(r chi.Router) {
					r.Get("/", integHandler.Get)
					r.Put("/", integHandler.Update)
					r.Delete("/", integHandler.Delete)
					r.Get("/links", integHandler.ListLinks)
					r.Get("/sync-logs", integHandler.ListSyncLogs)
					r.With(owns.Path("task", "taskID")).Post("/tasks/{taskID}/link", integHandler.LinkTask)
					r.With(owns.Path("task", "taskID")).Delete("/tasks/{taskID}/link", integHandler.UnlinkTask)
					r.With(owns.Path("task link", "linkID")).Post("/links/{linkID}/sync", integHandler.SyncLink)
				})
			})

			// MCP servers (Model Context Protocol)
			r.Route("/mcp-servers", func(r chi.Router) {
				r.With(can(model.PermAgentsRead)).Get("/", mcpHandler.List)
				r.With(can(model.PermAgentsUpdate)).Post("/", mcpHandler.Create)
				r.Route("/{mcpID}", func(r chi.Router) {
					r.Use(owns.Path("mcp", "mcpID"))
					r.With(can(model.PermAgentsRead)).Get("/", mcpHandler.Get)
					r.With(can(model.PermAgentsUpdate)).Put("/", mcpHandler.Update)
					r.With(can(model.PermAgentsDelete)).Delete("/", mcpHandler.Delete)
					r.With(can(model.PermAgentsRead)).Get("/tools", mcpHandler.ListTools)
				})
			})

			// Notifications (Slack, Teams)
			r.Route("/notifications", notifHandler.Routes(rbacSvc))

			// Human-in-the-loop approvals (Phase 3)
			r.Route("/approvals", func(r chi.Router) {
				r.Get("/", approvalHandler.List)
				r.Route("/{approvalID}", func(r chi.Router) {
					r.Get("/", approvalHandler.Get)
					r.With(canRun).Post("/decide", approvalHandler.Decide)
				})
			})

			// Governance (budgets + policies)
			r.Route("/governance", func(r chi.Router) {
				r.Get("/budgets", governanceHandler.ListBudgets)
				r.With(can(model.PermBudgetsManage)).Post("/budgets", governanceHandler.UpsertBudget)
				r.With(can(model.PermBudgetsManage), owns.Path("budget", "budgetID")).Delete("/budgets/{budgetID}", governanceHandler.DeleteBudget)
				r.Get("/budgets/alerts", governanceHandler.ListAlerts)
				r.Get("/policies", governanceHandler.ListPolicies)
				r.With(can(model.PermPoliciesManage), owns.Body("agent_id=agent")).Post("/policies", governanceHandler.UpsertPolicy)
				r.With(can(model.PermPoliciesManage), owns.Path("policy", "policyID")).Delete("/policies/{policyID}", governanceHandler.DeletePolicy)
			})

			// Usage dashboard: every user's own activity and AI cost; admins
			// may widen the scope (see handler.UsageHandler).
			r.Route("/usage", func(r chi.Router) {
				r.Get("/context", usageHandler.Context)
				r.Get("/summary", usageHandler.Summary)
				r.Get("/events", usageHandler.Events)
				r.Get("/events/{eventID}", usageHandler.Event)
				r.Get("/chart", usageHandler.Chart)
				r.Get("/costs", usageHandler.Costs)
				r.Get("/models", usageHandler.Models)
				r.Get("/users", usageHandler.Users)
				r.Get("/prices", usageHandler.Prices)
				r.Get("/export", usageHandler.Export)
			})

			// Analytics (usage, costs, top agents)
			r.Route("/analytics", func(r chi.Router) {
				r.Get("/usage", analyticsHandler.UsageTimeSeries)
				r.Get("/usage/summary", analyticsHandler.OrgUsageSummary)
				r.With(owns.Path("agent", "agentID")).Get("/agents/{agentID}", analyticsHandler.AgentAnalytics)
				r.Get("/top-agents", analyticsHandler.TopAgents)
			})

			// LLM benchmark (read-only, org-scoped per-call timings)
			r.Route("/benchmarks", func(r chi.Router) {
				r.Get("/models", llmBenchHandler.Models)
				r.Get("/runs", llmBenchHandler.Runs)
				r.Get("/runs/{kind}/{runID}", llmBenchHandler.Run)
				r.Get("/calls", llmBenchHandler.Calls)
			})

			// RBAC (roles and permissions)
			r.Route("/rbac", rbacHandler.Routes(rbacSvc))

			// SSO (OIDC config + login flows)
			r.Route("/sso", ssoHandler.Routes(rbacSvc))

			// Audit logs
			r.Route("/audit", func(r chi.Router) {
				r.Get("/actions", auditHandler.ListActions)
				r.Get("/logins", auditHandler.ListLogins)
			})

			// Pricing configuration
			r.Route("/pricing", func(r chi.Router) {
				r.Get("/", pricingHandler.ListActive)
				r.With(can(model.PermBudgetsManage)).Post("/", pricingHandler.Create)
				r.With(can(model.PermBudgetsManage), owns.Path("price", "configID")).Delete("/{configID}", pricingHandler.Deactivate)
			})

			// Agent leaderboard + anomaly detection
			r.Route("/leaderboard", func(r chi.Router) {
				r.Get("/", leaderboardHandler.Leaderboard)
				r.Get("/anomalies", leaderboardHandler.Anomalies)
			})

			// Chat sessions
			r.Route("/chat/sessions", func(r chi.Router) {
				r.Get("/", chatHandler.ListSessions)
				r.Post("/", chatHandler.StartSession)
				r.Route("/{sessionID}", func(r chi.Router) {
					r.Delete("/", chatHandler.DeleteSession)
					r.Get("/messages", chatHandler.GetHistory)
					r.Post("/messages", chatHandler.SendMessage)
					r.Post("/messages/stream", chatHandler.StreamMessage)
				})
			})

			// Stateless chat router (Slack/Telegram/UI ad-hoc calls).
			r.Post("/chat/route", chatRouterHandler.Route)

			// Multi-agent collaboration jobs
			r.Route("/multi-agent/jobs", func(r chi.Router) {
				r.Get("/", multiAgentHandler.ListJobs)
				r.With(canRun).Post("/", multiAgentHandler.RunJob)
				r.Get("/{jobID}", multiAgentHandler.GetJob)
			})

			// Live agent board — current activity per agent (powers the
			// Kanban view in the dashboard).
			r.Get("/agents/board", multiAgentHandler.Board)

			// Skills registry (OpenClaw-style capability bundles)
			r.Route("/skills", func(r chi.Router) {
				r.Get("/", skillHandler.List)
				r.With(can(model.PermAgentsUpdate)).Post("/", skillHandler.Create)
				r.With(owns.Path("usable skill", "skillID")).Get("/{skillID}", skillHandler.Get)
				r.With(can(model.PermAgentsUpdate), owns.Path("skill", "skillID")).Put("/{skillID}", skillHandler.Update)
				r.With(can(model.PermAgentsDelete), owns.Path("skill", "skillID")).Delete("/{skillID}", skillHandler.Delete)
			})
			// Per-agent skill enablement
			r.With(owns.Path("agent", "agentID")).Get("/agents/{agentID}/skills", skillHandler.ListForAgent)
			r.With(can(model.PermAgentsUpdate), owns.Path("agent", "agentID"), owns.Body("skill_id=usable skill")).Post("/agents/{agentID}/skills", skillHandler.EnableForAgent)
			r.With(can(model.PermAgentsUpdate), owns.Path("agent", "agentID")).Delete("/agents/{agentID}/skills/{skillID}", skillHandler.DisableForAgent)

			// Sprints (Scrum-style iteration board)
			r.Route("/sprints", func(r chi.Router) {
				r.Get("/", sprintHandler.List)
				r.With(can(model.PermProjectsCreate)).Post("/", sprintHandler.Create)
				r.Route("/{sprintID}", func(r chi.Router) {
					r.Get("/", sprintHandler.Get)
					r.With(can(model.PermProjectsUpdate)).Put("/", sprintHandler.Update)
					r.With(can(model.PermProjectsDelete)).Delete("/", sprintHandler.Delete)
					r.With(can(model.PermProjectsUpdate)).Post("/jobs", sprintHandler.AddJob)
					r.With(can(model.PermProjectsUpdate)).Delete("/jobs/{jobID}", sprintHandler.RemoveJob)
					r.With(can(model.PermProjectsUpdate)).Post("/agents", sprintHandler.AddAgent)
					r.With(can(model.PermProjectsUpdate)).Delete("/agents/{agentID}", sprintHandler.RemoveAgent)
				})
			})

			// Telegram account management
			if telegramHandler != nil {
				r.Route("/telegram", func(r chi.Router) {
					r.Post("/link-token", telegramHandler.GenerateLinkToken)
					r.Delete("/unlink", telegramHandler.UnlinkUser)
					r.Get("/status", telegramHandler.LinkStatus)
				})
			}

			// Cost-aware agent selection
			r.Post("/agents/select", selectorHandler.Select)
			r.With(can(model.PermAgentsUpdate)).Post("/agents/scores/refresh", selectorHandler.RefreshScores)

			// Uploads (MinIO)
			if uploadHandler != nil {
				r.Post("/uploads/avatar", uploadHandler.UploadAvatar)
				r.Get("/uploads/avatar/*", uploadHandler.ServeAvatar)
			}

			// Image generation. Registered unconditionally: /models answers
			// "enabled: false" when nothing is configured, which the UI renders
			// as a disabled control — a 404 there would look like a broken
			// deployment rather than a switched-off feature. File serving is
			// registered above, outside auth, so CMS covers stay loadable.
			r.Route("/images", func(r chi.Router) {
				r.Get("/models", imageHandler.ListModels)
				r.Get("/providers", imageHandler.Providers)
				r.Get("/usage", imageHandler.Usage)
				r.Get("/routing", imageHandler.Routing)
				r.With(middleware.RequirePermission(rbacSvc, model.PermOrgManage)).Put("/routing", imageHandler.PutRouting)
				r.With(canRun).Post("/generate", imageHandler.Generate)
				r.With(canRun).Post("/upload", imageHandler.Upload)
				r.Get("/", imageHandler.List)
			})

			// WebSocket
			r.Get("/ws", wsHandler.Connect)
		})
	})

	// ─── Scheduler dispatcher ───────────────────────────────────────────────
	// Ticks every 30s, picks up due scheduled_tasks, and dispatches them to
	// the appropriate path (blog pipeline / workflow / agent). Also backs
	// POST /scheduled-tasks/{id}/run for one-off operator tests.
	schedulerRunner := scheduler.NewRunner(schedulerRepo, blogSvc, workflowSvc, execSvc, multiAgentSvc, logger).
		WithCareer(careerSvc).
		WithMarketingEmail(emailSvc).
		WithAgents(agentRepo)
	schedulerHandler.WithRunner(schedulerRunner)
	go schedulerRunner.Start(ctx)

	// ─── Usage partition maintainer ─────────────────────────────────────────
	// usage_records is partitioned by month and migration 000008 only reaches
	// three months past boot. A server that outlives that horizon stops being
	// able to record usage, silently, and takes budget enforcement down with it
	// because spend is read from that table. Keeps the horizon rolling.
	go database.StartUsagePartitionMaintainer(ctx, pool, logger)

	// ─── Pentest reconciler ─────────────────────────────────────────────────
	// Ticks every STRIX_POLL_INTERVAL, claims due pentest runs with FOR UPDATE
	// SKIP LOCKED, and advances each by polling the workstation service. A no-op
	// when STRIX_BASE_URL is unset. Stops when ctx is cancelled on shutdown.
	go pentestReconciler.Start(ctx)
	// Same durable-queue shape as pentest: Postgres is the system of record,
	// the ClusterIP sidecar holds in-memory OpenCode jobs.
	go reviewReconciler.Start(ctx)
	go mailReconciler.Start(ctx)

	// ─── Blog orphan reconciler ─────────────────────────────────────────────
	// Fails running rows whose writer died (SIGKILL, OOM, node drain). SIGTERM
	// is handled by InterruptAll below; this loop covers the rest. Does not
	// restart generation — Retry is the user's action.
	go blogReconciler.Start(ctx)
	// Automatic publishes that failed are tried again over the day.
	go blogSvc.StartPublishRetrier(ctx)
	// Course runs are resumed, not failed: pick up runs handed back at shutdown
	// or left with a stale heartbeat by a killed pod.
	go courseSvc.StartResumer(ctx)
	// LinkedIn drafts for newly published articles, for orgs that connected it.
	go linkedInSvc.StartAutoDraft(ctx)
	// Facebook posts approved for a time are published when it comes.
	go facebookSvc.StartScheduler(ctx)
	go videoSvc.StartResumer(ctx)
	emailSvc.FailStale(ctx, 30*time.Minute)

	checkQuickActions(root, logger)

	srv := &http.Server{
		Addr:    cfg.ServerPort,
		Handler: r,
		// Header-only; keeps slowloris protection without killing a 5MB CV
		// upload that takes longer than 15s through the Int edge.
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       2 * time.Minute,
		// Must exceed the longest per-route handler deadline (research or sync
		// image generation), or the response is cut off after the work is done.
		WriteTimeout: max(researchRequestTimeout, imageRequestTimeout, chatRequestTimeout) + time.Minute,
		IdleTimeout:  60 * time.Second,
	}

	// Start server in a goroutine
	go func() {
		logger.Info("starting server",
			zap.String("port", cfg.ServerPort),
			zap.String("version", resolveVersion()),
		)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Fatal("server failed", zap.Error(err))
		}
	}()

	// Graceful shutdown on SIGINT/SIGTERM
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.Info("shutting down server...")
	// Fail in-flight article runs before the process dies, otherwise they stay
	// `running` forever and the UI cannot Retry or Delete them. stopping is
	// set first so a Generate that is still inside its HTTP handler cannot
	// start a new goroutine after we have cancelled the ones we know about.
	blogSvc.InterruptAll(nil)
	// Course runs are handed back instead: the next server resumes them from
	// their saved state.
	courseSvc.InterruptAll()
	cancel()

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Fatal("server forced shutdown", zap.Error(err))
	}

	// Flush queued spans before exit. Without this the last few traces of a
	// deploy are lost, which is exactly when they are most worth having.
	tracer.Close()
	if err := tracing.Shutdown(shutdownCtx); err != nil {
		logger.Warn("langfuse flush failed", zap.Error(err))
	}
	if err := llmBench.Close(shutdownCtx); err != nil {
		logger.Warn("llm benchmark flush failed", zap.Error(err))
	}
	jobsKit.tracker.Close()
	if err := usageKit.tracker.Close(shutdownCtx); err != nil {
		logger.Warn("usage events flush failed", zap.Error(err))
	}

	logger.Info("server stopped")
}

// modelDiscoveryInterval is how often the model list is re-probed. Models are
// installed rarely, so this only needs to be faster than a user's patience after
// running `ollama pull`.
const modelDiscoveryInterval = 5 * time.Minute

// startModelDiscovery warms the router's model cache and refreshes it on a
// ticker.
//
// The warm-up is synchronous but bounded, so the first request to the picker
// does not pay for discovery; the refresh runs for the process lifetime. Every
// failure is logged and swallowed — a provider that cannot be reached degrades
// to its static model list, which is far better than refusing to start.
func startModelDiscovery(router *llm.Router, logger *zap.Logger) {
	warmCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	for _, pm := range router.RefreshModels(warmCtx) {
		fields := []zap.Field{
			zap.String("provider", pm.Provider),
			zap.String("source", pm.Source),
			zap.Int("models", len(pm.Models)),
		}
		if pm.Error != "" {
			logger.Warn("model discovery degraded", append(fields, zap.String("error", pm.Error))...)
			continue
		}
		logger.Info("model discovery", fields...)
	}

	go func() {
		ticker := time.NewTicker(modelDiscoveryInterval)
		defer ticker.Stop()
		for range ticker.C {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			router.RefreshModels(ctx)
			cancel()
		}
	}()
}

func resolveVersion() string {
	if v := strings.TrimSpace(os.Getenv("APP_VERSION")); v != "" && v != "latest" {
		return v
	}
	if v := strings.TrimSpace(version); v != "" && v != "dev" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("APP_VERSION")); v != "" {
		return v
	}
	if v := strings.TrimSpace(version); v != "" {
		return v
	}
	return "dev"
}

func resolveGitSHA() string {
	if v := strings.TrimSpace(os.Getenv("APP_GIT_SHA")); v != "" {
		return v
	}
	return strings.TrimSpace(gitSHA)
}

func resolveBuildID() string {
	if v := strings.TrimSpace(os.Getenv("APP_BUILD_ID")); v != "" {
		return v
	}
	return strings.TrimSpace(buildID)
}

func resolveDeployedAt() time.Time {
	if s := strings.TrimSpace(os.Getenv("APP_DEPLOYED_AT")); s != "" {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t
		}
	}
	return startedAt
}

// facebookImages adapts the image service to the Facebook Page Manager's
// creatives. The URL it returns is what Facebook fetches, so a result with no
// stored URL is an error rather than an empty success.
type facebookImages struct{ images *service.ImageService }

func (f facebookImages) Enabled() bool { return f.images != nil && f.images.Enabled() }

func (f facebookImages) Generate(ctx context.Context, orgID, userID uuid.UUID, prompt string) (string, error) {
	res, err := f.images.Generate(ctx, service.GenerateImageRequest{
		OrgID: orgID, UserID: &userID, Prompt: prompt, Source: "facebook_page_manager",
	})
	if err != nil {
		return "", err
	}
	if res.URL == "" {
		return "", errors.New("the image was generated but has nowhere to be stored")
	}
	return res.URL, nil
}
