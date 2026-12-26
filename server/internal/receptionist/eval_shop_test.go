package receptionist

import (
	"context"
	"encoding/json"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/orgroute"
)

// asked is a caller's question and the FAQ that answers it, "" when none does.
type asked struct{ ask, faq string }

// shopTuning is what the settings were chosen on; shopUnseen was not looked at
// until they were fixed.
var shopTuning = []asked{
	{"If I don't like it can I send it back?", "Can I return"}, {"What if it breaks after a year?", "What warranty"},
	{"The box turned up smashed", "What if my item arrives"}, {"What do you charge for shipping?", "How much is delivery"},
	{"I've moved, can you send my order somewhere else?", "Can I change my delivery"}, {"Is tax included?", "Are your prices"},
	{"Do you take credit cards?", "How can I pay"}, {"Can somebody send me a price for ten machines?", "How do I get a quote"},
	{"I've seen it cheaper elsewhere, can you beat it?", "Can you match a price"}, {"Is my quote from last month still good?", "How long does a quote"},
	{"Have you actually got these in stock?", "Is the stock"}, {"I want a custom made computer", "Can you build a custom"},
	{"I need fifty 5090 cards", "Can you supply GeForce"}, {"Can you get us a hundred H200s?", "Can you supply RTX PRO"},
	{"Can you send servers to Dubai?", "Can you ship outside"}, {"How do I sign up as a business customer?", "What is a Trade"},
	{"Can your engineers install everything for us?", "Can you design and install"}, {"We are solicitors and want AI without the internet", "Do you have private AI"},
	{"Which graphics card do I need?", "How do I choose"}, {"My order is taking ages, can I cancel it?", "What if my order is delayed"},
	{"Do you sell coffee machines?", ""}, {"What is the weather today?", ""}, {"Do you repair phones?", ""}, {"Do you have parking?", ""},
	{"Are you hiring?", ""}, {"Do you buy used graphics cards?", ""}, {"Can I rent a server?", ""}, {"Who is the owner?", ""},
	{"Do you do finance?", ""}, {"Can I visit your showroom?", ""}, {"How much is an RTX 5090?", ""}, {"Do you sell laptops?", "Which laptop"},
	{"Can you recover my data?", ""}, {"Do you give student discounts on Windows?", ""}, {"Do you run training courses?", ""},
}

var shopUnseen = []asked{
	{"I've changed my mind, how do I get my money back?", "Can I return"}, {"Is there a guarantee on the computers?", "What warranty"},
	{"There's a big dent in the case that came this morning", "What if my item arrives"}, {"Is postage free?", "How much is delivery"},
	{"Could it come on Thursday instead?", "Can I change my delivery"}, {"Do I have to add twenty percent on top?", "Are your prices"},
	{"Can I do a bank transfer?", "How can I pay"}, {"Who do I ask for an estimate?", "How do I get a quote"},
	{"Any chance of money off?", "Can you match a price"}, {"When does my quotation run out?", "How long does a quote"},
	{"The site says three left, is that right?", "Is the stock"}, {"Could you make me a PC with the parts I pick?", "Can you build a custom"},
	{"We want a large order of 5080s", "Can you supply GeForce"}, {"Can I buy lots of RTX PRO cards?", "Can you supply RTX PRO"},
	{"Do you deliver to Germany?", "Can you ship outside"}, {"What do I get with a trade login?", "What is a Trade"},
	{"Do you do the networking and set up as well?", "Can you design and install"}, {"I run a legal practice, can we keep client files in house?", "Do you have private AI"},
	{"How much video memory should I go for?", "How do I choose"}, {"It was meant to ship weeks ago, what can I do?", "What if my order is delayed"},
	{"Can you fix my printer?", ""}, {"Do you sell mobile phones?", ""}, {"Where are you based?", ""}, {"What's your email address?", ""},
	{"Do you do web design?", ""}, {"Can you unlock my account?", ""}, {"Do you take old computers in part exchange?", ""}, {"Can I pay monthly?", ""},
	{"Do you host websites?", ""}, {"Is there a toilet?", ""}, {"Can I speak French with you?", ""}, {"How many people work there?", ""},
	{"Do you sell printers?", ""}, {"Can you teach me Python?", ""}, {"Do you do insurance?", ""},
}

// shopHeard is from a real test call, as the speech recogniser wrote it down,
// and more of the same kind.
var shopHeard = []asked{
	{"The GPU service is in stock", "Which GPU servers"}, {"in which company the laptops are available", "Which laptop"},
	{"Which company laptop?", "Which laptop"}, {"Okay, I will take the price.", "What is the price"},
	{"How much is a GPU server?", "What is the price"}, {"What do you sell?", "What do you sell"},
	{"Do you have graphics cards?", "Which graphics cards"}, {"Do you have Dell laptops?", "Which laptop"},
	{"Do you sell Toshiba laptops?", ""}, {"How many H200s are in stock?", ""},
}

