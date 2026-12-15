package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/imagegen"
	"github.com/jobshout/server/internal/imagestore"
	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/llmbench"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/repository"
	"github.com/jobshout/server/internal/usage"
)

// ImageService turns a prompt into a stored, recorded image.
//
// It is the single place the three steps happen together — generate, store,
// record — so that a cover image drawn by a blog run, an image an agent asked
// for, and one a person clicked for all end up in the same bucket and the same
// table, described the same way.
type ImageService struct {
	router *imagegen.Router
	// store is nil when object storage is not configured. Generation still
	// works in that case and the bytes go back to the caller; what is lost is
	// somewhere to serve them from later, which is a smaller loss than refusing
	// to draw at all on a developer's laptop.
	store  imagestore.Store
	repo   repository.ImageRepository
	logger *zap.Logger
	// access decides, per call, whether the org may use the provider and on
	// whose key. nil = no check.
	access ImageAccess
	// queue is this process's line for providers that draw one at a time.
	queue gpuQueue
	// taskDefaults is the model a task uses when the org picked none
	// (IMAGE_TASK_DEFAULTS). Tasks not in it use the platform default.
	taskDefaults map[string]model.ImageRoute
}

// WithTaskDefaults installs the per-task defaults (source → route).
func (s *ImageService) WithTaskDefaults(d map[string]model.ImageRoute) *ImageService {
	s.taskDefaults = d
	return s
}

// TaskDefaults is the default route of each task whose provider is
// configured on this server: what a task with no route of its own uses.
func (s *ImageService) TaskDefaults() map[string]model.ImageRoute {
	out := map[string]model.ImageRoute{}
	for source, rt := range s.taskDefaults {
		if s.HasProvider(rt.Provider) {
			out[source] = rt
		}
	}
	return out
}

// routeFor is the route an image for source uses when the request names no
// model: the org's choice while its provider is configured, else the task's
// default while that provider is configured. fromDefault reports the latter;
// ok is false when the platform default applies.
func (s *ImageService) routeFor(ctx context.Context, orgID uuid.UUID, source string) (rt model.ImageRoute, fromDefault, ok bool) {
	if s.repo != nil && source != "" {
		if routes, err := s.repo.Routes(ctx, orgID); err != nil {
			s.logger.Warn("image routes unavailable; using the task default", zap.Error(err))
		} else if r, found := routes[source]; found && s.HasProvider(r.Provider) {
			return r, false, true
		}
	}
	if r, found := s.taskDefaults[source]; found && s.HasProvider(r.Provider) {
		return r, true, true
	}
	return model.ImageRoute{}, false, false
}

// ImageAccess is the model-access check for image calls (entitlement).
type ImageAccess interface {
	// Gate returns a client built for this call (the org's own key, or
	// Claude-directed art with the renderers the org may use), nil to use the
	// server's providers, or an error when the org may not use the provider.
	// keySource is "platform" or "customer".
	Gate(ctx context.Context, orgID uuid.UUID, provider, model string) (client imagegen.Client, keySource string, err error)
	// Failed reports a failed call on the org's own key, so a rejected key is
	// marked invalid.
	Failed(ctx context.Context, orgID uuid.UUID, provider string, err error)
	// FallbackOK reports whether a failed call may be retried on provider's
	// server client: never for a provider the org set to its own key.
	FallbackOK(ctx context.Context, orgID uuid.UUID, provider string) bool
}

// WithAccess installs the model-access check.
func (s *ImageService) WithAccess(a ImageAccess) *ImageService {
	s.access = a
	return s
}

// NewImageService builds the service. Both store and repo may be nil.
func NewImageService(
	router *imagegen.Router,
	store imagestore.Store,
	repo repository.ImageRepository,
	logger *zap.Logger,
) *ImageService {
	return &ImageService{router: router, store: store, repo: repo, logger: logger}
}

// Enabled reports whether any image provider is configured. Callers use it to
// leave image work out of a run rather than failing a step over it.
func (s *ImageService) Enabled() bool {
	return s != nil && s.router.Enabled()
}

