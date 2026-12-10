package blog

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/jobshout/server/internal/integration/adapters/opsapi"
	"github.com/jobshout/server/internal/model"
)

// What each kind of interactive block is, what it may ask and what the
// pipeline adds to it. The model designs a block's questions and sums; who
// gets the answers, what is collected about the reader, consent, spam
// protection, retention and the reply email are fixed here and by the
// writer's settings.

// When a block asks for the reader's contact details.
const (
	contactNever    = iota
	contactOptional // when the design says "collect": "email me my numbers"
	contactAlways   // the block exists to collect them
)

// blockKind is the pipeline's rules for one kind of block (settings.kind).
type blockKind struct {
	contact int
	// records: it keeps responses with no contact details (a vote, a survey's
	// answers), so it has a Send button whatever it collects.
	records bool
	// tests is how many worked examples it must pass on the server.
	tests int
	// heading and purpose open its contact section: what the details are for.
	heading, purpose string
	// subject and reply are its reply email's subject (before the title) and
	// opening line.
	subject, reply string
	// about is the one line the design prompt says about it.
	about string
}

// blockKindOrder is the catalogue in the order the prompt lists it.
var blockKindOrder = []string{
	"calculator", "quiz", "poll", "survey", "chart", "lead", "booking", "newsletter", "download",
	"recommendation", "other",
}

var blockKinds = map[string]blockKind{
	"calculator": {contact: contactOptional, tests: 3,
		heading: "Email me my numbers", purpose: "We'll use your email to send you your numbers.",
		subject: "Your numbers", reply: "Thank you for using %s. Here is what it showed:",
		about: "the reader's numbers in, results out (calculations, result sentences, bars)"},
	"quiz": {contact: contactOptional, tests: 3,
		heading: "Email me my result", purpose: "We'll use your email to send you your result.",
		subject: "Your result", reply: "Thank you for taking %s. Here is your result:",
		about: "choice questions, a calculation that scores the answers (the reader's score), and a result " +
			"sentence for each score band (logic on the score)"},
	"poll": {contact: contactOptional, records: true,
		heading: "Email me the results", purpose: "Leave your email only if you'd like the results; we'll use it for that.",
		subject: "Thanks for voting", reply: "Thank you for voting in %s.",
		about: "one choice question (2 to 10 options) readers vote on"},
	"survey": {contact: contactOptional, records: true,
		heading: "Would you like a reply?", purpose: "Leave your email only if you'd like a reply; we'll use it for that.",
		subject: "Thanks for your answers", reply: "Thank you for answering %s.",
		about: "ratings and choices about the subject, and at most one free-text question"},
	"chart": {contact: contactNever,
		about: "a bars field comparing 2 to 6 figures from the findings, each a hidden calculation " +
			"labelled with its source and date"},
	"lead": {contact: contactAlways,
		heading: "Your details", purpose: "We'll use these details to reply to your enquiry.",
		subject: "We have your enquiry", reply: "Thank you for getting in touch through %s. We have your details and will reply soon.",
		about: "questions about what the reader needs (choices, a short message); the pipeline adds the " +
			"contact details"},
	"booking": {contact: contactAlways,
		heading: "Your details", purpose: "We'll use these details to confirm your booking.",
		subject: "We have your booking request", reply: "Thank you for your request through %s. We'll be in touch soon to confirm a time.",
		about: "the reader's preferred date and time, and choices of session"},
	"newsletter": {contact: contactAlways,
		heading: "Sign up", purpose: "We'll use your email to send you our newsletter.",
		subject: "You're signed up", reply: "Thank you for signing up through %s.",
		about: "one short paragraph on what readers get; the pipeline adds the email box"},
	"download": {contact: contactAlways,
		heading: "Your details", purpose: "We'll email you the download link.",
		subject: "Your download", reply: "Thank you for your interest in %s.",
		about: "not yours to build: decline it, saying the form must be made in the website's form builder " +
			"and chosen under \"Use an existing form\""},
	"recommendation": {contact: contactOptional,
		heading: "Email me my recommendation", purpose: "We'll use your email to send you your recommendation.",
		subject: "Your recommendation", reply: "Thank you for using %s. Here is what it showed:",
		about: "choice questions that lead to advice (result sentences shown by logic)"},
	"other": {contact: contactOptional,
		heading: "Your details", purpose: "We'll use these details to reply to you.",
		subject: "Thank you", reply: "Thank you for using %s. We have your details and will reply soon.",
		about: "anything else the client asked for, built from the field types below"},
}

