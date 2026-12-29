package phone

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/push"
)

// What a push to an app is about, as its "kind".
const (
	appCall   = "phone_call"
	appMissed = "phone_missed"
	appOver   = "phone_over"
)

var errVoIPToken = errors.New("not a VoIP push token")

// An iPhone's token, in hex.
var voipToken = regexp.MustCompile(`^[0-9a-f]{32,512}$`)

// APNs is what rings iPhones (push.APNs).
type APNs interface {
	Push(ctx context.Context, p push.APNsPush) error
}

// Apps rings the JobShout apps while they are closed: iPhones through PushKit,
// Android phones through FCM. Either may be missing: those phones then ring
// only while the app is open.
type Apps struct {
	pool *pgxpool.Pool
	apns APNs
	fcm  push.Sender
	log  *zap.Logger
}

// LoadApps reads the providers' settings. It is nil unless PHONE_APPS_ENABLED
// is true: the apps then have no phone. A provider with bad settings is off.
func LoadApps(pool *pgxpool.Pool, log *zap.Logger) *Apps {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("PHONE_APPS_ENABLED")), "true") {
		return nil
	}
	a := &Apps{pool: pool, log: log}
	if s, err := push.LoadAPNs(); err != nil {
		log.Error("phone: closed iPhones will not ring", zap.Error(err))
	} else if s != nil {
		a.apns = s
	}
	if s, err := push.LoadFCM(); err != nil {
		log.Error("phone: closed Android phones will not ring", zap.Error(err))
	} else if s != nil {
		a.fcm = s
	}
	log.Info("phone: apps", zap.Bool("rings_closed_iphone", a.apns != nil), zap.Bool("rings_closed_android", a.fcm != nil))
	return a
}

