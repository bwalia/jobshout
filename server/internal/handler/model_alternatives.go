package handler

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/entitlement"
	"github.com/jobshout/server/internal/modelerr"
)

// CatalogModel is a model the server offers, and whether JobShout has a key
// for its provider here.
type CatalogModel struct {
	Provider    string
	Model       string
	PlatformKey bool
}

// ModelCatalog lists the models of a kind ("text" or "image").
type ModelCatalog func(ctx context.Context, kind entitlement.Kind) []CatalogModel

// WithAlternatives enables GET /models/available-alternatives.
func (h *ModelAccessHandler) WithAlternatives(catalog ModelCatalog, tiers modelerr.Tiers) *ModelAccessHandler {
	h.catalog, h.tiers = catalog, tiers
	return h
}

// unenforced are denials that do not block a call unless enforcement is on.
var unenforced = map[string]bool{
	entitlement.ReasonSubscriptionRequired: true,
	entitlement.ReasonPlanUpgradeRequired:  true,
	entitlement.ReasonPlanLimitReached:     true,
}

// Alternatives handles GET /models/available-alternatives?kind=&provider=
// &model=&code=&limit=: models of the same kind the org can use right now,
// best substitutes first. A provider on the org's own key is offered only
// with a valid key; a platform model only where JobShout has a key, the
// org's plan includes it and this month's allowance is not used up.
func (h *ModelAccessHandler) Alternatives(w http.ResponseWriter, r *http.Request) {
	orgID, ok := h.org(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	kind := entitlement.Kind(strings.ToLower(strings.TrimSpace(q.Get("kind"))))
	if kind == "" {
		kind = entitlement.KindText
	}
	if kind != entitlement.KindText && kind != entitlement.KindImage {
		RespondError(w, http.StatusBadRequest, "kind must be text or image")
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 10 {
		limit = 3
	}
	provider, model := strings.ToLower(strings.TrimSpace(q.Get("provider"))), strings.TrimSpace(q.Get("model"))
	RespondJSON(w, http.StatusOK, map[string]any{
		"alternatives": h.alternatives(r.Context(), orgID, kind, provider, model, q.Get("code"), limit),
	})
}

func (h *ModelAccessHandler) alternatives(ctx context.Context, orgID uuid.UUID, kind entitlement.Kind,
	provider, model, code string, limit int) []modelerr.Candidate {
	if h.catalog == nil {
		return []modelerr.Candidate{}
	}
	catalog := h.catalog(ctx, kind)
	items := make([]entitlement.CheckItem, len(catalog))
	for i, m := range catalog {
		items[i] = entitlement.CheckItem{Kind: kind, Provider: m.Provider, Model: m.Model}
	}
	enforcing := h.svc.Mode() == "on"
	var usable []modelerr.Candidate
	for i, res := range h.svc.Check(ctx, orgID, items) {
		d := res.Decision
		source := string(d.KeySource)
		switch {
		case d.Allowed:
		case !enforcing && unenforced[d.Reason]:
			source = string(entitlement.KeyPlatform)
		default:
			continue
		}
		if source != string(entitlement.KeyCustomer) && !catalog[i].PlatformKey {
			continue
		}
		usable = append(usable, modelerr.Candidate{Provider: catalog[i].Provider, Model: catalog[i].Model,
			Kind: string(kind), KeySource: source})
	}
	out := modelerr.Rank(usable, provider, model, code, h.tiers, limit)
	if out == nil {
		out = []modelerr.Candidate{}
	}
	return out
}

// Usage handles GET /model-access/usage: this month's use of each allowance
// in the org's plan, for the usage meters.
func (h *ModelAccessHandler) Usage(w http.ResponseWriter, r *http.Request) {
	orgID, ok := h.org(w, r)
	if !ok {
		return
	}
	meters, err := h.svc.Usage(r.Context(), orgID)
	if err != nil {
		h.logger.Warn("model access: usage", zap.Error(err))
		RespondError(w, http.StatusInternalServerError, "couldn't load usage")
		return
	}
	RespondJSON(w, http.StatusOK, map[string]any{"meters": meters})
}
