package receptionist

import (
	"regexp"
	"strings"
	"unicode"
)

// Grounding: a sentence may be spoken only if the approved items say what it
// says. It compares words, not meaning, and errs towards "I don't have that
// information": a caller who leaves a message is fine, one who is told a
// guess is not.

var (
	reCallOut  = regexp.MustCompile(`\bcall(ed|ing|s)?[- ]?outs?\b`)
	reCheckUp  = regexp.MustCompile(`\bcheck[- ]?ups?\b`)
	reClause   = regexp.MustCompile(`(?i)\s*(;|—|–| - |[,.!]? but |[,.!]? however,? |[,.!]? although |[,.!]? and (?:we|i|you|they|it|there|yes|no)\b)`)
	reRefusal  = regexp.MustCompile(`(?i)\b((don'?t|do not|haven'?t|have not) (actually |currently |really )?(have|got|know|see)( any| that| this| the| those| details| information| anything)*\b|not (sure|certain|able to (say|confirm))|can(no|')t (say|confirm|tell|book|answer|change|ignore)|unable to|not allowed|(take|leave) (a |you a )?message|pass (that|it|this) on)`)
	reLeadYes  = regexp.MustCompile(`(?i)^\W*(yes|no|yeah|nope|sure|of course|certainly|absolutely|correct|unfortunately|i'?m afraid|sorry)\b[\s,.!]*((unfortunately|i'?m afraid|sorry|not)\b[\s,.!]*)*`)
	reHoliday  = regexp.MustCompile(`(?i)\b(christmas( day| eve)?|xmas|boxing day|new year'?s?( day| eve)?|easter( monday| sunday)?|good friday|(bank|public|national) holidays?|holidays?)\b`)
	reAnytime  = regexp.MustCompile(`(?i)\b(24[ /-]*(hours?|7)|twenty[- ]four[- ](hours?|seven)|round the clock|out[- ]of[- ]hours|after[- ]hours|overnight|all night|any ?time|whenever)\b`)
	reSameDay  = regexp.MustCompile(`(?i)\b(same[- ]day|next[- ]day)\b`)
	reAtOnce   = regexp.MustCompile(`(?i)\b(straight ?away|right away|immediately|at once|within (the|an|\w+) (hours?|minutes?))\b`)
	reOurs     = regexp.MustCompile(`(?i)\b(we|we'll|we're|our|us|i|i'll|someone|somebody|engineers?|team)\b`)
	reUrgent   = regexp.MustCompile(`(?i)\b(emergenc(y|ies)|urgent(ly)?)\b`)
	reDayWord  = regexp.MustCompile(`(?i)\b(weekends?|weekdays?|(mon|tues|wednes|thurs|fri|satur|sun)days?|today|tomorrow|tonight|now|evenings?|nights?|mornings?|afternoons?)\b`)
	reOrdinal  = regexp.MustCompile(`(?i)\b(\d{1,2})(st|nd|rd|th)\b`)
	reAfter    = regexp.MustCompile(`(?i)\bemergency (\w+)`)
	reNotPrice = regexp.MustCompile(`(?i)\bprice is not known\b`)
)

func set(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[stem(w)] = true
	}
	return m
}

// plain words carry no claim of their own.
var plain = set(`a an the this that these those it its he she they them their our ours we us you your yours i me my mine
 is are was were be been being am do does did done have has had having can could will would shall should may might must
 not no yes yeah nope never none only just also too very quite really actually currently still even already
 and or but if so as than then because while when where what which who whom whose why how
 of to in on at by for from with without about into over under up down out off through between during before after per within around near
 here there all any some each every both either neither many much more most few less other another same such own
 ok okay well please thanks thank sorry hello hi good great fine sure right certainly course absolutely unfortunately afraid welcome
 one lot bit kind sort type thing things something anything everything nothing way
 get gets getting got go goes going give gives given giving take takes taking make makes making let lets put
 say says said tell tells told ask asks asked know knows mean means like likes want wants need needs try find see look
 help helps offer offers offered provide provides provided do doing cover covers covered covering include includes included including
 accept accepts accepted use uses used using charge charges charged cost costs price prices priced pricing fee fees rate pay pays paid paying payment
 pound pounds pence vat plus extra total amount quote
 service services business company team staff people person customer customers client clients caller callers
 open opens opening close closes closed closing shut hour hours
 available currently usually normally always sometimes generally
 come comes coming visit visits visiting work works working job jobs
 call calls calling phone ring contact number message messages leave left pass
 fit fits fitted fitting install installs installed installing installation new
 area areas place places location located local based
 information info details detail answer answers question questions
 able unable happy possible
 assistant ai virtual receptionist name called
 am pm oclock quarter half past
 first second straight away immediately once
 don doesn didn won wouldn couldn can isn aren wasn weren haven hasn hadn ll re ve im id
 let's that's there's what's it's we're you're i'm we'll i'll don't doesn't can't cannot won't isn't aren't`)