// blockKindOf is a design's kind as the catalogue spells it; anything else is
// "other".
func blockKindOf(kind string) string {
	k := strings.ToLower(strings.TrimSpace(kind))
	if _, ok := blockKinds[k]; ok {
		return k
	}
	return "other"
}

// requestKinds reads a client's request ("Callback form with name, email and
// phone") as a kind, by its first word that names one. It only labels a
// request that was not built; a built block has the kind its design gave.
var requestKinds = []struct{ word, kind string }{
	{"calculat", "calculator"}, {"quiz", "quiz"}, {"poll", "poll"}, {"vote", "poll"}, {"survey", "survey"},
	{"feedback", "survey"}, {"chart", "chart"}, {"graph", "chart"}, {"download", "download"},
	{"newsletter", "newsletter"}, {"sign-up", "newsletter"}, {"signup", "newsletter"}, {"booking", "booking"},
	{"book a", "booking"}, {"recommend", "recommendation"}, {"lead", "lead"}, {"callback", "lead"},
	{"call back", "lead"}, {"enquir", "lead"}, {"contact", "lead"},
}

func requestKind(request string) string {
	r := strings.ToLower(request)
	best, kind := len(r)+1, "other"
	for _, rk := range requestKinds {
		if i := strings.Index(r, rk.word); i >= 0 && i < best {
			best, kind = i, rk.kind
		}
	}
	return kind
}

// noEmailPattern is a client's request saying the block asks for no email
// ("No email.", "without an email address", "don't ask for contact details"):
// the block then never offers "email me", whatever its design says.
var noEmailPattern = regexp.MustCompile(
	`(?i)\b(no|without( an?)?|(don[’']?t|do not) (ask for|collect)( an?)?)\s+(e-?mails?|contact details?)\b`)

// The contact section's keys: the model may not use them.
const (
	keyName        = "your_name"
	keyEmail       = "your_email"
	keyPhone       = "your_phone"
	keyAddress     = "your_address"
	keyContactTime = "contact_time"
	keyConsent     = "marketing_consent"
	keyDisclaimer  = "disclaimer"
)

var reservedKeys = map[string]bool{
	keyName: true, keyEmail: true, keyPhone: true, keyAddress: true, keyContactTime: true, keyConsent: true,
	keyDisclaimer: true, "contact_heading": true, "contact_purpose": true,
}

// contactTypes are questions only the pipeline's contact section asks;
// barredTypes are never in a block in a post (uploads, hidden link values,
// signatures, and pictures: one comes from the media library, and no one is
// there to choose it).
var (
	contactTypes = map[string]bool{"name": true, "email": true, "phone": true, "address": true, "consent": true}
	barredTypes  = map[string]bool{"file_upload": true, "hidden": true, "agreement": true, "image": true}
)

// quizKeys are what an OpsAPI that scores quizzes works out once the answers
// are sent: only what's shown after sending (when: after_submit) may read them.
var quizKeys = map[string]bool{"quiz_score": true, "quiz_max": true}

// kindRules is a kind's rules on this website. An OpsAPI that scores quizzes
// itself (1.0.563) marks the right answers on the server, so a quiz is sent to
// see its score; one with charts draws a chart field.
func kindRules(kind string, caps *opsapi.FormCapabilities) blockKind {
	k := blockKinds[kind]
	switch {
	case kind == "quiz" && caps.Has("quiz_scoring"):
		k.records = true
		k.about = "3 to 8 choice questions answerable from the article, each right answer marked " +
			"\"correct\": true. The server scores them when the reader sends; a result with " +
			"\"when\": \"after_submit\" shows {{quiz_score}} out of {{quiz_max}}"
	case kind == "chart" && caps.Has("chart"):
		k.about = "a chart field of figures from the findings, every point copied exactly, with its source " +
			"(title, https url, checked_on); or a sweep showing how a calculation above moves as one number changes"
	}
	return k
}

// fieldTypes561 are the field types of OpsAPI 1.0.561, the release before
// capabilities: what an older website has (lib/forms/fields.lua TYPES).
var fieldTypes561 = []string{
	"address", "bars", "boolean", "calculation", "consent", "date", "email", "file_upload", "heading", "hidden",
	"long_text", "multi_select", "name", "number", "page_break", "paragraph", "phone", "radio", "rating", "result",
	"share", "short_text", "single_select", "table", "time", "url",
}

// displayTypes hold no answer, so nothing can read them.
var displayTypes = map[string]bool{
	"result": true, "bars": true, "share": true, "heading": true, "page_break": true, "paragraph": true,
	"chart": true, "poll_results": true, "image": true, "link": true,
}

