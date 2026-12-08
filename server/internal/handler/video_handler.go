package handler

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/repository"
	"github.com/jobshout/server/internal/video"
)

// VideoRuns is what the Video Producer tab reads and does. Satisfied by
// *video.Service.
type VideoRuns interface {
	List(ctx context.Context, orgID uuid.UUID, limit int) ([]model.VideoRun, error)
	Get(ctx context.Context, orgID, id uuid.UUID) (*model.VideoRun, error)
	Cancel(ctx context.Context, orgID, id uuid.UUID) (*model.VideoRun, error)
}

// VideoSharing is the public-link and download side of finished videos.
// Satisfied by *video.Service.
type VideoSharing interface {
	Share(ctx context.Context, orgID, id uuid.UUID) (*model.VideoRun, error)
	Unshare(ctx context.Context, orgID, id uuid.UUID) (*model.VideoRun, error)
	Download(ctx context.Context, orgID, id uuid.UUID) (string, error)
	Public(ctx context.Context, shareID string, countView bool) (*model.PublicVideo, error)
	ShareURL(run *model.VideoRun) string
}

// VideoHandler serves the Video Producer's tab: every run and where it has got
// to, plus sharing and downloading a finished video. Videos start through
// POST /tasks/launch like any other agent. Every route except PublicVideo is
// scoped to the caller's org.
type VideoHandler struct {
	runs  VideoRuns
	share VideoSharing
}

// NewVideoHandler constructs the handler.
func NewVideoHandler(runs VideoRuns) *VideoHandler {
	h := &VideoHandler{runs: runs}
	if s, ok := runs.(VideoSharing); ok {
		h.share = s
	}
	return h
}

// videoShareResponse is a run with its public link spelled out.
type videoShareResponse struct {
	*model.VideoRun
	ShareURL string `json:"share_url"`
}

// ShareRun POST /api/v1/videos/runs/{runID}/share — turn the public link on
// (making it the first time) and return it.
func (h *VideoHandler) ShareRun(w http.ResponseWriter, r *http.Request) {
	orgID, id, ok := videoRun(w, r)
	if !ok || !h.sharing(w) {
		return
	}
	run, err := h.share.Share(r.Context(), orgID, id)
	if err != nil {
		videoError(w, err)
		return
	}
	RespondJSON(w, http.StatusOK, videoShareResponse{VideoRun: run, ShareURL: h.share.ShareURL(run)})
}

// UnshareRun POST /api/v1/videos/runs/{runID}/unshare — turn the public link
// off. The link is kept, so sharing again brings the same one back.
func (h *VideoHandler) UnshareRun(w http.ResponseWriter, r *http.Request) {
	orgID, id, ok := videoRun(w, r)
	if !ok || !h.sharing(w) {
		return
	}
	run, err := h.share.Unshare(r.Context(), orgID, id)
	if err != nil {
		videoError(w, err)
		return
	}
	RespondJSON(w, http.StatusOK, videoShareResponse{VideoRun: run, ShareURL: h.share.ShareURL(run)})
}

// DownloadRun GET /api/v1/videos/runs/{runID}/download — redirect to the file
// served as an attachment named jobshout-video-<title>-<date>.mp4.
func (h *VideoHandler) DownloadRun(w http.ResponseWriter, r *http.Request) {
	orgID, id, ok := videoRun(w, r)
	if !ok || !h.sharing(w) {
		return
	}
	u, err := h.share.Download(r.Context(), orgID, id)
	if err != nil {
		videoError(w, err)
		return
	}
	http.Redirect(w, r, u, http.StatusFound)
}

// PublicVideo GET /api/v1/public/videos/{shareID} — a shared video for the
// public watch page. No auth: the slug is the capability. ?view=1 counts a
// view (the page sends it once per render; link-preview fetches do not).
func (h *VideoHandler) PublicVideo(w http.ResponseWriter, r *http.Request) {
	if !h.sharing(w) {
		return
	}
	shareID := chi.URLParam(r, "shareID")
	if !video.ValidShareID(shareID) {
		RespondError(w, http.StatusNotFound, "video not found")
		return
	}
	pv, err := h.share.Public(r.Context(), shareID, r.URL.Query().Get("view") == "1")
	if err != nil {
		if errors.Is(err, repository.ErrVideoRunNotFound) {
			RespondError(w, http.StatusNotFound, "video not found")
			return
		}
		videoError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	RespondJSON(w, http.StatusOK, pv)
}

func (h *VideoHandler) sharing(w http.ResponseWriter) bool {
	if h.share == nil {
		RespondError(w, http.StatusServiceUnavailable, "video sharing is not available")
		return false
	}
	return true
}

// videoRunsLimit is how much history the tab shows.
const videoRunsLimit = 50

// ListRuns GET /api/v1/videos/runs
func (h *VideoHandler) ListRuns(w http.ResponseWriter, r *http.Request) {
	orgID, ok := videoOrg(w, r)
	if !ok {
		return
	}
	runs, err := h.runs.List(r.Context(), orgID, videoRunsLimit)
	if err != nil {
		videoError(w, err)
		return
	}
	RespondJSON(w, http.StatusOK, map[string]any{"data": runs})
}

// GetRun GET /api/v1/videos/runs/{runID}
func (h *VideoHandler) GetRun(w http.ResponseWriter, r *http.Request) {
	orgID, id, ok := videoRun(w, r)
	if !ok {
		return
	}
	run, err := h.runs.Get(r.Context(), orgID, id)
	if err != nil {
		videoError(w, err)
		return
	}
	RespondJSON(w, http.StatusOK, run)
}

// CancelRun POST /api/v1/videos/runs/{runID}/cancel
func (h *VideoHandler) CancelRun(w http.ResponseWriter, r *http.Request) {
	orgID, id, ok := videoRun(w, r)
	if !ok {
		return
	}
	run, err := h.runs.Cancel(r.Context(), orgID, id)
	if err != nil {
		videoError(w, err)
		return
	}
	RespondJSON(w, http.StatusOK, run)
}

func videoOrg(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	orgID, err := uuid.Parse(middleware.GetOrgID(r.Context()))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid org_id in token")
		return uuid.Nil, false
	}
	return orgID, true
}

func videoRun(w http.ResponseWriter, r *http.Request) (uuid.UUID, uuid.UUID, bool) {
	orgID, ok := videoOrg(w, r)
	if !ok {
		return uuid.Nil, uuid.Nil, false
	}
	id, err := uuid.Parse(chi.URLParam(r, "runID"))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid run ID")
		return uuid.Nil, uuid.Nil, false
	}
	return orgID, id, true
}

func videoError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, repository.ErrVideoRunNotFound):
		RespondError(w, http.StatusNotFound, "video run not found")
	case errors.Is(err, video.ErrNotShareable):
		RespondError(w, http.StatusConflict, err.Error())
	case errors.Is(err, video.ErrNoRuns):
		RespondError(w, http.StatusServiceUnavailable, err.Error())
	default:
		RespondError(w, http.StatusInternalServerError, "video runs: "+err.Error())
	}
}
