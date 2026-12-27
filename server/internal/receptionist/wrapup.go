package receptionist

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// Call outcomes, most useful first: a call that ended with a message says so
// even if the caller also asked something.
const (
	OutcomeMessage     = "message"
	OutcomeTransferred = "transferred"
	OutcomeUnanswered  = "unanswered" // asked something we could not answer, and left it there
	OutcomeAnswered    = "answered"
	OutcomeFailed      = "failed" // something broke before anything was settled
	OutcomeNone        = "none"   // nothing asked: a wrong number, or silence
)

// settle is how long after a call its record is written: the last reply may
// still be being saved when the caller rings off.
const settle = 15 * time.Second

// record fills in the call's record from what is stored. It is put together
// from what happened, not written by a model: it cannot say anything that did
// not happen, and it costs no GPU time.
func record(b *Business, c *Call, turns []Turn, msgs []Message) (*Lead, []Delivery) {
	st := c.State
	c.Urgent, c.TransferredTo = st.Urgent, st.PutThrough
	for _, m := range msgs {
		c.Urgent = c.Urgent || reUrgent.MatchString(m.Body)
	}
	c.Questions = []Question{}
	missed := 0
	for _, t := range turns {
		if t.Role != RoleCaller || !slices.Contains(st.Asked, t.Turn) {
			continue
		}
		q := Question{Text: t.Content, Answered: !slices.Contains(st.Unanswered, t.Turn)}
		if !q.Answered {
			missed++
		}
		c.Questions = append(c.Questions, q)
	}
	switch {
	case len(msgs) > 0:
		c.Outcome = OutcomeMessage
	case c.TransferredTo != "":
		c.Outcome = OutcomeTransferred
	case missed > 0:
		c.Outcome = OutcomeUnanswered
	case len(c.Questions) > 0:
		c.Outcome = OutcomeAnswered
	case c.EndReason == "failed" || c.EndReason == "lost":
		c.Outcome = OutcomeFailed
	default:
		c.Outcome = OutcomeNone
	}
	c.Summary = summary(c, msgs, missed)

	lead := leadFrom(c, msgs)
	var out []Delivery
	if lead != nil && b.CRMWebsite != "" {
		out = append(out, Delivery{Kind: KindCRM})
	}
	if b.Alerts.wants(c) {
		for _, id := range b.Alerts.Channels {
			out = append(out, Delivery{Kind: KindAlert, ChannelID: id})
		}
	}
	return lead, out
}

// summary says what happened in a sentence or two. It quotes nothing the
// caller said, because it is kept longer than the transcript.
func summary(c *Call, msgs []Message, missed int) string {
	who := "The caller"
	var out []string
	if n := len(msgs); n > 0 {
		if name := msgs[n-1].CallerName; name != "" {
			who = name
		}
		s := who + " left a message"
		if n > 1 {
			s = fmt.Sprintf("%s left %d messages", who, n)
		}
		if !msgs[n-1].Confirmed {
			s += " but rang off, or was not clear, before confirming it"
		}
		out = append(out, s+".")
	}
	if c.TransferredTo != "" {
		out = append(out, "Put through to "+c.TransferredTo+".")
	}
	if n := len(c.Questions); n > 0 {
		s := "Asked one question"
		if n > 1 {
			s = fmt.Sprintf("Asked %d questions", n)
		}
		switch {
		case missed == 0 && n == 1:
			s += ", which was answered"
		case missed == 0:
			s += ", all answered"
		case missed == n && n == 1:
			s += ", which the approved information does not cover"
		case missed == n:
			s += ", none of which the approved information covers"
		default:
			s += fmt.Sprintf("; the approved information does not cover %d", missed)
		}
		out = append(out, s+".")
	}
	for _, q := range c.State.Quoted {
		out = append(out, "Quoted: "+q+".")
	}
	if len(out) == 0 {
		out = append(out, "Nothing was asked.")
	}
	if c.Urgent {
		out = append([]string{"Urgent."}, out...)
	}
	switch c.EndReason {
	case "failed":
		out = append(out, "The call was cut short by a fault.")
	case "lost":
		out = append(out, "The call was lost.")
	}
	return strings.Join(out, " ")
}

// leadFrom is the person who left a message, or nil. Someone who only asked a
// question did not give their details, so they are not made a lead.
func leadFrom(c *Call, msgs []Message) *Lead {
	if len(msgs) == 0 {
		return nil
	}
	m := msgs[len(msgs)-1]
	for _, o := range slices.Backward(msgs) {
		if o.Confirmed {
			m = o
			break
		}
	}
	l := &Lead{Name: m.CallerName, Phone: m.Phone}
	if l.Phone == "" {
		l.Phone = c.Caller
	}
	return l
}

// ─── Background work ────────────────────────────────────────────────────────