// GenerateRequest is what a caller asks for.
type GenerateImageRequest struct {
	OrgID  uuid.UUID
	UserID *uuid.UUID
	Prompt string
	// Provider and Model may be empty, meaning "whatever is configured".
	Provider string
	Model    string
	Width    int
	Height   int
	Steps    int
	Seed     int64
	// Source records what asked for the image. Defaults to manual.
	Source string
	// BlogRunID links the image to the article run it was drawn for. Nil when
	// no article asked for it.
	BlogRunID *uuid.UUID
	// ExpectText is every word the picture must show (imagegen.GenerateRequest).
	ExpectText []string
	// NoText asks for a picture with no words (imagegen.GenerateRequest).
	NoText bool
	// Text is how much readable text the picture carries: a hosted failure
	// falls back only to a workstation model that letters that much.
	Text imagegen.TextNeed
}

// GenerateImageResult is the produced image, plus where it went.
type GenerateImageResult struct {
	// PNG is always populated. URL is empty when there was nowhere to store it.
	PNG []byte
	URL string

	Provider   string
	Model      string
	Seed       int64
	Width      int
	Height     int
	DurationMS int
	// RecordID is the generated_images row, nil when there was no repository to
	// write to.
	RecordID *uuid.UUID
}

// Generate produces one image, stores it if it can, and records that it
// happened.
//
// Storage and recording failures are logged and swallowed rather than returned:
// the expensive part already succeeded, and throwing away a picture that took
// 25 seconds of a shared GPU because a bookkeeping row would not insert serves
// nobody. The caller can tell what happened from the empty URL.
func (s *ImageService) Generate(ctx context.Context, req GenerateImageRequest) (*GenerateImageResult, error) {
	if !s.Enabled() {
		return nil, fmt.Errorf("image generation is not configured on this server")
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return nil, fmt.Errorf("a prompt is required")
	}

	source := req.Source
	if source == "" {
		source = model.ImageSourceManual
	}
	taskDefault := false
	if req.Provider == "" && req.Model == "" {
		// The org's model for this task, else the task's default.
		if rt, fromDefault, ok := s.routeFor(ctx, req.OrgID, source); ok {
			req.Provider, req.Model, taskDefault = rt.Provider, rt.Model, fromDefault
		}
	}

	seed := req.Seed
	if seed == 0 {
		// Zero is the zero value of an omitted field, not a request for seed 0.
		// -1 is this package's "choose one", so an unset seed means unseeded
		// rather than always producing the same picture.
		seed = -1
	}

	genReq := imagegen.GenerateRequest{
		Prompt:     req.Prompt,
		Model:      req.Model,
		Width:      req.Width,
		Height:     req.Height,
		Steps:      req.Steps,
		Seed:       seed,
		Text:       req.Text,
		ExpectText: req.ExpectText,
		NoText:     req.NoText,
	}
	keySource := ""
	var resp *imagegen.GenerateResponse
	var err error
	var own imagegen.Client
	provider := req.Provider
	if provider == "" {
		provider = s.router.DefaultProvider()
	}
	if s.access != nil && req.OrgID != uuid.Nil {
		own, keySource, err = s.access.Gate(ctx, req.OrgID, provider, req.Model)
		if err != nil && taskDefault {
			// A built-in default the org's plan does not cover falls back to
			// the platform default rather than failing; the org chose nothing.
			s.logger.Info("image task default not allowed for org; using the platform default",
				zap.String("source", source), zap.String("provider", provider), zap.Error(err))
			req.Provider, req.Model = "", ""
			provider = s.router.DefaultProvider()
			own, keySource, err = s.access.Gate(ctx, req.OrgID, provider, req.Model)
		}
		if err != nil {
			return nil, err
		}
	}
	// One job per picture in the Tasks menu. Stop cancels jobCtx, which the
	// drawing runs under; storing and recording stay on ctx.
	jobCtx, jobID, finish := jobs.Track(ctx, jobs.Spec{
		OrgID:  req.OrgID,
		UserID: req.UserID,
		Title:  imageJobTitle(req.Prompt),
		Source: imageJobSource(source),
		Type:   jobs.TypeImage,
		Input: map[string]any{
			"prompt": req.Prompt, "provider": provider, "model": req.Model,
			"width": req.Width, "height": req.Height,
		},
	})
	var result *GenerateImageResult
	defer func() {
		if err != nil {
			finish(err, nil)
			return
		}
		var out any
		if result != nil && result.URL != "" {
			out = jobs.Result{URL: result.URL, Label: "Open image"}
		}
		finish(nil, out)
	}()
	if serialProviders[provider] {
		leave := s.queue.join(jobID)
		defer leave()
	} else {
		jobs.Message(jobID, "Drawing the picture")
	}

	started := time.Now()
	defer func() { recordImageCall(ctx, req, provider, keySource, resp, err, started) }()
	if own != nil {
		// Built for this call: this provider only, no fallback to the server's.
		if err = genReq.Normalize(); err != nil {
			return nil, err
		}
		resp, err = own.Generate(jobCtx, genReq)
		if err != nil {
			err = imageStopError(jobCtx, err)
			if jobCtx.Err() == nil {
				s.access.Failed(ctx, req.OrgID, provider, err)
			}
			return nil, err
		}
	} else {
		genCtx := jobCtx
		if s.access != nil && req.OrgID != uuid.Nil {
			// The fallback order never reaches a provider on the org's own key.
			genCtx = imagegen.WithFallbackSkip(jobCtx, func(p string) bool {
				return !s.access.FallbackOK(ctx, req.OrgID, p)
			})
		}
		resp, err = s.router.Generate(genCtx, req.Provider, genReq)
		if err != nil {
			err = imageStopError(jobCtx, err)
			return nil, err
		}
	}
	jobs.Message(jobID, "Saving the picture")

	result = &GenerateImageResult{
		PNG:        resp.PNG,
		Provider:   resp.Provider,
		Model:      resp.Model,
		Seed:       resp.Seed,
		Width:      resp.Width,
		Height:     resp.Height,
		DurationMS: resp.DurationMS,
	}

	if s.store != nil {
		url, err := s.store.Put(ctx, req.OrgID, resp.PNG)
		if err != nil {
			s.logger.Warn("image generated but not stored",
				zap.Error(err), zap.String("provider", resp.Provider))
		} else {
			result.URL = url
		}
	}

	if s.repo != nil {
		record := &model.GeneratedImage{
			OrgID:      req.OrgID,
			CreatedBy:  req.UserID,
			Prompt:     req.Prompt,
			Provider:   resp.Provider,
			Model:      resp.Model,
			Seed:       resp.Seed,
			Width:      resp.Width,
			Height:     resp.Height,
			URL:        result.URL,
			Source:     source,
			BlogRunID:  req.BlogRunID,
			DurationMS: resp.DurationMS,
			KeySource:  keySource,
		}
		if err := s.repo.Create(ctx, record); err != nil {
			s.logger.Warn("image generated but not recorded", zap.Error(err))
		} else {
			id := record.ID
			result.RecordID = &id
		}
	}

	return result, nil
}

