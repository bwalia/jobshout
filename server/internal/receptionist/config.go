package receptionist

import (
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Config is read from RECEPTIONIST_* so the platform config does not grow a
// field per agent. Off unless RECEPTIONIST_ENABLED is true and a secret is set.
type Config struct {
	On bool
	// VoiceSecret is shared with voice-service/: it signs that service's
	// requests, and the token each call is then limited to.
	VoiceSecret string
	// Model is the self-hosted (Ollama) model that answers callers. It is not
	// the agent's Models tab: that can name a hosted model.
	Model string
	// ReplyTimeout is how long a caller waits for the first words before the
	// receptionist falls back to taking a message.
	ReplyTimeout time.Duration
	// Orgs are the workspaces the receptionist is switched on for
	// (RECEPTIONIST_ORGS, comma-separated ids). Everywhere else it does not
	// appear at all.
	Orgs map[uuid.UUID]bool
	// AllOrgs switches it on for every workspace, those made later included
	// (RECEPTIONIST_ORGS is exactly "*").
	AllOrgs bool
	// VoiceURL is where voice-service answers, with the name and password it
	// expects (VOICE_USER and VOICE_PASSWORD there). Only talking from the
	// dashboard needs them; phone calls reach voice-service by themselves.
	VoiceURL, VoiceUser, VoicePassword string
}

// DefaultModel did best of the small self-hosted models on the receptionist
// rules (30/30) and was the quickest.
const DefaultModel = "llama3.2:3b"

// EmbedModel is the self-hosted model that compares questions with FAQs.
// minLikeness was measured with it.
const EmbedModel = "nomic-embed-text"

// LoadConfig reads RECEPTIONIST_*.
func LoadConfig() Config {
	c := Config{
		On:           strings.EqualFold(strings.TrimSpace(os.Getenv("RECEPTIONIST_ENABLED")), "true"),
		VoiceSecret:  strings.TrimSpace(os.Getenv("RECEPTIONIST_VOICE_SECRET")),
		Model:        strings.TrimSpace(os.Getenv("RECEPTIONIST_MODEL")),
		ReplyTimeout: 4 * time.Second,
		Orgs:         map[uuid.UUID]bool{},

		VoiceURL:      strings.TrimSpace(os.Getenv("RECEPTIONIST_VOICE_URL")),
		VoiceUser:     strings.TrimSpace(os.Getenv("RECEPTIONIST_VOICE_USER")),
		VoicePassword: strings.TrimSpace(os.Getenv("RECEPTIONIST_VOICE_PASSWORD")),
	}
	c.AllOrgs = strings.TrimSpace(os.Getenv("RECEPTIONIST_ORGS")) == "*"
	for _, v := range strings.Split(os.Getenv("RECEPTIONIST_ORGS"), ",") {
		if id, err := uuid.Parse(strings.TrimSpace(v)); err == nil && id != uuid.Nil {
			c.Orgs[id] = true
		}
	}
	if c.VoiceUser == "" {
		c.VoiceUser = "asterisk"
	}
	if c.Model == "" {
		c.Model = DefaultModel
	}
	if d, err := time.ParseDuration(os.Getenv("RECEPTIONIST_REPLY_TIMEOUT")); err == nil && d > 0 {
		c.ReplyTimeout = d
	}
	return c
}

// Enabled reports whether calls can be answered at all.
func (c Config) Enabled() bool { return c.On && len(c.VoiceSecret) >= minSecret }

// CanTalk reports whether people can call from the dashboard.
func (c Config) CanTalk() bool { return c.Enabled() && c.VoiceURL != "" && c.VoicePassword != "" }

const minSecret = 32

// HostedOllama reports whether an Ollama URL is Ollama's own hosted service
// rather than a server of ours.
func HostedOllama(base string) bool {
	u, err := url.Parse(base)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "ollama.com" || strings.HasSuffix(h, ".ollama.com")
}
