// Package billing talks to Stripe for JobShout subscriptions: Checkout
// sessions to subscribe, the customer portal to change or cancel, and
// verified webhooks, which are the only thing that makes a subscription
// active. It uses Stripe's REST API directly rather than the SDK: four calls
// do not justify a dependency.
package billing

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const stripeAPI = "https://api.stripe.com"

// Stripe is a minimal Stripe client.
type Stripe struct {
	secretKey     string
	webhookSecret string
	// prices maps a plan code to its Stripe price id (STRIPE_PRICES).
	prices  map[string]string
	baseURL string
	http    *http.Client
	now     func() time.Time
}

// NewStripe builds a client; Enabled is false until a secret key and at least
// one price are configured.
func NewStripe(secretKey, webhookSecret string, prices map[string]string) *Stripe {
	return &Stripe{
		secretKey: strings.TrimSpace(secretKey), webhookSecret: strings.TrimSpace(webhookSecret),
		prices: prices, baseURL: stripeAPI,
		http: &http.Client{Timeout: 20 * time.Second}, now: time.Now,
	}
}

// ParsePrices reads "pro=price_123,pro_plus=price_456".
func ParsePrices(s string) map[string]string {
	out := map[string]string{}
	for _, part := range strings.Split(s, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out
}

// Enabled reports whether checkout can run.
func (s *Stripe) Enabled() bool { return s != nil && s.secretKey != "" && len(s.prices) > 0 }

// WebhookEnabled reports whether webhooks can be verified.
func (s *Stripe) WebhookEnabled() bool { return s != nil && s.webhookSecret != "" }

// PriceFor returns the Stripe price of a plan.
func (s *Stripe) PriceFor(plan string) (string, bool) {
	p, ok := s.prices[plan]
	return p, ok
}

// PlanForPrice is the reverse of PriceFor.
func (s *Stripe) PlanForPrice(price string) string {
	for plan, p := range s.prices {
		if p == price {
			return plan
		}
	}
	return ""
}

// CheckoutParams describe a subscription checkout.
type CheckoutParams struct {
	OrgID, Plan, CustomerID, CustomerEmail, SuccessURL, CancelURL string
}

// CreateCheckoutSession starts a subscription checkout and returns its URL.
// The org and plan travel as metadata on the subscription, so every later
// webhook can be tied back to the org without trusting the browser.
func (s *Stripe) CreateCheckoutSession(ctx context.Context, p CheckoutParams) (string, error) {
	price, ok := s.PriceFor(p.Plan)
	if !ok {
		return "", fmt.Errorf("billing: no Stripe price configured for plan %q", p.Plan)
	}
	f := url.Values{}
	f.Set("mode", "subscription")
	f.Set("line_items[0][price]", price)
	f.Set("line_items[0][quantity]", "1")
	f.Set("success_url", p.SuccessURL)
	f.Set("cancel_url", p.CancelURL)
	f.Set("client_reference_id", p.OrgID)
	f.Set("metadata[org_id]", p.OrgID)
	f.Set("metadata[plan]", p.Plan)
	f.Set("subscription_data[metadata][org_id]", p.OrgID)
	f.Set("subscription_data[metadata][plan]", p.Plan)
	f.Set("allow_promotion_codes", "true")
	if p.CustomerID != "" {
		f.Set("customer", p.CustomerID)
	} else if p.CustomerEmail != "" {
		f.Set("customer_email", p.CustomerEmail)
	}
	var out struct {
		URL string `json:"url"`
	}
	if err := s.post(ctx, "/v1/checkout/sessions", f, &out); err != nil {
		return "", err
	}
	return out.URL, nil
}

// CreatePortalSession returns a customer-portal URL to change or cancel.
func (s *Stripe) CreatePortalSession(ctx context.Context, customerID, returnURL string) (string, error) {
	f := url.Values{}
	f.Set("customer", customerID)
	f.Set("return_url", returnURL)
	var out struct {
		URL string `json:"url"`
	}
	if err := s.post(ctx, "/v1/billing_portal/sessions", f, &out); err != nil {
		return "", err
	}
	return out.URL, nil
}

// Subscription is the part of a Stripe subscription JobShout reads.
type Subscription struct {
	ID               string
	Customer         string
	Status           string
	OrgID            string
	Plan             string
	CurrentPeriodEnd *time.Time
}

type rawSubscription struct {
	ID               string            `json:"id"`
	Customer         string            `json:"customer"`
	Status           string            `json:"status"`
	CurrentPeriodEnd int64             `json:"current_period_end"`
	Metadata         map[string]string `json:"metadata"`
	Items            struct {
		Data []struct {
			CurrentPeriodEnd int64 `json:"current_period_end"`
			Price            struct {
				ID string `json:"id"`
			} `json:"price"`
		} `json:"data"`
	} `json:"items"`
}

func (s *Stripe) parseSubscription(raw rawSubscription) Subscription {
	sub := Subscription{ID: raw.ID, Customer: raw.Customer, Status: raw.Status,
		OrgID: raw.Metadata["org_id"], Plan: raw.Metadata["plan"]}
	end := raw.CurrentPeriodEnd
	if len(raw.Items.Data) > 0 {
		// Newer API versions carry the period on the item, not the subscription.
		if end == 0 {
			end = raw.Items.Data[0].CurrentPeriodEnd
		}
		// The price decides the plan: a plan change in the portal updates the
		// price, not the metadata written at checkout.
		if p := s.PlanForPrice(raw.Items.Data[0].Price.ID); p != "" {
			sub.Plan = p
		}
	}
	if end > 0 {
		t := time.Unix(end, 0).UTC()
		sub.CurrentPeriodEnd = &t
	}
	return sub
}

// GetSubscription reads a subscription from Stripe.
func (s *Stripe) GetSubscription(ctx context.Context, id string) (Subscription, error) {
	var raw rawSubscription
	if err := s.get(ctx, "/v1/subscriptions/"+url.PathEscape(id), &raw); err != nil {
		return Subscription{}, err
	}
	return s.parseSubscription(raw), nil
}

// Event is a verified webhook event.
type Event struct {
	ID   string
	Type string
	// Subscription is set for customer.subscription.* events and, after a
	// fetch, for checkout.session.completed.
	Subscription *Subscription
	// SessionSubscriptionID and SessionOrgID are set for
	// checkout.session.completed.
	SessionSubscriptionID string
	SessionOrgID          string
}

// ErrBadSignature is returned for a webhook that fails verification.
var ErrBadSignature = errors.New("billing: webhook signature verification failed")

// VerifyAndParse checks the Stripe-Signature header (HMAC-SHA256 of
// "timestamp.payload" with the endpoint secret, within five minutes) and
// parses the event. Nothing in an unverified payload is trusted.
func (s *Stripe) VerifyAndParse(payload []byte, sigHeader string) (Event, error) {
	if !s.WebhookEnabled() {
		return Event{}, errors.New("billing: STRIPE_WEBHOOK_SECRET is not configured")
	}
	var ts int64
	var sigs []string
	for _, part := range strings.Split(sigHeader, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch k {
		case "t":
			ts, _ = strconv.ParseInt(v, 10, 64)
		case "v1":
			sigs = append(sigs, v)
		}
	}
	if ts == 0 || len(sigs) == 0 {
		return Event{}, ErrBadSignature
	}
	if age := s.now().Sub(time.Unix(ts, 0)); age > 5*time.Minute || age < -5*time.Minute {
		return Event{}, ErrBadSignature
	}
	mac := hmac.New(sha256.New, []byte(s.webhookSecret))
	mac.Write([]byte(strconv.FormatInt(ts, 10) + "."))
	mac.Write(payload)
	want := mac.Sum(nil)
	valid := false
	for _, sig := range sigs {
		got, err := hex.DecodeString(sig)
		if err == nil && hmac.Equal(got, want) {
			valid = true
			break
		}
	}
	if !valid {
		return Event{}, ErrBadSignature
	}

	var env struct {
		ID   string `json:"id"`
		Type string `json:"type"`
		Data struct {
			Object json.RawMessage `json:"object"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &env); err != nil {
		return Event{}, fmt.Errorf("billing: webhook body: %w", err)
	}
	ev := Event{ID: env.ID, Type: env.Type}
	switch {
	case strings.HasPrefix(env.Type, "customer.subscription."):
		var raw rawSubscription
		if err := json.Unmarshal(env.Data.Object, &raw); err != nil {
			return Event{}, fmt.Errorf("billing: subscription object: %w", err)
		}
		sub := s.parseSubscription(raw)
		ev.Subscription = &sub
	case env.Type == "checkout.session.completed":
		var sess struct {
			Subscription      string            `json:"subscription"`
			ClientReferenceID string            `json:"client_reference_id"`
			Metadata          map[string]string `json:"metadata"`
		}
		if err := json.Unmarshal(env.Data.Object, &sess); err != nil {
			return Event{}, fmt.Errorf("billing: session object: %w", err)
		}
		ev.SessionSubscriptionID = sess.Subscription
		ev.SessionOrgID = sess.ClientReferenceID
		if ev.SessionOrgID == "" {
			ev.SessionOrgID = sess.Metadata["org_id"]
		}
	}
	return ev, nil
}

// MapStatus maps a Stripe subscription status to JobShout's.
func MapStatus(stripeStatus string) string {
	switch stripeStatus {
	case "active":
		return "active"
	case "trialing":
		return "trialing"
	case "past_due", "unpaid":
		return "past_due"
	case "canceled", "incomplete_expired":
		return "canceled"
	}
	return "none"
}

func (s *Stripe) post(ctx context.Context, path string, form url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL+path, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return s.do(req, out)
}

func (s *Stripe) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.baseURL+path, nil)
	if err != nil {
		return err
	}
	return s.do(req, out)
}

func (s *Stripe) do(req *http.Request, out any) error {
	if s.secretKey == "" {
		return errors.New("billing: STRIPE_SECRET_KEY is not configured")
	}
	req.SetBasicAuth(s.secretKey, "")
	resp, err := s.http.Do(req)
	if err != nil {
		return fmt.Errorf("billing: stripe: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(body, &e)
		msg := e.Error.Message
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		return fmt.Errorf("billing: stripe %d: %s", resp.StatusCode, msg)
	}
	return json.Unmarshal(body, out)
}