// ListModels reports every image model available across configured providers.
func (s *ImageService) ListModels(ctx context.Context) []imagegen.ModelInfo {
	models, _ := s.DiscoverModels(ctx)
	return models
}

// DiscoverModels is ListModels plus, per provider whose model list could not
// be read, the reason.
func (s *ImageService) DiscoverModels(ctx context.Context) ([]imagegen.ModelInfo, map[string]string) {
	if !s.Enabled() {
		return nil, nil
	}
	return s.router.Discover(ctx)
}

// HasProvider reports whether the named image provider is configured.
func (s *ImageService) HasProvider(name string) bool {
	return s.Enabled() && slices.Contains(s.router.Providers(), name)
}

// Routes returns the org's image model per task.
func (s *ImageService) Routes(ctx context.Context, orgID uuid.UUID) (map[string]model.ImageRoute, error) {
	if s == nil || s.repo == nil {
		return map[string]model.ImageRoute{}, nil
	}
	return s.repo.Routes(ctx, orgID)
}

// SetRoutes replaces the org's image model per task. The caller validates.
func (s *ImageService) SetRoutes(ctx context.Context, orgID uuid.UUID, routes map[string]model.ImageRoute, updatedBy *uuid.UUID) error {
	if s == nil || s.repo == nil {
		return fmt.Errorf("image routing needs a database")
	}
	return s.repo.PutRoutes(ctx, orgID, routes, updatedBy)
}

// DefaultProvider names the provider used when a request does not choose one.
func (s *ImageService) DefaultProvider() string {
	if s == nil {
		return ""
	}
	return s.router.DefaultProvider()
}

