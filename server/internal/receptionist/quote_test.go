package receptionist

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func moveOut() Quote {
	return Quote{ID: uuid.New(), Title: "Move-out clean", BasePence: 20000, Approved: true, Items: []QuoteItem{
		{Kind: ItemCount, Label: "bedroom", Pence: 3000, Included: 1, Most: 6},
		{Kind: ItemCount, Label: "bathroom", Pence: 4000, Included: 1},
		{Kind: ItemExtra, Label: "oven", Pence: 5000},
		{Kind: ItemExtra, Label: "fridge", Pence: 4000},
		{Kind: ItemDiscount, Label: "weekly visits", Ask: "Would you like us every week?", Percent: 10},
	}}
}

func quoting(t *testing.T, qs ...Quote) *talk {
	t.Helper()
	tk := newTalk(t, "We cover Leeds.")
	tk.x.entries = nil
	for i := range qs {
		if err := qs[i].validate(); err != nil {
			t.Fatal(err)
		}
	}
	tk.x.quotes = qs
	return tk
}

// price is what the caller was quoted, or "" if they were not.
func (tk *talk) price() string {
	if q := tk.x.call.State.Quoted; len(q) > 0 {
		return q[len(q)-1]
	}
	return ""
}

func TestQuote_allInOneBreath(t *testing.T) {
	tk := quoting(t, moveOut())
	got := tk.says("How much is a move-out clean for a one bedroom, two bathroom flat? I'd want the oven and fridge done too.")
	if got != "Would you like us every week?" {
		t.Fatalf("asked %q; want only what was not said", got)
	}
	got = tk.says("No, just a one-off.")
	// 200 + 0 + 40 + 50 + 40
	want := "Move-out clean with 1 bedroom, 2 bathrooms, oven and fridge comes to £330. " + sayEstimate + " " + sayOffer
	if got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	if tk.model.calls != 0 {
		t.Errorf("the model was used %d times", tk.model.calls)
	}
}

func TestQuote_oneQuestionAtATime(t *testing.T) {
	tk := quoting(t, moveOut())
	for _, step := range [][2]string{
		{"What do you charge for a move out clean?", "How many bedrooms?"},
		{"Three.", "How many bathrooms?"},
		{"To.", "Would you like the oven included?"},
		{"Yes please.", "Would you like the fridge included?"},
		{"No thanks.", "Would you like us every week?"},
	} {
		if got := tk.says(step[0]); got != step[1] {
			t.Fatalf("%q -> %q, want %q", step[0], got, step[1])
		}
	}
	tk.says("Yes")
	// (200 + 60 + 40 + 50) less 10%
	if got := tk.price(); got != "Move-out clean with 3 bedrooms, 2 bathrooms, oven and 10 percent off for weekly visits: £315" {
		t.Fatalf("quoted %q", got)
	}
}

func TestQuote_answersThatAreNotStraight(t *testing.T) {
	for name, c := range map[string]struct {
		says []string
		want string // the next question
	}{
		"an answer to a later question":    {[]string{"One bathroom."}, "How many bedrooms?"},
		"both at once":                     {[]string{"Two bedrooms and one bathroom."}, "Would you like the oven included?"},
		"short forms":                      {[]string{"It's a two bed, one bath."}, "Would you like the oven included?"},
		"twins":                            {[]string{"Two double bedrooms."}, "How many bathrooms?"},
		"cannot decide":                    {[]string{"One or two."}, "Sorry, I didn't get that. How many bedrooms?"},
		"none":                             {[]string{"None, it's a studio."}, "How many bathrooms?"},
		"no to one, and something else":    {[]string{"Two", "One", "No, just the fridge."}, "Would you like the fridge included?"},
		"are you a robot":                  {[]string{"Are you a robot?"}, "I'm an AI assistant for Harbour Lane Plumbing, not a person. How many bedrooms?"},
		"too many to quote":                {[]string{"Nine bedrooms."}, "For more than 6 bedrooms the team needs to give you a price. " + sayOffer},
		"gives up after three":             {[]string{"Er.", "Hmm.", "Well."}, "I'm sorry, I can't work that price out. " + sayOffer},
		"changes their mind":               {[]string{"Never mind."}, "No problem. Is there anything else I can help with?"},
		"would rather leave a message":     {[]string{"Can someone call me back?"}, sayAskName},
		"wants a person, and there's none": {[]string{"Can I speak to a real person?"}, sayNoTransfer},
	} {
		t.Run(name, func(t *testing.T) {
			tk := quoting(t, moveOut())
			got := tk.says("How much is a move-out clean?")
			for _, s := range c.says {
				got = tk.says(s)
			}
			if got != c.want {
				t.Errorf("heard %q, want %q", got, c.want)
			}
			if tk.price() != "" {
				t.Errorf("quoted %q", tk.price())
			}
		})
	}
}

