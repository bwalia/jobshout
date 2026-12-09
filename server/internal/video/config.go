package video

import (
	"os"
	"strings"
	"time"
)

// Config is the Video Producer's own configuration. It reads VIDEO_* variables
// so the platform config does not grow a field per agent. The renderer is the
// workstation image service, so its address and gateway secret are the image
// service's, set by main.
type Config struct {
	// Model overrides the LLM model that writes the script. Empty uses the
	// provider's default.
	Model    string
	Provider string
	// BaseURL and JWTSecret reach the workstation image service, which renders
	// video beside images: one GPU, one lock, one gateway host.
	BaseURL   string
	JWTSecret string
	// PublicBaseURL makes the finished video's link absolute on the board,
	// where a relative path is not clickable.
	PublicBaseURL string
	// MaxRuntime is the least time a run gets, script to stored file. Longer
	// videos get more (Service.budget): an animated three-minute video is
	// about six hours of GPU.
	MaxRuntime time.Duration
	// PollInterval is how often a render's progress is checked.
	PollInterval time.Duration
	// FFmpeg makes video thumbnails (VIDEO_FFMPEG, default "ffmpeg" on PATH).
	// Without it videos still render and share, just with no preview image.
	FFmpeg string
	// OmniModel is the Gemini Omni Flash model that animates shots when a
	// launch asks for it (VIDEO_OMNI_MODEL; chart ai.videoOmniModel). Empty,
	// or no OmniAPIKey, and such launches animate on the workstation instead.
	OmniModel string
	// OmniAPIKey is the platform's GEMINI_API_KEY, set by main. It travels
	// with an Omni render to the workstation, which keeps it in memory only.
	OmniAPIKey string
}

// OmniReady says whether launches can animate with Gemini Omni Flash.
func (c Config) OmniReady() bool { return c.OmniModel != "" && c.OmniAPIKey != "" }

// LoadConfig reads VIDEO_* variables with safe defaults.
func LoadConfig() Config {
	return Config{
		Model:        strings.TrimSpace(os.Getenv("VIDEO_MODEL")),
		MaxRuntime:   durationEnv("VIDEO_MAX_RUNTIME", 4*time.Hour),
		PollInterval: durationEnv("VIDEO_POLL_INTERVAL", 20*time.Second),
		FFmpeg:       strings.TrimSpace(os.Getenv("VIDEO_FFMPEG")),
		OmniModel:    strings.TrimSpace(os.Getenv("VIDEO_OMNI_MODEL")),
	}
}

func durationEnv(key string, def time.Duration) time.Duration {
	d, err := time.ParseDuration(strings.TrimSpace(os.Getenv(key)))
	if err != nil || d <= 0 {
		return def
	}
	return d
}

// MotionOmni is the hosted motion engine: Gemini Omni Flash animates each
// still instead of LTX on the workstation. Chosen per launch ("Pictures").
const MotionOmni = "omni"

// HostedMotion is the provider and model that animate a launch which picks
// Gemini Omni Flash, or "" when this server can't offer it.
func (s *Service) HostedMotion() (provider, model string) {
	if s == nil || !s.cfg.OmniReady() {
		return "", ""
	}
	return "gemini", s.cfg.OmniModel
}