// CanLetter reports whether a configured provider letters need's text with
// its default model (imagegen.Letters).
func (s *ImageService) CanLetter(need imagegen.TextNeed) bool {
	return s != nil && s.router.CanLetter(need)
}

// Recent lists the images this org has generated, newest first.
func (s *ImageService) Recent(ctx context.Context, orgID uuid.UUID, limit int) ([]model.GeneratedImage, error) {
	if s.repo == nil {
		return nil, fmt.Errorf("image history is not available on this server")
	}
	return s.repo.ListByOrg(ctx, orgID, limit)
}

// Fetch returns a stored image's bytes by object key.
func (s *ImageService) Fetch(ctx context.Context, key string) ([]byte, error) {
	if s.store == nil {
		return nil, fmt.Errorf("image storage is not configured on this server")
	}
	return s.store.Get(ctx, key)
}

// StoreUpload keeps a user-supplied image (e.g. a product photo) in the same
// bucket and URL scheme as generated images, so it can be fetched back by key
// and served by the existing file route. Returns the serving URL.
func (s *ImageService) StoreUpload(ctx context.Context, orgID uuid.UUID, data []byte, ext, contentType string) (string, error) {
	if s.store == nil {
		return "", fmt.Errorf("image storage is not configured on this server")
	}
	return s.store.PutFile(ctx, orgID, data, ext, contentType)
}

// ProviderStatuses reports every image provider, configured or not, for the
// "Built-in providers" cards.
func (s *ImageService) ProviderStatuses() []imagegen.ProviderStatus {
	if s == nil {
		return nil
	}
	return s.router.Statuses()
}

// FallbackOrder is the configured provider fallback chain.
func (s *ImageService) FallbackOrder() []string {
	if s == nil {
		return nil
	}
	return s.router.FallbackOrder()
}

// Usage counts the org's images per provider and model over the last days.
func (s *ImageService) Usage(ctx context.Context, orgID uuid.UUID, days int) ([]model.ImageUsage, error) {
	if s == nil || s.repo == nil {
		return nil, fmt.Errorf("image usage is not available on this server")
	}
	if days <= 0 || days > 365 {
		days = 30
	}
	return s.repo.Usage(ctx, orgID, time.Now().AddDate(0, 0, -days))
}

// recordImageCall records one image generation as an AI model call for the
// Usage dashboard, priced per image or by the tokens the reply reported.
// Images drawn by Claude are skipped: the Claude calls that drew them are
// recorded (and priced) themselves.
func recordImageCall(ctx context.Context, req GenerateImageRequest, provider, keySource string,
	resp *imagegen.GenerateResponse, err error, started time.Time) {
	if resp == nil && err == nil {
		return // stopped before any provider was called
	}
	model := req.Model
	var u llm.Usage
	if resp != nil {
		provider, model, u = resp.Provider, firstNonEmptyString(resp.Model, model), resp.Usage
	}
	if provider == imagegen.ProviderClaude || provider == imagegen.ProviderClaudeArt || provider == "" {
		return
	}
	if _, ok := usage.ActorFrom(ctx); !ok {
		ctx = usage.WithActor(ctx, req.OrgID.String(), idOrEmpty(req.UserID), "")
	}
	if keySource == "" {
		keySource = "platform"
	}
	llmbench.RecordCall(ctx, llmbench.Call{
		Provider: provider, Model: model, ModelType: usage.TypeImage,
		Units: 1, UnitType: "image", Usage: u, Stage: "image_" + req.Source,
		KeySource: keySource, Start: started, End: time.Now(), Err: err,
	})
}

func idOrEmpty(id *uuid.UUID) string {
	if id == nil || *id == uuid.Nil {
		return ""
	}
	return id.String()
}

func firstNonEmptyString(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// ModelFor names the provider and model an image for source would be made
// with now: the org's route for source while its provider is configured,
// else the task's default (IMAGE_TASK_DEFAULTS), else the platform default.
func (s *ImageService) ModelFor(ctx context.Context, orgID uuid.UUID, source string) (string, string) {
	if !s.Enabled() {
		return "", ""
	}
	provider, model := "", ""
	if rt, _, ok := s.routeFor(ctx, orgID, source); ok {
		provider, model = rt.Provider, rt.Model
	}
	return s.router.Planned(provider, model)
}