func TestQuote_onlyWhenAskedFor(t *testing.T) {
	deep := moveOut()
	deep.ID, deep.Title = uuid.New(), "Deep clean"
	for said, want := range map[string]bool{
		"How much is a deep clean?":              true,
		"I'd like a quote please.":               true,
		"Hi, we’d like a quote.":                 true,
		"I'm looking for a quote":                true,
		"Can I get an estimate?":                 true,
		"Do you do a deep clean?":                false,
		"What's included in a move-out clean?":   false,
		"How much is a call-out?":                false,
		"I'd like a quote for a new boiler.":     false,
		"How long is my quote valid for?":        false,
		"Do you charge for parking?":             false,
		"I'd like to leave a message about cost": false,
	} {
		tk := quoting(t, moveOut(), deep)
		tk.says(said)
		if got := strings.HasPrefix(tk.x.call.State.Step, stepQuote); got != want {
			t.Errorf("%q: quoting = %v, want %v (heard %q)", said, got, want, tk.x.said)
		}
	}
}

func TestQuote_whichOne(t *testing.T) {
	deep := moveOut()
	deep.ID, deep.Title = uuid.New(), "Deep clean"
	tk := quoting(t, moveOut(), deep)
	if got := tk.says("I'd like a quote."); got != "I can work out a price for Move-out clean or Deep clean. Which would you like?" {
		t.Fatalf("got %q", got)
	}
	if got := tk.says("The deep clean, for two bedrooms."); got != "How many bathrooms?" {
		t.Fatalf("got %q", got)
	}
	if id := tk.x.call.State.Quote.ID; id != deep.ID {
		t.Error("picked the wrong one")
	}
	one := quoting(t, deep)
	one.says("I'd like a quote.")
	if got := one.says("Yes."); got != "How many bedrooms?" {
		t.Errorf("got %q", got)
	}
}

func TestQuote_draftsAreNeverUsed(t *testing.T) {
	q := moveOut()
	q.Approved = false
	tk := quoting(t, q)
	tk.says("How much is a move-out clean?")
	if tk.x.call.State.Step != "" || tk.price() != "" {
		t.Fatalf("a draft was used: %q", tk.x.said)
	}
	// Withdrawn while the caller is answering.
	tk = quoting(t, moveOut())
	tk.says("How much is a move-out clean?")
	tk.x.quotes = nil
	if got := tk.says("Two"); got != sayUnknown {
		t.Errorf("got %q", got)
	}
}

func TestQuote_emergencyComesFirst(t *testing.T) {
	tk := quoting(t, moveOut())
	tk.x.biz.EmergencyInfo = "Call 999."
	tk.says("How much is a move-out clean?")
	if got := tk.says("Actually this is an emergency!"); !strings.HasPrefix(got, "Call 999.") || tk.x.call.State.Quote != nil {
		t.Errorf("got %q", got)
	}
}

func TestQuote_goesWithTheMessage(t *testing.T) {
	tk := quoting(t, moveOut())
	for _, s := range []string{"How much is a move-out clean with two bedrooms and one bathroom?", "No", "No", "No", "Yes please", "Jen Walsh",
		"07700 900123", "Please book me in", "Yes"} {
		tk.says(s)
	}
	if len(tk.saved) != 1 || tk.saved[0].Body != "Please book me in\n(Quoted on this call: Move-out clean with 2 bedrooms and 1 bathroom: £230)" {
		t.Fatalf("saved %+v", tk.saved)
	}
	c := &Call{State: tk.x.call.State}
	record(plumber(), c, nil, nil)
	if !strings.Contains(c.Summary, "Quoted: Move-out clean with 2 bedrooms and 1 bathroom: £230.") {
		t.Errorf("summary %q", c.Summary)
	}
}

