package receptionist

import (
	"strings"
	"testing"
)

// Taken from a real test call that went badly.

func TestOverview_whatCanYouTellMe(t *testing.T) {
	for _, q := range []string{
		"I am asking that which information can you give me.",
		"I am asking from you that which information can you give me.",
		"Okay, let it go. What you can provide me the information.",
		"What can you help me with?", "What services do you offer?", "How can you help me?",
	} {
		tk := newTalk(t, "unused")
		tk.x.call.State.Offered = true
		if got := tk.says(q); got != "I can tell you about our opening hours and call-out. What would you like to know?" {
			t.Errorf("%q: %q", q, got)
		}
		if tk.x.call.State.Step != "" || tk.model.calls != 0 || len(tk.x.call.State.Unanswered) != 0 {
			t.Errorf("%q: state %+v, model calls %d", q, tk.x.call.State, tk.model.calls)
		}
	}
	for _, q := range []string{"What can you tell me about the price?", "What information do you have about parking?",
		"Which areas do you cover?", "What do you charge?", "What can you tell me about your opening hours?"} {
		tk := newTalk(t, "It's £65 plus VAT.")
		if tk.says(q); tk.model.calls == 0 {
			t.Errorf("%q was answered with the list", q)
		}
	}
}

func TestLetItGo_isNotYes(t *testing.T) {
	tk := newTalk(t, "unused")
	tk.x.call.State.Offered = true
	if tk.says("Okay let it go"); tk.x.call.State.Step != "" {
		t.Error("started taking a message")
	}
	if tk.says("No I have to end call"); !tk.has("hangup") {
		t.Error("did not hang up")
	}
}

func TestPhone_inPieces(t *testing.T) {
	for _, tc := range []struct {
		say  []string
		want string
	}{
		{[]string{"07700", "900", "1 2 3"}, "+447700900123"},
		{[]string{"7 7 0 0", "it's 900 1", "two three"}, "+447700900123"},
		{[]string{"0770090012", "3"}, "+447700900123"},
		{[]string{"0 1 1 3", "oh sorry, let me look", "4 9 6", "0 0 0 0"}, "+441134960000"},
	} {
		tk := newTalk(t, "unused")
		tk.x.call.State = State{Step: stepPhone, Name: "Ani"}
		last := ""
		for _, s := range tc.say {
			last = tk.says(s)
		}
		// A remark in between starts the number again.
		if len(tc.say) == 4 {
			if tk.x.call.State.Step != stepPhone {
				t.Errorf("%v: took half a number: %+v", tc.say, tk.x.call.State)
			}
			continue
		}
		if tk.x.call.State.Phone != tc.want || last != sayAskBody {
			t.Errorf("%v: %q, %+v", tc.say, last, tk.x.call.State)
		}
	}
}

func TestConfirm_questionIsNotAYes(t *testing.T) {
	tk := newTalk(t, "unused")
	tk.x.call.State = State{Step: stepConfirm, Name: "Ani", Body: "hello"}
	for range 2 {
		got := tk.says("I am asking from you that which information can you give me.")
		if !strings.HasPrefix(got, "I can tell you about") || !strings.HasSuffix(got, "yes or no.") || len(tk.saved) != 0 {
			t.Fatalf("%q, saved %d", got, len(tk.saved))
		}
	}
	if tk.says("yes"); len(tk.saved) != 1 {
		t.Error("not saved")
	}
}

func TestFAQ_whenTheModelsWordsDoNotPass(t *testing.T) {
	faq := Entry{Kind: KindFAQ, Title: "Are you taking new patients?", Body: "We are taking new private patients. The NHS list is full.", Approved: true}
	for q, want := range map[string]string{
		"Are you taking on NHS patients?":        faq.Body,
		"Are you taking patients with braces?":   sayUnknown,
		"Are you taking patients on Sunday?":     sayUnknown,
		"Do you have an NHS dentist in Bramley?": sayUnknown,
	} {
		tk := newTalk(t, "Yes, we have a hygienist in Skipton.")
		tk.x.entries = []Entry{faq}
		if got := tk.says(q); got != want {
			t.Errorf("%q: %q", q, got)
		}
		faq.Approved = false
		tk.x.entries = []Entry{faq}
		if got := tk.says(q); got != sayUnknown {
			t.Errorf("draft used for %q: %q", q, got)
		}
		faq.Approved = true
	}
}
