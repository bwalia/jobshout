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
	tk.x.said, tk.events = nil, nil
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
	if o := opening(plumber(), false); !strings.Contains(o, "AI assistant") {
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
