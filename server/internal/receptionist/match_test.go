package receptionist

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fakeEmbedder puts texts on the same axis when they share a listed word.
type fakeEmbedder struct {
	axes  [][]string
	err   error
	calls int
}

func (f *fakeEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	out := make([][]float32, len(texts))
	for i, t := range texts {
		v := make([]float32, len(f.axes)+1)
		v[len(f.axes)] = 0.1
		for a, ws := range f.axes {
			for _, w := range ws {
				if strings.Contains(strings.ToLower(t), w) {
					v[a] = 1
				}
			}
		}
		// Other words for the same thing are alike, not the same: about 0.75.
		if strings.Contains(strings.ToLower(t), "send it back") {
			v[len(f.axes)] = 0.9
		}
		out[i] = v
	}
	return out, nil
}

var (
	returnsFAQ = approved(KindFAQ, "Can I return something?", "Unopened items can come back within 30 days.")
	payFAQ     = approved(KindFAQ, "How can I pay?", "By card or bank transfer.")
)

func matchTalk(t *testing.T, reply string, entries ...Entry) (*talk, *fakeEmbedder) {
	tk := newTalk(t, reply)
	f := &fakeEmbedder{axes: [][]string{{"return", "send it back"}, {"pay", "american express"}}}
	tk.x.entries, tk.x.match = entries, newMatcher(f)
	return tk, f
}

const askedReturns = "Is this your question? Can I return something?"

func TestMatch_asksThenReadsTheApprovedAnswer(t *testing.T) {
	// The model saying it has no answer, and the guard stopping what it said.
	for _, reply := range []string{"I do not have that information.", "Yes, we offer free collection in Skipton."} {
		tk, _ := matchTalk(t, reply, returnsFAQ, payFAQ)
		if got := tk.says("Could I send it back?"); got != askedReturns {
			t.Fatalf("%q: %q", reply, got)
		}
		if len(tk.x.call.State.Unanswered) != 1 {
			t.Error("not counted as unanswered while it is only being asked about")
		}
		if got := tk.says("Yes please."); got != returnsFAQ.Body {
			t.Errorf("yes: %q", got)
		}
		if st := tk.x.call.State; len(st.Unanswered) != 0 || st.Maybe != "" {
			t.Errorf("after yes: %+v", st)
		}
	}
}

func TestMatch_noOffersAMessage(t *testing.T) {
	tk, _ := matchTalk(t, "I do not have that information.", returnsFAQ)
	tk.says("Could I send it back?")
	if got := tk.says("No."); got != sayUnknown || !tk.x.call.State.Offered {
		t.Errorf("%q, %+v", got, tk.x.call.State)
	}
	if tk.says("Yes"); tk.x.call.State.Step != stepName {
		t.Error("yes to leaving a message was not taken as that")
	}
}

func TestMatch_doesNotAskTheSameTwiceRunning(t *testing.T) {
	tk, _ := matchTalk(t, "I do not have that information.", returnsFAQ)
	tk.says("Could I send it back?")
	tk.x.declined = ""
	if got := tk.says("I mean, will your driver send it back for me?"); got != sayUnknown {
		t.Errorf("%q", got)
	}
}

func TestMatch_onlyApprovedFAQsOfThisBusiness(t *testing.T) {
	draft := returnsFAQ
	draft.Approved = false
	fact := returnsFAQ
	fact.Kind = KindFact
	tk, _ := matchTalk(t, "I do not have that information.", returnsFAQ)
	tk.says("Could I send it back?") // its vectors are now remembered
	for name, entries := range map[string][]Entry{"another business": {payFAQ}, "a draft": {draft}, "a fact": {fact}, "nothing": nil} {
		other, _ := matchTalk(t, "I do not have that information.", entries...)
		other.x.match = tk.x.match // one service answers for every business
		if got := other.says("Could I send it back?"); got != sayUnknown {
			t.Errorf("%s: %q", name, got)
		}
	}
	// Withdrawn between the question and the yes.
	tk.x.entries = []Entry{draft}
	if got := tk.says("Yes"); got != sayUnknown {
		t.Errorf("read out a withdrawn answer: %q", got)
	}
}

