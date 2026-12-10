package blog

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/jobshout/server/internal/research"
)

// The figures checklist. Every figure in an article should come from a
// verified finding or from a block's checked value; the draft is told so and
// the review checks it, but a model still writes numbers from memory, in the
// prose and in the blocks it designs. This lists the figures nothing
// supports, for a person to check before the post goes live. It never changes
// the article.

// maxUncheckedFigures is the most the checklist lists.
const maxUncheckedFigures = 30

var (
	// numberPattern is a number with what makes it a figure: a currency
	// before it, a unit or scale after it.
	numberPattern = regexp.MustCompile(`(?i)([£$€]\s?)?(\d{1,3}(?:,\d{3})+|\d+)(\.\d+)?` +
		`(\s?(?:%|per ?cent\b|percentage points?\b|pp\b|bps\b|basis points\b|x\b|bn\b|billion\b|million\b|m\b|` +
		`thousand\b|k\b))?`)
	// Text no reader takes for a claim: code, links' targets and citations
	// (and block lines, markerPattern).
	fencePattern = regexp.MustCompile("(?s)```.*?```")
	codePattern  = regexp.MustCompile("`[^`\n]*`")
	linkPattern  = regexp.MustCompile(`\]\([^)\s]*\)|https?://\S+|<!--.*?-->|\[\d+(?:\s*[,;–-]\s*\d+)*\]`)
)

// figure is one number in the text.
type figure struct {
	text     string
	value    float64 // as written, in its own unit
	scale    float64 // what the unit multiplies it by (1, 1e3, 1e6, 1e9)
	decimals int
	at       int
}

// figuresIn are the figures in text: money, percentages, points and
// multiples, and plain numbers that are decimals or 100 and over and not a
// year. Small whole numbers (counts, steps, days of a month) are not figures
// a reader checks.
func figuresIn(text string, all bool) []figure {
	var out []figure
	for _, m := range numberPattern.FindAllStringSubmatchIndex(text, -1) {
		if m[0] > 0 {
			// Part of a word or a longer number ("H2", "v1.2.3", "COVID-19"
			// is still read: its 19 is small).
			if c := text[m[0]-1]; c == '.' || c == '_' || (c|0x20 >= 'a' && c|0x20 <= 'z') {
				continue
			}
		}
		whole := strings.ReplaceAll(text[m[4]:m[5]], ",", "")
		frac := ""
		if m[6] >= 0 {
			frac = text[m[6]:m[7]]
		}
		v, err := strconv.ParseFloat(whole+frac, 64)
		if err != nil {
			continue
		}
		money, unit := m[2] >= 0, ""
		if m[8] >= 0 {
			unit = strings.ToLower(strings.TrimSpace(text[m[8]:m[9]]))
		}
		scale := 1.0
		switch unit {
		case "k", "thousand":
			scale = 1e3
		case "m", "million":
			scale = 1e6
		case "bn", "billion":
			scale = 1e9
		}
		year := !money && unit == "" && frac == "" && !strings.Contains(text[m[4]:m[5]], ",") && v >= 1900 && v <= 2100
		if !all && (year || (!money && unit == "" && frac == "" && v < 100)) {
			continue
		}
		decimals := 0
		if frac != "" {
			decimals = len(frac) - 1
		}
		out = append(out, figure{text: strings.TrimSpace(text[m[0]:m[1]]), value: v, scale: scale, decimals: decimals, at: m[0]})
	}
	return out
}

// uncheckedFigures lists the figures in the article's prose and in the
// blocks the writer built that no finding and no block's checked value
// supports, each with the words around it (and a block's title, so the
// reviewer knows where it is), first mention in each place only, at most
// maxUncheckedFigures.
//
// A figure is supported by a number within 0.5% of it, or one that rounds
// to it as written ("about 5%" for 4.97%, "£1.4bn" for £1,362m).
func uncheckedFigures(markdown string, rb *research.Brief, blocks []articleBlock) []string {
	var known []float64
	for _, b := range blocks {
		known = append(known, b.values...)
	}
	if rb != nil {
		for _, f := range rb.Findings {
			for _, n := range figuresIn(f.Claim+" \n "+f.Quote, true) {
				known = append(known, n.value, n.value*n.scale)
			}
		}
	}
	text := fencePattern.ReplaceAllString(markdown, "")
	for _, p := range []*regexp.Regexp{codePattern, linkPattern, markerPattern} {
		text = p.ReplaceAllString(text, " ")
	}
	var out []string
	seen := map[string]bool{}
	list := func(text, where string) {
		for _, f := range figuresIn(text, false) {
			if len(out) == maxUncheckedFigures {
				return
			}
			if seen[where+f.text] || supported(f, known) {
				continue
			}
			seen[where+f.text] = true
			out = append(out, fmt.Sprintf("%s: %s“%s”", f.text, where, around(text, f.at, len(f.text))))
		}
	}
	list(text, "")
	for _, b := range blocks {
		list(b.text, fmt.Sprintf("in the block “%s”: ", b.Title))
	}
	return out
}

// blockText is what the reader reads in a block the writer designed, a line
// a piece: its title and description, and its fields' labels, help, text
// (paragraphs and results) and option labels. The contact section and the
// disclaimer are the pipeline's, not the design's.
func blockText(form map[string]any) string {
	lines := []string{str(form["title"]), str(form["description"])}
	for _, raw := range designFields(form) {
		f, _ := raw.(map[string]any)
		lines = append(lines, str(f["label"]), str(f["help"]), str(f["text"]))
		opts, _ := f["options"].([]any)
		for _, o := range opts {
			if m, ok := o.(map[string]any); ok {
				o = m["label"]
			}
			lines = append(lines, str(o))
		}
	}
	return strings.Join(lines, "\n")
}

func supported(f figure, known []float64) bool {
	for _, k := range known {
		if near(f.value, k) || near(f.value*f.scale, k) ||
			roundTo(k, f.decimals) == f.value || roundTo(k/f.scale, f.decimals) == f.value {
			return true
		}
	}
	return false
}

func near(a, b float64) bool {
	return a == b || math.Abs(a-b) <= 0.005*math.Max(math.Abs(a), math.Abs(b))
}

func roundTo(v float64, decimals int) float64 {
	p := math.Pow(10, float64(decimals))
	return math.Round(v*p) / p
}

// around is the line a figure is on, cut to some 60 characters each side.
func around(text string, at, n int) string {
	start := strings.LastIndexByte(text[:at], '\n') + 1
	end := len(text)
	if i := strings.IndexByte(text[at:], '\n'); i >= 0 {
		end = at + i
	}
	before, after := text[start:at], text[at+n:end]
	if r := []rune(before); len(r) > 60 {
		before = "…" + string(r[len(r)-60:])
	}
	if r := []rune(after); len(r) > 60 {
		after = string(r[:60]) + "…"
	}
	return strings.Join(strings.Fields(strings.TrimLeft(before+text[at:at+n]+after, "#>-* ")), " ")
}
