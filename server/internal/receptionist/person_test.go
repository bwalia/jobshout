package receptionist

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

type fakePhone map[uuid.UUID]bool

func (p fakePhone) Free(_, u uuid.UUID) bool                                   { return p[u] }
func (p fakePhone) CanUse(context.Context, uuid.UUID, uuid.UUID) (bool, error) { return true, nil }

func (p fakePhone) GuestTicket(_, _, to uuid.UUID, name string) string {
	return name + " to " + to.String()
}

func TestReachable(t *testing.T) {
	free, away := uuid.New(), uuid.New()
	number, owner, other := Transfer{Label: "Office", Number: "200"}, Transfer{Label: "Asha", UserID: &free}, Transfer{Label: "Ben", UserID: &away}
	for name, tc := range map[string]struct {
		channel string
		caller  uuid.UUID
		noPhone bool
		all     []Transfer
		want    string
	}{
		"browser, someone is there":     {channel: "web-1", all: []Transfer{number, other, owner}, want: "Asha"},
		"browser, nobody is there":      {channel: "web-1", all: []Transfer{number, other}},
		"browser, only they are there":  {channel: "web-1", caller: free, all: []Transfer{owner}},
		"browser, only numbers":         {channel: "web-1", all: []Transfer{number}, want: "Office"},
		"phone line never rings a page": {channel: "1766.1", all: []Transfer{owner, number}, want: "Office"},
		"phone line, only people":       {channel: "1766.1", all: []Transfer{owner}},
		"the phone is off":              {channel: "web-1", noPhone: true, all: []Transfer{owner, number}, want: "Office"},
	} {
		t.Run(name, func(t *testing.T) {
			s := &Service{phone: fakePhone{free: true}}
			if tc.noPhone {
				s.phone = nil
			}
			s.webCallers.Store(tc.channel, tc.caller)
			got := ""
			for _, x := range s.reachable(&Call{ChannelID: tc.channel}, tc.all) {
				got += x.Label
			}
			if got != tc.want {
				t.Errorf("got %q; want %q", got, tc.want)
			}
		})
	}
	if owner.target() != "user:"+free.String() || number.target() != "200" {
		t.Error("wrong target")
	}
}
