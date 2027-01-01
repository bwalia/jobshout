package blog

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// posterCases are scenes in the shapes writers plan, one per layout and a
// second seed where a layout has a second object, with labels at the longest
// cleanCoverLabels lets through. POSTER_PREVIEW_DIR=/some/dir writes them out
// to look at.
var posterCases = []struct {
	seed  string
	scene coverScene
}{
	{"flow-a", coverScene{Layout: layoutFlow, Labels: []string{"Agent runs", "Append-only events", "External checkpoint", "Auditable record"}}},
	{"flow-b", coverScene{Layout: layoutFlow, Labels: []string{"Write the plan", "Flush to disk", "Run the tool", "Seal the event", "Anchor outside"}}},
	{"hub-a", coverScene{Layout: layoutHub, Labels: []string{"Agent identity", "Deterministic policy", "Credential isolation", "Runtime governance", "Audit trail"}}},
	{"hub-c", coverScene{Layout: layoutHub, Labels: []string{"Shared GPU memory", "Planner agent", "Coding agent", "Review agent", "Search agent", "Support agent"}}},
	{"loop-a", coverScene{Layout: layoutLoop, Labels: []string{"Plan", "Generate tests", "Run in CI", "Review failures"}}},
	{"loop-b", coverScene{Layout: layoutLoop, Labels: []string{"Claim a job", "Renew the lease", "Release it"}}},
	{"bars-a", coverScene{Layout: layoutBars, Stat: "-68%", Labels: []string{"Baseline 100", "Routing 76", "Caching 51", "Batching 32"}}},
	{"bars-b", coverScene{Layout: layoutBars, Stat: "5 to 200+", Trend: []float64{5, 50, 120, 200}, Labels: []string{"Manual reports", "Parameterized runs", "Centralized metrics", "Continuous validation"}}},
	{"versus-a", coverScene{Layout: layoutVersus, Labels: []string{"Latency and load reduced", "Audit trail lost"}}},
	{"ripple-a", coverScene{Layout: layoutRipple, Labels: []string{"Malicious skill", "Credential theft", "Prompt exposure", "Inference interception", "Cascading compromise"}}},
	{"ripple-b", coverScene{Layout: layoutRipple, Labels: []string{"Bad deploy", "Slow queue", "Timeouts"}}},
	{"tree-a", coverScene{Layout: layoutTree, Labels: []string{"Two verified plans", "Cheaper search", "Forty candidates"}}},
	{"iceberg-a", coverScene{Layout: layoutIceberg, Labels: []string{"etcd capacity", "Go GC contention", "Object decode", "Watch allocation", "Per-request overhead"}}},
	{"hierarchy-a", coverScene{Layout: layoutHierarchy, Labels: []string{"One admission policy", "Training cluster", "Inference cluster", "Edge nodes"}}},
	{"threshold-c", coverScene{Layout: layoutThreshold, Labels: []string{"Score distribution", "Cache hit rate", "Alert", "Trace kept"}}},
	{"versus-c", coverScene{Layout: layoutVersus, Labels: []string{"Fewer round trips", "Larger blast radius"}}},
	{"iceberg-d", coverScene{Layout: layoutIceberg, Labels: []string{"Exfiltrated model code", "Credential reuse", "Unreviewed agent", "No separation"}}},
	{"threshold-a", coverScene{Layout: layoutThreshold, Labels: []string{"Normal traffic", "Queue depth", "Page on-call", "Incident record"}}},
}

// Every layout, and a scene too thin for its layout, gives a full-size cover.
func TestDrawPoster(t *testing.T) {
	dir := os.Getenv("POSTER_PREVIEW_DIR")
	for _, c := range posterCases {
		img, object, err := drawPoster(c.scene, c.seed)
		if err != nil {
			t.Fatalf("%s: %v", c.seed, err)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(img))
		if err != nil || cfg.Width != int(designW) || cfg.Height != int(designH) {
			t.Errorf("%s: %dx%d, %v", c.seed, cfg.Width, cfg.Height, err)
		}
		if dir != "" {
			if err := os.WriteFile(filepath.Join(dir, c.seed+"-"+object+".png"), img, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// Every layout the planner can name has an object of its own.
func TestPosterObjects_CoverEveryLayout(t *testing.T) {
	seen := map[string]bool{}
	for _, l := range coverLayouts {
		if len(posterObjects[l]) == 0 {
			t.Errorf("layout %s has no poster", l)
		}
		for _, o := range posterObjects[l] {
			if seen[o.name] {
				t.Errorf("object %s is used twice", o.name)
			}
			seen[o.name] = true
		}
	}
}

// The same article is drawn the same way again; others differ.
func TestDrawPoster_FixedBySeed(t *testing.T) {
	s := posterCases[0].scene
	a, _, _ := drawPoster(s, "one-post")
	b, _, _ := drawPoster(s, "one-post")
	if !bytes.Equal(a, b) {
		t.Error("redrawing the same article changed its cover")
	}
	different := 0
	for _, seed := range []string{"p1", "p2", "p3", "p4", "p5"} {
		if o, _, _ := drawPoster(s, seed); !bytes.Equal(a, o) {
			different++
		}
	}
	if different < 4 {
		t.Errorf("only %d of 5 other articles got a different cover", different)
	}
}

// A scene with nothing to label is left to the card.
func TestDrawPoster_RefusesAnEmptyScene(t *testing.T) {
	for _, s := range []coverScene{{}, {Layout: layoutHub, Labels: []string{"Alone"}}} {
		if _, _, err := drawPoster(s, "x"); err == nil {
			t.Errorf("drew %+v", s)
		}
	}
}
