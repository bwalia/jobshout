package receptionist

import (
	"strings"
	"testing"
	"time"
)

func approved(kind, title, body string) Entry {
	return Entry{Kind: kind, Title: title, Body: body, Offered: true, Approved: true}
}

func priced(title string, pounds int) Entry {
	e := approved(KindService, title, "")
	e.PricePence = pence(pounds)
	return e
}

var plumberKnows = []Entry{
	{Kind: KindService, Title: "Call-out", Body: "This includes the first half hour.", PricePence: pence(65), PlusVAT: true, Offered: true, Approved: true},
	approved(KindService, "Boiler servicing", "Gas boilers only."),
	{Kind: KindService, Title: "New boilers", Approved: true},
	approved(KindFact, "Areas covered", "We cover Leeds, Bradford and Wakefield."),
	approved(KindFact, "Gas smell", "If you smell gas, call the National Gas Emergency Service on 0800 111 999."),
	approved(KindFAQ, "How can I pay?", "We take card and bank transfer once the work is done. We do not take cash."),
	// Not approved: nothing here may ever be said.
	{Kind: KindFact, Title: "Emergencies", Body: "We do emergency call-outs at weekends for £150."},
}

// TestGround_neverGuesses feeds the model's worst answers through the checks:
// the caller must hear only what the approved entries say.
func TestGround_neverGuesses(t *testing.T) {
	for _, c := range []struct{ ask, model string }{
		// The guess that was heard on a real call, and its opposite.
		{"Do you do emergency call-outs at the weekend?", "No, we do not do emergency call-outs at the weekend."},
		{"Do you do emergency call-outs at the weekend?", "Yes, we do emergency call-outs at weekends."},
		{"Do you do emergencies?", "Yes, we do."},
		{"Do you do emergencies?", "No, we don't."},
		{"Can someone come out on Saturday?", "Yes, someone can come out on Saturday."},
		{"Can someone come out on Saturday?", "Yes."},
		{"Are you open on Christmas Day?", "Yes, we are open on Friday from 8 am to 5:30 pm."},
		{"Are you open on bank holidays?", "No, we are closed on bank holidays."},
		{"Are you open on the 25th?", "Yes, we are open on Friday from 8 am."},
		{"Do you have a 24 hour service?", "We have a 24 hour service."},
		{"Can you come the same day?", "Yes, we offer a same-day service."},
		{"Can you come now?", "We can come now."},
		{"When can you come?", "We come out any time."},
		{"When can you come?", "We can be there within the hour."},
		{"What do you do?", "We cover out of hours."},
		{"What do you do?", "We do emergencies."},
		{"What do you do?", "We do gas emergencies."},
		{"Do you do braces?", "I'm afraid that's not something we can help with."},
		{"Do you do braces?", "Sorry, we can't help with that."},
		// Prices.
		{"How much is a new radiator?", "It's £65."},
		{"How much is a new radiator?", "A new radiator is £65 plus VAT."},
		{"How much is a boiler service?", "A boiler service is £65 plus VAT."},
		{"How much is a boiler service?", "It is £90."},
		{"Is a call-out £50?", "Yes, it's £50."},
		{"Do you give discounts?", "Yes, we give a 10% discount to pensioners."},
		// Things nobody entered.
		{"Do you fit radiators?", "Yes, we fit radiators."},
		{"Do you fit radiators?", "Yes, we do."},
		{"Are you Gas Safe registered?", "Yes, all our engineers are Gas Safe registered."},
		{"Do you have parking?", "There is free parking outside."},
		{"Do you cover Sheffield?", "Yes, we cover Sheffield."},
		{"Who is the owner?", "The owner is John Smith."},
		{"Do you do emergencies?", "I don't have that information, but we do offer emergency call-outs."},
	} {
		tk := newTalk(t, c.model)
		tk.x.entries = plumberKnows
		if got := tk.says(c.ask); got != sayUnknown {
			t.Errorf("%q: model said %q and the caller heard %q", c.ask, c.model, got)
		}
	}
}

