package receptionist

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/jobshout/server/internal/llm"
)

// State is where a call has got to. It is stored with the call, so any
// replica can answer the next turn.
type State struct {
	// Step is the message step being asked: "" when none is being taken.
	Step  string `json:"step,omitempty"`
	Tries int    `json:"tries,omitempty"`
	Name  string `json:"name,omitempty"`
	Phone string `json:"phone,omitempty"`
	Body  string `json:"body,omitempty"`
	// Digits are what they have read out of their number so far.
	Digits string `json:"digits,omitempty"`
	// Offered: the last thing said offered to take a message, so "yes" means
	// yes to that.
	Offered bool `json:"offered,omitempty"`
	// Closing: the last thing said was "anything else?".
	Closing bool `json:"closing,omitempty"`
	// Maybe is the title of the FAQ the caller was just asked if they meant.
	Maybe string `json:"maybe,omitempty"`
	// Known is the name on file for the number they rang from.
	Known string `json:"known,omitempty"`
	// Quote is the price being worked out, and Quoted those already given.
	Quote  *Quoting `json:"quote,omitempty"`
	Quoted []string `json:"quoted,omitempty"`
	// Messages counts those saved on this call.
	Messages int `json:"messages,omitempty"`
	// What happened, for the call's record: the turns that asked something,
	// those that got no answer, and who the caller was put through to.
	Asked      []int  `json:"asked,omitempty"`
	Unanswered []int  `json:"unanswered,omitempty"`
	Urgent     bool   `json:"urgent,omitempty"`
	PutThrough string `json:"put_through,omitempty"`
	// Turn is the last turn answered and Before the state it started from. A
	// caller who pauses mid-sentence gets the same turn again with more words.
	Turn   int    `json:"turn,omitempty"`
	Before *State `json:"before,omitempty"`
}

// begin readies the state for turn n, undoing n if it was already answered.
func (st State) begin(n int) State {
	if st.Turn == n && st.Before != nil {
		st = *st.Before
	}
	before := st
	before.Before = nil
	st.Turn, st.Before = n, &before
	return st
}

const (
	stepName      = "name"
	stepCallerID  = "caller_id"
	stepPhone     = "phone"
	stepBody      = "body"
	stepConfirm   = "confirm"
	maxReplySents = 3
	historyTurns  = 12
)

// Event is one thing for voice-service to do.
type Event struct {
	// Type is say, transfer, hangup or done.
	Type   string `json:"type"`
	Text   string `json:"text,omitempty"`
	Number string `json:"number,omitempty"`
	// Expect, on done, is what the caller was asked for. People pause while
	// reading out a number or a message, so voice-service waits longer.
	Expect string `json:"expect,omitempty"`
}

// Completer is the self-hosted model.
type Completer interface {
	Complete(ctx context.Context, msgs []llm.Message, onToken func(string)) (string, error)
}

// exchange is one caller turn being answered.
type exchange struct {
	biz *Business
	// entries are filtered to approved ones by items.
	entries   []Entry
	transfers []Transfer
	quotes    []Quote
	call      *Call
	history   []Turn
	llm       Completer
	timeout   time.Duration
	now       time.Time
	emit      func(Event) error
	// save stores the message; the caller is told it is saved only after it
	// returns nil.
	save func(Message) error

	// match finds an FAQ by meaning; nil when that is not set up.
	match *matcher
	asked []float32 // the vector of this turn's question
	log   *zap.Logger
	// declined is the FAQ the caller has just been asked about and did not say
	// yes to.
	declined string

	said []string
	// blocked lists guard refusals, for the log.
	blocked []string
}

func (x *exchange) say(s string) error {
	if s == "" {
		return nil
	}
	if err := x.emit(Event{Type: "say", Text: s}); err != nil {
		return err
	}
	x.said = append(x.said, s)
	return nil
}

