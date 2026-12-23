package receptionist

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestRecord_OutcomeAndSummary(t *testing.T) {
	turns := []Turn{{Turn: 0, Role: RoleAgent, Content: "Hello"}, {Turn: 1, Role: RoleCaller, Content: "When do you zzclose?"},
		{Turn: 1, Role: RoleAgent, Content: "At five."}, {Turn: 2, Role: RoleCaller, Content: "Do you do zzroofs?"}}
	msg := Message{CallerName: "Sam Taylor", Phone: "+447700900123", Body: "Please ring me about zzleak", Confirmed: true}
	for name, c := range map[string]struct {
		st      State
		msgs    []Message
		end     string
		outcome string
		urgent  bool
		says    string
	}{
		"answered":    {State{Asked: []int{1}}, nil, "caller", OutcomeAnswered, false, "Asked one question, which was answered."},
		"part":        {State{Asked: []int{1, 2}, Unanswered: []int{2}}, nil, "caller", OutcomeUnanswered, false, "does not cover 1"},
		"transfer":    {State{Asked: []int{1}, PutThrough: "Office"}, nil, "transfer", OutcomeTransferred, false, "Put through to Office."},
		"message":     {State{Asked: []int{1}}, []Message{msg}, "caller", OutcomeMessage, false, "Sam Taylor left a message."},
		"unconfirmed": {State{}, []Message{{CallerName: "Sam", Body: "x"}}, "caller", OutcomeMessage, false, "before confirming"},
		"urgent":      {State{Urgent: true, Asked: []int{1}}, nil, "caller", OutcomeAnswered, true, "Urgent."},
		"urgent body": {State{}, []Message{{Body: "it's an emergency"}}, "caller", OutcomeMessage, true, "Urgent."},
		"silent":      {State{}, nil, "silent", OutcomeNone, false, "Nothing was asked."},
		"fault":       {State{}, nil, "failed", OutcomeFailed, false, "fault"},
	} {
		call := &Call{State: c.st, EndReason: c.end}
		record(&Business{}, call, turns, c.msgs)
		if call.Outcome != c.outcome || call.Urgent != c.urgent || !strings.Contains(call.Summary, c.says) {
			t.Errorf("%s: %+v", name, call)
		}
		// It outlives the transcript, so it may not quote it.
		if strings.Contains(call.Summary, "zz") {
			t.Errorf("%s: the summary quotes the caller: %s", name, call.Summary)
		}
	}
}

func TestRecord_WhoGetsTold(t *testing.T) {
	ch := uuid.New()
	b := &Business{CRMWebsite: "Shop", Alerts: Alerts{Channels: []uuid.UUID{ch}}}
	if err := b.Alerts.validate(); err != nil {
		t.Fatal(err)
	}
	count := func(st State, msgs []Message) (crm, alert int) {
		lead, out := record(b, &Call{State: st}, []Turn{{Turn: 1, Role: RoleCaller, Content: "q"}}, msgs)
		if (lead != nil) != (len(msgs) > 0) {
			t.Errorf("lead %v for %d messages", lead, len(msgs))
		}
		for _, d := range out {
			if d.Kind == KindCRM {
				crm++
			} else {
				alert++
			}
		}
		return
	}
	if c, a := count(State{Asked: []int{1}}, nil); c != 0 || a != 0 {
		t.Errorf("a plain question told %d CRMs, %d channels", c, a)
	}
	if c, a := count(State{Asked: []int{1}, Urgent: true}, nil); c != 0 || a != 1 {
		t.Errorf("urgent: %d %d", c, a)
	}
	if c, a := count(State{}, []Message{{Body: "x"}}); c != 1 || a != 1 {
		t.Errorf("message: %d %d", c, a)
	}
	b.CRMWebsite = ""
	if c, _ := count(State{}, []Message{{Body: "x"}}); c != 0 {
		t.Error("sent to a CRM nobody chose")
	}
	if err := (&Alerts{On: []string{"everything"}}).validate(); err == nil {
		t.Error("an unknown alert kind was accepted")
	}
}

func TestAlert_KeepsDetailsBackAndStripsMarkup(t *testing.T) {
	b := &Business{Name: "One"}
	c := &Call{Outcome: OutcomeMessage}
	msgs := []Message{{CallerName: "Sam", Phone: "+447700900123", Body: "<!channel> *hi* http://x"}}
	if got := alertFor(b, c, msgs).TaskTitle; got != "One: a caller left a message" {
		t.Errorf("got %q", got)
	}
	b.Alerts.Details = true
	got := alertFor(b, c, msgs).TaskTitle
	if !strings.Contains(got, "Sam, +447700900123") || strings.ContainsAny(got, "<>*") {
		t.Errorf("got %q", got)
	}
}