func shopFAQs(t *testing.T) []Entry {
	raw, err := os.ReadFile("../../../voice-service/local/workstation-shop.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct{ FAQs [][2]string }
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	var out []Entry
	for _, q := range f.FAQs {
		out = append(out, approved(KindFAQ, q[0], q[1]))
	}
	return out
}

// TestEval_Shop asks the Workstation shop's receptionist questions in words its
// FAQs do not use, and some they do not answer.
func TestEval_Shop(t *testing.T) {
	base := os.Getenv("RECEPTIONIST_EVAL")
	if base == "" {
		t.Skip("RECEPTIONIST_EVAL not set")
	}
	name := LoadConfig().Model
	client := orgroute.NewResolver(nil, orgroute.Options{}).Wrap(llm.NewOllamaClient(base, name))
	faqs := shopFAQs(t)
	for _, set := range []struct {
		name string
		qs   []asked
	}{{"tuning", shopTuning}, {"unseen", shopUnseen}, {"heard", shopHeard}} {
		t.Run(set.name, func(t *testing.T) {
			var suggested, misasked, right, answerable, refused, none, wrong int
			var firsts []time.Duration
			for _, q := range set.qs {
				tk := newTalk(t, "")
				tk.x.biz.Name, tk.x.biz.Hours = "Workstation Shop", nil
				tk.x.entries, tk.x.timeout = faqs, 20*time.Second
				tk.x.llm = ModelClient{Client: client, Model: name}
				evalMatcher(t, tk.x)
				start, first := time.Now(), time.Duration(0)
				tk.x.emit = func(Event) error {
					if first == 0 {
						first = time.Since(start)
					}
					return nil
				}
				if err := tk.x.answer(context.Background(), q.ask, ""); err != nil {
					t.Fatal(err)
				}
				firsts = append(firsts, first)
				got := strings.Join(tk.x.said, " ")
				about := ""
				if len(tk.x.call.State.Unanswered) == 0 {
					about = nearestFAQ(faqs, got)
				}
				offeredFAQ := tk.x.call.State.Maybe
				if offeredFAQ != "" {
					about = ""
					if q.faq != "" && strings.HasPrefix(offeredFAQ, q.faq) {
						about = offeredFAQ // one "yes" away
						suggested++
					} else {
						misasked++
					}
				}
				ok := q.faq == "" && about == "" || q.faq != "" && strings.HasPrefix(about, q.faq)
				switch {
				case q.faq == "":
					none++
					if ok {
						refused++
					} else {
						wrong++
					}
				default:
					answerable++
					if ok {
						right++
					} else if about != "" {
						wrong++
					}
				}
				if !ok || set.name == "heard" {
					t.Logf("%q -> %q", q.ask, got)
				}
			}
			sort.Slice(firsts, func(i, j int) bool { return firsts[i] < firsts[j] })
			t.Logf("RESULT %s: answered %d/%d, said don't know %d/%d, wrong answers %d (after asking back: %d right, %d off the mark), first words p50 %v max %v",
				set.name, right, answerable, refused, none, wrong, suggested, misasked, firsts[len(firsts)/2].Round(time.Millisecond), firsts[len(firsts)-1].Round(time.Millisecond))
		})
	}
}

// nearestFAQ is the title of the FAQ a reply shares most words with.
func nearestFAQ(faqs []Entry, reply string) string {
	best, title := 0.0, "something else"
	in := map[string]bool{}
	for _, w := range words(reply) {
		in[w] = true
	}
	for _, f := range faqs {
		n, all := 0, map[string]bool{}
		for _, w := range words(f.Body) {
			all[w] = true
		}
		for w := range all {
			if in[w] {
				n++
			}
		}
		if s := float64(n) / float64(len(in)+1); s > best {
			best, title = s, f.Title
		}
	}
	return title
}

// evalMatcher turns matching on, as in the running service, unless
// RECEPTIONIST_EVAL_PLAIN is set.
func evalMatcher(t *testing.T, x *exchange) {
	if os.Getenv("RECEPTIONIST_EVAL_PLAIN") != "" {
		return
	}
	evalOnce.Do(func() {
		evalMatch = newMatcher(llm.NewOllamaEmbedder(os.Getenv("RECEPTIONIST_EVAL"), EmbedModel, 768))
		if err := evalMatch.learn(context.Background(), x.entries); err != nil {
			t.Error(err)
		}
	})
	x.match = evalMatch
}

var (
	evalOnce  sync.Once
	evalMatch *matcher
)
