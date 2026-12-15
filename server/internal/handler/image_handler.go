package handler

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/imagegen"
	"github.com/jobshout/server/internal/imagestore"
	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/service"
)

// ImageHandler serves the image generation API: generating one, listing what
// can generate it, browsing what has been generated, and serving the bytes.
type ImageHandler struct {
	images *service.ImageService
}

// NewImageHandler builds the handler over the image service.
func NewImageHandler(images *service.ImageService) *ImageHandler {
	return &ImageHandler{images: images}
}

// generateImageRequest is the POST body.
type generateImageRequest struct {
	Prompt   string `json:"prompt"`
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
	Steps    int    `json:"steps,omitempty"`
	Seed     int64  `json:"seed,omitempty"`
}

// generateImageResponse is what comes back.
type generateImageResponse struct {
	// URL is empty when object storage is not configured. ImageBase64 is
	// populated in exactly that case, so the caller can still display what it
	// asked for — a picture that exists but has no home is still a picture.
	URL         string `json:"url,omitempty"`
	ImageBase64 string `json:"image_base64,omitempty"`

	Provider   string `json:"provider"`
	Model      string `json:"model"`
	Seed       int64  `json:"seed"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	DurationMS int    `json:"duration_ms"`
	ID         string `json:"id,omitempty"`
}

// Generate handles POST /api/v1/images/generate.
func (h *ImageHandler) Generate(w http.ResponseWriter, r *http.Request) {
	orgID, ok := h.orgFromRequest(w, r)
	if !ok {
		return
	}

	var req generateImageRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Prompt) == "" {
		RespondError(w, http.StatusBadRequest, "a prompt is required")
		return
	}

	// The person who asked is recorded where there is one. A request made by a
	// schedule has no user, and the column is nullable for that reason.
	var userID *uuid.UUID
	if raw := middleware.GetUserID(r.Context()); raw != "" {
		if parsed, err := uuid.Parse(raw); err == nil {
			userID = &parsed
		}
	}

	seed := req.Seed
	if seed == 0 {
		seed = -1
	}

	result, err := h.images.Generate(r.Context(), service.GenerateImageRequest{
		OrgID:    orgID,
		UserID:   userID,
		Prompt:   req.Prompt,
		Provider: req.Provider,
		Model:    req.Model,
		Width:    req.Width,
		Height:   req.Height,
		Steps:    req.Steps,
		Seed:     seed,
		Source:   model.ImageSourceManual,
	})
	if err != nil {
		if RespondAccessDenied(w, err) {
			return
		}
		RespondError(w, imageErrorStatus(err), err.Error())
		return
	}

	resp := generateImageResponse{
		URL:        result.URL,
		Provider:   result.Provider,
		Model:      result.Model,
		Seed:       result.Seed,
		Width:      result.Width,
		Height:     result.Height,
		DurationMS: result.DurationMS,
	}
	if result.RecordID != nil {
		resp.ID = result.RecordID.String()
	}
	if result.URL == "" {
		resp.ImageBase64 = base64.StdEncoding.EncodeToString(result.PNG)
	}

	RespondJSON(w, http.StatusOK, resp)
}

// imageRoutingResponse is GET/PUT /api/v1/images/routing: the tasks an org
// can give its own image model, and the ones it has.
type imageRoutingResponse struct {
	Tasks  []model.ImageTask           `json:"tasks"`
	Routes map[string]model.ImageRoute `json:"routes"`
	// Defaults is what a task without a route uses, for tasks that have a
	// default of their own; the rest use the platform default.
	Defaults map[string]model.ImageRoute `json:"defaults"`
}

func (h *ImageHandler) respondRouting(w http.ResponseWriter, r *http.Request, orgID uuid.UUID) {
	routes, err := h.images.Routes(r.Context(), orgID)
	if err != nil {
		RespondError(w, http.StatusInternalServerError, "failed to load image routing")
		return
	}
	RespondJSON(w, http.StatusOK, imageRoutingResponse{
		Tasks: model.ImageTasks, Routes: routes, Defaults: h.images.TaskDefaults(),
	})
}

// Routing handles GET /api/v1/images/routing.
func (h *ImageHandler) Routing(w http.ResponseWriter, r *http.Request) {
	if orgID, ok := h.orgFromRequest(w, r); ok {
		h.respondRouting(w, r, orgID)
	}
}

// PutRouting handles PUT /api/v1/images/routing. Every route names a known
// task and a configured provider; a task left out uses the platform default.
func (h *ImageHandler) PutRouting(w http.ResponseWriter, r *http.Request) {
	orgID, ok := h.orgFromRequest(w, r)
	if !ok {
		return
	}
	var req struct {
		Routes map[string]model.ImageRoute `json:"routes"`
	}
	if !DecodeJSON(w, r, &req) {
		return
	}
	for source, rt := range req.Routes {
		if !slices.ContainsFunc(model.ImageTasks, func(t model.ImageTask) bool { return t.Source == source }) {
			RespondError(w, http.StatusBadRequest, "unknown image task "+source)
			return
		}
		if !h.images.HasProvider(rt.Provider) {
			RespondError(w, http.StatusBadRequest, "image provider "+rt.Provider+" is not configured")
			return
		}
	}
	var userID *uuid.UUID
	if parsed, err := uuid.Parse(middleware.GetUserID(r.Context())); err == nil {
		userID = &parsed
	}
	if err := h.images.SetRoutes(r.Context(), orgID, req.Routes, userID); err != nil {
		RespondError(w, http.StatusInternalServerError, "failed to save image routing")
		return
	}
	h.respondRouting(w, r, orgID)
}

// imageModelsResponse is the payload behind the image model picker. It mirrors
// the LLM picker's shape so the two controls can share a component.
type imageModelsResponse struct {
	Enabled         bool                 `json:"enabled"`
	DefaultProvider string               `json:"default_provider"`
	Models          []imagegen.ModelInfo `json:"models"`
	// ProviderErrors says, per provider, why its model list could not be
	// read; the picker shows it so a missing provider is explained.
	ProviderErrors map[string]string `json:"provider_errors,omitempty"`
}

// ListModels handles GET /api/v1/images/models.
//
// It answers with enabled:false rather than an error when nothing is
// configured: "this platform cannot draw" is a state the UI should render, not
// a failure it should apologise for.
func (h *ImageHandler) ListModels(w http.ResponseWriter, r *http.Request) {
	if !h.images.Enabled() {
		RespondJSON(w, http.StatusOK, imageModelsResponse{Enabled: false, Models: []imagegen.ModelInfo{}})
		return
	}

	models, problems := h.images.DiscoverModels(r.Context())
	if models == nil {
		models = []imagegen.ModelInfo{}
	}
	RespondJSON(w, http.StatusOK, imageModelsResponse{
		Enabled:         true,
		DefaultProvider: h.images.DefaultProvider(),
		Models:          models,
		ProviderErrors:  problems,
	})
}

// imageProvidersResponse is GET /api/v1/images/providers.
type imageProvidersResponse struct {
	DefaultProvider string                    `json:"default_provider"`
	FallbackOrder   []string                  `json:"fallback_order"`
	Providers       []imagegen.ProviderStatus `json:"providers"`
}

// Providers handles GET /api/v1/images/providers: one status per image
// provider (available, not configured or disabled). Only names and states are
// returned; keys never leave the server.
func (h *ImageHandler) Providers(w http.ResponseWriter, r *http.Request) {
	providers := h.images.ProviderStatuses()
	if providers == nil {
		providers = []imagegen.ProviderStatus{}
	}
	order := h.images.FallbackOrder()
	if order == nil {
		order = []string{}
	}
	RespondJSON(w, http.StatusOK, imageProvidersResponse{
		DefaultProvider: h.images.DefaultProvider(),
		FallbackOrder:   order,
		Providers:       providers,
	})
}

// Usage handles GET /api/v1/images/usage?days=30: images drawn per provider
// and model.
func (h *ImageHandler) Usage(w http.ResponseWriter, r *http.Request) {
	orgID, ok := h.orgFromRequest(w, r)
	if !ok {
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	usage, err := h.images.Usage(r.Context(), orgID, days)
	if err != nil {
		RespondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	RespondJSON(w, http.StatusOK, map[string]any{"usage": usage})
}

// List handles GET /api/v1/images — the org's generated images, newest first.
func (h *ImageHandler) List(w http.ResponseWriter, r *http.Request) {
	orgID, ok := h.orgFromRequest(w, r)
	if !ok {
		return
	}

	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))

	images, err := h.images.Recent(r.Context(), orgID, limit)
	if err != nil {
		RespondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	RespondJSON(w, http.StatusOK, map[string]any{"images": images})
}

// Serve handles GET /api/v1/images/file/* — the stored bytes.
//
// The route is registered without auth: object keys contain UUIDs (not
// sequential IDs), and CMS featured-image previews load this URL with a plain
// <img> that cannot attach a JWT.
func (h *ImageHandler) Serve(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimPrefix(r.URL.Path, imagestore.URLPrefix)
	if key == "" {
		RespondError(w, http.StatusBadRequest, "missing image key")
		return
	}

	data, err := h.images.Fetch(r.Context(), key)
	if err != nil {
		RespondError(w, http.StatusNotFound, "image not found")
		return
	}

	w.Header().Set("Content-Type", contentTypeForKey(key))
	// ?download=<name> saves the file instead of playing it (the Download
	// buttons). The name is reduced to safe characters and keeps the key's
	// extension, so it cannot smuggle in a header or a different file type.
	if name := downloadFilename(r.URL.Query().Get("download"), key); name != "" {
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	}
	// Generated images never change: the key contains a UUID, so a new image is
	// a new key. Caching hard is safe and keeps an article's cover off the
	// storage backend on every page view.
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	// ServeContent, not Write: it answers Range requests, without which Safari
	// will not play a video at all and no browser can seek one.
	// ponytail: Fetch reads the whole object for each request, ranges
	// included. Fine at today's sizes (a 1-minute 720p video is ~6 MB); stream
	// the MinIO object (an io.ReadSeeker) here if videos grow past tens of MB.
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}

// Upload handles POST /api/v1/images/upload — a user-supplied image (a product
// photo for the Video Producer) stored in the image bucket so it can be fetched
// back by key and served by the file route. Multipart form, "file" field.
func (h *ImageHandler) Upload(w http.ResponseWriter, r *http.Request) {
	orgID, ok := h.orgFromRequest(w, r)
	if !ok {
		return
	}
	// 5 MB, matching the avatar cap; a product photo needs no more.
	r.Body = http.MaxBytesReader(w, r.Body, 5<<20)
	file, _, err := r.FormFile("file")
	if err != nil {
		RespondError(w, http.StatusBadRequest, "expected a multipart file field named 'file'")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		RespondError(w, http.StatusBadRequest, "could not read the uploaded file: "+err.Error())
		return
	}
	// Sniff the bytes rather than trust the client's header: the extension
	// decides the content type the file route serves it back with.
	ext, contentType, ok := imageUpload(http.DetectContentType(data))
	if !ok {
		RespondError(w, http.StatusBadRequest, "only PNG, JPEG, WebP or GIF images are allowed")
		return
	}
	url, err := h.images.StoreUpload(r.Context(), orgID, data, ext, contentType)
	if err != nil {
		RespondError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	RespondJSON(w, http.StatusOK, map[string]any{"url": url})
}

// imageUpload maps a sniffed content type to the key extension and content type
// to store an upload under. ok is false for anything that is not a web image.
func imageUpload(detected string) (ext, contentType string, ok bool) {
	switch {
	case strings.HasPrefix(detected, "image/png"):
		return "png", "image/png", true
	case strings.HasPrefix(detected, "image/jpeg"):
		return "jpg", "image/jpeg", true
	case strings.HasPrefix(detected, "image/webp"):
		return "webp", "image/webp", true
	case strings.HasPrefix(detected, "image/gif"):
		return "gif", "image/gif", true
	}
	return "", "", false
}

// contentTypeForKey serves a stored object as what its extension says it is.
// Generated images are PNG; the Video Producer stores MP4s and uploaded product
// photos (JPEG/WebP/GIF) in the same bucket and route.
func contentTypeForKey(key string) string {
	switch {
	case strings.HasSuffix(key, ".mp4"):
		return "video/mp4"
	case strings.HasSuffix(key, ".jpg"), strings.HasSuffix(key, ".jpeg"):
		return "image/jpeg"
	case strings.HasSuffix(key, ".webp"):
		return "image/webp"
	case strings.HasSuffix(key, ".gif"):
		return "image/gif"
	default:
		return "image/png"
	}
}

// downloadFilename makes a requested download name safe for a
// Content-Disposition header: letters, digits, dot, dash and underscore only,
// ending in the stored file's own extension. "" when none was asked for.
func downloadFilename(requested, key string) string {
	if strings.TrimSpace(requested) == "" {
		return ""
	}
	ext := path.Ext(key)
	base := strings.TrimSuffix(requested, path.Ext(requested))
	var b strings.Builder
	for _, c := range base {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.':
			b.WriteRune(c)
		case c == ' ':
			b.WriteRune('-')
		}
		if b.Len() >= 120 {
			break
		}
	}
	name := strings.Trim(b.String(), ".-")
	if name == "" {
		name = "jobshout-file"
	}
	return name + ext
}

// orgFromRequest resolves the calling organization, answering the request with
// an error and reporting false when there is none.
func (h *ImageHandler) orgFromRequest(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	raw := middleware.GetOrgID(r.Context())
	if raw == "" {
		RespondError(w, http.StatusUnauthorized, "missing organization context")
		return uuid.Nil, false
	}
	orgID, err := uuid.Parse(raw)
	if err != nil {
		RespondError(w, http.StatusUnauthorized, "invalid organization context")
		return uuid.Nil, false
	}
	return orgID, true
}

// imageErrorStatus maps a generation failure onto a status code that says what
// the caller should do about it.
//
// The distinction that matters is between "this server cannot do this" (fix
// configuration), "the generator is busy" (try again shortly) and "your request
// was wrong" (change it). Collapsing all three into 500 makes a busy GPU look
// like a bug.
func imageErrorStatus(err error) int {
	msg := err.Error()
	switch {
	case errors.Is(err, jobs.ErrStopped):
		// Stopped from the Tasks menu: the request was fine, the person
		// changed their mind.
		return http.StatusConflict
	case strings.Contains(msg, "took too long"):
		return http.StatusGatewayTimeout
	case strings.Contains(msg, "not configured"):
		return http.StatusServiceUnavailable
	case strings.Contains(msg, "busy"):
		return http.StatusServiceUnavailable
	case strings.Contains(msg, "a prompt is required"):
		return http.StatusBadRequest
	default:
		return http.StatusInternalServerError
	}
}