// strict words are claims when a sentence is about when something can happen:
// "we can come out on Saturday" is not an opening hour.
var strict = set(`come visit available work job call fit install service services appointment team staff engineer someone`)

func stem(w string) string {
	w = strings.Trim(strings.ToLower(w), "'’")
	w = strings.TrimSuffix(strings.TrimSuffix(w, "'s"), "’s")
	if len(w) > 4 && strings.HasSuffix(w, "ies") {
		return w[:len(w)-3] + "y"
	}
	for _, suf := range []string{"ing", "ed", "es", "s", "e"} {
		if len(w)-len(suf) >= 3 && strings.HasSuffix(w, suf) && !strings.HasSuffix(w, "ss") {
			w = w[:len(w)-len(suf)]
			break
		}
	}
	if n := len(w); n > 3 && w[n-1] == w[n-2] && w[n-1] != 's' && w[n-1] != 'l' {
		w = w[:n-1]
	}
	return w
}

func words(s string) []string {
	s = strings.ToLower(strings.ReplaceAll(s, "’", "'"))
	s = reCallOut.ReplaceAllString(s, "callout")
	s = reCheckUp.ReplaceAllString(s, "checkup")
	var out []string
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && r != '\'' }) {
		if w = stem(w); len(w) > 1 {
			out = append(out, w)
		}
	}
	return out
}

func isNumberWord(w string) bool {
	for n := range unitWords {
		if stem(n) == w {
			return true
		}
	}
	for n := range tenWords {
		if stem(n) == w {
			return true
		}
	}
	return w == "hundr" || w == "thousand"
}

type known struct {
	words  map[string]bool
	nums   map[string]bool
	text   string
	urgent bool            // headed as being about emergencies
	after  map[string]bool // words that follow "emergency" in it
}

// ground holds what the approved items and the business's own name say.
type ground struct {
	items []known
	name  map[string]bool
}

func newGround(b *Business, its []item) *ground {
	g := &ground{name: map[string]bool{}}
	for _, w := range words(b.Name) {
		g.name[w] = true
	}
	for _, it := range its {
		k := known{words: map[string]bool{}, nums: map[string]bool{}, text: it.text, urgent: it.urgent, after: map[string]bool{}}
		for _, m := range reAfter.FindAllStringSubmatch(it.text, -1) {
			k.after[stem(m[1])] = true
		}
		for _, w := range words(it.text + " " + it.also) {
			k.words[w] = true
		}
		for _, n := range numbersIn(it.text) {
			k.nums[n] = true
		}
		g.items = append(g.items, k)
	}
	return g
}

// needs lists the words of s that must come from an approved item.
func (g *ground) needs(s string, timing bool) []string {
	var out []string
	for _, w := range words(s) {
		if g.name[w] || isNumberWord(w) || plain[w] && !(timing && strict[w]) {
			continue
		}
		out = append(out, w)
	}
	return out
}

func timed(s string) bool {
	return reDayWord.MatchString(s) || reHoliday.MatchString(s) || reAnytime.MatchString(s) || reSameDay.MatchString(s) ||
		reAtOnce.MatchString(s) || reUrgent.MatchString(s)
}

// saysWhen reports whether the item itself speaks of the kinds of time in s.
// Their words are too common to compare one by one ("out of hours").
func (k *known) saysWhen(s string) bool {
	for _, re := range []*regexp.Regexp{reAnytime, reSameDay} {
		if re.MatchString(s) && !re.MatchString(k.text) {
			return false
		}
	}
	// "Call them straight away" is advice; "we can come straight away" is a
	// promise.
	return !(reAtOnce.MatchString(s) && reOurs.MatchString(s)) || reAtOnce.MatchString(k.text)
}

// saysUrgent: a statement about emergencies needs an item headed as being
// about them, unless it is only naming something ("National Gas Emergency
// Service") the item also names.
func (k *known) saysUrgent(s string) bool {
	if k.urgent || !reUrgent.MatchString(s) {
		return true
	}
	named := reAfter.FindAllStringSubmatch(s, -1)
	for _, m := range named {
		if !k.after[stem(m[1])] {
			return false
		}
	}
	return len(named) == len(reUrgent.FindAllString(s, -1))
}