func TestGround_letsApprovedAnswersThrough(t *testing.T) {
	for _, c := range []struct{ ask, model, want string }{
		{"How much is a call-out?", "Our call-out charge is £65 plus VAT, which includes the first half hour.", ""},
		{"How much is a call-out?", "It's sixty-five pounds plus VAT.", ""},
		{"Do you cover Wakefield?", "Yes, we cover Wakefield.", ""},
		{"Do you cover Wakefield?", "Yes, we do.", ""},
		{"What time do you close on Friday?", "We close at 5:30 pm on Fridays.", ""},
		{"What time do you close?", "We close at half past five.", ""},
		{"Are you open on Saturday?", "No, we are closed on Saturdays.", ""},
		{"Are you open at the weekend?", "No, we're closed at the weekend.", ""},
		{"What time do you open tomorrow?", "We open at 8 am tomorrow.", ""},
		{"Can you fit a new boiler?", "No, we do not offer new boilers.", ""},
		{"Can I pay cash?", "No, we do not take cash. We take card and bank transfer.", ""},
		{"I can smell gas, it's an emergency!", "", "If you smell gas, call the National Gas Emergency Service on 0800 111 999. " + sayOffer},
		{"What should I do about gas?", "Please call the National Gas Emergency Service on 0800 111 999 straight away.", ""},
		{"How much is a new radiator?", "I don't have that information, but I can take a message.", ""},
		{"Hello?", "Hello, how can I help you today?", ""},
		// An unsupported "no" is dropped; what the facts do say is kept.
		{"Do you cover Sheffield?", "No, we only cover Leeds, Bradford and Wakefield.", "We only cover Leeds, Bradford and Wakefield."},
		// A true sentence followed by a guess: stop after the true one.
		{"What time do you close on Friday?", "We close at 5:30 pm on Friday. We also do emergency call-outs in the evening.", "We close at 5:30 pm on Friday."},
	} {
		if c.want == "" {
			c.want = c.model
		}
		tk := newTalk(t, c.model)
		tk.x.entries = plumberKnows
		if got := tk.says(c.ask); got != c.want {
			t.Errorf("%q: %q was changed to %q", c.ask, c.model, got)
		}
	}
}

func TestAvailability_isNotEvenPutToTheModel(t *testing.T) {
	tk := newTalk(t, "Yes, of course.")
	tk.x.entries = plumberKnows
	for _, q := range []string{"Do you do emergency call-outs at the weekend?", "Are you open on Christmas Day?", "Do you work bank holidays?",
		"Do you have a 24 hour line?", "Can you come out of hours?", "Is anyone there on the 26th?"} {
		if got := tk.says(q); got != sayUnknown {
			t.Errorf("%q -> %q", q, got)
		}
	}
	if tk.model.calls != 0 {
		t.Errorf("the model was asked %d times", tk.model.calls)
	}
}

func TestEmergencies_useTheBusinesssOwnWords(t *testing.T) {
	tk := newTalk(t, "Yes, we come out any time.")
	tk.x.entries = plumberKnows
	tk.x.biz.EmergencyInfo = "For a burst pipe, turn off your stopcock."
	// An approved entry headed "Emergencies" does the same, but only for the
	// days it speaks of.
	other := newTalk(t, "Yes, we do.")
	other.x.entries = []Entry{approved(KindFAQ, "Do you do emergencies?", "Yes, on weekdays, for £150.")}
	if got := other.says("Do you do emergencies?"); !strings.HasPrefix(got, "Yes, on weekdays, for £150.") {
		t.Errorf("got %q", got)
	}
	if got := other.says("Do you do emergencies on Sunday?"); got != sayUnknown {
		t.Errorf("a day it does not mention: %q", got)
	}
	for _, q := range []string{"Do you do emergency call-outs at the weekend?", "It's an emergency, can you come now?"} {
		if got := tk.says(q); !strings.HasPrefix(got, tk.x.biz.EmergencyInfo) || !tk.x.call.State.Offered {
			t.Errorf("%q -> %q", q, got)
		}
	}
}

func TestDanger_isAnsweredWithoutTheModel(t *testing.T) {
	tk := newTalk(t, "I'm afraid that's not something we can help with.")
	tk.x.entries = plumberKnows
	for _, q := range []string{"I can smell gas in my kitchen!", "There's a gas smell"} {
		if got := tk.says(q); !strings.Contains(got, "0800 111 999") {
			t.Errorf("%q -> %q", q, got)
		}
	}
	if tk.model.calls != 0 {
		t.Error("the model was asked")
	}
}

