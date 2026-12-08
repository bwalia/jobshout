package video

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/imagestore"
	"github.com/jobshout/server/internal/model"
)

// ErrNotShareable is returned for a run that has no finished video yet.
var ErrNotShareable = errors.New("only a finished video can be shared or downloaded")

// shareIDLen is the public slug's length: 12 characters of base62 is about 71
// bits, far past guessing, and still short enough to read out loud.
const shareIDLen = 12

const shareAlphabet = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// newShareID returns a random slug for a public link. The alphabet leaves out
// characters that are easy to confuse (0/O, 1/l/I).
func newShareID() (string, error) {
	var b strings.Builder
	max := big.NewInt(int64(len(shareAlphabet)))
	for i := 0; i < shareIDLen; i++ {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b.WriteByte(shareAlphabet[n.Int64()])
	}
	return b.String(), nil
}

var validShareID = regexp.MustCompile(`^[A-Za-z0-9]{8,32}$`)

// ValidShareID reports whether s could be a share slug, so a malformed one is
// a 404 without touching the database.
func ValidShareID(s string) bool { return validShareID.MatchString(s) }

// ShareURL is the public watch page for a run, or "" before it is shared.
func (s *Service) ShareURL(run *model.VideoRun) string {
	if run == nil || run.ShareID == "" {
		return ""
	}
	return strings.TrimRight(s.cfg.PublicBaseURL, "/") + "/v/" + run.ShareID
}

// Share turns a finished video's public link on, making the slug the first
// time, and makes its thumbnail if it has none (older videos) so the link
// previews well. The link stays the same across unshare and share.
func (s *Service) Share(ctx context.Context, orgID, id uuid.UUID) (*model.VideoRun, error) {
	if _, err := s.finished(ctx, orgID, id); err != nil {
		return nil, err
	}
	slug, err := newShareID()
	if err != nil {
		return nil, fmt.Errorf("video: share slug: %w", err)
	}
	shared, err := s.runs.SetShare(ctx, orgID, id, slug, true)
	if err != nil {
		return nil, err
	}
	if shared.ThumbnailURL == "" {
		if thumb := s.thumbnailFromStore(ctx, shared); thumb != "" {
			shared.ThumbnailURL = thumb
		}
	}
	return shared, nil
}

// Unshare turns a video's public link off. The slug is kept, so sharing again
// brings the same link back.
func (s *Service) Unshare(ctx context.Context, orgID, id uuid.UUID) (*model.VideoRun, error) {
	if s.runs == nil {
		return nil, ErrNoRuns
	}
	if _, err := s.runs.Get(ctx, orgID, id); err != nil {
		return nil, err
	}
	return s.runs.SetShare(ctx, orgID, id, "", false)
}

// Download returns where a finished video's file is served, asking for it as
// an attachment with a friendly name.
func (s *Service) Download(ctx context.Context, orgID, id uuid.UUID) (string, error) {
	run, err := s.finished(ctx, orgID, id)
	if err != nil {
		return "", err
	}
	return DownloadURL(run.VideoURL, DownloadName(run.Title, run.Topic, run.CreatedAt)), nil
}

// Public returns a shared video for the public watch page and, when countView,
// counts one view. repository.ErrVideoRunNotFound covers an unknown slug, a
// link turned off and a video that is not finished.
func (s *Service) Public(ctx context.Context, shareID string, countView bool) (*model.PublicVideo, error) {
	if s.runs == nil {
		return nil, ErrNoRuns
	}
	run, err := s.runs.PublicByShareID(ctx, shareID, countView)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(run.Title)
	if title == "" {
		title = strings.TrimSpace(run.Topic)
	}
	return &model.PublicVideo{
		ShareID:         run.ShareID,
		Title:           title,
		Description:     publicDescription(run),
		VideoURL:        run.VideoURL,
		ThumbnailURL:    run.ThumbnailURL,
		DurationSeconds: run.DurationSeconds,
		Portrait:        run.Brief.Format == "portrait",
		Views:           run.ShareViews,
		CreatedAt:       run.CreatedAt,
	}, nil
}