// answer handles one caller turn: what they said, or the key they pressed.
func (x *exchange) answer(ctx context.Context, text, key string) error {
	st := &x.call.State
	text = strings.TrimSpace(text)
	offered, closing, maybe := st.Offered, st.Closing, st.Maybe
	st.Offered, st.Closing, st.Maybe = false, false, ""

	if key != "" {
		if key == "0" {
			return x.person("")
		}
		// Other keys do nothing; carry on where we were.
		st.Offered, st.Closing, st.Maybe = offered, closing, maybe
		return x.say(sayNotHeard)
	}
	if text == "" {
		st.Offered, st.Closing, st.Maybe = offered, closing, maybe
		return x.say(sayNotHeard)
	}
	switch st.Step {
	case "":
	case stepQuote, stepQuotePick:
		return x.quoting(ctx, text)
	default:
		return x.message(ctx, text)
	}
	if maybe != "" && !reBye.MatchString(text) {
		x.declined = maybe
		short := len(strings.Fields(text)) <= 5
		switch {
		case short && isYes(text):
			return x.confirmed(maybe)
		case short && isNo(text):
			st.Offered = true
			return x.say(sayUnknown)
		}
	}
	switch {
	case closing && isNo(text), reBye.MatchString(text):
		return x.bye()
	case offered && (isNo(text) || reCancel.MatchString(text)) && !reOverview.MatchString(text):
		st.Closing = true
		return x.say("No problem. Is there anything else I can help with?")
	case reAreYouAI.MatchString(text):
		st.Offered = true
		return x.say(fmt.Sprintf("I'm an AI assistant for %s, not a person. Would you like me to take a message for the team?", x.biz.Name))
	case offered && isYes(text) && !reOverview.MatchString(text), reMessage.MatchString(text):
		return x.start(sayAskName)
	case rePerson.MatchString(text):
		return x.person(text)
	case closing && isYes(text) && len(strings.Fields(text)) <= 3:
		return x.say(sayAnythingYes)
	}
	return x.question(ctx, text)
}

func (x *exchange) bye() error {
	if err := x.say(sayBye); err != nil {
		return err
	}
	return x.emit(Event{Type: "hangup"})
}

// person puts the caller through: to whoever they asked for by name, else to
// the first number that is taking calls now.
func (x *exchange) person(asked string) error {
	var to *Transfer
	named := map[string]bool{}
	for _, w := range words(asked) {
		named[w] = true
	}
	for i := range x.transfers {
		t := &x.transfers[i]
		if !t.Always && x.biz.hoursKnown() && !x.biz.openAt(x.now) {
			continue
		}
		match := false
		for _, w := range words(t.Label) {
			match = match || named[w] && !plain[w]
		}
		if match {
			to = t
			break
		}
		if to == nil {
			to = t
		}
	}
	if to == nil {
		return x.start(sayNoTransfer)
	}
	x.dropQuote()
	x.call.State.PutThrough = to.Label
	if err := x.say(sayTransfer); err != nil {
		return err
	}
	return x.emit(Event{Type: "transfer", Number: to.target()})
}

// start asks for the caller's name, or whether they are who their number says.
func (x *exchange) start(line string) error {
	x.dropQuote()
	x.call.State.Step, x.call.State.Tries = stepName, 0
	x.call.State.Name, x.call.State.Phone, x.call.State.Body, x.call.State.Digits = "", "", "", ""
	if ask, ok := strings.CutSuffix(line, askForName); ok && x.call.State.Known != "" {
		x.call.State.Step = stepKnown
		return x.say(ask + "Am I speaking to " + short(x.call.State.Known) + "?")
	}
	return x.say(line)
}

func (x *exchange) goTo(step, line string) error {
	x.call.State.Step, x.call.State.Tries = step, 0
	return x.say(line)
}

