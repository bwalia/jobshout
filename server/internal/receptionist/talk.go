package receptionist

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"go.uber.org/zap"
)

// Talking to the receptionist from the dashboard. The browser's sound goes
// through here to voice-service, which treats it like any call from the phone
// system: same speech, same answers, same history. Nothing is dialled.

// ticketTTL is how long after pressing the button a call can be started.
const ticketTTL = 30 * time.Second

// mintTicket lets a browser, which cannot send headers with a WebSocket, start
// one call to one business. Its login token never goes in a URL.
func mintTicket(secret string, s Scope, user uuid.UUID, guest string, now time.Time) (string, error) {
	return jwt.NewWithClaims(jwt.SigningMethodHS256, callClaims{
		Org: s.OrgID, Business: s.BusinessID, Call: uuid.New(), User: user, Guest: guest,
		RegisteredClaims: jwt.RegisteredClaims{
			Audience: jwt.ClaimStrings{audTalk}, IssuedAt: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(ticketTTL)),
		},
	}).SignedString([]byte(secret))
}

func parseTicket(secret, raw string) (*callClaims, error) {
	var c callClaims
	if err := parse(secret, raw, audTalk, &c); err != nil {
		return nil, err
	}
	if c.Org == uuid.Nil || c.Business == uuid.Nil || c.Call == uuid.Nil {
		return nil, errToken
	}
	return &c, nil
}

// talkNumber is the number a browser call is answered on.
func (s *Service) talkNumber(ctx context.Context, sc Scope) (*Business, string, error) {
	if !s.cfg.CanTalk() {
		return nil, "", invalid("talking from the browser is not set up on this server")
	}
	b, err := s.store.GetBusiness(ctx, sc)
	if err != nil {
		return nil, "", err
	}
	if !b.Enabled {
		return nil, "", invalid("press Start answering first")
	}
	numbers, err := s.store.ListNumbers(ctx, sc)
	if err != nil {
		return nil, "", err
	}
	if len(numbers) == 0 {
		return nil, "", invalid("add a number callers dial in Setup first")
	}
	return b, numbers[0].Number, nil
}

func (h *Handler) talkTicket(w http.ResponseWriter, r *http.Request) {
	h.inBusiness(w, r, func(s Scope) (any, error) {
		if _, _, err := h.svc.talkNumber(r.Context(), s); err != nil {
			return nil, err
		}
		var user uuid.UUID
		if u := userID(r); u != nil {
			user = *u
		}
		t, err := mintTicket(h.svc.cfg.VoiceSecret, s, user, "", h.svc.now())
		return map[string]string{"ticket": t}, err
	})
}

// Any origin may connect: what lets a page in is the ticket, not a cookie.
var talkUpgrader = websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

func (h *Handler) talk(w http.ResponseWriter, r *http.Request) {
	c, err := parseTicket(h.svc.cfg.VoiceSecret, r.URL.Query().Get("ticket"))
	if err == nil && !h.svc.Allowed(c.Org) {
		err = ErrNotFound
	}
	if err != nil {
		h.fail(w, err)
		return
	}
	b, number, err := h.svc.talkNumber(r.Context(), c.scope())
	if err != nil {
		h.fail(w, err)
		return
	}
	if c.Guest != "" {
		leave, err := h.svc.guests.enter(c.Business)
		if err != nil {
			h.fail(w, err)
			return
		}
		defer leave()
	}
	browser, err := talkUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return // Upgrade has answered
	}
	defer browser.Close()
	// Not the request's context: that ends after 30 seconds.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), time.Duration(b.MaxCallSeconds)*time.Second+time.Minute)
	defer cancel()
	// A channel is used once, so a ticket is too.
	channel := webChannel + c.Call.String()
	h.svc.webCallers.Store(channel, c.User)
	defer h.svc.webCallers.Delete(channel)
	outcome, to, _ := strings.Cut(h.svc.relay(ctx, browser, number, channel), ":"+personTarget)
	ended := map[string]string{"event": "ended", "outcome": outcome, "to": to}
	if person, err := uuid.Parse(to); err == nil && c.Guest != "" && h.svc.phone != nil {
		// A guest is not told who it is, only given a way to ring them.
		ended["to"], ended["line"] = "", h.svc.phone.GuestTicket(c.Org, c.Business, person, c.Guest)
	}
	_ = browser.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_ = browser.WriteJSON(ended)
	_ = browser.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
}

// relay carries sound both ways until either side leaves, and says how it
// ended: done, transfer, busy or failed. A transfer to someone in JobShout says
// who, for the browser to ring.
func (s *Service) relay(ctx context.Context, browser *websocket.Conn, number, channel string) string {
	base, err := url.Parse(s.cfg.VoiceURL)
	if err != nil {
		return "failed"
	}
	ws := *base
	ws.Scheme = "ws" + strings.TrimPrefix(base.Scheme, "http")
	ws.Path = strings.TrimRight(base.Path, "/") + "/media"
	ws.RawQuery = url.Values{"call": {number + "||" + channel}}.Encode()
	req, _ := http.NewRequest(http.MethodGet, base.String(), nil)
	req.SetBasicAuth(s.cfg.VoiceUser, s.cfg.VoicePassword)
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second, Subprotocols: []string{"media"}}
	voice, res, err := dialer.DialContext(ctx, ws.String(), req.Header)
	if err != nil {
		if res != nil && res.StatusCode == http.StatusServiceUnavailable {
			return "busy"
		}
		s.log.Warn("receptionist: voice service not reached", zap.Error(err))
		return "failed"
	}
	defer voice.Close()
	stop := context.AfterFunc(ctx, func() { voice.Close() })
	defer stop()

	// What the browser says. Closing voice ends the loop below.
	browser.SetReadLimit(16 << 10)
	go func() {
		defer voice.Close()
		for {
			_ = browser.SetReadDeadline(time.Now().Add(10 * time.Second))
			kind, data, err := browser.ReadMessage()
			if err != nil {
				return
			}
			_ = voice.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if err := voice.WriteMessage(kind, data); err != nil {
				return
			}
		}
	}()

	for {
		kind, data, err := voice.ReadMessage()
		if err != nil {
			break
		}
		if kind == websocket.TextMessage {
			var m struct {
				Command string `json:"command"`
			}
			if json.Unmarshal(data, &m) == nil && m.Command == "HANGUP" {
				break
			}
		}
		_ = browser.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if browser.WriteMessage(kind, data) != nil {
			break
		}
	}
	return s.voiceOutcome(ctx, base, channel)
}

// voiceOutcome asks how a call ended, as the phone system does.
func (s *Service) voiceOutcome(ctx context.Context, base *url.URL, channel string) string {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base.JoinPath("outcome", channel).String(), nil)
	if err != nil {
		return "failed"
	}
	req.SetBasicAuth(s.cfg.VoiceUser, s.cfg.VoicePassword)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "failed"
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 256))
	// A number they would be put through to stays here.
	o, to, _ := strings.Cut(string(body), ":")
	if o == "transfer" && strings.HasPrefix(to, personTarget) {
		return string(body)
	}
	switch o {
	case "done", "transfer":
		return o
	}
	return "failed"
}
