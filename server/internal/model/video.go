package model

import (
	"time"

	"github.com/google/uuid"
)

const (
	BuiltinVideoProducer = "video_producer"
	AgentNameVideo       = "Video Producer"
)

// Video run statuses. scripting → queued → rendering → done; any of the
// first three can end in failed or cancelled.
const (
	VideoRunScripting = "scripting"
	VideoRunQueued    = "queued"
	VideoRunRendering = "rendering"
	VideoRunDone      = "done"
	VideoRunFailed    = "failed"
	VideoRunCancelled = "cancelled"
)

// VideoShot is one line of narration and the picture shown while it is spoken.
// ShowsProduct marks a product-video shot that features the product itself (as
// opposed to a supporting or lifestyle scene), so the renderer can use the
// uploaded product photo for it instead of drawing one.
type VideoShot struct {
	Narration    string `json:"narration"`
	Visual       string `json:"visual"`
	ShowsProduct bool   `json:"shows_product,omitempty"`
}

// Video kinds. Explainer is the original narrated-documentary behaviour; anime
// is an animated story; product is a promotional video for one product.
const (
	VideoKindExplainer = "explainer"
	VideoKindAnime     = "anime"
	VideoKindProduct   = "product"
)

// VideoBrief is what a launch asked for.
type VideoBrief struct {
	Kind         string `json:"kind,omitempty"`
	Seconds      int    `json:"seconds"`
	Format       string `json:"format"`
	Voice        string `json:"voice"`
	Style        string `json:"style,omitempty"`
	Motion       bool   `json:"motion"`
	MotionEngine string `json:"motion_engine,omitempty"` // "" (LTX on the workstation) or "omni"
	Captions     bool   `json:"captions"`
	Notes        string `json:"notes,omitempty"`
	ProductName  string `json:"product_name,omitempty"`
	ProductImage string `json:"product_image,omitempty"` // URL of the uploaded product photo
}

// VideoRun is one Video Producer launch and where it has got to. Stage and
// Message are the workstation's own words while it renders ("motion",
// "Animating shot 4 of 10"); before that they say the script is being written
// or the render is waiting its turn.
type VideoRun struct {
	ID              uuid.UUID   `json:"id"`
	OrgID           uuid.UUID   `json:"org_id"`
	TaskID          *uuid.UUID  `json:"task_id,omitempty"`
	AgentID         *uuid.UUID  `json:"agent_id,omitempty"`
	RequestedBy     *uuid.UUID  `json:"requested_by,omitempty"`
	Topic           string      `json:"topic"`
	Brief           VideoBrief  `json:"brief"`
	Title           string      `json:"title"`
	Shots           []VideoShot `json:"shots"`
	Status          string      `json:"status"`
	Stage           string      `json:"stage"`
	Progress        float64     `json:"progress"`
	Message         string      `json:"message"`
	Error           string      `json:"error,omitempty"`
	Notes           []string    `json:"notes"`
	VideoURL        string      `json:"video_url,omitempty"`
	DurationSeconds float64     `json:"duration_seconds"`
	MotionModel     string      `json:"motion_model,omitempty"`
	// MotionProvider ("workstation" or "gemini") and BilledSeconds (hosted
	// seconds asked for) come from the finished render for usage; not stored.
	MotionProvider  string  `json:"-"`
	BilledSeconds   float64 `json:"-"`
	EstimateMinutes int     `json:"estimate_minutes"`
	// ThumbnailURL is a frame of the finished video (link previews, the share
	// dialog). Empty until made: at collection, or on first Share for older runs.
	ThumbnailURL string `json:"thumbnail_url,omitempty"`
	// ShareID is the public link's slug (/v/<share_id>), made on first Share.
	// IsPublic turns that link off without changing it.
	ShareID    string     `json:"share_id,omitempty"`
	IsPublic   bool       `json:"is_public"`
	ShareViews int        `json:"share_views"`
	SharedAt   *time.Time `json:"shared_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// PublicVideo is what the public watch page (/v/<share_id>) may show: nothing
// about the org, the task or the brief.
type PublicVideo struct {
	ShareID         string    `json:"share_id"`
	Title           string    `json:"title"`
	Description     string    `json:"description"`
	VideoURL        string    `json:"video_url"`
	ThumbnailURL    string    `json:"thumbnail_url,omitempty"`
	DurationSeconds float64   `json:"duration_seconds"`
	Portrait        bool      `json:"portrait"`
	Views           int       `json:"views"`
	CreatedAt       time.Time `json:"created_at"`
}

// Unfinished reports whether the run can still change.
func (r VideoRun) Unfinished() bool {
	return r.Status == VideoRunScripting || r.Status == VideoRunQueued || r.Status == VideoRunRendering
}
