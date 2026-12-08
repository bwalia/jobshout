package handler

import (
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/repository"
	"github.com/jobshout/server/internal/usage"
)

// UsageHandler serves the Usage dashboard (/api/v1/usage/*).
//
// Who sees what:
//   - everyone sees their own usage (scope=me, the default);
//   - org admins (JWT role admin) may also ask for their whole org (scope=org)
//     and one user in it (user_id);
//   - platform admins (PLATFORM_ADMIN_EMAILS) may ask for every org
//     (scope=all) or any one (org_id).
//
// Provider cost is shown to everyone unless USAGE_SHOW_PROVIDER_COST is
// false; then only admins see it and everyone else gets null amounts.
type UsageHandler struct {
	repo            repository.UsageEventRepository
	book            *usage.Book
	fx              *usage.FX
	isPlatformAdmin func(email string) bool
	showCost        bool
	logger          *zap.Logger
}

// NewUsageHandler creates a UsageHandler.
func NewUsageHandler(repo repository.UsageEventRepository, book *usage.Book, fx *usage.FX,
	isPlatformAdmin func(string) bool, showCost bool, logger *zap.Logger) *UsageHandler {
	if isPlatformAdmin == nil {
		isPlatformAdmin = func(string) bool { return false }
	}
	if logger == nil {
		logger = zap.NewNop()
	}
	return &UsageHandler{repo: repo, book: book, fx: fx, isPlatformAdmin: isPlatformAdmin, showCost: showCost, logger: logger}
}

// viewer is who is asking and what they may see.
type viewer struct {
	userID        *uuid.UUID
	orgID         *uuid.UUID
	orgAdmin      bool
	platformAdmin bool
}

func (h *UsageHandler) viewer(r *http.Request) viewer {
	ctx := r.Context()
	return viewer{
		userID:        usage.ParseID(middleware.GetUserID(ctx)),
		orgID:         usage.ParseID(middleware.GetOrgID(ctx)),
		orgAdmin:      middleware.GetRole(ctx) == "admin",
		platformAdmin: h.isPlatformAdmin(email(r)),
	}
}

func (v viewer) admin() bool { return v.orgAdmin || v.platformAdmin }

var errScope = errors.New("you can only see your own usage")

// scope resolves ?scope=me|org|all, ?user_id and ?org_id against what the
// viewer may see.
func (v viewer) scope(r *http.Request) (usage.Scope, error) {
	q := r.URL.Query()
	if v.userID == nil && v.orgID == nil {
		return usage.Scope{}, errScope
	}
	s := usage.Scope{OrgID: v.orgID, UserID: v.userID}
	switch q.Get("scope") {
	case "", "me":
	case "org":
		if !v.admin() {
			return s, errScope
		}
		s.UserID = nil
	case "all":
		if !v.platformAdmin {
			return s, errScope
		}
		s = usage.Scope{}
	default:
		return s, fmt.Errorf("unknown scope %q", q.Get("scope"))
	}
	if raw := q.Get("org_id"); raw != "" {
		id := usage.ParseID(raw)
		if id == nil {
			return s, errors.New("invalid org_id")
		}
		if !v.platformAdmin && (v.orgID == nil || *id != *v.orgID) {
			return s, errScope
		}
		s.OrgID = id
		if q.Get("scope") == "all" {
			s.UserID = nil
		}
	}
	if raw := q.Get("user_id"); raw != "" {
		id := usage.ParseID(raw)
		if id == nil {
			return s, errors.New("invalid user_id")
		}
		if !v.admin() && (v.userID == nil || *id != *v.userID) {
			return s, errScope
		}
		s.UserID = id
	}
	return s, nil
}

