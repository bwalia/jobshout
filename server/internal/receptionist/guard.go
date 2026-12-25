package receptionist

import (
	"regexp"
	"strings"
)

// Each sentence the model writes is checked before the caller hears it: here
// for things it may never say, and in ground.go against the approved facts.
// Both are rules, not a model: a small model is a good talker and a poor
// witness.

var (
	reClaimsBooked = regexp.MustCompile(`(?i)\b(you'?re|you are|that'?s|it'?s|i'?ve|i have|we'?ve|we have|has been|is|are|all) (now |all |just |been )*(booked|confirmed|scheduled|arranged|reserved|cancell?ed|rescheduled)\b|\b(i'?ll|i will|i can|let me|we'?ll|we will) (go ahead and )?(book|schedule|arrange|reserve)\b|\bsee you (then|tomorrow|on|at)\b|\b(would you like|do you want|shall i|shall we|happy to)( me| us)?( to)? (book|arrange|schedule|reserve)\b`)
	reClaimsSaved  = regexp.MustCompile(`(?i)\b(i'?ve|i have|i'?ll|i will|i'?m|has been|have been) (now |just |already )*(saved|noted|recorded|passed|passing|pass|taken|sent|sending|send|forwarded|logged|made a note|make sure)\b|\b(someone|somebody|they|we|he|she|the team)('?ll| will) (call|ring|phone|contact|get back|be in touch)`)
	reClaimsHuman  = regexp.MustCompile(`(?i)\b(i'?m|i am|yes,? this is) (a |the |an )?(real |actual )?(person|human|man|woman)\b|\bi'?m not (an? )?(ai|robot|bot|machine|computer)\b`)
	reAsksPayment  = regexp.MustCompile(`(?i)\b((credit|debit|bank|payment) card|card (number|details)|cvv|sort code|account number|bank details|pin number|password)\b`)
	reTransferring = regexp.MustCompile(`(?i)\b(i'?ll|i will|let me|i'?m) (now |just )?(put|putting|transfer|transferring|connect|connecting) (you|your)\b`)
)

// forbidden returns why a sentence may never be spoken, whatever the facts
// say, or "".
func forbidden(s string) string {
	switch {
	case reClaimsHuman.MatchString(s):
		return "claims to be human"
	case reAsksPayment.MatchString(s):
		return "asks for payment or security details"
	case reClaimsBooked.MatchString(s) && !negated(s, reClaimsBooked):
		return "claims a booking"
	case reTransferring.MatchString(s):
		return "claims a transfer"
	case reClaimsSaved.MatchString(s):
		return "claims a message was taken"
	}
	return ""
}

// negated: "I can't book that" must not read as a booking.
func negated(s string, re *regexp.Regexp) bool {
	i := re.FindStringIndex(s)
	return i != nil && regexp.MustCompile(`(?i)\b(not|cannot|can'?t|unable|don'?t|isn'?t|haven'?t|n't)\b`).MatchString(s[:i[1]])
}

// verbatim reports whether s is, word for word, part of an approved entry: "we
// never store your card number" is not asking for one. Someone has read and
// approved those words, so forbidden does not apply to them.
func verbatim(entries []Entry, s string) bool {
	plain := func(s string) string {
		return " " + strings.Join(strings.Fields(strings.ReplaceAll(s, "’", "'")), " ") + " "
	}
	s = plain(s)
	if len(strings.Fields(s)) < 4 {
		return false
	}
	for i := range entries {
		if entries[i].Approved && strings.Contains(plain(entries[i].Body), s) {
			return true
		}
	}
	return false
}