// Add makes a signed-in app ring for its user while closed. token is the
// iPhone's; an Android phone has none of its own.
func (a *Apps) Add(ctx context.Context, user, device uuid.UUID, token string, sandbox bool) error {
	token = strings.ToLower(strings.TrimSpace(token))
	if token != "" && !voipToken.MatchString(token) {
		return errVoIPToken
	}
	return pgx.BeginFunc(ctx, a.pool, func(tx pgx.Tx) error {
		// The same phone after signing in again is a new device.
		if token != "" {
			if _, err := tx.Exec(ctx, `DELETE FROM phone_devices WHERE voip_token = $1 AND device_id <> $2`, token, device); err != nil {
				return fmt.Errorf("phone: adding a phone: %w", err)
			}
		}
		tag, err := tx.Exec(ctx, `INSERT INTO phone_devices (device_id, voip_token, sandbox)
			SELECT id, NULLIF($3, ''), $4 FROM devices WHERE id = $1 AND user_id = $2 AND (platform = 'ios') = ($3 <> '')
			ON CONFLICT (device_id) DO UPDATE SET voip_token = EXCLUDED.voip_token, sandbox = EXCLUDED.sandbox`, device, user, token, sandbox)
		if err != nil {
			return fmt.Errorf("phone: adding a phone: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// Remove stops a phone of someone's from ringing while closed.
func (a *Apps) Remove(ctx context.Context, user, device uuid.UUID) error {
	if _, err := a.pool.Exec(ctx, `DELETE FROM phone_devices p USING devices d
		WHERE p.device_id = $1 AND d.id = p.device_id AND d.user_id = $2`, device, user); err != nil {
		return fmt.Errorf("phone: removing a phone: %w", err)
	}
	return nil
}

// Of the phones that ring, those there is a way to: $1 iPhones, $2 Android.
const ringable = `phone_devices p JOIN devices d ON d.id = p.device_id
	AND (($1 AND p.voip_token IS NOT NULL) OR ($2 AND d.push_provider = '` + model.PushProviderFCM + `' AND COALESCE(d.push_token, '') <> ''))`

// Reachable is who of a workspace has a phone that rings while closed.
func (a *Apps) Reachable(ctx context.Context, org uuid.UUID) (map[uuid.UUID]bool, error) {
	rows, err := a.pool.Query(ctx, `SELECT DISTINCT u.id FROM `+ringable+` JOIN users u ON u.id = d.user_id WHERE u.org_id = $3`, a.apns != nil, a.fcm != nil, org)
	if err != nil {
		return nil, fmt.Errorf("phone: reachable by app: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	out := map[uuid.UUID]bool{}
	for _, id := range ids {
		out[id] = true
	}
	return out, err
}

type appPhone struct {
	device  uuid.UUID
	voip    string
	sandbox bool
	// For notifications, if the app may show them.
	alert, provider string
	alertSandbox    bool
}

// Send tells all of someone's phones.
func (a *Apps) Send(ctx context.Context, user uuid.UUID, n Notice, ttl time.Duration) {
	rows, err := a.pool.Query(ctx, `SELECT d.id, COALESCE(p.voip_token, ''), p.sandbox, COALESCE(d.push_token, ''), d.push_provider,
		COALESCE(d.push_environment, '') = 'sandbox' FROM `+ringable+` WHERE d.user_id = $3`, a.apns != nil, a.fcm != nil, user)
	if err != nil {
		a.log.Error("phone: finding phones to ring", zap.Error(err))
		return
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (p appPhone, err error) {
		return p, row.Scan(&p.device, &p.voip, &p.sandbox, &p.alert, &p.provider, &p.alertSandbox)
	})
	if err != nil {
		a.log.Error("phone: finding phones to ring", zap.Error(err))
		return
	}
	for _, p := range all {
		go func() {
			err := a.send(ctx, p, n, ttl)
			if errors.Is(err, push.ErrUnregistered) {
				_, err = a.pool.Exec(ctx, `DELETE FROM phone_devices WHERE device_id = $1`, p.device)
			}
			if err != nil {
				a.log.Warn("phone: ringing a phone", zap.String("kind", n.Kind), zap.Error(err))
			}
		}()
	}
}

func (a *Apps) send(ctx context.Context, p appPhone, n Notice, ttl time.Duration) error {
	title, body := n.Name, "JobShout call"
	kind := appCall
	switch n.Kind {
	case noticeMissed:
		kind, title, body = appMissed, "Missed call", n.Name
	case noticeOver:
		kind = appOver
	}
	if p.voip == "" {
		data := map[string]string{"kind": kind, "call": n.Call.String(), "name": n.Name}
		if n.AI {
			data["ai"] = "true"
		}
		return a.fcm.Send(ctx, p.alert, push.Message{Title: title, Body: body, Data: data, TTL: ttl})
	}
	switch n.Kind {
	case noticeCall:
		// iOS stops waking an app that is woken for anything but a call to show,
		// so this is all that goes this way. Apple wants it now or not at all: a
		// phone that gets it late would ring for a call that is over.
		return a.apns.Push(ctx, push.APNsPush{Token: p.voip, Sandbox: p.sandbox, VoIP: true,
			Payload: map[string]any{"kind": kind, "call": n.Call, "name": n.Name, "ai": n.AI}})
	case noticeMissed:
		if p.alert == "" || p.provider != model.PushProviderAPNs {
			return nil
		}
		err := a.apns.Push(ctx, push.APNsPush{Token: p.alert, Sandbox: p.alertSandbox, TTL: ttl, Payload: map[string]any{
			"aps":  map[string]any{"alert": map[string]string{"title": title, "body": body}, "sound": "default", "thread-id": "phone"},
			"type": kind, "call": n.Call,
		}})
		if errors.Is(err, push.ErrUnregistered) {
			return nil // that is the token for notifications: it still rings
		}
		return err
	}
	return nil // over: the app it woke has a line, and hears it there
}

// ── the routes ──

// UseApps lets the JobShout apps have a phone. Nil leaves them without.
func (h *Handler) UseApps(a *Apps) {
	if a != nil {
		h.apps = a
		h.hub.Wake(a)
	}
}

func (h *Handler) appsOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.apps == nil {
			h.reply(w, nil, ErrNotFound)
			return
		}
		next(w, r)
	}
}

// app tells an app that it has a phone: one that is off answers 404.
func (h *Handler) app(w http.ResponseWriter, _ *http.Request) {
	h.reply(w, map[string]bool{"enabled": true}, nil)
}

func (h *Handler) addDevice(w http.ResponseWriter, r *http.Request) {
	_, user, err := who(r)
	device, idErr := uuid.Parse(chi.URLParam(r, "deviceID"))
	if err == nil && idErr != nil {
		err = ErrNotFound
	}
	var in struct {
		Token   string `json:"voip_token"`
		Sandbox bool   `json:"sandbox"`
	}
	if err == nil && json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in) != nil {
		err = errVoIPToken
	}
	if err == nil {
		err = h.apps.Add(r.Context(), user, device, in.Token, in.Sandbox)
	}
	h.reply(w, map[string]bool{"ok": true}, err)
}

func (h *Handler) removeDevice(w http.ResponseWriter, r *http.Request) {
	_, user, err := who(r)
	device, idErr := uuid.Parse(chi.URLParam(r, "deviceID"))
	if err == nil && idErr != nil {
		err = ErrNotFound
	}
	if err == nil {
		err = h.apps.Remove(r.Context(), user, device)
	}
	h.reply(w, map[string]bool{"ok": true}, err)
}
