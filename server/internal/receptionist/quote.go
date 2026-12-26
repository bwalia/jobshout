package receptionist

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
)

// Quotes are worked out here, never by the model: it asks nothing, adds
// nothing up and does not see a price until it has been given.

// Quote item kinds.
const (
	ItemCount    = "count"    // so much for each one
	ItemExtra    = "extra"    // so much if they want it
	ItemDiscount = "discount" // so many per cent off if it applies
)

const (
	stepQuote     = "quote"
	stepQuotePick = "quote_pick"

	maxQuotes     = 20
	maxQuoteItems = 12
	maxPence      = 100_000_000
	defaultMost   = 20
	noAnswerYet   = -1
)

// Quote is a price the receptionist can work out by asking a few questions.
// Like an entry it is used only while approved, and a change saved without
// approving it makes it a draft again.
type Quote struct {
	ID        uuid.UUID   `json:"id"`
	Title     string      `json:"title"` // Move-out clean
	BasePence int         `json:"base_pence"`
	PlusVAT   bool        `json:"plus_vat"`
	Items     []QuoteItem `json:"items"`

	Approved   bool       `json:"approved"`
	ApprovedBy *uuid.UUID `json:"approved_by,omitempty"`
	ApprovedAt *time.Time `json:"approved_at,omitempty"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// QuoteItem is one question, and what the answer adds or takes off.
type QuoteItem struct {
	Kind  string `json:"kind"`
	Label string `json:"label"` // bedroom, oven, weekly visits
	Ask   string `json:"ask"`   // How many bedrooms?
	// Pence is for each one (count) or for having it (extra).
	Pence int `json:"pence,omitempty"`
	// Included is how many the starting price covers. Count only.
	Included int `json:"included,omitempty"`
	// Most is the largest number quoted for; above it a person has to. Count only.
	Most int `json:"most,omitempty"`
	// Percent off the whole. Discount only.
	Percent int `json:"percent,omitempty"`
}

func (q *Quote) validate() error {
	q.Title = strings.Trim(strings.Join(strings.Fields(q.Title), " "), " .?!")
	if q.Title == "" || len(q.Title) > 80 {
		return invalid("say what the quote is for, in up to 80 characters")
	}
	if len(newGround(&Business{}, nil).needs(q.Title, false)) == 0 {
		return invalid("name the quote more exactly, like \"Move-out clean\"; callers have to be able to ask for it")
	}
	if q.BasePence < 0 || q.BasePence > maxPence {
		return invalid("the starting price is not valid")
	}
	if len(q.Items) == 0 {
		return invalid("add at least one question; a price that never changes belongs on a service")
	}
	if len(q.Items) > maxQuoteItems {
		return invalid(fmt.Sprintf("a quote can ask up to %d questions", maxQuoteItems))
	}
	off, seen := 0, map[string]bool{}
	for i := range q.Items {
		it := &q.Items[i]
		it.Label = strings.Trim(strings.Join(strings.Fields(it.Label), " "), " .?!")
		it.Ask = strings.Join(strings.Fields(it.Ask), " ")
		if it.Label == "" || len(it.Label) > 40 || len(it.Ask) > 160 {
			return invalid("every question needs a name of up to 40 characters, and up to 160 for its words")
		}
		if seen[strings.ToLower(it.Label)] {
			return invalid(it.Label + " is there twice")
		}
		seen[strings.ToLower(it.Label)] = true
		// What another kind uses is dropped, so it cannot come back later.
		switch it.Kind {
		case ItemCount:
			it.Percent = 0
			if it.Most == 0 {
				it.Most = defaultMost
			}
			if it.Most < 1 || it.Most > 1000 || it.Included < 0 || it.Included > it.Most {
				return invalid(it.Label + ": the most must be 1 to 1000, and no fewer than are included")
			}
			if it.Ask == "" {
				it.Ask = "How many " + plural(it.Label) + "?"
			}
		case ItemExtra:
			it.Percent, it.Included, it.Most = 0, 0, 0
			if it.Ask == "" {
				it.Ask = "Would you like the " + it.Label + " included?"
			}
		case ItemDiscount:
			it.Pence, it.Included, it.Most = 0, 0, 0
			if it.Percent < 1 || it.Percent > 100 {
				return invalid(it.Label + ": the discount must be 1 to 100 per cent")
			}
			if it.Ask == "" {
				return invalid(it.Label + ": write the question that decides the discount")
			}
			off += it.Percent
		default:
			return invalid("a question must be a count, an extra or a discount")
		}
		if it.Pence < 0 || it.Pence > maxPence {
			return invalid(it.Label + ": that price is not valid")
		}
		if !strings.HasSuffix(it.Ask, "?") {
			it.Ask = strings.TrimRight(it.Ask, ".! ") + "?"
		}
	}
	if off > 100 {
		return invalid("the discounts come to more than 100 per cent")
	}
	return nil
}

// total is the price in pence for one answer to each item: a number for a
// count, 1 or 0 for the others. Discounts are added together and come off
// the whole, to the nearest penny.
func (q *Quote) total(answers []int) int {
	sum, off := q.BasePence, 0
	for i, it := range q.Items {
		switch n := answers[i]; it.Kind {
		case ItemCount:
			sum += max(0, n-it.Included) * it.Pence
		case ItemExtra:
			sum += n * it.Pence
		case ItemDiscount:
			off += n * it.Percent
		}
	}
	return (sum*(100-off) + 50) / 100
}

// describe is what was priced: "Move-out clean with 1 bedroom and oven".
func (q *Quote) describe(answers []int) string {
	var with, less []string
	for i, it := range q.Items {
		n := answers[i]
		switch {
		case n == 0:
		case it.Kind == ItemCount && n == 1:
			with = append(with, "1 "+it.Label)
		case it.Kind == ItemCount:
			with = append(with, strconv.Itoa(n)+" "+plural(it.Label))
		case it.Kind == ItemExtra:
			with = append(with, it.Label)
		default:
			less = append(less, fmt.Sprintf("%d percent off for %s", it.Percent, it.Label))
		}
	}
	s := q.Title
	if parts := append(with, less...); len(parts) > 0 {
		s += " with " + list(parts, "and")
	}
	return s
}

func (q *Quote) price(answers []int) string {
	p := money(q.total(answers))
	if q.PlusVAT {
		p += " plus VAT"
	}
	return p
}

// line is the quote as the setup page shows it.
func (q *Quote) line() string {
	parts := []string{"starts at " + money(q.BasePence)}
	for _, it := range q.Items {
		switch it.Kind {
		case ItemCount:
			s := money(it.Pence) + " for each " + it.Label
			if it.Included > 0 {
				s += fmt.Sprintf(" after the first %d", it.Included)
			}
			parts = append(parts, s)
		case ItemExtra:
			parts = append(parts, money(it.Pence)+" for "+it.Label)
		case ItemDiscount:
			parts = append(parts, fmt.Sprintf("%d%% off for %s", it.Percent, it.Label))
		}
	}
	s := "Quote for " + q.Title + ": " + strings.Join(parts, ", ")
	if q.PlusVAT {
		s += ", plus VAT"
	}
	return s + "."
}

func money(pence int) string {
	s := fmt.Sprintf("£%d", pence/100)
	if r := pence % 100; r != 0 {
		s += fmt.Sprintf(".%02d", r)
	}
	return s
}

func list(parts []string, link string) string {
	if len(parts) < 2 {
		return strings.Join(parts, "")
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " " + link + " " + parts[len(parts)-1]
}

func plural(s string) string {
	l := strings.ToLower(s)
	switch {
	case len(l) > 1 && strings.HasSuffix(l, "y") && !strings.ContainsRune("aeiou", rune(l[len(l)-2])):
		return s[:len(s)-1] + "ies"
	case strings.HasSuffix(l, "s"), strings.HasSuffix(l, "x"), strings.HasSuffix(l, "ch"), strings.HasSuffix(l, "sh"):
		return s + "es"
	}
	return s + "s"
}

// ─── On the call ────────────────────────────────────────────────────────────

// Quoting is a quote being worked out. It is replaced, never changed, because
// the state before a turn may be gone back to.
type Quoting struct {
	ID uuid.UUID `json:"id"`
	// Answers has one for each item, noAnswerYet until it is given.
	Answers []int `json:"answers"`
}

var (
	reWantsQuote = regexp.MustCompile(`(?i)\b(get|give me|like|want|need|have|after|send me|do me|looking for)( \w+){0,3} (quote|quotation|estimate)\b|^\W*(a |an )?(quote|quotation|estimate)\b`)
	// Said when asking for a quote, without saying what for.
	reQuoteWord = regexp.MustCompile(`(?i)\b(quotations?|estimates?|(i|we)['’]d|looking|send)\b`)
	reNot       = regexp.MustCompile(`(?i)\b(no|not|without|don'?t|do not|except|excluding|apart from|instead)\b`)
	reNone      = regexp.MustCompile(`(?i)\b(none|zero|nought)\b`)
	reRingOff   = regexp.MustCompile(`(?i)\b(good ?bye|bye|hang up|(end|finish) (the |this )?call)\b`)
)

func (x *exchange) quote(id uuid.UUID) *Quote {
	for i := range x.quotes {
		if q := &x.quotes[i]; q.ID == id && q.Approved {
			return q
		}
	}
	return nil
}

// quoteAsked finds the quotes a caller is asking for: one when they named it,
// several when it could be any of those.
func (x *exchange) quoteAsked(text string) []*Quote {
	wants := reWantsQuote.MatchString(text)
	if !wants && !reAsksPrice.MatchString(text) {
		return nil
	}
	g := newGround(x.biz, nil)
	said, named, all := map[string]bool{}, []*Quote{}, []*Quote{}
	for _, w := range words(text) {
		said[w] = true
	}
	most := 0
	for i := range x.quotes {
		q := &x.quotes[i]
		if !q.Approved {
			continue
		}
		all = append(all, q)
		head := newGround(&Business{}, nil).needs(q.Title, false) // even words in our own name
		if len(head) < max(most, 1) || slices.ContainsFunc(head, func(w string) bool { return !said[w] }) {
			continue
		}
		if len(head) > most {
			most, named = len(head), nil // "deep oven clean" over "oven clean"
		}
		named = append(named, q)
	}
	if len(named) > 0 {
		return named
	}
	// "I'd like a quote": for what? But a quote for a thing we have no
	// calculator for is not ours to answer.
	if wants && len(g.needs(reQuoteWord.ReplaceAllString(text, " "), false)) == 0 {
		return all
	}
	return nil
}

// startQuote begins on what the caller asked a price for, or reports false.
func (x *exchange) startQuote(text string) (bool, error) {
	if x.call.State.Step != "" {
		return false, nil // in the middle of a message
	}
	switch found := x.quoteAsked(text); len(found) {
	case 0:
		return false, nil
	case 1:
		if found[0].asks(text) {
			return true, x.beginQuote(found[0], text)
		}
		fallthrough
	default:
		x.call.State.Step, x.call.State.Tries = stepQuotePick, 0
		return true, x.say(whichQuote(found))
	}
}

// asks reports whether text names the quote.
func (q *Quote) asks(text string) bool {
	said := words(text)
	for _, w := range newGround(&Business{}, nil).needs(q.Title, false) {
		if slices.Contains(said, w) {
			return true
		}
	}
	return false
}

func whichQuote(qs []*Quote) string {
	if len(qs) == 1 {
		return "I can work out a price for " + qs[0].Title + ". Is that what you need?"
	}
	var names []string
	for _, q := range qs {
		names = append(names, q.Title)
	}
	return "I can work out a price for " + list(names, "or") + ". Which would you like?"
}

func (x *exchange) beginQuote(q *Quote, text string) error {
	answers := slices.Repeat([]int{noAnswerYet}, len(q.Items))
	q.hear(answers, text)
	x.call.State.Step = stepQuote
	return x.nextQuestion(q, answers, "")
}

// nextQuestion asks for the first thing not yet known, or gives the price.
func (x *exchange) nextQuestion(q *Quote, answers []int, before string) error {
	st := &x.call.State
	st.Tries, st.Quote = 0, &Quoting{ID: q.ID, Answers: answers}
	for i, a := range answers {
		if it := q.Items[i]; it.Kind == ItemCount && a > it.Most {
			x.dropQuote()
			x.noAnswer()
			st.Offered = true
			return x.say(fmt.Sprintf("For more than %d %s the team needs to give you a price. %s", it.Most, plural(it.Label), sayOffer))
		}
	}
	if i := slices.Index(answers, noAnswerYet); i >= 0 {
		return x.say(before + q.Items[i].Ask)
	}
	x.dropQuote()
	what, price := q.describe(answers), q.price(answers)
	st.Quoted = append(slices.Clone(st.Quoted), what+": "+price)
	st.Offered = true
	for _, s := range []string{what + " comes to " + price + ".", sayEstimate, sayOffer} {
		if err := x.say(s); err != nil {
			return err
		}
	}
	return nil
}

func (x *exchange) dropQuote() {
	x.call.State.Step, x.call.State.Tries, x.call.State.Quote = "", 0, nil
}

// quoting takes the caller's answer to a quote's question.
func (x *exchange) quoting(ctx context.Context, text string) error {
	st := &x.call.State
	// Anything that matters more than a price ends the quote.
	switch {
	case reUrgent.MatchString(text) || danger(x.biz, x.entries, text) != "":
		x.dropQuote()
		return x.question(ctx, text)
	case reCancel.MatchString(text):
		x.dropQuote()
		st.Closing = true
		return x.say("No problem. Is there anything else I can help with?")
	case reRingOff.MatchString(text):
		x.dropQuote()
		return x.bye()
	case rePerson.MatchString(text):
		x.dropQuote()
		return x.person(text)
	case reMessage.MatchString(text):
		x.dropQuote()
		return x.start(sayAskName)
	}
	if st.Step == stepQuotePick {
		return x.pickQuote(ctx, text)
	}
	var q *Quote
	if st.Quote != nil {
		q = x.quote(st.Quote.ID)
	}
	if q == nil || len(st.Quote.Answers) != len(q.Items) {
		x.dropQuote() // changed or withdrawn while they were on the line
		return x.unknown()
	}
	answers := slices.Clone(st.Quote.Answers)
	at := slices.Index(answers, noAnswerYet)
	if at < 0 {
		x.dropQuote()
		return x.unknown()
	}
	other := q.hear(answers, text)
	if answers[at] == noAnswerYet {
		// "One bathroom" is not an answer to "how many bedrooms?".
		answers[at] = q.Items[at].answer(text, !other)
	}
	if answers[at] != noAnswerYet || other {
		return x.nextQuestion(q, answers, "")
	}
	ask := q.Items[at].Ask
	if reAreYouAI.MatchString(text) {
		return x.say("I'm an AI assistant for " + x.biz.Name + ", not a person. " + ask)
	}
	if reQuestion.MatchString(text) {
		if err := x.question(ctx, text); err != nil || len(x.said) == 0 {
			return err
		}
		st.Offered = false // the next "yes" is to our question
		return x.say(ask)
	}
	if st.Tries++; st.Tries < 3 {
		return x.say("Sorry, I didn't get that. " + ask)
	}
	x.dropQuote()
	x.noAnswer()
	st.Offered = true
	return x.say("I'm sorry, I can't work that price out. " + sayOffer)
}

func (x *exchange) pickQuote(ctx context.Context, text string) error {
	st := &x.call.State
	var all, named []*Quote
	for i := range x.quotes {
		if q := &x.quotes[i]; q.Approved {
			all = append(all, q)
			if q.asks(text) {
				named = append(named, q)
			}
		}
	}
	// Words that fit several ("the clean") may still name one of them whole.
	if len(named) > 1 {
		if whole := x.quoteAsked("price " + text); len(whole) == 1 {
			named = whole
		}
	}
	switch {
	case len(named) == 1:
		return x.beginQuote(named[0], text)
	case len(all) == 1 && isYes(text):
		return x.beginQuote(all[0], text)
	case len(all) == 0:
		x.dropQuote()
		return x.unknown()
	case len(named) == 0 && isNo(text):
		x.dropQuote()
		x.noAnswer()
		st.Offered = true
		return x.say("I can't work out a price for anything else. " + sayOffer)
	case len(named) == 0 && reQuestion.MatchString(text):
		x.dropQuote()
		return x.question(ctx, text)
	}
	if st.Tries++; st.Tries < 2 {
		if len(named) == 0 {
			named = all
		}
		return x.say(whichQuote(named))
	}
	x.dropQuote()
	return x.unknown()
}

// hear notes what the caller has said about any item, asked or not: "a two
// bed flat with the oven done". It reports whether there was anything.
func (q *Quote) hear(answers []int, text string) bool {
	heard := false
	said := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	title := words(q.Title)
	for i := range q.Items {
		it := &q.Items[i]
		if answers[i] != noAnswerYet {
			continue
		}
		if it.Kind == ItemCount {
			if n := it.counted(q, said); n >= 0 {
				answers[i], heard = n, true
			}
			continue
		}
		// With a "not" in it, which thing is not wanted is guesswork: ask.
		if reNot.MatchString(text) || strings.Contains(text, "?") && !reAsksPrice.MatchString(text) {
			continue
		}
		label, have := words(it.Label), words(text)
		if len(label) > 0 && !slices.ContainsFunc(label, func(w string) bool { return !slices.Contains(have, w) || slices.Contains(title, w) }) {
			answers[i], heard = 1, true
		}
	}
	return heard
}

// counted is the number said with this item's name ("two bedrooms", "2 double
// bedrooms", "two bed"), or noAnswerYet.
func (it *QuoteItem) counted(q *Quote, said []string) int {
	for i, w := range said {
		if !it.names(w) {
			continue
		}
		for back := 1; back <= 2 && i-back >= 0; back++ {
			prev := said[i-back]
			if n := numbersIn(prev); len(n) == 1 {
				if v, err := strconv.Atoi(n[0]); err == nil {
					// "twenty one bedrooms"
					if i-back > 0 && tenWords[said[i-back-1]] > 0 && v < 10 && unitWords[prev] == v {
						v += tenWords[said[i-back-1]]
					}
					return v
				}
			}
			if slices.ContainsFunc(q.Items, func(o QuoteItem) bool { return o.Kind == ItemCount && o.names(prev) }) {
				break // the number before that one is for that one
			}
		}
	}
	return noAnswerYet
}

// names reports whether w is this item: its last word, or people's short form
// of it ("bed", "bath").
func (it *QuoteItem) names(w string) bool {
	f := strings.Fields(strings.ToLower(it.Label))
	last := f[len(f)-1]
	return stem(w) == stem(last) || len(w) >= 3 && len(last) >= len(w)+3 && strings.HasPrefix(last, w)
}

// answer reads a direct reply to this item's question. A bare number counts
// only when it was not said of something else.
func (it *QuoteItem) answer(text string, bare bool) int {
	if it.Kind != ItemCount {
		switch {
		case isNo(text) || reNone.MatchString(text):
			return 0
		case isYes(text):
			return 1
		}
		return noAnswerYet
	}
	if !bare {
		return noAnswerYet
	}
	nums := numbersIn(text)
	if f := strings.Fields(text); len(nums) == 0 && len(f) == 1 { // "To." is "two"
		if d := digitWords[strings.ToLower(strings.Trim(f[0], ".,!?"))]; d != "" {
			nums = []string{d}
		}
	}
	switch {
	case len(nums) == 1:
		if n, err := strconv.Atoi(nums[0]); err == nil && n >= 0 {
			return n
		}
	case len(nums) == 0 && (isNo(text) || reNone.MatchString(text)):
		return 0
	}
	return noAnswerYet // none, or "one or two"
}