// readableTypes are what a formula, a result's {{key}} or bars may read
// (OpsAPI Fields.READABLE); numericTypes what bars and maths need.
var (
	readableTypes = map[string]bool{
		"number": true, "rating": true, "radio": true, "single_select": true, "boolean": true, "calculation": true,
		"nps": true,
	}
	numericTypes = map[string]bool{"number": true, "rating": true, "calculation": true, "nps": true}
	choiceTypes  = map[string]bool{"radio": true, "single_select": true, "multi_select": true, "boolean": true}
)

// siteFieldTypes are the field types the website has.
func siteFieldTypes(caps *opsapi.FormCapabilities) map[string]bool {
	list := fieldTypes561
	if caps != nil && len(caps.FieldTypes) > 0 {
		list = caps.FieldTypes
	}
	out := make(map[string]bool, len(list))
	for _, t := range list {
		out[t] = true
	}
	return out
}

// forbiddenAsks is what a block may never ask: special-category data, dates
// of birth, ID or National Insurance numbers, and bank or card details. It is
// matched in a question's key, label, help, placeholder and options.
var forbiddenAsks = []struct {
	pattern *regexp.Regexp
	what    string
}{
	{regexp.MustCompile(`date[ _]of[ _]birth|\bdob\b|birth[ _]?date|birthday`), "a date of birth"},
	{regexp.MustCompile(`national[ _]insurance|\bni[ _](number|no)\b|passport[ _](number|no)|` +
		`driving[ _]licen[cs]e[ _](number|no)|\bid[ _](number|card)\b|identity[ _](number|card)`),
		"an ID or National Insurance number"},
	{regexp.MustCompile(`sort[ _]code|account[ _]number|card[ _]number|bank[ _]details|\biban\b|\bcvv\b`),
		"bank or card details"},
	{regexp.MustCompile(`health[ _]condition|medical[ _](condition|history)|disabilit|illness|diagnos|pregnan|` +
		`mental[ _]health`), "health"},
	{regexp.MustCompile(`religio|ethnic|\brace\b|sexual|gender[ _]identity|political|trade[ _]union|genetic|` +
		`biometric|criminal|conviction`), "special-category data (religion, ethnicity, sexuality, politics, " +
		"union membership, genetics, biometrics or criminal records)"},
}

func forbiddenAsk(f map[string]any) string {
	var b strings.Builder
	for _, k := range []string{"key", "label", "help", "placeholder"} {
		b.WriteString(str(f[k]) + " ")
	}
	if opts, ok := f["options"].([]any); ok {
		for _, o := range opts {
			if m, ok := o.(map[string]any); ok {
				b.WriteString(str(m["label"]) + " " + str(m["value"]) + " ")
			} else {
				b.WriteString(fmt.Sprint(o) + " ")
			}
		}
	}
	text := strings.ToLower(b.String())
	for _, f := range forbiddenAsks {
		if f.pattern.MatchString(text) {
			return f.what
		}
	}
	return ""
}

