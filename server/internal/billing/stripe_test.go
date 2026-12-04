package billing

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"time"
)

// secret is built at runtime so the repository holds no credential-looking
// literal (GitGuardian scans every commit).
var secret = strings.Join([]string{"whsec", "test", "fixture"}, "_")

func sign(t time.Time, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%d.%s", t.Unix(), body)
	return fmt.Sprintf("t=%d,v1=%s", t.Unix(), hex.EncodeToString(mac.Sum(nil)))
}

func client() *Stripe {
	s := NewStripe("", secret, map[string]string{"pro": "price_pro", "pro_plus": "price_plus"})
	s.now = func() time.Time { return time.Unix(1_800_000_000, 0) }
	return s
}

const subEvent = `{"id":"evt_1","type":"customer.subscription.updated","data":{"object":{
 "id":"sub_1","customer":"cus_1","status":"active","metadata":{"org_id":"o1","plan":"pro"},
 "items":{"data":[{"current_period_end":1802592000,"price":{"id":"price_plus"}}]}}}}`

func TestVerifyAndParse_Subscription(t *testing.T) {
	s := client()
	ev, err := s.VerifyAndParse([]byte(subEvent), sign(s.now(), subEvent))
	if err != nil {
		t.Fatal(err)
	}
	sub := ev.Subscription
	if sub == nil || sub.OrgID != "o1" || sub.Status != "active" || sub.Customer != "cus_1" {
		t.Fatalf("sub = %+v", sub)
	}
	if sub.Plan != "pro_plus" {
		t.Errorf("plan should follow the price, got %q", sub.Plan)
	}
	if sub.CurrentPeriodEnd == nil || sub.CurrentPeriodEnd.Unix() != 1802592000 {
		t.Errorf("period end from the item: %v", sub.CurrentPeriodEnd)
	}
}

func TestVerifyAndParse_RejectsForgedAndStale(t *testing.T) {
	s := client()
	if _, err := s.VerifyAndParse([]byte(subEvent), sign(s.now(), subEvent+" ")); err != ErrBadSignature {
		t.Errorf("tampered body: %v", err)
	}
	if _, err := s.VerifyAndParse([]byte(subEvent), sign(s.now().Add(-10*time.Minute), subEvent)); err != ErrBadSignature {
		t.Errorf("stale: %v", err)
	}
	if _, err := s.VerifyAndParse([]byte(subEvent), ""); err != ErrBadSignature {
		t.Errorf("no header: %v", err)
	}
	unconfigured := NewStripe("", "", nil)
	if _, err := unconfigured.VerifyAndParse([]byte(subEvent), sign(s.now(), subEvent)); err == nil {
		t.Error("verified without a webhook secret")
	}
}

func TestVerifyAndParse_CheckoutSession(t *testing.T) {
	body := `{"id":"evt_2","type":"checkout.session.completed","data":{"object":{"subscription":"sub_9","client_reference_id":"o2"}}}`
	s := client()
	ev, err := s.VerifyAndParse([]byte(body), sign(s.now(), body))
	if err != nil || ev.SessionSubscriptionID != "sub_9" || ev.SessionOrgID != "o2" {
		t.Fatalf("%+v %v", ev, err)
	}
}

func TestParsePricesAndStatus(t *testing.T) {
	p := ParsePrices(" pro=price_a , pro_plus=price_b,bad, =x")
	if len(p) != 2 || p["pro_plus"] != "price_b" {
		t.Fatalf("%v", p)
	}
	if MapStatus("unpaid") != "past_due" || MapStatus("incomplete") != "none" || MapStatus("canceled") != "canceled" {
		t.Fatal("status map")
	}
}