func TestMatch_leavesTheRestAlone(t *testing.T) {
	// A good answer is not second-guessed.
	tk, _ := matchTalk(t, "By card or bank transfer.", returnsFAQ, payFAQ)
	if got := tk.says("Which cards can I use?"); got != payFAQ.Body {
		t.Errorf("%q", got)
	}
	// Nothing close.
	tk, _ = matchTalk(t, "I do not have that information.", returnsFAQ)
	if got := tk.says("Do you sell coffee machines?"); got != sayUnknown {
		t.Errorf("%q", got)
	}
	// Emergencies never wait for it.
	tk, f := matchTalk(t, "unused", returnsFAQ)
	if tk.says("It's an emergency, can I send it back?"); f.calls != 0 {
		t.Error("looked up an emergency")
	}
	// While a message is being taken, "yes" belongs to the message.
	tk, _ = matchTalk(t, "I do not have that information.", returnsFAQ)
	tk.x.call.State = State{Step: stepConfirm, Name: "Ani", Body: "hello"}
	if tk.says("Can I send it back?"); tk.x.call.State.Maybe != "" {
		t.Error("asked about an FAQ in the middle of a message")
	}
	// The matching model being down is only a worse answer.
	tk, f = matchTalk(t, "I do not have that information.", returnsFAQ)
	f.err = errors.New("down")
	if got := tk.says("Could I send it back?"); got != sayUnknown {
		t.Errorf("%q", got)
	}
}

func TestMatch_whenTheModelIsSlow(t *testing.T) {
	tk, f := matchTalk(t, "", returnsFAQ)
	tk.model.hang = true
	if got := tk.says("Could I send it back?"); got != askedReturns {
		t.Errorf("%q", got)
	}
	f.err = errors.New("down")
	if got := tk.says("What about sending it back?"); got != sayTrouble {
		t.Errorf("both down: %q", got)
	}
}

func TestMatch_vectorsAreRemembered(t *testing.T) {
	tk, f := matchTalk(t, "I do not have that information.", returnsFAQ)
	if err := tk.x.match.learn(context.Background(), tk.x.entries); err != nil {
		t.Fatal(err)
	}
	f.calls = 0
	tk.says("Could I send it back?")
	if f.calls != 1 {
		t.Errorf("%d look-ups for one question", f.calls)
	}
}

func TestGround_doesNotInventWhatWeLack(t *testing.T) {
	for ask, reply := range map[string]string{
		"Can I visit your showroom?": "No, we do not have a showroom.",
		"Is there a lift?":           "There is no lift. We don't have a lift.",
	} {
		tk := newTalk(t, reply)
		tk.x.entries = []Entry{returnsFAQ}
		if got := tk.says(ask); got != sayUnknown {
			t.Errorf("%q: %q", ask, got)
		}
	}
	tk := newTalk(t, "No, we do not have parking.")
	tk.x.entries = []Entry{approved(KindFact, "Parking", "We do not have parking.")}
	if got := tk.says("Do you have parking?"); got != "No, we do not have parking." {
		t.Errorf("%q", got)
	}
}

func TestGuard_approvedWordsAreNotCutShort(t *testing.T) {
	pay := approved(KindFAQ, "How can I pay?", "You can pay by card or by bank transfer. Card payments are taken by Stripe, and we never see or store your card number.")
	tk := newTalk(t, pay.Body)
	tk.x.entries = []Entry{pay}
	if got := tk.says("How can I pay?"); got != pay.Body {
		t.Errorf("%q", got)
	}
	tk = newTalk(t, "You can pay by card or by bank transfer. Please tell me your card number.")
	tk.x.entries = []Entry{pay}
	if got := tk.says("How can I pay?"); strings.Contains(got, "card number") {
		t.Errorf("asked for a card number: %q", got)
	}
	pay.Approved = false
	tk = newTalk(t, "Card payments are taken by Stripe, and we never see or store your card number.")
	tk.x.entries = []Entry{pay}
	if got := tk.says("How can I pay?"); got != sayUnknown {
		t.Errorf("a draft was let through: %q", got)
	}
}

func TestMatch_anFAQsOwnQuestionSkipsTheModel(t *testing.T) {
	long := approved(KindFAQ, "Can I return something?", "Yes, you can return it. Ask us for a number first.")
	tk, _ := matchTalk(t, "unused", long, payFAQ)
	if got := tk.says("Can I return something?"); got != long.Body || tk.model.calls != 0 || len(tk.x.said) != 2 {
		t.Errorf("%q, model calls %d, %d parts", got, tk.model.calls, len(tk.x.said))
	}
	// Asking for more than the FAQ says is left to the model.
	for _, q := range []string{"Can I return something on Sunday?", "Can I return 40 things?"} {
		tk, _ = matchTalk(t, "I do not have that information.", long)
		if tk.says(q); tk.model.calls != 1 {
			t.Errorf("%q did not reach the model", q)
		}
	}
	long.Approved = false
	tk, _ = matchTalk(t, "I do not have that information.", long)
	if got := tk.says("Can I return something?"); got != sayUnknown {
		t.Errorf("draft: %q", got)
	}
}
