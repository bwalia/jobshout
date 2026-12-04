package handler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/billing"
	"github.com/jobshout/server/internal/entitlement"
	"github.com/jobshout/server/internal/modelerr"
	"github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/repository"
)

// KeyTester validates an org's key for one provider account with a cheap
// call. It returns nil when the provider accepted it.
type KeyTester func(ctx context.Context, account, apiKey, model string) error

// ModelAccessHandler serves access modes, own keys, subscriptions, the
// platform-admin access rules and Stripe billing.
type ModelAccessHandler struct {
	svc         *entitlement.Service
	repo        *repository.ModelAccessRepository
	stripe      *billing.Stripe
	test        KeyTester
	frontendURL string
	logger      *zap.Logger
	catalog     ModelCatalog
	tiers       modelerr.Tiers
}

// NewModelAccessHandler builds the handler.
func NewModelAccessHandler(svc *entitlement.Service, repo *repository.ModelAccessRepository,
	stripe *billing.Stripe, test KeyTester, frontendURL string, logger *zap.Logger) *ModelAccessHandler {
	if logger == nil {
		logger = zap.NewNop()
	}
	return &ModelAccessHandler{svc: svc, repo: repo, stripe: stripe, test: test,
		frontendURL: strings.TrimRight(frontendURL, "/"), logger: logger}
}

// RespondErrorCode writes an error with a machine-readable code.
func RespondErrorCode(w http.ResponseWriter, status int, code, msg string) {
	RespondJSON(w, status, map[string]string{"error": msg, "code": code})
}

// RespondAccessDenied writes a model-access denial (402/403 with the reason
// code) and reports whether err was one.
func RespondAccessDenied(w http.ResponseWriter, err error) bool {
	d, ok := entitlement.AsDenied(err)
	if !ok {
		return false
	}
	RespondErrorCode(w, d.HTTPStatus(), d.Decision.Reason, d.Decision.Message)
	return true
}

func (h *ModelAccessHandler) org(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(middleware.GetOrgID(r.Context()))
	if err != nil {
		RespondError(w, http.StatusUnauthorized, "no organization on this session")
		return uuid.Nil, false
	}
	return id, true
}

func userPtr(r *http.Request) *uuid.UUID {
	if id, err := uuid.Parse(middleware.GetUserID(r.Context())); err == nil {
		return &id
	}
	return nil
}

func email(r *http.Request) string {
	e, _ := r.Context().Value(middleware.ContextKeyEmail).(string)
	return e
}

func account(w http.ResponseWriter, r *http.Request) (string, bool) {
	a := strings.ToLower(chi.URLParam(r, "provider"))
	if !entitlement.IsAccount(a) {
		RespondError(w, http.StatusNotFound, "unknown provider "+a)
		return "", false
	}
	return a, true
}

type subscriptionView struct {
	*repository.SubscriptionRecord
	Active bool `json:"active"`
}