// str is a JSON value as text: a string as it is, else "".
func str(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

// designFields is a design's field list (create_form's fields, or a schema's).
func designFields(form map[string]any) []any {
	if fields, ok := form["fields"].([]any); ok {
		return fields
	}
	if schema, ok := form["schema"].(map[string]any); ok {
		fields, _ := schema["fields"].([]any)
		return fields
	}
	return nil
}

var (
	fieldKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	templateRef     = regexp.MustCompile(`\{\{\s*(?:was\.)?([A-Za-z_][A-Za-z0-9_]*)\s*\}\}`)
	yearPattern     = regexp.MustCompile(`\b(19|20)\d\d\b`)
	plainNumber     = regexp.MustCompile(`^\s*-?\d+(\.\d+)?\s*$`)
)

// formulaWords are the formula language's words that are not keys.
var formulaWords = map[string]bool{"and": true, "or": true, "not": true, "true": true, "false": true}

// formulaRefs are the keys a formula reads: its words that are not functions
// (a word before "("), the language's own words, text in quotes or numbers.
func formulaRefs(formula string) []string {
	var refs []string
	isDigit := func(c byte) bool { return c >= '0' && c <= '9' }
	isWord := func(c byte) bool { return c == '_' || isDigit(c) || (c|0x20 >= 'a' && c|0x20 <= 'z') }
	for i := 0; i < len(formula); {
		c := formula[i]
		switch {
		case c == '"' || c == '\'':
			end := strings.IndexByte(formula[i+1:], c)
			if end < 0 {
				return refs
			}
			i += end + 2
		case isDigit(c) || c == '.':
			for i < len(formula) && (isDigit(formula[i]) || formula[i] == '.') {
				i++
			}
			if i+1 < len(formula) && formula[i]|0x20 == 'e' &&
				(isDigit(formula[i+1]) || (formula[i+1] == '-' || formula[i+1] == '+') && i+2 < len(formula) && isDigit(formula[i+2])) {
				i += 2
				for i < len(formula) && isDigit(formula[i]) {
					i++
				}
			}
		case isWord(c):
			j := i
			for j < len(formula) && isWord(formula[j]) {
				j++
			}
			word := formula[i:j]
			k := j
			for k < len(formula) && formula[k] == ' ' {
				k++
			}
			if (k >= len(formula) || formula[k] != '(') && !formulaWords[strings.ToLower(word)] {
				refs = append(refs, word)
			}
			i = j
		default:
			i++
		}
	}
	return refs
}

// fieldRef is a key a field reads; numeric when it must be a number, poll
// when it must be a poll question.
type fieldRef struct {
	key           string
	numeric, poll bool
}

// fieldRefs are the keys a field reads, as OpsAPI checks them: a
// calculation's formula, a result's {{key}}s, bars' items and the poll a
// poll_results draws.
func fieldRefs(f map[string]any) []fieldRef {
	var refs []fieldRef
	switch str(f["type"]) {
	case "calculation":
		for _, k := range formulaRefs(str(f["formula"])) {
			refs = append(refs, fieldRef{key: k})
		}
	case "result":
		for _, m := range templateRef.FindAllStringSubmatch(str(f["text"]), -1) {
			refs = append(refs, fieldRef{key: m[1]})
		}
	case "bars":
		items, _ := f["items"].([]any)
		for _, it := range items {
			if m, ok := it.(map[string]any); ok {
				refs = append(refs, fieldRef{key: str(m["key"]), numeric: true})
			}
		}
	case "poll_results":
		refs = append(refs, fieldRef{key: str(f["field"]), poll: true})
	case "chart":
		if p := str(f["poll"]); p != "" {
			refs = append(refs, fieldRef{key: p, poll: true})
		}
		if sweep, ok := f["sweep"].(map[string]any); ok {
			refs = append(refs, fieldRef{key: str(sweep["input"]), numeric: true})
		}
		series, _ := f["series"].([]any)
		for _, s := range series {
			if m, ok := s.(map[string]any); ok && str(m["key"]) != "" {
				refs = append(refs, fieldRef{key: str(m["key"]), numeric: true})
			}
		}
	}
	return refs
}

// logicRefs are the questions a field's logic rules read.
func logicRefs(f map[string]any) []string {
	logic, _ := f["logic"].(map[string]any)
	rules, _ := logic["rules"].([]any)
	var out []string
	for _, r := range rules {
		if m, ok := r.(map[string]any); ok {
			out = append(out, str(m["field"]))
		}
	}
	return out
}

// layoutTypes may go without a key: nothing reads them.
var layoutTypes = map[string]bool{"heading": true, "paragraph": true, "page_break": true}

// unitConstants are plain numbers a formula may hold without a source: units
// of time and scale, not facts.
var unitConstants = map[string]bool{
	"0": true, "1": true, "7": true, "12": true, "24": true, "52": true, "60": true, "100": true, "365": true,
	"1000": true,
}

// precheckBlock is everything wrong with a design that can be seen without
// OpsAPI, all at once. OpsAPI stops at a form's first problem, so a repair
// round told one problem at a time runs out of rounds (the first calculator
// on live was dropped that way). It mirrors OpsAPI's own checks where they
// decide whether a form saves (lib/forms/fields.lua), the kind's rules, and
// what a block may never ask.
func precheckBlock(d blockDesign, kind string, caps *opsapi.FormCapabilities) []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	form := d.form()
	if str(form["title"]) == "" {
		add("give the form a title")
	}
	fields := designFields(form)
	if len(fields) == 0 && blockKinds[kind].contact != contactAlways {
		add("give the form its fields")
	}
	types := siteFieldTypes(caps)
	scored := caps.Has("quiz_scoring")
	above := map[string]string{} // key → type, of the fields above that hold a value
	polls := map[string]bool{}   // keys of poll questions (public_results) above
	seen := map[string]bool{}
	results := map[string]bool{}
	count := map[string]int{}
	for i, raw := range fields {
		f, ok := raw.(map[string]any)
		if !ok {
			add("field %d must be an object", i+1)
			continue
		}
		typ, key := str(f["type"]), str(f["key"])
		name := fmt.Sprintf("field %d", i+1)
		if label := str(f["label"]); label != "" {
			name = fmt.Sprintf("field '%s'", label)
		}
		switch {
		case typ == "":
			add("%s needs a type", name)
			continue
		case contactTypes[typ] || f["maps_to"] == "marketing_consent":
			add("%s: remove this %s question; the pipeline adds the reader's contact details and consent", name, typ)
			continue
		case barredTypes[typ]:
			add("%s: remove this %s question; a block in a post may not use it", name, typ)
			continue
		case !types[typ]:
			add("%s: this website has no %q fields", name, typ)
			continue
		}
		count[typ]++
		switch {
		case key == "" && layoutTypes[typ]:
		case !fieldKeyPattern.MatchString(key) || len(key) > 40:
			add("%s needs a key in lower_snake_case, at most 40 characters", name)
		case reservedKeys[key]:
			add("%s: the key '%s' is the contact section's; choose another", name, key)
		case seen[key]:
			add("%s: the key '%s' is used twice", name, key)
		}
		seen[key] = true
		if !displayTypes[typ] && typ != "calculation" {
			if what := forbiddenAsk(f); what != "" {
				add("%s asks for %s, which a block may never ask for", name, what)
			}
		}
		afterSubmit := scored && str(f["when"]) == "after_submit"
		for _, ref := range fieldRefs(f) {
			src, ok := above[ref.key]
			if !ok && afterSubmit && quizKeys[ref.key] {
				src, ok = "calculation", true
			}
			switch {
			case !ok:
				add("%s: '%s' must be the key of a question or calculation above it", name, ref.key)
			case ref.poll && !polls[ref.key]:
				add("%s: '%s' must be a poll question (public_results) above it", name, ref.key)
			case ref.poll:
			case ref.numeric && !numericTypes[src]:
				add("%s: '%s' can't be used here (use a number or calculation)", name, ref.key)
			case !readableTypes[src]:
				add("%s: '%s' can't be used here (use a number, choice, yes/no or calculation)", name, ref.key)
			}
		}
		for _, ref := range logicRefs(f) {
			if _, ok := above[ref]; !ok && !(afterSubmit && quizKeys[ref]) {
				add("%s: its logic reads '%s', which must be a question above it", name, ref)
			}
		}
		if from := str(f["default_from"]); from != "" && above[from] != "calculation" {
			add("%s: default_from must be the key of a calculation above it", name)
		}
		switch typ {
		case "number":
			v, _ := f["validation"].(map[string]any)
			if str(f["display"]) == "slider" && (v["min"] == nil || v["max"] == nil) {
				add("%s: a slider needs validation.min and validation.max", name)
			}
		case "calculation":
			formula := str(f["formula"])
			switch {
			case formula == "":
				add("%s needs its formula", name)
			case plainNumber.MatchString(formula) && !unitConstants[strings.TrimSpace(formula)] &&
				!yearPattern.MatchString(str(f["label"])):
				add("%s: label the constant with its source and the date you checked it, "+
					"e.g. \"Bank Rate (Bank of England, 9 Dec 2026)\"", name)
			}
		case "result":
			results[key] = true
			if str(f["text"]) == "" {
				add("%s needs its text", name)
			}
		case "radio", "single_select", "multi_select":
			if opts, _ := f["options"].([]any); len(opts) < 2 {
				add("%s needs at least 2 options", name)
			}
		case "bars":
			if items, _ := f["items"].([]any); len(items) < 2 || len(items) > 6 {
				add("%s needs 2 to 6 items", name)
			}
		}
		if f["public_results"] == true {
			polls[key] = true
		}
		if !displayTypes[typ] && key != "" {
			above[key] = typ
		}
	}
	problems = append(problems, kindProblems(kind, fields, count, polls, caps)...)
	if need := blockKinds[kind].tests; len(d.Tests) < need {
		add("give at least %d worked examples (there are %d)", need, len(d.Tests))
	}
	for i, t := range d.Tests {
		name := firstNonBlank(t.Name, fmt.Sprintf("example %d", i+1))
		if len(t.Expect) == 0 && len(t.ExpectText) == 0 {
			add("%s: it expects nothing; give the values it should produce", name)
		}
		for _, k := range sortedKeys(t.Answers) {
			if _, ok := above[k]; !ok {
				add("%s answers '%s', which is not a question of the form", name, k)
			}
		}
		for _, k := range sortedKeys(t.Expect) {
			if _, ok := above[k]; !ok && !(scored && quizKeys[k]) {
				add("%s expects '%s', which is not a question or calculation of the form", name, k)
			}
		}
		for _, k := range sortedKeys(t.ExpectText) {
			if !results[k] {
				add("%s expects words from '%s', which is not a result of the form", name, k)
			}
		}
	}
	return problems
}