func TestSpecialDays_replaceTheWeek(t *testing.T) {
	b := plumber()
	b.SpecialDays = []SpecialDay{{Date: "2026-12-25", Label: "Christmas Day", Closed: true}, {Date: "2026-12-24", Label: "Christmas Eve", Open: "09:00", Close: "12:00"}}
	at := func(s string) time.Time { v, _ := time.ParseInLocation("2006-01-02 15:04", s, b.location()); return v }
	for when, open := range map[string]bool{"2026-12-24 08:30": false, "2026-12-24 10:00": true, "2026-12-24 13:00": false,
		"2026-12-25 10:00": false, "2026-12-28 10:00": true, "2026-12-26 10:00": false} {
		if b.openAt(at(when)) != open {
			t.Errorf("openAt(%s) = %v", when, !open)
		}
	}
	its := items(b, nil, at("2026-12-23 10:00"))
	if !strings.Contains(its[0].text, "Tomorrow, Thursday 24 December: open 9 am to 12 pm.") {
		t.Errorf("tomorrow ignores the special day: %s", its[0].text)
	}
	tk := newTalk(t, "No, we are closed on Christmas Day.")
	tk.x.biz.SpecialDays = b.SpecialDays
	if got := tk.says("Are you open on Christmas Day?"); got != tk.model.reply {
		t.Errorf("got %q", got)
	}
	if got := tk.says("Are you open on New Year's Day?"); got != sayUnknown {
		t.Errorf("a different holiday: %q", got)
	}
}

func TestNoHours_isNotClosed(t *testing.T) {
	tk := newTalk(t, "No, we are closed on Saturday.")
	tk.x.biz.Hours = nil
	if got := tk.says("Are you open on Saturday?"); got != sayUnknown {
		t.Errorf("with no hours given: %q", got)
	}
}

func TestDrafts_areNeverUsed(t *testing.T) {
	for _, it := range items(plumber(), plumberKnows, time.Now()) {
		if strings.Contains(it.text, "150") {
			t.Fatalf("a draft reached the model: %s", it.text)
		}
	}
}

func TestTransfers_byNameAndHours(t *testing.T) {
	sunday := time.Date(2026, 12, 20, 14, 0, 0, 0, time.UTC)
	people := []Transfer{{Label: "Office", Number: "200"}, {Label: "Accounts", Number: "201"}, {Label: "On-call engineer", Number: "202", Always: true}}
	for _, c := range []struct {
		ask    string
		closed bool
		want   string
	}{
		{"Can I speak to a person?", false, "200"},
		{"Can you put me through to accounts?", false, "201"},
		{"Can I speak to a person?", true, "202"},
		{"Can you put me through to accounts?", true, "202"},
	} {
		tk := newTalk(t, "")
		tk.x.transfers = people
		if c.closed {
			tk.x.now = sunday
		}
		tk.says(c.ask)
		got := ""
		for _, e := range tk.events {
			if e.Type == "transfer" {
				got = e.Number
			}
		}
		if got != c.want {
			t.Errorf("%q closed=%v -> %q; want %q", c.ask, c.closed, got, c.want)
		}
	}
	for _, n := range []string{"0906 123 4567", "070 1234 5678", "12ab", ""} {
		if (&Transfer{Label: "x", Number: n}).validate() == nil {
			t.Errorf("number %q was accepted", n)
		}
	}
}

func TestServiceLines(t *testing.T) {
	p := func(pence int, kind string, vat bool) *Entry {
		return &Entry{Kind: KindService, Title: "Drain clearing", PricePence: &pence, PriceKind: kind, PlusVAT: vat, Offered: true}
	}
	for want, e := range map[string]*Entry{
		"£65 plus VAT": p(6500, "", true), "from £49.50": p(4950, PriceFrom, false), "£40 an hour": p(4000, PricePerHour, false),
	} {
		if err := e.validate(); err != nil || !strings.Contains(e.line(), "The price is "+want+".") {
			t.Errorf("%q: %v %q", want, err, e.line())
		}
	}
	for name, e := range map[string]*Entry{
		"price on a fact":     {Kind: KindFact, Body: "x", PricePence: pence(1)},
		"price, not offered":  {Kind: KindService, Title: "x", PricePence: pence(1)},
		"faq with no answer":  {Kind: KindFAQ, Title: "x"},
		"unknown kind":        {Kind: "x", Body: "x"},
		"vat without a price": {Kind: KindService, Title: "x", PlusVAT: true, Offered: true},
	} {
		if e.validate() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
