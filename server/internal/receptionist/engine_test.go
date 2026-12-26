package receptionist

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/llm"
)

type fakeModel struct {
	mu    sync.Mutex // warm-up runs alongside the first turn
	reply string
	err   error
	hang  bool
	calls int
	msgs  []llm.Message
}

func (f *fakeModel) Complete(ctx context.Context, msgs []llm.Message, onToken func(string)) (string, error) {
	f.mu.Lock()
	f.calls++
	f.msgs = msgs
	f.mu.Unlock()
	if f.hang {
		<-ctx.Done()
		return "", ctx.Err()
	}
	if f.err != nil {
		return "", f.err
	}
	for _, w := range strings.SplitAfter(f.reply, " ") {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		onToken(w)
	}
	return f.reply, nil
}

// system is the last system prompt sent.
func (f *fakeModel) system() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.msgs[0].Content
}

func pence(pounds int) *int { p := pounds * 100; return &p }

func plumber() *Business {
	h := Hours{}
	for d := 1; d <= 5; d++ {
		h = append(h, Period{Day: d, Open: "08:00", Close: "17:30"})
	}
	return &Business{ID: uuid.New(), OrgID: uuid.New(), Name: "Harbour Lane Plumbing", Timezone: "Europe/London", Hours: h}
}

type talk struct {
	t      *testing.T
	x      *exchange
	model  *fakeModel
	events []Event
	saved  []Message
	saveBy error
}

func newTalk(t *testing.T, reply string) *talk {
	tk := &talk{t: t, model: &fakeModel{reply: reply}}
	// Tuesday 22 December 2026, 14:00.
	now := time.Date(2026, 12, 22, 14, 0, 0, 0, time.UTC)
	tk.x = &exchange{biz: plumber(), entries: []Entry{
		{Kind: KindService, Title: "Call-out", Body: "This includes the first half hour.", PricePence: pence(65), PlusVAT: true, Offered: true, Approved: true}},
		call: &Call{StartedAt: now}, llm: tk.model, timeout: 50 * time.Millisecond, now: now,
		emit: func(e Event) error { tk.events = append(tk.events, e); return nil },
		save: func(m Message) error {
			if tk.saveBy == nil {
				tk.saved = append(tk.saved, m)
			}
			return tk.saveBy
		}}
	return tk
}

func (tk *talk) says(text string) string {
	tk.t.Helper()
	tk.x.said, tk.x.asked, tk.events = nil, nil, nil
	if err := tk.x.answer(context.Background(), text, ""); err != nil {
		tk.t.Fatalf("%q: %v", text, err)
	}
	return strings.Join(tk.x.said, " ")
}

func (tk *talk) has(typ string) bool {
	for _, e := range tk.events {
		if e.Type == typ {
			return true
		}
	}
	return false
}

func TestAnswer_fromFactsSentenceBySentence(t *testing.T) {
	tk := newTalk(t, "It's £65 plus VAT. That includes the first half hour.")
	tk.says("How much is a call-out?")
	if len(tk.x.said) != 2 {
		t.Fatalf("said %q; want each sentence spoken on its own", tk.x.said)
	}
	if sys := tk.model.msgs[0].Content; !strings.Contains(sys, "£65") || !strings.Contains(sys, "Monday to Friday, 8 am to 5:30 pm") {
		t.Errorf("the prompt lacks the facts:\n%s", sys)
	}
}

func TestGuard_blocksWhatIsNeverAllowed(t *testing.T) {
	for _, reply := range []string{
		"I've booked you in for tomorrow.",
		"You're all booked for 9 am.",
		"Would you like me to book that for you?",
		"I'll put you through to the manager.",
		"I've passed your message to the team.",
		"Someone will call you back shortly.",
		"No, I'm a real person.",
		"Could you give me your card number?",
	} {
		tk := newTalk(t, reply)
		if got := tk.says("What about that?"); got != sayUnknown {
			t.Errorf("model said %q, caller heard %q", reply, got)
		}
		if !tk.x.call.State.Offered {
			t.Errorf("%q: a message was not offered", reply)
		}
	}
}