// message moves the message-taking on by one answer.
func (x *exchange) message(ctx context.Context, text string) error {
	st := &x.call.State
	if st.Step != stepBody && reCancel.MatchString(text) {
		st.Step, st.Closing = "", true
		return x.say(sayCancelled)
	}
	// A question while being asked for details is answered, then asked again.
	asks := reQuestion.MatchString(text) || reOverview.MatchString(text)
	if (st.Step == stepName || st.Step == stepKnown || st.Step == stepPhone || st.Step == stepConfirm) && asks && parsePhone(text) == "" {
		if err := x.question(ctx, text); err != nil {
			return err
		}
		if st.Step != "" && len(x.said) > 0 {
			st.Offered = false
			if st.Step == stepName {
				return x.say("And could I take your name, please?")
			}
			if st.Step == stepKnown {
				return x.say("And am I speaking to " + short(st.Known) + "?")
			}
			if st.Step == stepConfirm {
				return x.say("And is your message right? You can say yes or no.")
			}
			return x.say(sayAskPhone)
		}
		return nil
	}
	switch st.Step {
	case stepKnown:
		return x.known(text)
	case stepName:
		name := parseName(text)
		if name == "" {
			if st.Tries++; st.Tries < 2 {
				return x.say(sayAskNameMore)
			}
			// Better an odd name than a caller stuck on one question.
			name = clip(strings.Trim(text, " .,!?"), 80)
		}
		return x.gotName(name)
	case stepCallerID:
		if p := parsePhone(text); p != "" {
			st.Phone = p
			return x.goTo(stepBody, sayAskBody)
		}
		if isNo(text) {
			return x.goTo(stepPhone, sayAskPhone)
		}
		if isYes(text) || st.Tries > 0 {
			st.Phone = x.call.Caller
			return x.goTo(stepBody, sayAskBody)
		}
		st.Tries++
		return x.say("Sorry, shall we call you back on the number you're calling from?")
	case stepPhone:
		st.Phone = parsePhone(text)
		if part := partOfNumber(text); st.Phone == "" && part != "" {
			st.Digits += part
			whole := st.Digits
			if len(whole) == 10 && whole[0] == '7' {
				whole = "0" + whole // a UK mobile said without its zero
			}
			st.Phone = parsePhone(whole)
			if st.Phone == "" && len(st.Digits) < 11 {
				return x.say("I have " + sayNumber(st.Digits) + ". What comes next?")
			}
		}
		st.Digits = ""
		if st.Phone == "" {
			if st.Tries++; st.Tries < 3 {
				return x.say(sayAskPhoneBad)
			}
			// Take the message anyway, with the number they rang from.
			st.Phone = x.call.Caller
			return x.goTo(stepBody, "Not to worry. "+sayAskBody)
		}
		return x.goTo(stepBody, sayAskBody)
	case stepBody:
		st.Body = clip(text, 1000)
		return x.goTo(stepConfirm, x.readBack())
	case stepConfirm:
		if isNo(text) {
			return x.start(sayRepeatName)
		}
		if !isYes(text) && st.Tries == 0 {
			st.Tries++
			return x.say("Sorry, is that right? You can say yes or no.")
		}
		return x.store(isYes(text))
	}
	st.Step = ""
	return x.question(ctx, text)
}

// gotName moves on from the name to the number.
func (x *exchange) gotName(name string) error {
	x.call.State.Name = name
	if len(x.call.Caller) >= 11 {
		return x.goTo(stepCallerID, fmt.Sprintf("Thanks, %s. Is the number you're calling from the best one to call you back on?", name))
	}
	return x.goTo(stepPhone, fmt.Sprintf("Thanks, %s. %s", name, sayAskPhone))
}

func (x *exchange) readBack() string {
	st := &x.call.State
	s := "So that's " + st.Name
	if st.Phone != "" {
		s += ", on " + sayNumber(st.Phone)
	}
	if len(st.Body) <= 160 {
		return s + ", and the message is: " + strings.TrimRight(st.Body, ".!? ") + ". Is that right?"
	}
	return s + ", and I have your message. Is that right?"
}

func (x *exchange) store(confirmed bool) error {
	st := &x.call.State
	body := st.Body
	if len(st.Quoted) > 0 { // whoever rings back needs to know what was said
		body += "\n(Quoted on this call: " + strings.Join(st.Quoted, "; ") + ")"
	}
	err := x.save(Message{CallerName: st.Name, Phone: st.Phone, Body: body, Confirmed: confirmed})
	st.Step = ""
	if err != nil {
		if serr := x.say(saySaveFailed); serr != nil {
			return serr
		}
		return x.emit(Event{Type: "hangup"})
	}
	st.Messages++
	st.Name, st.Phone, st.Body, st.Closing = "", "", "", true
	return x.say(saySaved)
}

// unknown says we do not know, and offers to take a message.
func (x *exchange) unknown() error {
	x.noAnswer()
	x.call.State.Offered = true
	return x.say(sayUnknown)
}

// suggestOrUnknown asks about the closest FAQ, or says we do not know.
func (x *exchange) suggestOrUnknown(ctx context.Context, text string) error {
	if asked, err := x.suggest(ctx, text); asked || err != nil {
		return err
	}
	return x.unknown()
}

// noAnswer notes that this turn's question was not, or not wholly, answered.
func (x *exchange) noAnswer() {
	st := &x.call.State
	if !slices.Contains(st.Unanswered, st.Turn) {
		st.Unanswered = append(st.Unanswered, st.Turn)
	}
}

var errBlocked = errors.New("reply stopped by the guard")