// filter reads the shared query parameters. from/to are RFC 3339 or
// YYYY-MM-DD; the default is the last 30 days.
func (h *UsageHandler) filter(w http.ResponseWriter, r *http.Request) (usage.Filter, viewer, bool) {
	v := h.viewer(r)
	s, err := v.scope(r)
	if err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, errScope) {
			code = http.StatusForbidden
		}
		RespondError(w, code, err.Error())
		return usage.Filter{}, v, false
	}
	q := r.URL.Query()
	tz := q.Get("tz")
	loc, err := time.LoadLocation(tz)
	if err != nil || tz == "" {
		loc, tz = time.UTC, "UTC"
	}
	to := time.Now()
	from := to.AddDate(0, 0, -30)
	if raw := q.Get("from"); raw != "" {
		t, ok := parseWhen(raw, loc, false)
		if !ok {
			RespondError(w, http.StatusBadRequest, "invalid from")
			return usage.Filter{}, v, false
		}
		from = t
	}
	if raw := q.Get("to"); raw != "" {
		t, ok := parseWhen(raw, loc, true)
		if !ok {
			RespondError(w, http.StatusBadRequest, "invalid to")
			return usage.Filter{}, v, false
		}
		to = t
	}
	if !to.After(from) {
		RespondError(w, http.StatusBadRequest, "to must be after from")
		return usage.Filter{}, v, false
	}
	groupBy := q.Get("groupBy")
	if groupBy == "" {
		groupBy = q.Get("group_by")
	}
	return usage.Filter{
		Scope:   s,
		From:    from,
		To:      to,
		Feature: q.Get("feature"),
		Action:  q.Get("action"),
		Agent:   q.Get("agent"),
		Status:  q.Get("status"),
		Model:   q.Get("model"),
		Search:  q.Get("search"),
		GroupBy: groupBy,
		TZ:      tz,
	}, v, true
}

// parseWhen reads an RFC 3339 time or a date; a date as "to" means the end
// of that day.
func parseWhen(s string, loc *time.Location, end bool) (time.Time, bool) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	if d, err := time.ParseInLocation("2006-01-02", s, loc); err == nil {
		if end {
			d = d.AddDate(0, 0, 1)
		}
		return d, true
	}
	return time.Time{}, false
}

// respond writes v, nulling every amount of money the viewer may not see.
func (h *UsageHandler) respond(w http.ResponseWriter, v viewer, body any) {
	if !h.showCost && !v.admin() {
		HideMoney(body)
	}
	RespondJSON(w, http.StatusOK, body)
}

func (h *UsageHandler) failed(w http.ResponseWriter, what string, err error) {
	h.logger.Error("usage: query failed", zap.String("what", what), zap.Error(err))
	RespondError(w, http.StatusInternalServerError, "could not load "+what)
}

// Context handles GET /usage/context: what the viewer may see.
func (h *UsageHandler) Context(w http.ResponseWriter, r *http.Request) {
	v := h.viewer(r)
	features, err := h.repo.Features(r.Context(), usage.Scope{OrgID: v.orgID, UserID: v.userID})
	if err != nil {
		h.failed(w, "usage", err)
		return
	}
	RespondJSON(w, http.StatusOK, map[string]any{
		"is_admin":          v.admin(),
		"is_platform_admin": v.platformAdmin,
		"show_cost":         h.showCost || v.admin(),
		"fx_usd_gbp":        h.fx.Rate(),
		"fx_updated_at":     h.fx.UpdatedAt(),
		"features":          features,
		"default_scope":     "me",
	})
}

// Summary handles GET /usage/summary.
func (h *UsageHandler) Summary(w http.ResponseWriter, r *http.Request) {
	f, v, ok := h.filter(w, r)
	if !ok {
		return
	}
	s, err := h.repo.Summary(r.Context(), f, v.admin())
	if err != nil {
		h.failed(w, "the summary", err)
		return
	}
	h.respond(w, v, s)
}