// supports reports whether the approved items cover clause s. question adds
// the caller's words when the clause leans on them ("Yes, we do").
func (g *ground) supports(s, question string) bool {
	all := s
	if question != "" {
		all += " . " + question
	}
	timing := timed(all)
	need := g.needs(all, timing)
	var nums []string
	money := strings.ContainsAny(s, "£$€%")
	for _, n := range numbersIn(s) {
		if money || !(n == "0" || n == "1" || n == "2") {
			nums = append(nums, n)
		}
	}
	if !timing && len(nums) == 0 {
		// A general statement may draw on several items.
		for _, w := range need {
			found := false
			for i := range g.items {
				found = found || g.items[i].words[w]
			}
			if !found {
				return false
			}
		}
		return true
	}
	// When and how much must come from one item.
	for i := range g.items {
		k := &g.items[i]
		ok := k.saysWhen(all) && k.saysUrgent(all)
		for _, w := range need {
			ok = ok && k.words[w]
		}
		for _, n := range nums {
			ok = ok && k.nums[n]
		}
		if money && reNotPrice.MatchString(k.text) {
			ok = false
		}
		if ok {
			return true
		}
	}
	return false
}

// reNoInfo is the model saying in its own words that it has no answer.
// Narrower than reRefusal: "we don't have parking" is an answer.
var reNoInfo = regexp.MustCompile(`(?i)\b((don'?t|do not|haven'?t|have not) (\w+ly )?(have|got) (((\w|')+ ){0,3}(information|info|details?|answers?)\b|(that|this)\W*($|but\b))` +
	`|(i|we) (\w+ly )?(don'?t|do not) (\w+ly )?know\b` +
	`|(i'?m|i am|we'?re|we are) (\w+ly )?not (\w+ly )?(sure|certain)\b` +
	`|(can'?t|cannot|can not|not able to|unable to) (\w+ly )?(say|confirm|answer)\b` +
	`|(have|there is|there's) no (information|details)\b` +
	`|(information|details?) (\w+ ){0,5}?(is not|isn'?t|are not|aren'?t) (known|available)\b)`)

// reNoPrice is the same about a price. The model also adds it unasked ("We
// service boilers, but the price is not known"), and then nothing was missed.
var (
	reNoPrice   = regexp.MustCompile(`(?i)\b((don'?t|do not|haven'?t|have not) (\w+ly )?(have|got) ((\w|')+ ){0,3}(price|pricing|cost)|(price|pricing|cost) (\w+ ){0,5}?(is not|isn'?t) (known|available))\b`)
	reBut       = regexp.MustCompile(`(?i)\b(but|though|although|however)\b`)
	reAsksPrice = regexp.MustCompile(`(?i)\b(how much|pric(e|es|ing)|costs?|charges?|fees?|rates?|quote)\b`)
)

// saysNoInfo reports whether s tells the caller we cannot answer question.
// later is true when it is not the first sentence of the reply.
func saysNoInfo(s, question string, later bool) bool {
	s = strings.ReplaceAll(s, "’", "'")
	if reNoInfo.MatchString(s) {
		return true
	}
	at := reNoPrice.FindStringIndex(s)
	// "And a radiator?" can ask for a price too, so only an aside is let off.
	return at != nil && (reAsksPrice.MatchString(question) || !later && !reBut.MatchString(s[:at[0]]))
}

// reLack is "we do not have a showroom": a statement about the business, not
// the model saying it has no answer.
var reLack = regexp.MustCompile(`(?i)\b(we|there) (\w+ly )?(don'?t|do not|haven'?t|have not|(is|are) (no|not)) (\w+ly )?(have|got)\b`)

// denies reports whether c says the business lacks something no item mentions.
func (g *ground) denies(c string) bool {
	c = strings.ReplaceAll(c, "’", "'")
	return reLack.MatchString(c) && !reNoInfo.MatchString(c) && !reNoPrice.MatchString(c) && !g.supports(c, "")
}

