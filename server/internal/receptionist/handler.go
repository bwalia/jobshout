package receptionist

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/middleware"
)

// Handler serves the receptionist's settings and history to signed-in users
// (Routes), and live calls to voice-service (VoiceRoutes).
type Handler struct{ svc *Service }

// NewHandler builds the handler.
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// Routes mounts the signed-in routes. All of them, reads included, sit behind
// the permission main passes in: calls and transcripts are personal data, so
// being able to see agents is not enough.
func (h *Handler) Routes(r chi.Router) {
	r.Use(h.allowedOnly)
	r.Get("/status", h.status)
	r.Get("/usage", h.usage)
	r.Get("/alert-channels", h.alertChannels)
	r.Get("/businesses", h.listBusinesses)
	r.Post("/businesses", h.createBusiness)
	r.Route("/businesses/{businessID}", func(r chi.Router) {
		r.Get("/", h.getBusiness)
		r.Put("/", h.updateBusiness)
		r.Delete("/", h.deleteBusiness)
		r.Get("/numbers", h.listNumbers)
		r.Post("/numbers", h.addNumber)
		r.Delete("/numbers/{id}", h.deleteNumber)
		r.Get("/setup", h.setup)
		r.Post("/talk", h.talkTicket)
		r.Get("/link", h.getLink)
		r.Post("/link", h.newLink)
		r.Delete("/link", h.deleteLink)
		r.Get("/transfers", h.listTransfers)
		r.Post("/transfers", h.saveTransfer)
		r.Put("/transfers/{id}", h.saveTransfer)
		r.Delete("/transfers/{id}", h.deleteTransfer)
		r.Get("/entries", h.listEntries)
		r.Post("/entries", h.saveEntry)
		r.Put("/entries/{id}", h.saveEntry)
		r.Delete("/entries/{id}", h.deleteEntry)
		r.Get("/quotes", h.listQuotes)
		r.Post("/quotes", h.saveQuote)
		r.Put("/quotes/{id}", h.saveQuote)
		r.Delete("/quotes/{id}", h.deleteQuote)
		r.Get("/calls", h.listCalls)
		r.Get("/calls/{id}", h.getCall)
		r.Delete("/calls/{id}", h.deleteCall)
		r.Get("/messages", h.listMessages)
		r.Get("/leads", h.listLeads)
		r.Get("/leads/{id}", h.getLead)
		r.Put("/leads/{id}", h.updateLead)
		r.Delete("/leads/{id}", h.deleteLead)
		r.Post("/leads/{id}/crm", h.syncLead)
		r.Get("/crm", h.checkCRM)
	})
}

// allowedOnly answers "not found" in workspaces the receptionist is not
// switched on for, as if it did not exist.
func (h *Handler) allowedOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o, err := org(r)
		if err != nil || !h.svc.Allowed(o) {
			h.fail(w, ErrNotFound)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// VoiceRoutes mounts what voice-service calls. They are outside the user
// login: starting a call needs the service's signed token, and everything
// after that the call's own token. A browser has a ticket instead.
func (h *Handler) VoiceRoutes(r chi.Router) {
	r.Post("/calls", h.startCall)
	r.Post("/turn", h.turn)
	r.Post("/note", h.note)
	r.Post("/end", h.end)
	r.Get("/talk", h.talk) // from a browser, with a ticket
}

func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	status, msg := http.StatusInternalServerError, "something went wrong"
	var inv *InvalidError
	switch {
	case errors.As(err, &inv):
		status, msg = http.StatusBadRequest, inv.Msg
	case errors.Is(err, ErrNotFound):
		status, msg = http.StatusNotFound, "not found"
	case errors.Is(err, ErrConflict):
		status, msg = http.StatusConflict, "that name or number is already in use"
	case errors.Is(err, ErrCallEnded):
		status, msg = http.StatusConflict, ErrCallEnded.Error()
	case errors.Is(err, errBusy):
		status, msg = http.StatusTooManyRequests, errBusy.Error()
	case errors.Is(err, errToken):
		status, msg = http.StatusUnauthorized, errToken.Error()
	default:
		h.svc.log.Error("receptionist: request failed", zap.Error(err))
	}
	respond(w, status, map[string]string{"error": msg})
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(v); err != nil {
		respond(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return false
	}
	return true
}

// ─── Settings and history ───────────────────────────────────────────────────

func org(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(middleware.GetOrgID(r.Context()))
	if err != nil || id == uuid.Nil {
		return uuid.Nil, ErrNotFound
	}
	return id, nil
}

// scope is the caller's org and the business in the path. That the business
// is theirs is settled by every query, which matches both.
func scope(r *http.Request) (Scope, error) {
	o, err := org(r)
	if err != nil {
		return Scope{}, err
	}
	b, err := uuid.Parse(chi.URLParam(r, "businessID"))
	if err != nil {
		return Scope{}, ErrNotFound
	}
	return Scope{OrgID: o, BusinessID: b}, nil
}

func pathID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return uuid.Nil, ErrNotFound
	}
	return id, nil
}