// Events handles GET /usage/events.
func (h *UsageHandler) Events(w http.ResponseWriter, r *http.Request) {
	f, v, ok := h.filter(w, r)
	if !ok {
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	p, err := h.repo.Events(r.Context(), f, page, parseLimit(r, 25))
	if err != nil {
		h.failed(w, "activity", err)
		return
	}
	h.respond(w, v, p)
}

// Event handles GET /usage/events/{eventID}.
func (h *UsageHandler) Event(w http.ResponseWriter, r *http.Request) {
	v := h.viewer(r)
	s, err := v.scope(r)
	if err != nil {
		RespondError(w, http.StatusForbidden, err.Error())
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "eventID"))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid event id")
		return
	}
	d, err := h.repo.Event(r.Context(), s, id)
	if errors.Is(err, repository.ErrUsageEventNotFound) {
		RespondError(w, http.StatusNotFound, "event not found")
		return
	}
	if err != nil {
		h.failed(w, "the event", err)
		return
	}
	h.respond(w, v, d)
}

// Chart handles GET /usage/chart.
func (h *UsageHandler) Chart(w http.ResponseWriter, r *http.Request) {
	f, v, ok := h.filter(w, r)
	if !ok {
		return
	}
	b, err := h.repo.Chart(r.Context(), f)
	if err != nil {
		h.failed(w, "the chart", err)
		return
	}
	h.respond(w, v, b)
}

// Costs handles GET /usage/costs.
func (h *UsageHandler) Costs(w http.ResponseWriter, r *http.Request) {
	f, v, ok := h.filter(w, r)
	if !ok {
		return
	}
	b, err := h.repo.Costs(r.Context(), f)
	if err != nil {
		h.failed(w, "costs", err)
		return
	}
	h.respond(w, v, b)
}

// Models handles GET /usage/models.
func (h *UsageHandler) Models(w http.ResponseWriter, r *http.Request) {
	f, v, ok := h.filter(w, r)
	if !ok {
		return
	}
	m, err := h.repo.Models(r.Context(), f)
	if err != nil {
		h.failed(w, "models", err)
		return
	}
	h.respond(w, v, m)
}

// Users handles GET /usage/users: top users by cost (admins only).
func (h *UsageHandler) Users(w http.ResponseWriter, r *http.Request) {
	f, v, ok := h.filter(w, r)
	if !ok {
		return
	}
	if !v.admin() {
		RespondError(w, http.StatusForbidden, "admins only")
		return
	}
	u, err := h.repo.TopUsers(r.Context(), f, parseLimit(r, 10))
	if err != nil {
		h.failed(w, "users", err)
		return
	}
	h.respond(w, v, u)
}

// priceView is one price as the dashboard lists it.
type priceView struct {
	Provider        string    `json:"provider"`
	Model           string    `json:"model"`
	ModelType       string    `json:"model_type"`
	InputPerM       float64   `json:"input_per_m"`
	CachedInputPerM *float64  `json:"cached_input_per_m"`
	OutputPerM      float64   `json:"output_per_m"`
	UnitPrice       float64   `json:"unit_price"`
	UnitType        string    `json:"unit_type"`
	SelfHosted      bool      `json:"self_hosted"`
	EffectiveFrom   time.Time `json:"effective_from"`
	SourceURL       string    `json:"source_url"`
}

// Prices handles GET /usage/prices: the platform price of each model in
// force now (an org's own overrides are not listed).
func (h *UsageHandler) Prices(w http.ResponseWriter, r *http.Request) {
	v := h.viewer(r)
	out := []priceView{}
	if h.showCost || v.admin() {
		out = CurrentPrices(h.book, time.Now())
	}
	RespondJSON(w, http.StatusOK, out)
}

// CurrentPrices is the newest platform price of each provider/model at now.
func CurrentPrices(book *usage.Book, now time.Time) []priceView {
	best := map[string]usage.Price{}
	var order []string
	for _, p := range book.All() {
		if p.OrgID != nil || p.EffectiveFrom.After(now) {
			continue
		}
		key := p.Provider + ":" + p.Model
		cur, ok := best[key]
		if !ok {
			order = append(order, key)
		}
		if !ok || p.EffectiveFrom.After(cur.EffectiveFrom) {
			best[key] = p
		}
	}
	out := make([]priceView, 0, len(order))
	for _, k := range order {
		p := best[k]
		out = append(out, priceView{Provider: p.Provider, Model: p.Model, ModelType: p.ModelType,
			InputPerM: p.InputPerM, CachedInputPerM: p.CachedInputPerM, OutputPerM: p.OutputPerM,
			UnitPrice: p.UnitPrice, UnitType: p.UnitType, SelfHosted: p.SelfHosted,
			EffectiveFrom: p.EffectiveFrom, SourceURL: p.SourceURL})
	}
	return out
}

