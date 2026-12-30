package gpuprice

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/middleware"
)

const (
	maxRuns    = 60
	maxPoints  = 90
	maxChanges = 200
)

// Handler serves the agent's tab.
type Handler struct{ svc *Service }

// NewHandler builds a Handler.
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// Routes mounts the tab's API. mayDecide guards approving and rejecting.
func (h *Handler) Routes(r chi.Router, mayDecide func(http.Handler) http.Handler) {
	r.Use(h.allowedOnly)
	r.Get("/latest", h.latest)
	r.Get("/runs", h.runs)
	r.Post("/runs", h.start)
	r.Get("/products/{productID}/history", h.history)
	r.Get("/changes", h.changes)
	r.With(mayDecide).Post("/changes/{changeID}/approve", h.decide(true))
	r.With(mayDecide).Post("/changes/{changeID}/reject", h.decide(false))
}

func orgOf(r *http.Request) uuid.UUID {
	id, _ := uuid.Parse(middleware.GetOrgID(r.Context()))
	return id
}

func (h *Handler) allowedOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.svc.Allowed(orgOf(r)) {
			respond(w, http.StatusNotFound, map[string]string{"error": "not found"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// answer sends v, or the error in words the user can act on.
func (h *Handler) answer(w http.ResponseWriter, v any, err error) {
	var refused *RefusedError
	switch {
	case err == nil:
		respond(w, http.StatusOK, v)
	case errors.Is(err, ErrNotConnected):
		respond(w, http.StatusConflict, map[string]string{"error": ErrNotConnected.Error()})
	case errors.As(err, &refused):
		// The shop's own "no" keeps its status; its login failing is not the user's login failing.
		status := http.StatusBadGateway
		if s := refused.Status; s == http.StatusNotFound || s == http.StatusConflict || s == http.StatusUnprocessableEntity {
			status = s
		}
		respond(w, status, map[string]string{"error": refused.Message})
	default:
		h.svc.log.Error("gpu prices", zap.Error(err))
		respond(w, http.StatusBadGateway, map[string]string{"error": "could not reach the shop's prices; try again in a minute"})
	}
}

func (h *Handler) latest(w http.ResponseWriter, r *http.Request) {
	run, err := h.svc.store.LatestRun(r.Context(), orgOf(r))
	h.answer(w, map[string]any{"run": run}, err)
}

func (h *Handler) runs(w http.ResponseWriter, r *http.Request) {
	runs, err := h.svc.store.ListRuns(r.Context(), orgOf(r), maxRuns)
	h.answer(w, map[string]any{"runs": runs}, err)
}

func (h *Handler) history(w http.ResponseWriter, r *http.Request) {
	points, err := h.svc.store.History(r.Context(), orgOf(r), chi.URLParam(r, "productID"), maxPoints)
	h.answer(w, map[string]any{"points": points}, err)
}

func (h *Handler) start(w http.ResponseWriter, r *http.Request) {
	user, err := uuid.Parse(middleware.GetUserID(r.Context()))
	if err != nil {
		respond(w, http.StatusUnauthorized, map[string]string{"error": "sign in again"})
		return
	}
	run, err := h.svc.Run(r.Context(), RunRequest{OrgID: orgOf(r), UserID: &user, Source: SourcePerson})
	h.answer(w, map[string]any{"run": run}, err)
}

func (h *Handler) changes(w http.ResponseWriter, r *http.Request) {
	list, err := h.svc.shop.Changes(r.Context(), orgOf(r), r.URL.Query().Get("status"), maxChanges)
	h.answer(w, map[string]any{"changes": list}, err)
}

func (h *Handler) decide(approve bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := uuid.Parse(chi.URLParam(r, "changeID"))
		if err != nil {
			respond(w, http.StatusBadRequest, map[string]string{"error": "invalid price change"})
			return
		}
		user, err := uuid.Parse(middleware.GetUserID(r.Context()))
		if err != nil {
			respond(w, http.StatusUnauthorized, map[string]string{"error": "sign in again"})
			return
		}
		var body struct {
			Note string `json:"note"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body); err != nil {
			respond(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
			return
		}
		change, err := h.svc.Decide(r.Context(), orgOf(r), user, id, approve, body.Note)
		h.answer(w, change, err)
	}
}