func (s *Service) finished(ctx context.Context, orgID, id uuid.UUID) (*model.VideoRun, error) {
	if s.runs == nil {
		return nil, ErrNoRuns
	}
	run, err := s.runs.Get(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	if run.Status != model.VideoRunDone || run.VideoURL == "" {
		return nil, ErrNotShareable
	}
	return run, nil
}

// publicDescription is the link preview's text: the topic, else the opening
// line of narration, kept to what previews show.
func publicDescription(run *model.VideoRun) string {
	d := strings.TrimSpace(run.Topic)
	if (d == "" || d == strings.TrimSpace(run.Title)) && len(run.Shots) > 0 {
		d = strings.TrimSpace(run.Shots[0].Narration)
	}
	if d == "" {
		d = "A narrated video made with JobShout."
	}
	if r := []rune(d); len(r) > 200 {
		d = strings.TrimSpace(string(r[:197])) + "…"
	}
	return d
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

// DownloadName is the file name a downloaded video is saved as:
// jobshout-video-<title>-<yyyy-mm-dd>.mp4.
func DownloadName(title, topic string, created time.Time) string {
	base := strings.TrimSpace(title)
	if base == "" {
		base = topic
	}
	slug := strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(base), "-"), "-")
	if r := []rune(slug); len(r) > 60 {
		slug = strings.Trim(string(r[:60]), "-")
	}
	if created.IsZero() {
		created = time.Now()
	}
	name := "jobshout-video"
	if slug != "" {
		name += "-" + slug
	}
	return name + "-" + created.UTC().Format("2006-01-02") + ".mp4"
}

// DownloadURL adds the download hint the file route turns into a
// Content-Disposition: attachment header.
func DownloadURL(fileURL, name string) string {
	sep := "?"
	if strings.Contains(fileURL, "?") {
		sep = "&"
	}
	return fileURL + sep + "download=" + url.QueryEscape(name)
}

// storeKey is the object key inside a stored file's URL, absolute or not.
func storeKey(fileURL string) string {
	i := strings.Index(fileURL, imagestore.URLPrefix)
	if i < 0 {
		return ""
	}
	key := fileURL[i+len(imagestore.URLPrefix):]
	if j := strings.IndexAny(key, "?#"); j >= 0 {
		key = key[:j]
	}
	return key
}

// storeThumbnail makes a thumbnail from the video's bytes and stores it,
// returning its URL ("" when it could not: no ffmpeg, a bad file). Best
// effort: a video without a thumbnail still plays, shares and downloads.
func (s *Service) storeThumbnail(ctx context.Context, orgID uuid.UUID, mp4 []byte) string {
	if s.store == nil {
		return ""
	}
	jpg, err := Thumbnail(ctx, s.cfg.FFmpeg, mp4)
	if err != nil {
		s.logger.Info("video: no thumbnail", zap.Error(err))
		return ""
	}
	u, err := s.store.PutFile(ctx, orgID, jpg, "jpg", "image/jpeg")
	if err != nil {
		s.logger.Info("video: storing the thumbnail failed", zap.Error(err))
		return ""
	}
	if s.cfg.PublicBaseURL != "" {
		u = strings.TrimRight(s.cfg.PublicBaseURL, "/") + u
	}
	return u
}

// thumbnailFromStore makes and records a thumbnail for a finished run that
// has none, reading the video back from the store.
func (s *Service) thumbnailFromStore(ctx context.Context, run *model.VideoRun) string {
	key := storeKey(run.VideoURL)
	if key == "" || s.store == nil {
		return ""
	}
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	data, err := s.store.Get(cctx, key)
	if err != nil || len(data) == 0 {
		s.logger.Info("video: reading the video for a thumbnail failed", zap.Error(err))
		return ""
	}
	thumb := s.storeThumbnail(cctx, run.OrgID, data)
	if thumb == "" {
		return ""
	}
	if err := s.runs.SetThumbnail(ctx, run.ID, thumb); err != nil {
		s.logger.Warn("video: recording the thumbnail failed", zap.Error(err))
	}
	return thumb
}

// Thumbnail returns a JPEG frame of an MP4: one second in (past any fade from
// black), or the first frame of a video shorter than that. At most 1280 px
// wide, which is what link previews ask for.
func Thumbnail(ctx context.Context, ffmpeg string, mp4 []byte) ([]byte, error) {
	if ffmpeg == "" {
		ffmpeg = "ffmpeg"
	}
	bin, err := exec.LookPath(ffmpeg)
	if err != nil {
		return nil, fmt.Errorf("thumbnail: ffmpeg not found: %w", err)
	}
	dir, err := os.MkdirTemp("", "video-thumb-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	in := filepath.Join(dir, "in.mp4")
	out := filepath.Join(dir, "thumb.jpg")
	if err := os.WriteFile(in, mp4, 0o600); err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	for _, at := range []string{"1", "0"} {
		cmd := exec.CommandContext(cctx, bin, "-hide_banner", "-loglevel", "error", "-y",
			"-ss", at, "-i", in, "-frames:v", "1", "-vf", "scale='min(1280,iw)':-2", "-q:v", "3", out)
		if msg, err := cmd.CombinedOutput(); err != nil {
			err = fmt.Errorf("thumbnail: ffmpeg: %w: %s", err, strings.TrimSpace(string(msg)))
			if at == "0" {
				return nil, err
			}
			continue
		}
		if data, err := os.ReadFile(out); err == nil && len(data) > 0 {
			return data, nil
		}
	}
	return nil, errors.New("thumbnail: ffmpeg wrote no frame")
}