// RunJobs does what follows a call until ctx ends: records, the CRM, alerts
// and deletion. Deletion runs even where the receptionist is switched off.
func (s *Service) RunJobs(ctx context.Context) {
	go every(ctx, time.Hour, func() { s.DeleteOld(ctx) })
	if !s.cfg.Enabled() {
		return
	}
	go every(ctx, 5*time.Second, func() { s.wrapUp(ctx, s.now().Add(-settle)) })
	// Alerts do not wait behind a slow CRM, nor one workspace behind another's.
	go every(ctx, 5*time.Second, func() { s.deliverAll(ctx, KindAlert) })
	for range 3 {
		go every(ctx, 5*time.Second, func() { s.deliverAll(ctx, KindCRM) })
	}
}

func every(ctx context.Context, d time.Duration, f func()) {
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		f()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// orgs are the workspaces the receptionist is switched on for. When that is
// every workspace, all reads the ones the caller needs from the database.
func (s *Service) orgs(ctx context.Context, all func(context.Context) ([]uuid.UUID, error)) ([]uuid.UUID, error) {
	if !s.cfg.Enabled() {
		return nil, nil
	}
	if s.cfg.AllOrgs {
		return all(ctx)
	}
	out := []uuid.UUID{}
	for id := range s.cfg.Orgs {
		if s.Allowed(id) {
			out = append(out, id)
		}
	}
	return out, nil
}

// wrapUp writes the records of calls that ended before a time.
func (s *Service) wrapUp(ctx context.Context, before time.Time) {
	orgs, err := s.orgs(ctx, s.store.OrgsWithBusiness)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error("receptionist: listing workspaces", zap.Error(err))
		}
		return
	}
	for _, id := range orgs {
		if err := s.sweep(ctx, id); err != nil && ctx.Err() == nil {
			s.log.Error("receptionist: closing lost calls", zap.Error(err))
		}
	}
	for {
		more, err := s.store.WrapNext(ctx, orgs, before, record)
		if err != nil && ctx.Err() == nil {
			s.log.Error("receptionist: writing a call's record", zap.Error(err))
		}
		if err != nil || !more {
			return
		}
	}
}

// DeleteOld deletes what each business no longer keeps.
func (s *Service) DeleteOld(ctx context.Context) {
	for _, step := range []struct {
		what string
		run  func(context.Context) (int, error)
	}{
		{"transcripts", s.store.DeleteOldTranscripts},
		{"calls", s.store.DeleteOldCalls},
		{"leads", s.store.DeleteOldLeads},
		{"customers' names", s.store.DeleteOldGuestNames},
	} {
		n, err := step.run(ctx)
		if err != nil && ctx.Err() == nil {
			s.log.Error("receptionist: deleting old "+step.what, zap.Error(err))
		}
		if n > 0 {
			s.log.Info("receptionist: deleted old "+step.what, zap.Int("count", n))
		}
	}
}

const (
	deliveryLease   = 5 * time.Minute
	deliveryTimeout = 2 * time.Minute
)

// Waits between attempts. The CRM's add up to less than the 24 hours it
// remembers a request for, so a retry can never add a lead twice.
var retryAfter = map[string][]time.Duration{
	KindCRM:   {time.Minute, 5 * time.Minute, 20 * time.Minute, time.Hour, 3 * time.Hour, 6 * time.Hour, 12 * time.Hour},
	KindAlert: {30 * time.Second, 2 * time.Minute, 10 * time.Minute, 30 * time.Minute, 2 * time.Hour},
}

func (s *Service) deliverAll(ctx context.Context, kind string) {
	for ctx.Err() == nil {
		var d *Delivery
		orgs, err := s.orgs(ctx, s.store.OrgsWithBusiness)
		if err == nil {
			d, err = s.store.ClaimDelivery(ctx, orgs, kind, deliveryLease)
		}
		if err != nil && ctx.Err() == nil {
			s.log.Error("receptionist: next delivery", zap.Error(err))
		}
		if err != nil || d == nil {
			return
		}
		s.deliver(ctx, d)
	}
}

// permanentError is a delivery that another try will not fix.
type permanentError struct{ msg string }

func (e *permanentError) Error() string { return e.msg }

func (s *Service) deliver(ctx context.Context, d *Delivery) {
	dctx, cancel := context.WithTimeout(ctx, deliveryTimeout)
	defer cancel()
	var err error
	if d.Kind == KindCRM {
		err = s.sendCRM(dctx, d)
	} else {
		err = s.sendAlert(dctx, d)
	}
	if ctx.Err() != nil {
		return // shutting down: the lease runs out and it is tried again
	}
	waits := retryAfter[d.Kind]
	d.NextAt = s.now()
	var perm *permanentError
	switch {
	case err == nil:
		d.Status, d.LastError = StatusDone, ""
	case isPermanent(err, &perm), d.Attempts > len(waits):
		d.Status, d.LastError = StatusFailed, clip(err.Error(), 300)
	default:
		d.NextAt, d.LastError = s.now().Add(waits[d.Attempts-1]), clip(err.Error(), 300)
	}
	if err != nil {
		s.log.Warn("receptionist: delivery failed", zap.String("kind", d.Kind), zap.String("call_id", d.CallID.String()),
			zap.Int("attempt", d.Attempts), zap.String("status", d.Status), zap.String("why", d.LastError))
	}
	if err := s.store.FinishDelivery(ctx, d); err != nil {
		s.log.Error("receptionist: recording a delivery", zap.Error(err))
	}
}