// optionalID is the id in the path, or none on a route without one.
func optionalID(r *http.Request) (uuid.UUID, error) {
	if chi.URLParam(r, "id") == "" {
		return uuid.Nil, nil
	}
	return pathID(r)
}

func userID(r *http.Request) *uuid.UUID {
	if u, err := uuid.Parse(middleware.GetUserID(r.Context())); err == nil {
		return &u
	}
	return nil
}

func (h *Handler) reply(w http.ResponseWriter, status int, v any, err error) {
	if err != nil {
		h.fail(w, err)
		return
	}
	respond(w, status, v)
}

func (h *Handler) status(w http.ResponseWriter, _ *http.Request) {
	respond(w, http.StatusOK, h.svc.Status())
}

func (h *Handler) usage(w http.ResponseWriter, r *http.Request) {
	o, err := org(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	month := h.svc.now().UTC()
	if v := r.URL.Query().Get("month"); v != "" {
		if month, err = time.Parse("2006-01", v); err != nil {
			h.fail(w, invalid("month must be YYYY-MM"))
			return
		}
	}
	list, err := h.svc.UsageFor(r.Context(), o, month)
	h.reply(w, http.StatusOK, map[string]any{"month": month.Format("2006-01"), "businesses": list}, err)
}

func (h *Handler) listBusinesses(w http.ResponseWriter, r *http.Request) {
	o, err := org(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	list, err := h.svc.store.ListBusinesses(r.Context(), o)
	h.reply(w, http.StatusOK, list, err)
}

func (h *Handler) createBusiness(w http.ResponseWriter, r *http.Request) {
	o, err := org(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	b := Business{GreetByName: true}
	if !decode(w, r, &b) {
		return
	}
	b.ID, b.OrgID = uuid.Nil, o
	err = h.svc.SaveBusiness(r.Context(), &b, userID(r))
	h.reply(w, http.StatusCreated, b, err)
}

func (h *Handler) getBusiness(w http.ResponseWriter, r *http.Request) {
	s, err := scope(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	b, err := h.svc.store.GetBusiness(r.Context(), s)
	h.reply(w, http.StatusOK, b, err)
}

// updateBusiness changes the fields sent and leaves the rest.
func (h *Handler) updateBusiness(w http.ResponseWriter, r *http.Request) {
	s, err := scope(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	b, err := h.svc.store.GetBusiness(r.Context(), s)
	if err != nil {
		h.fail(w, err)
		return
	}
	// A channel deleted since would otherwise block every later save.
	if err := h.svc.dropGoneChannels(r.Context(), b); err != nil {
		h.fail(w, err)
		return
	}
	// Lists are replaced whole: decoding over the old one would mix the two.
	hours, days := b.Hours, b.SpecialDays
	b.Hours, b.SpecialDays = nil, nil
	if !decode(w, r, b) {
		return
	}
	if b.Hours == nil {
		b.Hours = hours
	}
	if b.SpecialDays == nil {
		b.SpecialDays = days
	}
	b.ID, b.OrgID = s.BusinessID, s.OrgID
	err = h.svc.SaveBusiness(r.Context(), b, nil)
	h.reply(w, http.StatusOK, b, err)
}

func (h *Handler) deleteBusiness(w http.ResponseWriter, r *http.Request) {
	s, err := scope(r)
	if err == nil {
		err = h.svc.store.DeleteBusiness(r.Context(), s)
	}
	h.reply(w, http.StatusNoContent, nil, err)
}

// inBusiness runs f once the business is known to be the caller's, so an
// empty list never stands in for "not yours".
func (h *Handler) inBusiness(w http.ResponseWriter, r *http.Request, f func(Scope) (any, error)) {
	s, err := scope(r)
	if err == nil {
		_, err = h.svc.store.GetBusiness(r.Context(), s)
	}
	if err != nil {
		h.fail(w, err)
		return
	}
	v, err := f(s)
	h.reply(w, http.StatusOK, v, err)
}

func (h *Handler) listNumbers(w http.ResponseWriter, r *http.Request) {
	h.inBusiness(w, r, func(s Scope) (any, error) { return h.svc.store.ListNumbers(r.Context(), s) })
}

func (h *Handler) addNumber(w http.ResponseWriter, r *http.Request) {
	var n Number
	if !decode(w, r, &n) {
		return
	}
	h.inBusiness(w, r, func(s Scope) (any, error) { return &n, h.svc.AddNumber(r.Context(), s, &n) })
}

func (h *Handler) deleteNumber(w http.ResponseWriter, r *http.Request) {
	h.inBusiness(w, r, func(s Scope) (any, error) {
		id, err := pathID(r)
		if err != nil {
			return nil, err
		}
		return map[string]bool{"deleted": true}, h.svc.store.DeleteNumber(r.Context(), s, id)
	})
}

func (h *Handler) setup(w http.ResponseWriter, r *http.Request) {
	h.inBusiness(w, r, func(s Scope) (any, error) { return h.svc.SetupOf(r.Context(), s) })
}

func (h *Handler) listTransfers(w http.ResponseWriter, r *http.Request) {
	h.inBusiness(w, r, func(s Scope) (any, error) { return h.svc.store.ListTransfers(r.Context(), s) })
}

// saveTransfer serves POST (no id in the path) and PUT.
func (h *Handler) saveTransfer(w http.ResponseWriter, r *http.Request) {
	var t Transfer
	if !decode(w, r, &t) {
		return
	}
	h.inBusiness(w, r, func(s Scope) (any, error) {
		id, err := optionalID(r)
		if err != nil {
			return nil, err
		}
		t.ID = id
		return &t, h.svc.SaveTransfer(r.Context(), s, &t)
	})
}

func (h *Handler) deleteTransfer(w http.ResponseWriter, r *http.Request) {
	h.inBusiness(w, r, func(s Scope) (any, error) {
		id, err := pathID(r)
		if err != nil {
			return nil, err
		}
		return map[string]bool{"deleted": true}, h.svc.store.DeleteTransfer(r.Context(), s, id)
	})
}

func (h *Handler) listEntries(w http.ResponseWriter, r *http.Request) {
	h.inBusiness(w, r, func(s Scope) (any, error) { return h.svc.store.ListEntries(r.Context(), s) })
}

// saveEntry serves POST (no id in the path) and PUT. An entry is replaced
// whole, and is approved only when the request says so.
func (h *Handler) saveEntry(w http.ResponseWriter, r *http.Request) {
	e := Entry{Offered: true}
	if !decode(w, r, &e) {
		return
	}
	h.inBusiness(w, r, func(s Scope) (any, error) {
		id, err := optionalID(r)
		if err != nil {
			return nil, err
		}
		e.ID = id
		return &e, h.svc.SaveEntry(r.Context(), s, &e, userID(r))
	})
}

func (h *Handler) deleteEntry(w http.ResponseWriter, r *http.Request) {
	h.inBusiness(w, r, func(s Scope) (any, error) {
		id, err := pathID(r)
		if err != nil {
			return nil, err
		}
		return map[string]bool{"deleted": true}, h.svc.store.DeleteEntry(r.Context(), s, id)
	})
}

func (h *Handler) listQuotes(w http.ResponseWriter, r *http.Request) {
	h.inBusiness(w, r, func(s Scope) (any, error) { return h.svc.store.ListQuotes(r.Context(), s) })
}

// saveQuote serves POST (no id in the path) and PUT. Like an entry, a quote is
// replaced whole, and is approved only when the request says so.
func (h *Handler) saveQuote(w http.ResponseWriter, r *http.Request) {
	var q Quote
	if !decode(w, r, &q) {
		return
	}
	h.inBusiness(w, r, func(s Scope) (any, error) {
		id, err := optionalID(r)
		if err != nil {
			return nil, err
		}
		q.ID = id
		return &q, h.svc.SaveQuote(r.Context(), s, &q, userID(r))
	})
}

func (h *Handler) deleteQuote(w http.ResponseWriter, r *http.Request) {
	h.inBusiness(w, r, func(s Scope) (any, error) {
		id, err := pathID(r)
		if err != nil {
			return nil, err
		}
		return map[string]bool{"deleted": true}, h.svc.store.DeleteQuote(r.Context(), s, id)
	})
}

func limit(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || n < 1 {
		return 50
	}
	return min(n, 200)
}

func (h *Handler) alertChannels(w http.ResponseWriter, r *http.Request) {
	o, err := org(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	list, err := h.svc.AlertChannels(r.Context(), o)
	h.reply(w, http.StatusOK, list, err)
}

// listCalls is the call history, newest first. ?before=<started_at of the
// last one> is the next page; ?outcome= narrows it.
func (h *Handler) listCalls(w http.ResponseWriter, r *http.Request) {
	h.inBusiness(w, r, func(s Scope) (any, error) {
		f := CallFilter{Limit: limit(r), Outcome: r.URL.Query().Get("outcome")}
		if v := r.URL.Query().Get("before"); v != "" {
			t, err := time.Parse(time.RFC3339Nano, v)
			if err != nil {
				return nil, invalid("before must be a date and time")
			}
			f.Before = &t
		}
		return h.svc.Calls(r.Context(), s, f)
	})
}

// withID is inBusiness for something in the business, named in the path.
func (h *Handler) withID(w http.ResponseWriter, r *http.Request, f func(Scope, uuid.UUID) (any, error)) {
	h.inBusiness(w, r, func(s Scope) (any, error) {
		id, err := pathID(r)
		if err != nil {
			return nil, err
		}
		return f(s, id)
	})
}

func (h *Handler) deleteCall(w http.ResponseWriter, r *http.Request) {
	h.withID(w, r, func(s Scope, id uuid.UUID) (any, error) {
		return map[string]bool{"deleted": true}, h.svc.store.DeleteCall(r.Context(), s, id)
	})
}

func (h *Handler) listLeads(w http.ResponseWriter, r *http.Request) {
	h.inBusiness(w, r, func(s Scope) (any, error) {
		return h.svc.store.ListLeads(r.Context(), s, r.URL.Query().Get("status"), limit(r))
	})
}

func (h *Handler) getLead(w http.ResponseWriter, r *http.Request) {
	h.withID(w, r, func(s Scope, id uuid.UUID) (any, error) {
		l, err := h.svc.store.GetLead(r.Context(), s, id)
		if err != nil {
			return nil, err
		}
		calls, err := h.svc.store.ListCalls(r.Context(), s, CallFilter{Limit: limit(r), LeadID: &id})
		return map[string]any{"lead": l, "calls": calls}, err
	})
}

// updateLead changes the fields sent: name, email and status.
func (h *Handler) updateLead(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name, Email, Status *string }
	if !decode(w, r, &in) {
		return
	}
	h.withID(w, r, func(s Scope, id uuid.UUID) (any, error) {
		l, err := h.svc.store.GetLead(r.Context(), s, id)
		if err != nil {
			return nil, err
		}
		for to, v := range map[*string]*string{&l.Name: in.Name, &l.Email: in.Email, &l.Status: in.Status} {
			if v != nil {
				*to = *v
			}
		}
		return l, h.svc.SaveLead(r.Context(), s, l)
	})
}

// deleteLead removes a person and all their calls, as when they ask us to.
func (h *Handler) deleteLead(w http.ResponseWriter, r *http.Request) {
	h.withID(w, r, func(s Scope, id uuid.UUID) (any, error) {
		return map[string]bool{"deleted": true}, h.svc.store.DeleteLead(r.Context(), s, id)
	})
}

func (h *Handler) syncLead(w http.ResponseWriter, r *http.Request) {
	h.withID(w, r, func(s Scope, id uuid.UUID) (any, error) {
		n, err := h.svc.SyncLead(r.Context(), s, id)
		return map[string]int{"queued": n}, err
	})
}

func (h *Handler) checkCRM(w http.ResponseWriter, r *http.Request) {
	h.inBusiness(w, r, func(s Scope) (any, error) { return h.svc.CheckCRM(r.Context(), s) })
}

func (h *Handler) getCall(w http.ResponseWriter, r *http.Request) {
	h.inBusiness(w, r, func(s Scope) (any, error) {
		id, err := pathID(r)
		if err != nil {
			return nil, err
		}
		c, err := h.svc.store.GetCall(r.Context(), s, id)
		if err != nil {
			return nil, err
		}
		turns, err := h.svc.store.ListTurns(r.Context(), s, id)
		if err != nil {
			return nil, err
		}
		msgs, err := h.svc.store.CallMessages(r.Context(), s, id)
		if err != nil {
			return nil, err
		}
		sent, err := h.svc.store.ListDeliveries(r.Context(), s, id)
		return map[string]any{"call": c, "turns": turns, "messages": msgs, "deliveries": sent}, err
	})
}

func (h *Handler) listMessages(w http.ResponseWriter, r *http.Request) {
	h.inBusiness(w, r, func(s Scope) (any, error) { return h.svc.store.ListMessages(r.Context(), s, limit(r)) })
}

// ─── Live calls ─────────────────────────────────────────────────────────────

func bearer(r *http.Request) string {
	t, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return t
}

func (h *Handler) startCall(w http.ResponseWriter, r *http.Request) {
	if !h.svc.cfg.Enabled() {
		h.fail(w, ErrNotFound)
		return
	}
	if err := checkServiceToken(h.svc.cfg.VoiceSecret, bearer(r)); err != nil {
		h.fail(w, err)
		return
	}
	var req StartRequest
	if !decode(w, r, &req) {
		return
	}
	res, err := h.svc.StartCall(r.Context(), req)
	h.reply(w, http.StatusCreated, res, err)
}

func (h *Handler) claims(w http.ResponseWriter, r *http.Request) (*callClaims, bool) {
	if !h.svc.cfg.Enabled() {
		h.fail(w, ErrNotFound)
		return nil, false
	}
	c, err := parseCallToken(h.svc.cfg.VoiceSecret, bearer(r))
	if err != nil {
		h.fail(w, err)
		return nil, false
	}
	return c, true
}

// turn streams events as JSON lines. Closing the request (the caller spoke
// over the reply) stops the model.
func (h *Handler) turn(w http.ResponseWriter, r *http.Request) {
	c, ok := h.claims(w, r)
	if !ok {
		return
	}
	var req TurnRequest
	if !decode(w, r, &req) {
		return
	}
	rc := http.NewResponseController(w)
	started := false
	enc := json.NewEncoder(w)
	err := h.svc.Turn(r.Context(), c.scope(), c.Call, req, func(e Event) error {
		if r.Context().Err() != nil {
			return r.Context().Err()
		}
		if !started {
			w.Header().Set("Content-Type", "application/x-ndjson")
			w.Header().Set("X-Accel-Buffering", "no")
			started = true
		}
		if err := enc.Encode(e); err != nil {
			return err
		}
		return rc.Flush()
	})
	if err != nil && r.Context().Err() == nil {
		if started {
			_ = enc.Encode(Event{Type: "error"})
			h.svc.log.Error("receptionist: turn failed", zap.String("call_id", c.Call.String()), zap.Error(err))
			return
		}
		h.fail(w, err)
	}
}

func (h *Handler) note(w http.ResponseWriter, r *http.Request) {
	c, ok := h.claims(w, r)
	if !ok {
		return
	}
	var req NoteRequest
	if !decode(w, r, &req) {
		return
	}
	h.reply(w, http.StatusOK, map[string]bool{"ok": true}, h.svc.Note(r.Context(), c.scope(), c.Call, req))
}

func (h *Handler) end(w http.ResponseWriter, r *http.Request) {
	c, ok := h.claims(w, r)
	if !ok {
		return
	}
	var req struct {
		Reason string `json:"reason"`
	}
	if !decode(w, r, &req) {
		return
	}
	h.reply(w, http.StatusOK, map[string]bool{"ok": true}, h.svc.EndCall(r.Context(), c.scope(), c.Call, req.Reason))
}
