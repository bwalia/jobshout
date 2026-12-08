package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/repository"
	"github.com/jobshout/server/internal/video"
)

// fakeVideoShare is a VideoRuns that also shares, as *video.Service does.
type fakeVideoShare struct {
	fakeVideoRuns
	views int
}

func (f *fakeVideoShare) Share(ctx context.Context, orgID, id uuid.UUID) (*model.VideoRun, error) {
	run, err := f.Get(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	if run.Status != model.VideoRunDone {
		return nil, video.ErrNotShareable
	}
	f.run.ShareID, f.run.IsPublic = "abcDEF234567", true
	r := f.run
	return &r, nil
}

func (f *fakeVideoShare) Unshare(ctx context.Context, orgID, id uuid.UUID) (*model.VideoRun, error) {
	if _, err := f.Get(ctx, orgID, id); err != nil {
		return nil, err
	}
	f.run.IsPublic = false
	r := f.run
	return &r, nil
}

func (f *fakeVideoShare) Download(ctx context.Context, orgID, id uuid.UUID) (string, error) {
	if _, err := f.Get(ctx, orgID, id); err != nil {
		return "", err
	}
	return "/api/v1/images/file/o/v.mp4?download=jobshout-video-x-2026-12-08.mp4", nil
}

func (f *fakeVideoShare) Public(_ context.Context, shareID string, countView bool) (*model.PublicVideo, error) {
	if shareID != f.run.ShareID || !f.run.IsPublic {
		return nil, repository.ErrVideoRunNotFound
	}
	if countView {
		f.views++
	}
	return &model.PublicVideo{ShareID: shareID, Title: f.run.Title, VideoURL: f.run.VideoURL, Views: f.views}, nil
}

func (f *fakeVideoShare) ShareURL(run *model.VideoRun) string {
	if run.ShareID == "" {
		return ""
	}
	return "https://int.example/v/" + run.ShareID
}

func shareRouter(h *VideoHandler, orgID uuid.UUID) http.Handler {
	r := chi.NewRouter()
	r.Get("/public/videos/{shareID}", h.PublicVideo)
	r.Group(func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				ctx := context.WithValue(req.Context(), middleware.ContextKeyOrgID, orgID.String())
				next.ServeHTTP(w, req.WithContext(ctx))
			})
		})
		r.Post("/runs/{runID}/share", h.ShareRun)
		r.Post("/runs/{runID}/unshare", h.UnshareRun)
		r.Get("/runs/{runID}/download", h.DownloadRun)
	})
	return r
}

func do(t *testing.T, h http.Handler, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

func TestVideoShareRoutes(t *testing.T) {
	orgID := uuid.New()
	f := &fakeVideoShare{fakeVideoRuns: fakeVideoRuns{run: model.VideoRun{
		ID: uuid.New(), OrgID: orgID, Status: model.VideoRunDone, Title: "Tides", VideoURL: "/v.mp4"}}}
	h := NewVideoHandler(f)
	if h.share == nil {
		t.Fatal("a VideoRuns that can share must enable sharing")
	}
	router := shareRouter(h, orgID)
	runPath := "/runs/" + f.run.ID.String()

	rec := do(t, router, http.MethodPost, runPath+"/share")
	if rec.Code != http.StatusOK {
		t.Fatalf("share: %d %s", rec.Code, rec.Body)
	}
	var shared struct {
		ShareID  string `json:"share_id"`
		IsPublic bool   `json:"is_public"`
		ShareURL string `json:"share_url"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &shared)
	if shared.ShareURL != "https://int.example/v/abcDEF234567" || !shared.IsPublic {
		t.Errorf("share response = %+v", shared)
	}

	// The public page reads it without auth, and counts a view only when asked.
	if rec := do(t, router, http.MethodGet, "/public/videos/abcDEF234567"); rec.Code != http.StatusOK {
		t.Fatalf("public: %d", rec.Code)
	}
	rec = do(t, router, http.MethodGet, "/public/videos/abcDEF234567?view=1")
	var pv model.PublicVideo
	_ = json.Unmarshal(rec.Body.Bytes(), &pv)
	if pv.Views != 1 || pv.Title != "Tides" {
		t.Errorf("public video = %+v", pv)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("public video must not be cached (views, unshare)")
	}
	for _, bad := range []string{"nope", "abcDEF234567x", "..%2F..%2Fx"} {
		if rec := do(t, router, http.MethodGet, "/public/videos/"+bad); rec.Code != http.StatusNotFound {
			t.Errorf("public %q: %d, want 404", bad, rec.Code)
		}
	}

	rec = do(t, router, http.MethodGet, runPath+"/download")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") == "" {
		t.Errorf("download: %d location=%q", rec.Code, rec.Header().Get("Location"))
	}

	if rec := do(t, router, http.MethodPost, runPath+"/unshare"); rec.Code != http.StatusOK {
		t.Fatalf("unshare: %d", rec.Code)
	}
	if rec := do(t, router, http.MethodGet, "/public/videos/abcDEF234567"); rec.Code != http.StatusNotFound {
		t.Errorf("after unshare the public page must 404, got %d", rec.Code)
	}

	// Another org's video is not found; an unfinished one cannot be shared.
	if rec := do(t, router, http.MethodPost, "/runs/"+uuid.NewString()+"/share"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown run: %d, want 404", rec.Code)
	}
	f.run.Status = model.VideoRunRendering
	if rec := do(t, router, http.MethodPost, runPath+"/share"); rec.Code != http.StatusConflict {
		t.Errorf("unfinished: %d, want 409", rec.Code)
	}
}

func TestDownloadFilenameIsHeaderSafe(t *testing.T) {
	for _, c := range []struct{ in, key, want string }{
		{"", "o/v.mp4", ""},
		{"jobshout-video-tides-2026-12-08.mp4", "o/v.mp4", "jobshout-video-tides-2026-12-08.mp4"},
		{"my video.mp4", "o/v.mp4", "my-video.mp4"},
		{"evil\"\r\nSet-Cookie: x=1.exe", "o/v.mp4", "evilSet-Cookie-x1.mp4"},
		{"../../etc/passwd", "o/t.jpg", "etcpasswd.jpg"},
		{"\"\"", "o/v.mp4", "jobshout-file.mp4"},
	} {
		if got := downloadFilename(c.in, c.key); got != c.want {
			t.Errorf("downloadFilename(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