// kindProblems are the rules of the block's kind.
func kindProblems(kind string, fields []any, count map[string]int, polls map[string]bool,
	caps *opsapi.FormCapabilities) []string {
	var problems []string
	choices := count["radio"] + count["single_select"] + count["multi_select"] + count["boolean"]
	switch kind {
	case "calculator":
		if count["calculation"] == 0 {
			problems = append(problems, "a calculator needs at least one calculation")
		}
		if !showsResult(fields) {
			problems = append(problems, "show the reader a result: a calculation that is not hidden, a result sentence or bars")
		}
	case "quiz":
		if choices < 2 {
			problems = append(problems, "a quiz needs at least 2 questions with choices")
		}
		switch {
		case caps.Has("quiz_scoring"): // scored on the server: the answers never reach the page
			if !anyField(fields, marksAnswers) {
				problems = append(problems, "mark each right answer with \"correct\": true (or give options a \"score\")")
			}
			if !anyField(fields, func(f map[string]any) bool {
				return str(f["type"]) == "result" && str(f["when"]) == "after_submit"
			}) {
				problems = append(problems, "show the score with a result whose \"when\" is \"after_submit\"")
			}
		default:
			if count["calculation"] == 0 {
				problems = append(problems, "score the answers with a calculation")
			}
			if count["result"] == 0 {
				problems = append(problems, "give a result sentence for each score band")
			}
		}
	case "poll":
		if count["radio"]+count["single_select"]+count["multi_select"] == 0 {
			problems = append(problems, "a poll needs one question with 2 to 10 options")
		}
		for _, raw := range fields {
			f, _ := raw.(map[string]any)
			if opts, _ := f["options"].([]any); choiceTypes[str(f["type"])] && len(opts) > 10 {
				problems = append(problems, "keep a poll's question to at most 10 options")
			}
		}
		if caps.Has("public_results") && len(polls) == 0 {
			problems = append(problems, "give the poll's question \"public_results\": true so readers see the totals")
		}
	case "survey":
		questions := 0
		for t, n := range count {
			if !displayTypes[t] && t != "calculation" {
				questions += n
			}
		}
		if questions == 0 {
			problems = append(problems, "a survey needs at least one question")
		}
	case "chart":
		switch {
		case count["bars"]+count["chart"] > 0:
		case caps.Has("chart"):
			problems = append(problems, "a chart needs a chart field: figures from the findings with their "+
				"source, or a sweep of a calculation above")
		default:
			problems = append(problems, "a chart needs a bars field comparing 2 to 6 figures from the findings")
		}
	case "recommendation":
		if choices == 0 || !resultWithLogic(fields) {
			problems = append(problems, "a recommendation needs a question with choices and result sentences shown by logic")
		}
	}
	return problems
}