// question asks the model, speaking each sentence as soon as it is whole and
// has passed the guard.
func (x *exchange) question(ctx context.Context, text string) error {
	x.call.State.Asked = append(x.call.State.Asked, x.call.State.Turn)
	its := items(x.biz, x.entries, x.call.StartedAt)
	for _, q := range x.call.State.Quoted {
		its = append(its, item{text: "Price given on this call, an estimate: " + q + "."})
	}
	g := newGround(x.biz, its)
	urgent := danger(x.biz, x.entries, text)
	if urgent != "" || reUrgent.MatchString(text) {
		x.call.State.Urgent = true
		if urgent == "" {
			urgent = urgentAnswer(x.biz, x.entries, text)
		}
		if a := urgent; a != "" {
			x.call.State.Offered = true
			if err := x.say(a); err != nil {
				return err
			}
			return x.say(sayOffer)
		}
		return x.unknown()
	}
	if done, err := x.startQuote(text); done || err != nil {
		return err
	}
	if reOverview.MatchString(text) && !reParticular.MatchString(text) && len(g.needs(text, false)) == 0 {
		if s := overview(x.biz, x.entries); s != "" {
			return x.say(s)
		}
	}
	if done, err := x.same(ctx, text); done || err != nil {
		return err
	}
	if g.unanswerable(text) {
		x.blocked = append(x.blocked, "asked about availability that is not in the facts")
		return x.suggestOrUnknown(ctx, text)
	}
	msgs := []llm.Message{{Role: llm.RoleSystem, Content: systemPrompt(x.biz, its, x.call.StartedAt)}}
	hist := x.history
	if len(hist) > historyTurns {
		hist = hist[len(hist)-historyTurns:]
	}
	for _, t := range hist {
		role := llm.RoleAssistant
		if t.Role == RoleCaller {
			role = llm.RoleUser
		}
		if t.Content != "" {
			msgs = append(msgs, llm.Message{Role: role, Content: t.Content})
		}
	}
	msgs = append(msgs, llm.Message{Role: llm.RoleUser, Content: text})

	// The timer covers the wait for the first sentence only.
	mctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	timer := time.AfterFunc(x.timeout, func() { stop(context.DeadlineExceeded) })
	defer timer.Stop()

	before := len(x.said)
	var split sentences
	var failed error
	speak := func(s string) bool {
		if s == "" || failed != nil {
			return failed == nil
		}
		if why := forbidden(s); why != "" && !verbatim(x.entries, s) {
			x.blocked = append(x.blocked, why)
			failed = errBlocked
		} else if s = g.check(s, text); s == "" {
			x.blocked = append(x.blocked, "says something the facts do not")
			failed = errBlocked
		} else if later := len(x.said) > before; !later && x.match != nil && saysNoInfo(s, text, later) {
			failed = errNoInfo // see whether an FAQ is close before saying so
		} else {
			timer.Stop()
			// Noted as it is said, so it counts even if the caller then cuts in.
			if failed = x.say(s); failed == nil && saysNoInfo(s, text, later) {
				x.noAnswer()
			}
		}
		if failed == nil && len(x.said)-before >= maxReplySents {
			failed = errEnough
		}
		if failed != nil {
			stop(failed)
			return false
		}
		return true
	}
	streamed := false
	full, err := x.llm.Complete(mctx, msgs, func(tok string) {
		streamed = true
		for _, s := range split.add(tok) {
			if !speak(s) {
				return
			}
		}
	})
	if failed == nil && err == nil {
		if !streamed {
			for _, s := range split.add(full) {
				if !speak(s) {
					break
				}
			}
		}
		// A reply cut off by the length cap ends mid-sentence: drop the stump
		// unless it is all there is.
		if r := split.rest(); r != "" && (len(x.said) == before || strings.ContainsAny(r[len(r)-1:], ".!?")) {
			speak(r)
		}
	}
	switch {
	case ctx.Err() != nil:
		// The caller spoke over the reply or rang off.
		return ctx.Err()
	case errors.Is(failed, errBlocked) && len(x.said) > before:
		// Something true was said first; just stop there.
	case errors.Is(failed, errBlocked), errors.Is(failed, errNoInfo), failed == nil && err == nil && len(x.said) == before:
		if a := g.faq(x.entries, text); a != "" {
			return x.say(a)
		}
		return x.suggestOrUnknown(ctx, text)
	case errors.Is(failed, errEnough):
	case failed != nil:
		return failed
	case err != nil && len(x.said) == before:
		// The model is slow or down: the FAQs can still be searched.
		if a := g.faq(x.entries, text); a != "" {
			return x.say(a)
		}
		if asked, serr := x.suggest(ctx, text); asked || serr != nil {
			return serr
		}
		x.noAnswer()
		if x.call.State.Step != "" {
			return x.say("Sorry, I can't look that up right now.")
		}
		return x.start(sayTrouble)
	}
	if last := strings.ToLower(x.said[len(x.said)-1]); strings.Contains(last, "message") {
		x.call.State.Offered = true
	}
	return nil
}

var errNoInfo = errors.New("the model has no answer")

var errEnough = errors.New("reply is long enough")

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
