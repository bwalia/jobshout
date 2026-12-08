package video

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/repository"
)

func doneRun(orgID uuid.UUID) model.VideoRun {
	return model.VideoRun{
		ID: uuid.New(), OrgID: orgID, Status: model.VideoRunDone, Title: "Why Tides Turn",
		Topic: "How the moon moves the sea", VideoURL: "https://int.example/api/v1/images/file/o/2026/12/v.mp4",
		ThumbnailURL: "https://int.example/api/v1/images/file/o/2026/12/t.jpg",
		CreatedAt:    time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC),
	}
}

func shareService(runs *fakeRuns) *Service {
	cfg := testConfig()
	cfg.PublicBaseURL = "https://int.example"
	svc := NewService(fakeWriter{}, &fakeMedia{}, &fakeStore{}, cfg, nil)
	svc.BindRuns(runs)
	return svc
}

func TestShareMakesOneLinkThatSurvivesUnshare(t *testing.T) {
	orgID := uuid.New()
	runs := newFakeRuns()
	run := doneRun(orgID)
	runs.put(&run)
	svc := shareService(runs)
	ctx := context.Background()

	shared, err := svc.Share(ctx, orgID, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !ValidShareID(shared.ShareID) || len(shared.ShareID) != shareIDLen || !shared.IsPublic {
		t.Fatalf("share = %q public=%v", shared.ShareID, shared.IsPublic)
	}
	if got, want := svc.ShareURL(shared), "https://int.example/v/"+shared.ShareID; got != want {
		t.Errorf("ShareURL = %q, want %q", got, want)
	}

	off, err := svc.Unshare(ctx, orgID, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if off.IsPublic || off.ShareID != shared.ShareID {
		t.Fatalf("unshare: public=%v id=%q (want the same id, off)", off.IsPublic, off.ShareID)
	}
	if _, err := svc.Public(ctx, shared.ShareID, true); !errors.Is(err, repository.ErrVideoRunNotFound) {
		t.Errorf("a link that is off must 404, got %v", err)
	}

	again, err := svc.Share(ctx, orgID, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if again.ShareID != shared.ShareID {
		t.Errorf("sharing again changed the link: %q → %q", shared.ShareID, again.ShareID)
	}
}

func TestOnlyAFinishedVideoInTheOrgCanBeShared(t *testing.T) {
	orgID := uuid.New()
	runs := newFakeRuns()
	rendering := doneRun(orgID)
	rendering.Status, rendering.VideoURL = model.VideoRunRendering, ""
	runs.put(&rendering)
	done := doneRun(orgID)
	runs.put(&done)
	svc := shareService(runs)
	ctx := context.Background()

	if _, err := svc.Share(ctx, orgID, rendering.ID); !errors.Is(err, ErrNotShareable) {
		t.Errorf("rendering video: err = %v, want ErrNotShareable", err)
	}
	if _, err := svc.Download(ctx, orgID, rendering.ID); !errors.Is(err, ErrNotShareable) {
		t.Errorf("rendering download: err = %v, want ErrNotShareable", err)
	}
	if _, err := svc.Share(ctx, uuid.New(), done.ID); !errors.Is(err, repository.ErrVideoRunNotFound) {
		t.Errorf("another org's video: err = %v, want not found", err)
	}
}

func TestPublicShowsTheVideoAndCountsViews(t *testing.T) {
	orgID := uuid.New()
	runs := newFakeRuns()
	run := doneRun(orgID)
	run.Brief.Format = "portrait"
	runs.put(&run)
	svc := shareService(runs)
	ctx := context.Background()
	shared, _ := svc.Share(ctx, orgID, run.ID)

	for i := 0; i < 2; i++ {
		if _, err := svc.Public(ctx, shared.ShareID, true); err != nil {
			t.Fatal(err)
		}
	}
	pv, err := svc.Public(ctx, shared.ShareID, false)
	if err != nil {
		t.Fatal(err)
	}
	if pv.Views != 2 {
		t.Errorf("views = %d, want 2 (the uncounted read adds none)", pv.Views)
	}
	if pv.Title != "Why Tides Turn" || pv.Description != "How the moon moves the sea" || !pv.Portrait ||
		pv.VideoURL != run.VideoURL || pv.ThumbnailURL != run.ThumbnailURL {
		t.Errorf("public video = %+v", pv)
	}
}

func TestDownloadNameAndURL(t *testing.T) {
	created := time.Date(2026, 12, 8, 23, 0, 0, 0, time.UTC)
	if got := DownloadName("Why Tides Turn: A 60s Guide!", "", created); got != "jobshout-video-why-tides-turn-a-60s-guide-2026-12-08.mp4" {
		t.Errorf("DownloadName = %q", got)
	}
	if got := DownloadName("", "", created); got != "jobshout-video-2026-12-08.mp4" {
		t.Errorf("DownloadName (no title) = %q", got)
	}
	if got := DownloadURL("/api/v1/images/file/o/v.mp4", "a b.mp4"); got != "/api/v1/images/file/o/v.mp4?download=a+b.mp4" {
		t.Errorf("DownloadURL = %q", got)
	}
	if got := storeKey("https://x/api/v1/images/file/o/2026/12/v.mp4?download=a"); got != "o/2026/12/v.mp4" {
		t.Errorf("storeKey = %q", got)
	}
}

func TestShareIDsAreRandomAndValid(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		id, err := newShareID()
		if err != nil || !ValidShareID(id) || seen[id] {
			t.Fatalf("id %q err %v dup %v", id, err, seen[id])
		}
		seen[id] = true
	}
	for _, bad := range []string{"", "short", "has-dash-in-it", strings.Repeat("a", 33), "../../etc"} {
		if ValidShareID(bad) {
			t.Errorf("ValidShareID(%q) = true", bad)
		}
	}
}

func TestThumbnailFromARealVideo(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	src := dir + "/v.mp4"
	// Two seconds of test pattern: enough for the 1 s frame.
	if out, err := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i",
		"testsrc=size=320x180:rate=10:duration=2", "-pix_fmt", "yuv420p", src).CombinedOutput(); err != nil {
		t.Skipf("cannot make a test video: %v %s", err, out)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	jpg, err := Thumbnail(context.Background(), ffmpeg, data)
	if err != nil {
		t.Fatal(err)
	}
	if len(jpg) < 3 || jpg[0] != 0xFF || jpg[1] != 0xD8 {
		t.Fatalf("not a JPEG (%d bytes)", len(jpg))
	}
	if _, err := Thumbnail(context.Background(), ffmpeg, []byte("not a video")); err == nil {
		t.Error("garbage input must fail")
	}
}