// Get returns everything the Models & Providers page needs about access.
func (h *ModelAccessHandler) Get(w http.ResponseWriter, r *http.Request) {
	orgID, ok := h.org(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	providers, err := h.repo.ProviderAccess(ctx, orgID)
	if err != nil {
		RespondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	plans, err := h.repo.Plans(ctx)
	if err != nil {
		RespondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	rules, err := h.repo.Rules(ctx)
	if err != nil {
		RespondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	sub, err := h.repo.GetSubscription(ctx, orgID)
	if err != nil {
		RespondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var sv *subscriptionView
	if sub != nil {
		sv = &subscriptionView{SubscriptionRecord: sub, Active: (&entitlement.Subscription{
			PlanCode: sub.PlanCode, Status: sub.Status, CurrentPeriodEnd: sub.CurrentPeriodEnd,
		}).Active(time.Now())}
	}
	st, _ := h.repo.OrgState(ctx, orgID, h.svc.AdminEmails())
	RespondJSON(w, http.StatusOK, map[string]any{
		"enforcement":       h.svc.Mode(),
		"is_platform_admin": h.svc.IsPlatformAdmin(email(r)),
		"internal_org":      st.Internal,
		"subscription":      sv,
		"plans":             plans,
		"providers":         providers,
		"rules":             rules,
		"billing": map[string]any{
			"checkout_enabled": h.stripe.Enabled(),
			"portal_enabled":   h.stripe.Enabled() && sub != nil && sub.StripeCustomerID != "",
		},
	})
}

// Check returns the decision for each model named, for lock states in pickers.
func (h *ModelAccessHandler) Check(w http.ResponseWriter, r *http.Request) {
	orgID, ok := h.org(w, r)
	if !ok {
		return
	}
	var body struct {
		Items []entitlement.CheckItem `json:"items"`
	}
	if !DecodeJSON(w, r, &body) {
		return
	}
	if len(body.Items) > 500 {
		RespondError(w, http.StatusBadRequest, "at most 500 items")
		return
	}
	RespondJSON(w, http.StatusOK, map[string]any{"results": h.svc.Check(r.Context(), orgID, body.Items)})
}

// SetMode switches one provider between the subscription and the org's own
// key. Keys and the subscription are left as they are.
func (h *ModelAccessHandler) SetMode(w http.ResponseWriter, r *http.Request) {
	orgID, ok := h.org(w, r)
	if !ok {
		return
	}
	acct, ok := account(w, r)
	if !ok {
		return
	}
	var body struct {
		AccessMode string `json:"access_mode"`
	}
	if !DecodeJSON(w, r, &body) {
		return
	}
	if body.AccessMode != entitlement.ModePlatform && body.AccessMode != entitlement.ModeOwnKey {
		RespondError(w, http.StatusBadRequest, "access_mode must be platform_subscription or own_key")
		return
	}
	if err := h.repo.SetMode(r.Context(), orgID, acct, body.AccessMode, userPtr(r)); err != nil {
		RespondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	h.svc.Invalidate(orgID)
	h.Get(w, r)
}

// SaveKey stores (or replaces) the org's key for one provider. The response
// never contains the key.
func (h *ModelAccessHandler) SaveKey(w http.ResponseWriter, r *http.Request) {
	orgID, ok := h.org(w, r)
	if !ok {
		return
	}
	acct, ok := account(w, r)
	if !ok {
		return
	}
	var body struct {
		APIKey string `json:"api_key"`
	}
	if !DecodeJSON(w, r, &body) {
		return
	}
	key := strings.TrimSpace(body.APIKey)
	if len(key) < 8 || strings.ContainsAny(key, " \n\t") {
		RespondError(w, http.StatusBadRequest, "that does not look like an API key")
		return
	}
	if err := h.repo.SaveKey(r.Context(), orgID, acct, key, userPtr(r)); err != nil {
		h.logger.Error("model access: save key failed", zap.String("provider", acct), zap.Error(err))
		RespondError(w, http.StatusInternalServerError, "could not save the key")
		return
	}
	h.svc.Invalidate(orgID)
	h.Get(w, r)
}

// DeleteKey removes the org's key for one provider.
func (h *ModelAccessHandler) DeleteKey(w http.ResponseWriter, r *http.Request) {
	orgID, ok := h.org(w, r)
	if !ok {
		return
	}
	acct, ok := account(w, r)
	if !ok {
		return
	}
	if err := h.repo.DeleteKey(r.Context(), orgID, acct); err != nil {
		RespondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	h.svc.Invalidate(orgID)
	h.Get(w, r)
}

// TestKey makes a cheap call with the org's saved key and records the result.
func (h *ModelAccessHandler) TestKey(w http.ResponseWriter, r *http.Request) {
	orgID, ok := h.org(w, r)
	if !ok {
		return
	}
	acct, ok := account(w, r)
	if !ok {
		return
	}
	var body struct {
		Model string `json:"model"`
	}
	if r.ContentLength > 0 && !DecodeJSON(w, r, &body) {
		return
	}
	ctx := r.Context()
	key, err := h.repo.GetKey(ctx, orgID, acct)
	if err != nil {
		RespondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if key == "" {
		RespondErrorCode(w, http.StatusBadRequest, entitlement.ReasonOwnKeyMissing, "no key saved for this provider")
		return
	}
	tctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	testErr := h.test(tctx, acct, key, strings.TrimSpace(body.Model))
	status, msg := entitlement.KeyValid, ""
	if testErr != nil {
		msg = redactKey(testErr.Error(), key)
		if len(msg) > 300 {
			msg = msg[:300]
		}
		// A rejected key is invalid. Anything else (a model the account cannot
		// use, a rate limit, an outage) says nothing about the key itself.
		status = entitlement.KeyUnchecked
		if entitlement.IsAuthError(testErr) {
			status = entitlement.KeyInvalid
		}
	}
	if err := h.repo.SetKeyStatus(ctx, orgID, acct, status, msg); err != nil {
		RespondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	h.svc.Invalidate(orgID)
	RespondJSON(w, http.StatusOK, map[string]any{"ok": testErr == nil, "key_status": status, "error": msg})
}

// redactKey removes the key from an error message, in case a provider echoes it.
func redactKey(msg, key string) string {
	if key == "" {
		return msg
	}
	return strings.ReplaceAll(msg, key, "••••"+entitlement.Last4(key))
}

// ─── Platform admin ─────────────────────────────────────────────────────────

func (h *ModelAccessHandler) requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	if !h.svc.IsPlatformAdmin(email(r)) {
		RespondError(w, http.StatusForbidden, "platform admins only")
		return false
	}
	return true
}

// UpsertRule sets the access type and required plan for a provider's models.
func (h *ModelAccessHandler) UpsertRule(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	var ru entitlement.Rule
	if !DecodeJSON(w, r, &ru) {
		return
	}
	ru.Provider = strings.ToLower(strings.TrimSpace(ru.Provider))
	ru.Model = strings.TrimSpace(ru.Model)
	if ru.Model == "" {
		ru.Model = "*"
	}
	if (ru.Kind != entitlement.KindText && ru.Kind != entitlement.KindImage) || ru.Provider == "" {
		RespondError(w, http.StatusBadRequest, "kind (text|image) and provider are required")
		return
	}
	if ru.AccessType != entitlement.AccessFree && ru.AccessType != entitlement.AccessSubscription {
		RespondError(w, http.StatusBadRequest, "access_type must be free or subscription")
		return
	}
	if ru.AccessType == entitlement.AccessFree {
		ru.RequiredPlan = ""
	}
	id, err := h.repo.UpsertRule(r.Context(), ru, userPtr(r))
	if err != nil {
		RespondError(w, http.StatusBadRequest, err.Error())
		return
	}
	h.svc.Invalidate(uuid.Nil)
	ru.ID = id
	RespondJSON(w, http.StatusOK, ru)
}

// DeleteRule removes a rule.
func (h *ModelAccessHandler) DeleteRule(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "ruleID"))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid rule id")
		return
	}
	if err := h.repo.DeleteRule(r.Context(), id); err != nil {
		RespondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	h.svc.Invalidate(uuid.Nil)
	w.WriteHeader(http.StatusNoContent)
}

// SetSubscription lets a platform admin set an org's plan by hand (testing,
// invoiced customers). Paying customers' subscriptions come from Stripe.
func (h *ModelAccessHandler) SetSubscription(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	orgID, err := uuid.Parse(chi.URLParam(r, "orgID"))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid org id")
		return
	}
	var body struct {
		PlanCode         string     `json:"plan_code"`
		Status           string     `json:"status"`
		CurrentPeriodEnd *time.Time `json:"current_period_end"`
	}
	if !DecodeJSON(w, r, &body) {
		return
	}
	switch body.Status {
	case entitlement.SubNone, entitlement.SubActive, entitlement.SubTrialing, entitlement.SubPastDue, entitlement.SubCanceled:
	default:
		RespondError(w, http.StatusBadRequest, "status must be none, active, trialing, past_due or canceled")
		return
	}
	rec := repository.SubscriptionRecord{OrgID: orgID, PlanCode: body.PlanCode, Status: body.Status,
		CurrentPeriodEnd: body.CurrentPeriodEnd, Source: "admin"}
	if err := h.repo.UpsertSubscription(r.Context(), rec); err != nil {
		RespondError(w, http.StatusBadRequest, err.Error())
		return
	}
	h.svc.Invalidate(orgID)
	RespondJSON(w, http.StatusOK, rec)
}

// ─── Stripe ─────────────────────────────────────────────────────────────────

// Checkout starts a Stripe Checkout for a plan and returns its URL.
func (h *ModelAccessHandler) Checkout(w http.ResponseWriter, r *http.Request) {
	orgID, ok := h.org(w, r)
	if !ok {
		return
	}
	if !h.stripe.Enabled() {
		RespondErrorCode(w, http.StatusServiceUnavailable, "BILLING_NOT_CONFIGURED", "Payments are not set up on this server yet.")
		return
	}
	var body struct {
		PlanCode string `json:"plan_code"`
	}
	if !DecodeJSON(w, r, &body) {
		return
	}
	if _, ok := h.stripe.PriceFor(body.PlanCode); !ok {
		RespondError(w, http.StatusBadRequest, "unknown plan")
		return
	}
	ctx := r.Context()
	sub, _ := h.repo.GetSubscription(ctx, orgID)
	p := billing.CheckoutParams{
		OrgID: orgID.String(), Plan: body.PlanCode,
		SuccessURL: h.frontendURL + "/panel/llm-providers?billing=success",
		CancelURL:  h.frontendURL + "/panel/llm-providers?billing=cancel",
	}
	if sub != nil && sub.StripeCustomerID != "" {
		p.CustomerID = sub.StripeCustomerID
	} else if u := userPtr(r); u != nil {
		p.CustomerEmail = h.repo.UserEmail(ctx, *u)
	}
	url, err := h.stripe.CreateCheckoutSession(ctx, p)
	if err != nil {
		h.logger.Error("billing: checkout failed", zap.Error(err))
		RespondError(w, http.StatusBadGateway, "could not start checkout: "+err.Error())
		return
	}
	RespondJSON(w, http.StatusOK, map[string]string{"url": url})
}

// Portal returns a Stripe customer-portal URL to change or cancel.
func (h *ModelAccessHandler) Portal(w http.ResponseWriter, r *http.Request) {
	orgID, ok := h.org(w, r)
	if !ok {
		return
	}
	sub, err := h.repo.GetSubscription(r.Context(), orgID)
	if err != nil || sub == nil || sub.StripeCustomerID == "" || !h.stripe.Enabled() {
		RespondError(w, http.StatusBadRequest, "no Stripe subscription for this organization")
		return
	}
	url, err := h.stripe.CreatePortalSession(r.Context(), sub.StripeCustomerID, h.frontendURL+"/panel/llm-providers")
	if err != nil {
		RespondError(w, http.StatusBadGateway, err.Error())
		return
	}
	RespondJSON(w, http.StatusOK, map[string]string{"url": url})
}

// StripeWebhook applies verified subscription events. It is the only path
// that makes a Stripe subscription active. Public route: the signature is the
// authentication.
func (h *ModelAccessHandler) StripeWebhook(w http.ResponseWriter, r *http.Request) {
	payload, err := readLimited(r, 1<<20)
	if err != nil {
		RespondError(w, http.StatusBadRequest, "unreadable body")
		return
	}
	ev, err := h.stripe.VerifyAndParse(payload, r.Header.Get("Stripe-Signature"))
	if err != nil {
		h.logger.Warn("billing: webhook rejected", zap.Error(err))
		RespondError(w, http.StatusBadRequest, "invalid signature")
		return
	}
	ctx := r.Context()
	fresh, err := h.repo.RecordStripeEvent(ctx, ev.ID, ev.Type)
	if err != nil {
		RespondError(w, http.StatusInternalServerError, "could not record event")
		return
	}
	if !fresh {
		w.WriteHeader(http.StatusOK)
		return
	}
	if err := h.applyEvent(ctx, ev); err != nil {
		h.repo.ForgetStripeEvent(ctx, ev.ID) // let Stripe's retry apply it
		h.logger.Error("billing: webhook not applied", zap.String("type", ev.Type), zap.Error(err))
		RespondError(w, http.StatusInternalServerError, "not applied")
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (h *ModelAccessHandler) applyEvent(ctx context.Context, ev billing.Event) error {
	var sub *billing.Subscription
	orgHint := ""
	switch {
	case ev.Subscription != nil:
		sub = ev.Subscription
	case ev.Type == "checkout.session.completed" && ev.SessionSubscriptionID != "":
		// The session says which subscription; read its state from Stripe
		// itself rather than from the session.
		s, err := h.stripe.GetSubscription(ctx, ev.SessionSubscriptionID)
		if err != nil {
			return err
		}
		sub, orgHint = &s, ev.SessionOrgID
	default:
		return nil // not an event this handler uses
	}

	orgStr := sub.OrgID
	if orgStr == "" {
		orgStr = orgHint
	}
	if orgStr == "" {
		if rec, err := h.repo.FindSubscriptionByStripe(ctx, sub.ID); err == nil && rec != nil {
			orgStr = rec.OrgID.String()
		}
	}
	orgID, err := uuid.Parse(orgStr)
	if err != nil {
		return fmt.Errorf("subscription %s names no org", sub.ID)
	}
	status := billing.MapStatus(sub.Status)
	if ev.Type == "customer.subscription.deleted" {
		status = entitlement.SubCanceled
	}
	rec := repository.SubscriptionRecord{
		OrgID: orgID, PlanCode: sub.Plan, Status: status, CurrentPeriodEnd: sub.CurrentPeriodEnd,
		Source: "stripe", StripeCustomerID: sub.Customer, StripeSubscriptionID: sub.ID,
	}
	if err := h.repo.UpsertSubscription(ctx, rec); err != nil {
		return err
	}
	h.svc.Invalidate(orgID)
	h.logger.Info("billing: subscription updated", zap.String("org_id", orgID.String()),
		zap.String("plan", sub.Plan), zap.String("status", status))
	return nil
}

func readLimited(r *http.Request, n int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r.Body, n+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > n {
		return nil, errors.New("body too large")
	}
	return b, nil
}