// A caller who pauses is heard twice: the second hearing replaces the first.
func TestQuote_sameTurnAgain(t *testing.T) {
	tk := quoting(t, moveOut())
	st := func(n int) { tk.x.call.State = tk.x.call.State.begin(n) }
	st(1)
	tk.says("How much is a move-out clean?")
	st(2)
	tk.says("Two")
	st(2)
	tk.says("Two, no, three bedrooms")
	if a := tk.x.call.State.Quote.Answers; !slices.Equal(a, []int{3, -1, -1, -1, -1}) {
		t.Fatalf("answers %v", a)
	}
}

func TestQuote_roundsToThePenny(t *testing.T) {
	q := Quote{BasePence: 3333, Items: []QuoteItem{{Kind: ItemDiscount, Percent: 10}}}
	if got := q.total([]int{1}); got != 3000 { // 2999.7
		t.Errorf("got %d", got)
	}
}

func TestQuote_validate(t *testing.T) {
	for name, change := range map[string]func(*Quote){
		"no title":           func(q *Quote) { q.Title = " " },
		"title says nothing": func(q *Quote) { q.Title = "Our service" },
		"nothing to ask":     func(q *Quote) { q.Items = nil },
		"negative start":     func(q *Quote) { q.BasePence = -1 },
		"negative item":      func(q *Quote) { q.Items[0].Pence = -1 },
		"same thing twice":   func(q *Quote) { q.Items[1].Label = "Bedroom" },
		"unknown kind":       func(q *Quote) { q.Items[0].Kind = "formula" },
		"more than all off": func(q *Quote) {
			q.Items = append(q.Items, QuoteItem{Kind: ItemDiscount, Label: "x", Ask: "x", Percent: 95})
		},
		"discount, no words":   func(q *Quote) { q.Items[4].Ask = "" },
		"more in than allowed": func(q *Quote) { q.Items[0].Included = 7 },
	} {
		q := moveOut()
		change(&q)
		if q.validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// ─── Known callers ──────────────────────────────────────────────────────────

func TestKnown_nameIsCheckedNotAssumed(t *testing.T) {
	for said, want := range map[string]struct{ heard, name string }{
		"Yes, it is.":       {"Thanks, Jen Walsh. " + sayAskPhone, "Jen Walsh"},
		"Speaking.":         {"Thanks, Jen Walsh. " + sayAskPhone, "Jen Walsh"},
		"No, it's Tom.":     {"Thanks, Tom. " + sayAskPhone, "Tom"},
		"No.":               {"Sorry about that. " + askForName, ""},
		"No, she's out.":    {"Sorry about that. " + askForName, ""},
		"No, it's her son.": {"Sorry about that. " + askForName, ""},
		"It's Priya Shah.":  {"Thanks, Priya Shah. " + sayAskPhone, "Priya Shah"},
	} {
		tk := newTalk(t, "")
		tk.x.call.State.Known = "Jen Walsh"
		if got := tk.says("Can I leave a message?"); got != "Of course. Am I speaking to Jen?" {
			t.Fatalf("got %q", got)
		}
		if got := tk.says(said); got != want.heard || tk.x.call.State.Name != want.name {
			t.Errorf("%q: heard %q (name %q), want %q (%q)", said, got, tk.x.call.State.Name, want.heard, want.name)
		}
	}
}

func TestKnown_sayable(t *testing.T) {
	for name, want := range map[string]string{
		"Jen Walsh": "Jen Walsh", "Mary-Ann O'Neill": "Mary-Ann O'Neill", "": "", "the boiler thing": "", "Yes": "", "Sam 2": "",
		"I Said It Was Broken Again": "",
	} {
		if got := sayable(name); got != want {
			t.Errorf("sayable(%q) = %q, want %q", name, got, want)
		}
	}
	if short("Mrs Walsh") != "Mrs Walsh" || short("Jen Walsh") != "Jen" {
		t.Error("short")
	}
	if got := opening(plumber(), true, "Jen Walsh"); !strings.HasPrefix(got, "Hello, you've reached Harbour Lane Plumbing. Hi Jen. I'm an AI assistant.") {
		t.Errorf("got %q", got)
	}
}