// Export handles GET /usage/export?format=csv with the events filters.
func (h *UsageHandler) Export(w http.ResponseWriter, r *http.Request) {
	f, v, ok := h.filter(w, r)
	if !ok {
		return
	}
	if fm := r.URL.Query().Get("format"); fm != "" && fm != "csv" {
		RespondError(w, http.StatusBadRequest, "only format=csv is supported")
		return
	}
	cost := h.showCost || v.admin()
	loc, _ := time.LoadLocation(f.TZ)
	name := fmt.Sprintf("jobshout-usage-%s-to-%s.csv", f.From.In(loc).Format("2006-01-02"), f.To.In(loc).Format("2006-01-02"))
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	cw := csv.NewWriter(w)
	head := []string{"date_time", "user", "feature", "action", "what_happened", "agent", "item", "status",
		"duration_ms", "models", "ai_calls", "input_tokens", "output_tokens", "units", "unit_type"}
	if cost {
		head = append(head, "cost_usd", "cost_gbp", "cost_note")
	}
	_ = cw.Write(head)
	err := h.repo.ExportRows(r.Context(), f, func(e usage.EventRow, t usage.CallTotals) error {
		dur := ""
		if e.DurationMs != nil {
			dur = strconv.Itoa(*e.DurationMs)
		}
		row := []string{e.CreatedAt.In(loc).Format("2006-01-02 15:04:05"), e.UserName, e.Feature, e.Action,
			csvSafe(e.Description), e.AgentName, csvSafe(e.ResourceName), e.Status, dur,
			strings.Join(e.Models, "; "), strconv.Itoa(e.AICalls),
			strconv.FormatInt(t.InputTokens, 10), strconv.FormatInt(t.OutputTokens, 10),
			strconv.FormatFloat(t.Units, 'f', -1, 64), t.UnitType}
		if cost {
			note := ""
			if e.CostUnknown {
				note = "some calls have no price"
			}
			row = append(row, strconv.FormatFloat(*e.Cost.USD, 'f', 6, 64), strconv.FormatFloat(*e.Cost.GBP, 'f', 6, 64), note)
		}
		if err := cw.Write(row); err != nil {
			return err
		}
		cw.Flush()
		return cw.Error()
	})
	if err != nil {
		// Headers are sent; end the file with a marker rather than a JSON error.
		_ = cw.Write([]string{"# export stopped early: " + err.Error()})
	}
	cw.Flush()
}

// csvSafe stops a spreadsheet from reading user text as a formula.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

var moneyType = reflect.TypeOf(usage.Money{})

// HideMoney nulls every usage.Money reachable from v (a pointer, slice or
// map of report types), so a viewer who may not see provider cost gets none.
func HideMoney(v any) { hide(reflect.ValueOf(v)) }

func hide(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			hide(v.Elem())
		}
	case reflect.Struct:
		if v.Type() == moneyType {
			if v.CanSet() {
				v.Set(reflect.Zero(moneyType))
			}
			return
		}
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				hide(v.Field(i))
			}
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			hide(v.Index(i))
		}
	case reflect.Map:
		if v.Type().Elem() == moneyType {
			for _, k := range v.MapKeys() {
				v.SetMapIndex(k, reflect.Zero(moneyType))
			}
			return
		}
		for _, k := range v.MapKeys() {
			// Map values aren't addressable: copy, hide, store back.
			cp := reflect.New(v.Type().Elem()).Elem()
			cp.Set(v.MapIndex(k))
			hide(cp)
			v.SetMapIndex(k, cp)
		}
	}
}