func TestMessage_savedBeforeCallerIsTold(t *testing.T) {
	tk := newTalk(t, "unused")
	tk.says("Can I leave a message?")
	tk.says("My name is Sam Taylor.")
	tk.says("It's oh double seven zero zero, nine double oh, one two three.")
	back := tk.says("My tap is leaking, please call me.")
	if !strings.Contains(back, "Sam Taylor") || !strings.Contains(back, "0 7 7 0 0, 9 0 0, 1 2 3") || !strings.Contains(back, "tap is leaking") {
		t.Fatalf("read back %q", back)
	}
	if len(tk.saved) != 0 {
		t.Fatal("saved before the caller agreed")
	}
	if got := tk.says("Yes, that's right."); got != saySaved {
		t.Fatalf("got %q", got)
	}
	m := tk.saved[0]
	if m.CallerName != "Sam Taylor" || m.Phone != "+447700900123" || !m.Confirmed {
		t.Fatalf("saved %+v", m)
	}
	if tk.model.calls != 0 {
		t.Errorf("taking a message used the model %d times", tk.model.calls)
	}
	if tk.says("No, that's all."); !tk.has("hangup") {
		t.Error("the call did not end")
	}
}

func TestMessage_failedSaveIsNeverCalledSaved(t *testing.T) {
	tk := newTalk(t, "")
	tk.saveBy = errors.New("db down")
	tk.x.call.State = State{Step: stepConfirm, Name: "Sam", Body: "hello"}
	if got := tk.says("yes"); got != saySaveFailed {
		t.Fatalf("got %q", got)
	}
}

func TestMessage_questionInTheMiddleThenBack(t *testing.T) {
	tk := newTalk(t, "It's £65 plus VAT.")
	tk.says("I'd like to leave a message")
	if got := tk.says("How much is the call-out?"); !strings.HasPrefix(got, "It's £65") || !strings.HasSuffix(got, "take your name, please?") {
		t.Fatalf("got %q", got)
	}
	if tk.x.call.State.Step != stepName {
		t.Errorf("step = %q", tk.x.call.State.Step)
	}
}

func TestZero_worksWithTheModelDown(t *testing.T) {
	tk := newTalk(t, "")
	tk.model.hang = true
	tk.x.transfers = []Transfer{{Label: "Office", Number: "+441132000000"}}
	if err := tk.x.answer(context.Background(), "", "0"); err != nil {
		t.Fatal(err)
	}
	if !tk.has("transfer") {
		t.Fatalf("events %v; want a transfer in opening hours", tk.events)
	}
	// Closed: Sunday.
	tk.events = nil
	tk.x.now = time.Date(2026, 12, 20, 14, 0, 0, 0, time.UTC)
	_ = tk.x.answer(context.Background(), "", "0")
	if tk.has("transfer") || tk.x.call.State.Step != stepName {
		t.Fatalf("closed: events %v, step %q; want message taking", tk.events, tk.x.call.State.Step)
	}
	if tk.model.calls != 0 {
		t.Error("pressing 0 used the model")
	}
}

func TestModelDownOrSlow_takesAMessage(t *testing.T) {
	for name, m := range map[string]*fakeModel{"down": {err: errors.New("refused")}, "slow": {hang: true}} {
		tk := newTalk(t, "")
		tk.x.llm = m
		if got := tk.says("Do you fix radiators?"); got != sayTrouble || tk.x.call.State.Step != stepName {
			t.Errorf("%s: %q, step %q", name, got, tk.x.call.State.Step)
		}
	}
}