func showsResult(fields []any) bool {
	for _, raw := range fields {
		f, _ := raw.(map[string]any)
		switch str(f["type"]) {
		case "result", "bars":
			return true
		case "calculation":
			if str(f["display"]) != "hidden" {
				return true
			}
		}
	}
	return false
}

func anyField(fields []any, ok func(map[string]any) bool) bool {
	for _, raw := range fields {
		if f, _ := raw.(map[string]any); f != nil && ok(f) {
			return true
		}
	}
	return false
}

// marksAnswers reports whether a question marks a right answer (correct, or
// points by score) for the server to score.
func marksAnswers(f map[string]any) bool {
	opts, _ := f["options"].([]any)
	for _, o := range opts {
		if m, ok := o.(map[string]any); ok && (m["correct"] == true || m["score"] != nil) {
			return true
		}
	}
	return false
}

func resultWithLogic(fields []any) bool {
	for _, raw := range fields {
		f, _ := raw.(map[string]any)
		if str(f["type"]) == "result" && len(logicRefs(f)) > 0 {
			return true
		}
	}
	return false
}

// designSettings are the settings a block may take from the model. Everything
// else in settings is the pipeline's, or not sent.
var designSettings = []string{"language", "remember"}

// blockBody is the design cut down to what a block in a post may set, with
// what the pipeline adds. The model wrote it from web pages, so nothing that
// sends readers' answers anywhere comes from it: no targets, notification
// emails, redirects, webhooks or alerts. No closing date or response cap
// either (the post would show a closed form), and never published: a person
// publishes it with its post. Its personal questions were refused by the
// pre-check: the contact section, its purpose and privacy line, the marketing
// consent, spam protection, retention and the reply email are added here from
// the writer's settings.
//
// Settings merge on update, so a repair clears what the first design set.
func blockBody(d blockDesign, kind string, ws model.BlockSettings, caps *opsapi.FormCapabilities, update bool) map[string]any {
	form := d.form()
	body := map[string]any{}
	for _, k := range []string{"title", "description"} {
		if v, ok := form[k]; ok {
			body[k] = v
		}
	}
	fields := append([]any{}, designFields(form)...)
	visible := visibleCalculations(fields)
	if ws.Disclaimer != "" {
		fields = append(fields, map[string]any{"type": "paragraph", "key": keyDisclaimer, "text": ws.Disclaimer})
	}
	contact := d.collects(kind)
	if contact {
		fields = append(fields, contactFields(kind, ws, caps)...)
	}
	body["fields"] = fields

	submit := contact || kindRules(kind, caps).records
	settings := map[string]any{"submit": submit}
	in, _ := form["settings"].(map[string]any)
	for _, k := range designSettings {
		if v, ok := in[k]; ok {
			settings[k] = v
		} else if update {
			settings[k] = nil
		}
	}
	// The look is the design's (the skill says when to use the editorial
	// one); colours, fonts and logos are not. An older OpsAPI ignores it.
	theme := map[string]any{}
	if t, ok := in["theme"].(map[string]any); ok {
		for _, k := range []string{"look", "eyebrow", "submit_label"} {
			if v := str(t[k]); v != "" {
				theme[k] = v
			}
		}
	}
	if len(theme) > 0 {
		settings["theme"] = theme
	} else if update {
		settings["theme"] = nil
	}
	added := map[string]any{"captcha": nil, "retention_days": nil, "auto_reply": nil}
	if caps.Has("once") { // one vote per device; never sent to an older OpsAPI
		added["once"] = nil
		if kind == "poll" || kind == "survey" {
			added["once"] = "device"
		}
	}
	if submit {
		// Turnstile on every block that sends, so bots can't fill it in,
		// failing closed: a website without its keys refuses the form
		// (errNoSpamCheck).
		added["captcha"] = true
		added["retention_days"] = retention(ws)
	}
	if contact {
		added["auto_reply"] = autoReply(kind, str(form["title"]), visible, ws, caps)
	}
	for k, v := range added {
		if v != nil || update {
			settings[k] = v
		}
	}
	// An older OpsAPI is never sent a kind (capabilities say whether it
	// takes one).
	if caps.Has("kind") {
		settings["kind"] = kind
	}
	body["settings"] = settings
	return body
}

