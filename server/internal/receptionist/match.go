package receptionist

import (
	"context"
	"math"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
)

// Matching by meaning: when neither the model nor the words of a question lead
// to an answer, the FAQ closest in meaning is offered back to the caller ("Is
// this your question? ..."). It is asked, not answered: close in meaning is not
// the same as right, and a caller who says no has been told nothing wrong.

// Embedder turns text into vectors. It must be a server of ours: it is sent
// what callers say.
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// minLikeness is the least likeness worth asking the caller about, chosen with
// nomic-embed-text on shopTuning. Another model needs its own.
const minLikeness = 0.6

// sameLikeness is when the caller has as good as read out the FAQ's own
// question, and is answered without the model. The nearest wrong one measured
// was 0.89 ("Can I return a used item?" to "Can I return something?").
const sameLikeness = 0.92

// matchTimeout bounds how long a caller waits for it.
const matchTimeout = 1500 * time.Millisecond

// sameTimeout is the same when the model could answer instead.
const sameTimeout = 400 * time.Millisecond

// matcher finds the FAQ closest to a question among those it is given, so it
// can never bring in another business's.
type matcher struct {
	embed Embedder
	mu    sync.Mutex
	seen  map[string][]float32 // by the FAQ text, so an edited one is redone
}

// maxVectors bounds seen: about 15 MB.
const maxVectors = 5000

func newMatcher(e Embedder) *matcher { return &matcher{embed: e, seen: map[string][]float32{}} }

// UseEmbedder turns on matching by meaning.
func (s *Service) UseEmbedder(e Embedder) { s.match = newMatcher(e) }

func (m *matcher) one(ctx context.Context, text string) ([]float32, error) {
	v, err := m.embed.Embed(ctx, []string{text})
	if err != nil || len(v) == 0 {
		return nil, err
	}
	return v[0], nil
}

func (m *matcher) known(ctx context.Context, text string) ([]float32, error) {
	m.mu.Lock()
	v, ok := m.seen[text]
	m.mu.Unlock()
	if ok {
		return v, nil
	}
	v, err := m.one(ctx, text)
	if err != nil || len(v) == 0 {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.seen) >= maxVectors {
		m.seen = map[string][]float32{}
	}
	m.seen[text] = v
	return v, nil
}

// texts are what an FAQ is compared by: its question, and with its answer.
func (e *Entry) texts() [2]string { return [2]string{e.Title, e.Title + " " + e.Body} }

func (e *Entry) matchable() bool {
	return e.Approved && e.Kind == KindFAQ && e.Title != "" && e.Body != ""
}

// learn readies the vectors of a business's FAQs ahead of the first question.
func (m *matcher) learn(ctx context.Context, entries []Entry) error {
	for i := range entries {
		if !entries[i].matchable() {
			continue
		}
		for _, t := range entries[i].texts() {
			if _, err := m.known(ctx, t); err != nil {
				return err
			}
		}
	}
	return nil
}

// closest is the approved FAQ nearest in meaning to q, or nil when none is at
// least as like it as atLeast. asked keeps the vector of q for a second look.
func (m *matcher) closest(ctx context.Context, entries []Entry, q string, atLeast float64, asked *[]float32) (*Entry, error) {
	if m == nil {
		return nil, nil
	}
	var best *Entry
	top := atLeast
	for i := range entries {
		e := &entries[i]
		if !e.matchable() {
			continue
		}
		if *asked == nil {
			var err error
			if *asked, err = m.one(ctx, q); err != nil || *asked == nil {
				return nil, err
			}
		}
		for _, t := range e.texts() {
			v, err := m.known(ctx, t)
			if err != nil {
				return nil, err
			}
			if s := likeness(*asked, v); s >= top {
				best, top = e, s
			}
		}
	}
	return best, nil
}

// likeness is the cosine of the angle between a and b.
func likeness(a, b []float32) float64 {
	if len(a) != len(b) {
		return 0
	}
	var ab, aa, bb float64
	for i := range a {
		x, y := float64(a[i]), float64(b[i])
		ab, aa, bb = ab+x*y, aa+x*x, bb+y*y
	}
	if aa == 0 || bb == 0 {
		return 0
	}
	return ab / math.Sqrt(aa*bb)
}

// same answers a question that is an FAQ's own, in the approved words and
// without waiting for the model. It reports false when there is none.
func (x *exchange) same(ctx context.Context, text string) (bool, error) {
	// "How much is delivery on Sunday?" asks for more than the FAQ says.
	if x.match == nil || timed(text) || len(numbersIn(text)) > 0 {
		return false, nil
	}
	lctx, cancel := context.WithTimeout(ctx, sameTimeout)
	defer cancel()
	e, err := x.match.closest(lctx, x.entries, text, sameLikeness, &x.asked)
	if err != nil || e == nil {
		return false, ctx.Err() // the model can still answer
	}
	return true, x.read(e)
}

// read says an approved answer a sentence at a time, so that it starts sooner.
func (x *exchange) read(e *Entry) error {
	var split sentences
	for _, s := range append(split.add(e.Body), split.rest()) {
		if err := x.say(s); err != nil {
			return err
		}
	}
	return nil
}

// suggest asks whether the closest FAQ is what the caller meant. It reports
// false when there is none to ask about.
func (x *exchange) suggest(ctx context.Context, text string) (bool, error) {
	st := &x.call.State
	if x.match == nil || st.Step != "" {
		return false, nil // a "yes" would be taken for the message's
	}
	lctx, cancel := context.WithTimeout(ctx, matchTimeout)
	defer cancel()
	e, err := x.match.closest(lctx, x.entries, text, minLikeness, &x.asked)
	if err != nil {
		if ctx.Err() == nil && x.log != nil {
			x.log.Warn("receptionist: matching by meaning failed", zap.Error(err))
		}
		return false, ctx.Err()
	}
	if e == nil || e.Title == x.declined {
		return false, nil
	}
	x.noAnswer()
	st.Maybe = e.Title
	if strings.HasSuffix(e.Title, "?") {
		return true, x.say("Is this your question? " + e.Title)
	}
	return true, x.say("Are you asking about this? " + e.Title + ".")
}

// confirmed reads out the FAQ the caller said yes to, word for word.
func (x *exchange) confirmed(title string) error {
	st := &x.call.State
	for i := range x.entries {
		if e := &x.entries[i]; e.matchable() && e.Title == title {
			if n := len(st.Unanswered); n > 0 {
				st.Unanswered = st.Unanswered[:n-1] // the turn that asked is answered now
			}
			return x.read(e)
		}
	}
	return x.unknown() // removed or withdrawn since
}
