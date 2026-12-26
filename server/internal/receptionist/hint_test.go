package receptionist

import (
	"strings"
	"testing"
)

func TestHint(t *testing.T) {
	b := &Business{Name: "Workstation Shop"}
	draft := approved(KindFAQ, "Do you sell drones?", "We sell drones from Skydio.")
	draft.Approved = false
	got := hint(b, []Entry{approved(KindFAQ, "Which laptops do you have?", "We list laptops from Dell and Lenovo."), approved(KindFact, "Parking", "It is free."), draft}, nil)
	if got != "Workstation Shop. Which laptops do you have? Parking. Dell, Lenovo." {
		t.Errorf("%q", got)
	}
	var many []Entry
	for range 60 {
		many = append(many, approved(KindFAQ, "Is this a question of some length?", "Yes, from Acme."))
	}
	if h := hint(b, many, nil); len(h) > maxHint || !strings.HasSuffix(h, "Acme.") {
		t.Errorf("%d characters: %q", len(h), h)
	}
}