func retention(ws model.BlockSettings) int {
	if ws.RetentionDays < 1 || ws.RetentionDays > 3650 {
		return model.DefaultRetentionDays
	}
	return ws.RetentionDays
}

// leadFields are the contact details a lead or booking block asks for: the
// writer's choice, else name and email, and always a way to reply.
func leadFields(ws model.BlockSettings) []string {
	known := map[string]bool{model.LeadFieldName: true, model.LeadFieldEmail: true, model.LeadFieldPhone: true,
		model.LeadFieldAddress: true, model.LeadFieldContactTime: true}
	var out []string
	seen := map[string]bool{}
	for _, f := range ws.LeadFields {
		f = strings.ToLower(strings.TrimSpace(f))
		if known[f] && !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	if len(out) == 0 {
		return []string{model.LeadFieldName, model.LeadFieldEmail}
	}
	if !seen[model.LeadFieldEmail] && !seen[model.LeadFieldPhone] {
		out = append(out, model.LeadFieldEmail)
	}
	return out
}

// contactFields is the contact section a collecting block ends with: a
// heading, one line on what the details are for with the privacy notice, the
// details its kind needs, and a separate marketing consent that is never
// ticked in advance.
func contactFields(kind string, ws model.BlockSettings, caps *opsapi.FormCapabilities) []any {
	k := kindRules(kind, caps)
	want := []string{model.LeadFieldEmail}
	switch kind {
	case "lead", "booking":
		want = leadFields(ws)
	case "download":
		want = []string{model.LeadFieldName, model.LeadFieldEmail}
	}
	hasEmail := false
	for _, f := range want {
		hasEmail = hasEmail || f == model.LeadFieldEmail
	}
	// A vote or a survey answer counts without an email.
	emailRequired := !k.records
	purpose := k.purpose
	if ws.PrivacyURL != "" {
		purpose += " How we look after your details: " + ws.PrivacyURL
	}
	fields := []any{
		map[string]any{"type": "heading", "key": "contact_heading", "label": k.heading},
		map[string]any{"type": "paragraph", "key": "contact_purpose", "text": purpose},
	}
	for _, f := range want {
		switch f {
		case model.LeadFieldName:
			fields = append(fields, map[string]any{"type": "name", "key": keyName, "label": "Your name", "required": true})
		case model.LeadFieldEmail:
			label := "Your email"
			if !emailRequired {
				label = "Your email (optional)"
			}
			fields = append(fields, map[string]any{"type": "email", "key": keyEmail, "label": label, "required": emailRequired})
		case model.LeadFieldPhone:
			fields = append(fields, map[string]any{"type": "phone", "key": keyPhone, "label": "Your phone number",
				"maps_to": "phone", "required": !hasEmail})
		case model.LeadFieldAddress:
			fields = append(fields, map[string]any{"type": "address", "key": keyAddress, "label": "Your address",
				"maps_to": "address"})
		case model.LeadFieldContactTime:
			fields = append(fields, map[string]any{"type": "radio", "key": keyContactTime,
				"label": "Best time to contact you", "display": "buttons", "options": []any{
					map[string]any{"value": "morning", "label": "Morning"},
					map[string]any{"value": "afternoon", "label": "Afternoon"},
					map[string]any{"value": "evening", "label": "Evening"},
					map[string]any{"value": "any", "label": "Any time"},
				}})
		}
	}
	consent := ws.ConsentText
	if consent == "" {
		consent = model.DefaultConsentText
	}
	if ws.PrivacyURL != "" {
		consent += " Our privacy notice: " + ws.PrivacyURL
	}
	return append(fields, map[string]any{"type": "consent", "key": keyConsent, "label": "Keep in touch",
		"text": consent, "maps_to": "marketing_consent"})
}

// visibleCalculation is a calculation the reader sees, for the reply email.
type visibleCalculation struct{ key, label string }

func visibleCalculations(fields []any) []visibleCalculation {
	var out []visibleCalculation
	for _, raw := range fields {
		f, _ := raw.(map[string]any)
		if str(f["type"]) == "calculation" && str(f["display"]) != "hidden" && fieldKeyPattern.MatchString(str(f["key"])) {
			out = append(out, visibleCalculation{key: str(f["key"]), label: firstNonBlank(str(f["label"]), str(f["key"]))})
		}
	}
	return out
}

// autoReply is the email a reader who leaves their address gets, by kind:
// their numbers or result (OpsAPI fills each {{key}} on the server), or a
// thank-you. Never the model's words.
func autoReply(kind, title string, visible []visibleCalculation, ws model.BlockSettings,
	caps *opsapi.FormCapabilities) map[string]any {
	k := blockKinds[kind]
	title = truncateRunes(firstNonBlank(title, "our form"), 120)
	lines := []string{fmt.Sprintf(k.reply, title)}
	if kind == "quiz" && caps.Has("quiz_scoring") {
		lines = append(lines, "Your score: {{quiz_score}} out of {{quiz_max}}")
	}
	if kind == "calculator" || kind == "quiz" || kind == "recommendation" {
		for _, c := range visible {
			lines = append(lines, fmt.Sprintf("%s: {{%s}}", c.label, c.key))
		}
	}
	if ws.Disclaimer != "" {
		lines = append(lines, "", ws.Disclaimer)
	}
	return map[string]any{
		"enabled": true,
		"subject": truncateRunes(k.subject+": "+title, 200),
		"body":    truncateRunes(strings.Join(lines, "\n"), 5000),
	}
}

// blockUnavailable is why the pipeline will not build a block, whatever its
// design: "" when it may.
func blockUnavailable(kind string, collects bool, ws model.BlockSettings) string {
	switch {
	case kind == "download":
		return "a download needs its file chosen in the website's form builder: make the form there, " +
			"then choose it under \"Use an existing form\""
	case collects && strings.TrimSpace(ws.PrivacyURL) == "":
		return "a block that collects contact details needs the website's privacy page: " +
			"add it in the writer's settings, under Interactive blocks"
	}
	return ""
}

// siteTypesForPrompt lists the website's field types a design may use.
func siteTypesForPrompt(caps *opsapi.FormCapabilities) string {
	var out []string
	for t := range siteFieldTypes(caps) {
		if !contactTypes[t] && !barredTypes[t] {
			out = append(out, t)
		}
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}
