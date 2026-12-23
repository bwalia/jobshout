package receptionist

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Entry kinds.
const (
	KindFact    = "fact"
	KindFAQ     = "faq"
	KindService = "service"
)

// Entry is one thing the receptionist may tell callers: a fact (topic and
// text), an FAQ (question and answer) or a service (name, details, price).
// Only approved entries are ever used. Saving a change without approving it
// puts the entry back to draft.
type Entry struct {
	ID    uuid.UUID `json:"id"`
	Kind  string    `json:"kind"`
	Title string    `json:"title"`
	Body  string    `json:"body"`

	// Services only. A service with no price is answered with "I don't have
	// the price". Offered false means "we do not do this".
	PricePence *int   `json:"price_pence,omitempty"`
	PriceKind  string `json:"price_kind,omitempty"` // fixed, from, per_hour
	PlusVAT    bool   `json:"plus_vat,omitempty"`
	Offered    bool   `json:"offered"`

	Approved   bool       `json:"approved"`
	ApprovedBy *uuid.UUID `json:"approved_by,omitempty"`
	ApprovedAt *time.Time `json:"approved_at,omitempty"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// Price kinds.
const (
	PriceFixed   = "fixed"
	PriceFrom    = "from"
	PricePerHour = "per_hour"
)

func (e *Entry) validate() error {
	e.Title = strings.Join(strings.Fields(e.Title), " ")
	e.Body = strings.Join(strings.Fields(e.Body), " ")
	if len(e.Title) > 160 {
		return invalid("keep the title under 160 characters")
	}
	if e.Kind != KindService && (e.PricePence != nil || e.PriceKind != "" || e.PlusVAT) {
		return invalid("only a service has a price")
	}
	switch e.Kind {
	case KindFact:
		if e.Body == "" {
			return invalid("write the fact the receptionist may tell callers")
		}
	case KindFAQ:
		if e.Title == "" || e.Body == "" {
			return invalid("an FAQ needs a question and an answer")
		}
	case KindService:
		if e.Title == "" {
			return invalid("give the service a name")
		}
		if e.PricePence == nil {
			if e.PriceKind != "" || e.PlusVAT {
				return invalid("give the price, or leave the price options out")
			}
			break
		}
		if !e.Offered {
			return invalid("a service you do not offer cannot have a price")
		}
		if *e.PricePence < 0 || *e.PricePence > 100_000_000 {
			return invalid("that price is not valid")
		}
		if e.PriceKind == "" {
			e.PriceKind = PriceFixed
		}
		if e.PriceKind != PriceFixed && e.PriceKind != PriceFrom && e.PriceKind != PricePerHour {
			return invalid("price_kind must be fixed, from or per_hour")
		}
	default:
		return invalid("kind must be fact, faq or service")
	}
	return nil
}

func (e *Entry) price() string {
	p := fmt.Sprintf("£%d", *e.PricePence/100)
	if r := *e.PricePence % 100; r != 0 {
		p += fmt.Sprintf(".%02d", r)
	}
	switch e.PriceKind {
	case PriceFrom:
		p = "from " + p
	case PricePerHour:
		p += " an hour"
	}
	if e.PlusVAT {
		p += " plus VAT"
	}
	return p
}

// line is the entry as the model reads it.
func (e *Entry) line() string {
	body := strings.TrimSpace(e.Body)
	if body != "" && !strings.ContainsAny(body[len(body)-1:], ".!?") {
		body += "."
	}
	switch e.Kind {
	case KindFAQ:
		q := strings.TrimRight(e.Title, "?. ") + "?"
		return q + " " + body
	case KindService:
		if !e.Offered {
			return strings.TrimSpace(e.Title + ": we do not offer this. " + body)
		}
		s := e.Title + ": we offer this. "
		if e.PricePence != nil {
			s += "The price is " + e.price() + ". "
		} else {
			s += "The price is not known. "
		}
		return strings.TrimSpace(s + body)
	}
	if e.Title != "" {
		return e.Title + ": " + body
	}
	return body
}

// Transfer is someone a caller can be put through to.
type Transfer struct {
	ID     uuid.UUID `json:"id"`
	Label  string    `json:"label"`
	Number string    `json:"number"`
	// Always: also outside opening hours.
	Always   bool `json:"always"`
	Position int  `json:"position"`
}

func (t *Transfer) validate() error {
	t.Label = strings.Join(strings.Fields(t.Label), " ")
	if t.Label == "" || len(t.Label) > 60 {
		return invalid("say who the number is for, in up to 60 characters")
	}
	n, err := NormaliseNumber(t.Number)
	if err != nil {
		return err
	}
	// Premium and personal numbers cost the business by the minute, and a
	// caller can ask to be put through again and again.
	if strings.HasPrefix(n, "+449") || strings.HasPrefix(n, "+4470") {
		return invalid("calls cannot be put through to premium-rate or personal numbers")
	}
	t.Number = n
	return nil
}

// SpecialDay replaces the weekly hours on one date.
type SpecialDay struct {
	Date   string `json:"date"` // 2026-12-25
	Label  string `json:"label"`
	Closed bool   `json:"closed"`
	Open   string `json:"open,omitempty"`
	Close  string `json:"close,omitempty"`
}

func (d *SpecialDay) validate() error {
	d.Label = clip(strings.Join(strings.Fields(d.Label), " "), 60)
	if _, err := time.Parse(time.DateOnly, d.Date); err != nil {
		return invalid("special days: date must be YYYY-MM-DD")
	}
	if d.Closed {
		if d.Open != "" || d.Close != "" {
			return invalid("special days: give opening times or closed, not both")
		}
		return nil
	}
	return Hours{{Day: 1, Open: d.Open, Close: d.Close}}.validate()
}

func (d *SpecialDay) hours() string {
	if d.Closed {
		return "closed"
	}
	return "open " + clock(d.Open) + " to " + clock(d.Close)
}

func (b *Business) special(date string) *SpecialDay {
	for i := range b.SpecialDays {
		if b.SpecialDays[i].Date == date {
			return &b.SpecialDays[i]
		}
	}
	return nil
}

// hoursKnown reports whether the business has given any weekly hours.
func (b *Business) hoursKnown() bool { return len(b.Hours) > 0 }

// openAt reports whether the business is open at t.
func (b *Business) openAt(t time.Time) bool {
	t = t.In(b.location())
	if d := b.special(t.Format(time.DateOnly)); d != nil {
		return !d.Closed && Hours{{Day: isoDay(t), Open: d.Open, Close: d.Close}}.OpenAt(t)
	}
	return b.Hours.OpenAt(t)
}

func (b *Business) dayHours(t time.Time) string {
	if d := b.special(t.Format(time.DateOnly)); d != nil {
		return d.hours()
	}
	return b.Hours.on(isoDay(t))
}

// item is one approved thing that may be said. Checks work item by item, so
// two unrelated items cannot be joined into a claim neither of them makes.
type item struct {
	text string
	// also are words the item answers for without containing them.
	also string
	// urgent: it is headed as being about emergencies.
	urgent bool
}

// hourWords: opening hours answer questions put in these words. "Emergency",
// "call-out" and "appointment" are deliberately not among them.
const hourWords = "open close closed shut hours time weekend weekday week today tomorrow tonight now currently morning afternoon evening night lunchtime late early day until till from"

// items lists everything approved about the business.
func items(b *Business, entries []Entry, now time.Time) []item {
	var out []item
	local := now.In(b.location())
	if b.hoursKnown() {
		lines := []string{"Opening hours: " + b.Hours.Describe()}
		for _, d := range b.Hours.EachDay() {
			lines = append(lines, d+".")
		}
		next := local.AddDate(0, 0, 1)
		lines = append(lines,
			fmt.Sprintf("Today, %s: %s.", local.Format("Monday 2 January"), b.dayHours(local)),
			fmt.Sprintf("Tomorrow, %s: %s.", next.Format("Monday 2 January"), b.dayHours(next)))
		out = append(out, item{text: strings.Join(lines, " "), also: hourWords})
	}
	today := local.Format(time.DateOnly)
	for i := range b.SpecialDays {
		d := &b.SpecialDays[i]
		day, err := time.Parse(time.DateOnly, d.Date)
		if err != nil || d.Date < today || day.After(local.AddDate(0, 3, 0)) {
			continue
		}
		name := day.Format("Monday 2 January")
		if d.Label != "" {
			name = d.Label + ", " + name
		}
		out = append(out, item{text: name + ": " + d.hours() + ".", also: hourWords})
	}
	if b.EmergencyInfo != "" {
		out = append(out, item{text: "Emergencies: " + b.EmergencyInfo, also: "urgent", urgent: true})
	}
	for i := range entries {
		if entries[i].Approved {
			out = append(out, item{text: entries[i].line(), urgent: reUrgent.MatchString(entries[i].Title)})
		}
	}
	return out
}

// Check is one line of the setup checklist.
type Check struct {
	Key  string `json:"key"`
	Done bool   `json:"done"`
	// Without says what callers hear while it is missing.
	Without string `json:"without,omitempty"`
}

// Setup is how ready a business is, and exactly what the receptionist knows.
type Setup struct {
	Checks []Check `json:"checks"`
	Drafts int     `json:"drafts"`
	// Knows is every approved statement, as given to the model.
	Knows    []string `json:"knows"`
	Greeting string   `json:"greeting"`
}

func setupOf(b *Business, entries []Entry, numbers []Number, transfers []Transfer, now time.Time) Setup {
	s := Setup{Knows: []string{}, Greeting: opening(b, len(transfers) > 0)}
	services, prices := 0, 0
	for i := range entries {
		e := &entries[i]
		if !e.Approved {
			s.Drafts++
			continue
		}
		if e.Kind == KindService {
			services++
			if e.PricePence != nil || !e.Offered {
				prices++
			}
		}
	}
	for _, it := range items(b, entries, now) {
		s.Knows = append(s.Knows, it.text)
	}
	holidays := false
	for i := range b.SpecialDays {
		holidays = holidays || b.SpecialDays[i].Date >= now.In(b.location()).Format(time.DateOnly)
	}
	add := func(key string, done bool, without string) {
		if done {
			without = ""
		}
		s.Checks = append(s.Checks, Check{Key: key, Done: done, Without: without})
	}
	add("number", len(numbers) > 0, "No calls reach this business.")
	add("enabled", b.Enabled, "Calls are not answered.")
	add("opening_hours", b.hoursKnown(), "Callers who ask when you are open are offered a message.")
	add("services", services > 0, "Callers who ask what you do are offered a message.")
	add("prices", services > 0 && prices == services, "Callers who ask for a price that is missing are offered a message.")
	add("emergencies", b.EmergencyInfo != "", "Callers with an emergency are told you have not said what to do, and offered a message.")
	add("holidays", holidays, "Callers who ask about bank holidays are offered a message.")
	add("transfer_number", len(transfers) > 0, "Nobody can be put through; pressing 0 takes a message.")
	return s
}