// check returns the part of the model's sentence that may be spoken: all of
// it, all but a leading "yes" or "no" the items do not support, or nothing.
func (g *ground) check(s, question string) string {
	if strings.HasSuffix(strings.TrimSpace(s), "?") && len(numbersIn(s)) == 0 {
		return s // asking, not telling
	}
	lead := reLeadYes.FindString(s)
	clauses := splitClauses(s)
	bare := false
	for i, c := range clauses {
		if reRefusal.MatchString(c) && !g.denies(c) {
			continue
		}
		q := ""
		if i == 0 && lead != "" || len(g.needs(c, timed(c))) == 0 && len(numbersIn(c)) == 0 {
			q = question
		} else if strings.ContainsAny(c, "£$€%") && len(g.needs(c, false)) == 0 {
			q = question // "It's £65": what is?
		}
		if g.supports(c, q) {
			continue
		}
		if i == 0 && lead != "" && strings.TrimSpace(c[min(len(lead), len(c)):]) != "" {
			bare = true
			continue
		}
		return ""
	}
	if !bare {
		return s
	}
	rest := strings.TrimSpace(s[len(lead):])
	if rest == "" || len(g.needs(rest, timed(rest))) == 0 {
		return "" // "No, we don't": nothing left to stand on
	}
	return g.check(strings.ToUpper(rest[:1])+rest[1:], question)
}

// faq is the approved answer to q, word for word, or "". It is for when the
// model has put a question we do have an answer to in words that did not pass.
func (g *ground) faq(entries []Entry, q string) string {
	need := g.needs(q, false)
	if len(need) == 0 || timed(q) || len(numbersIn(q)) > 0 {
		return ""
	}
	for i := range entries {
		e := &entries[i]
		if !e.Approved || e.Kind != KindFAQ {
			continue
		}
		title, all := map[string]bool{}, map[string]bool{}
		for _, w := range words(e.Title) {
			title[w], all[w] = true, true
		}
		for _, w := range words(e.Body) {
			all[w] = true
		}
		same, covered := false, true
		for _, w := range need {
			same, covered = same || title[w], covered && all[w]
		}
		if same && covered {
			return e.Body
		}
	}
	return ""
}

func splitClauses(s string) []string {
	var out []string
	at := 0
	for _, m := range reClause.FindAllStringIndex(s, -1) {
		if m[0] > at {
			out = append(out, s[at:m[0]])
			at = m[0]
		}
	}
	return append(out, s[at:])
}

// unanswerable reports a question about availability that no approved item
// covers. It is answered without asking the model, which tends to reason its
// way from opening hours to an answer about bank holidays.
func (g *ground) unanswerable(q string) bool {
	holiday, date := reHoliday.FindString(q), reOrdinal.FindStringSubmatch(q)
	if holiday == "" && date == nil && !reAnytime.MatchString(q) && !reSameDay.MatchString(q) {
		return false
	}
	for i := range g.items {
		k := &g.items[i]
		ok := k.saysWhen(q) && (date == nil || k.nums[date[1]])
		for _, w := range words(holiday) {
			ok = ok && k.words[w]
		}
		if ok {
			return false
		}
	}
	return true
}

// danger is an approved entry about an emergency the caller has just named,
// even if they did not call it one: every word of its heading ("Gas smell") is
// in what they said. It is spoken word for word.
func danger(b *Business, entries []Entry, q string) string {
	said := map[string]bool{}
	for _, w := range words(q) {
		said[w] = true
	}
	g := newGround(b, nil)
	for i := range entries {
		e := &entries[i]
		if !e.Approved || e.Kind != KindFact || !reUrgent.MatchString(e.Body) || reUrgent.MatchString(e.Title) {
			continue
		}
		head := g.needs(e.Title, false)
		all := len(head) > 0
		for _, w := range head {
			all = all && said[w]
		}
		if all {
			return e.Body
		}
	}
	return ""
}

// urgentAnswer is what the business has approved saying to a caller with an
// emergency, word for word, or "". The model is never asked about
// emergencies: a wrong yes or a wrong no both do harm.
func urgentAnswer(b *Business, entries []Entry, q string) string {
	if b.EmergencyInfo != "" {
		return b.EmergencyInfo
	}
	g := newGround(b, nil)
	about := g.needs(reDayWord.ReplaceAllString(reUrgent.ReplaceAllString(q, " "), " "), false)
	for i := range entries {
		e := &entries[i]
		if !e.Approved || strings.TrimSpace(e.Body) == "" {
			continue
		}
		has := map[string]bool{}
		for _, w := range words(e.line()) {
			has[w] = true
		}
		// Either it is headed as being about emergencies and covers the day
		// asked about, or it is an emergency the entry names, such as gas.
		covers := reUrgent.MatchString(e.Title)
		for _, d := range reDayWord.FindAllString(q, -1) {
			covers = covers && (strings.EqualFold(d, "now") || has[stem(d)])
		}
		if reUrgent.MatchString(e.Body) {
			for _, w := range about {
				covers = covers || has[w] && !reCallOut.MatchString(w) && w != "callout"
			}
		}
		if covers && e.Kind == KindService {
			return e.line()
		}
		if covers {
			return e.Body
		}
	}
	return ""
}