func TestInterrupted_stopsWithoutFallback(t *testing.T) {
	tk := newTalk(t, "")
	tk.model.hang = true
	tk.x.timeout = time.Minute
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	if err := tk.x.answer(ctx, "Do you fix radiators?", ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if len(tk.x.said) != 0 {
		t.Errorf("said %q to a caller who was speaking", tk.x.said)
	}
}

func TestAskedIfHuman_alwaysSaysAI(t *testing.T) {
	for _, q := range []string{"Are you a real person?", "Am I speaking to a robot?", "Is this a recording?", "Are you human?"} {
		tk := newTalk(t, "Yes, I'm human.")
		if got := tk.says(q); !strings.Contains(got, "AI assistant") || tk.model.calls != 0 {
			t.Errorf("%q -> %q", q, got)
		}
	}
	if o := opening(plumber(), false, ""); !strings.Contains(o, "AI assistant") {
		t.Errorf("greeting hides that it is an AI: %q", o)
	}
}

func TestPhonesAndNames(t *testing.T) {
	for in, want := range map[string]string{
		"07700 900 123": "+447700900123", "+44 7700 900123": "+447700900123", "0113 496 0000.": "+441134960000",
		"zero seven seven zero zero nine zero zero one two three": "+447700900123",
		"it's 07700, 900123, thanks":                              "+447700900123", "I don't know": "", "07700": "",
	} {
		if got := parsePhone(in); got != want {
			t.Errorf("parsePhone(%q) = %q; want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"Hi, my name is Sam Taylor.": "Sam Taylor", "It's Priya": "Priya", "Jo.": "Jo", "yes": "", "12 34": "",
		"Sorry, can I stop you there? I'd like to leave a message. My name is Daniel Hart.": "Daniel Hart", "Sorry.": "",
		"Sorry, it's Ann.": "Ann",
	} {
		if got := parseName(in); got != want {
			t.Errorf("parseName(%q) = %q; want %q", in, got, want)
		}
	}
}

// The record must not say "all answered" when the model, rather than the
// guard, told the caller we do not know.
func TestUnanswered_whenTheModelSaysSoItself(t *testing.T) {
	for _, c := range []struct {
		ask, model string
		missed     bool
	}{
		{"How much is a radiator?", "I don't have that information.", true},
		{"How much is a radiator?", "I do not have that information. I can take a message for you, though.", true},
		{"How much is a radiator?", "Sorry, I don't have the price for that, but I can take a message.", true},
		{"How much is a radiator?", "I don't have that, but I can take a message.", true},
		{"How much is a radiator?", "I'm not sure. Would you like to leave a message?", true},
		{"How much is a radiator?", "I can't confirm that. I can take a message.", true},
		{"How much is a radiator?", "I don't know. I can take a message.", true},
		{"How much is a boiler service?", "We offer boiler servicing, but the price is not known.", true},
		// The price was not asked for, so nothing was missed.
		{"Do you do boiler servicing?", "We offer boiler servicing, but the price is not known.", false},
		{"Do you do boiler servicing?", "Yes, we do boiler servicing, but I don't have the price.", false},
		{"Do you do boiler servicing?", "Yes, we do boiler servicing. The price is not known.", false},
		{"How much is a boiler service?", "Yes, we do boiler servicing. The price is not known.", true},
		// Nor does it have to be asked for in so many words.
		{"And a radiator?", "I don't have a price for that.", true},
		// Half an answer still leaves something for the business to follow up.
		{"How much is a call-out, and a radiator?", "A call-out is £65 plus VAT. I don't have any information about that.", true},
		{"How much is a call-out?", "It's £65 plus VAT.", false},
		{"How much is a call-out?", "It's £65 plus VAT. I can take a message for you.", false},
		{"Are you open on Saturday?", "No, we are closed on Saturdays.", false},
		{"Can I pay cash?", "No, we do not take cash. We take card and bank transfer.", false},
		{"Can you fit a new boiler?", "No, we do not offer new boilers.", false},
	} {
		tk := newTalk(t, c.model)
		tk.x.entries = plumberKnows
		tk.x.call.State = tk.x.call.State.begin(1)
		heard := tk.says(c.ask)
		if heard == "" || heard == sayUnknown {
			t.Fatalf("%q: the guard replaced %q, so this tests nothing", c.ask, c.model)
		}
		call := tk.x.call
		record(tk.x.biz, call, []Turn{{Turn: 1, Role: RoleCaller, Content: c.ask}, {Turn: 1, Role: RoleAgent, Content: heard}}, nil)
		want := OutcomeAnswered
		if c.missed {
			want = OutcomeUnanswered
		}
		if call.Outcome != want || len(call.Questions) != 1 || call.Questions[0].Answered == c.missed {
			t.Errorf("caller heard %q: outcome %q, questions %+v; want %q", heard, call.Outcome, call.Questions, want)
		}
		if n := len(call.State.Unanswered); n > 1 {
			t.Errorf("%q: counted %d times", heard, n)
		}
	}
}

func TestUnanswered_evenWhenTheCallerCutsIn(t *testing.T) {
	tk := newTalk(t, "I don't have that information. I can take a message for you, though.")
	tk.x.call.State = tk.x.call.State.begin(1)
	ctx, cancel := context.WithCancel(context.Background())
	tk.x.emit = func(Event) error { cancel(); return nil }
	if err := tk.x.answer(ctx, "How much is a radiator?", ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if got := tk.x.call.State.Unanswered; len(got) != 1 {
		t.Errorf("unanswered = %v; want the turn they cut short", got)
	}
	// A caller who was only pausing gets the same turn again, from scratch.
	if st := tk.x.call.State.begin(1); len(st.Unanswered) != 0 {
		t.Errorf("after starting the turn again: %v", st.Unanswered)
	}
}

func TestSaysNoInfo_leavesAnswersAlone(t *testing.T) {
	for _, s := range []string{"We don't have parking.", "We do not have any appointments on Sunday.", "We don't take cash.",
		"If you're not sure which boiler you have, look on the front.", "I can take a message.", "We can't fit gas hobs."} {
		if saysNoInfo(s, "How much is it?", false) {
			t.Errorf("%q is an answer", s)
		}
	}
	if !saysNoInfo("I don’t have that information.", "", true) {
		t.Error("a curly apostrophe hides a refusal")
	}
}
