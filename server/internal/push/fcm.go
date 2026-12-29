package push

import (
	"bytes"
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	fcmScope      = "https://www.googleapis.com/auth/firebase.messaging"
	fcmSendBase   = "https://fcm.googleapis.com"
	fcmTokenURL   = "https://oauth2.googleapis.com/token"
	fcmEnvVar     = "FCM_SERVICE_ACCOUNT_JSON"
	fcmBaseEnvVar = "FCM_API_BASE"
	tokenLifetime = time.Hour
)

// FCM sends through Firebase Cloud Messaging's HTTP v1 API, authenticated as
// a Google service account (a JWT exchanged for a one-hour access token).
//
// Messages are data-only with high priority: the Android app builds the
// notification itself, so a tap behaves the same whether the app was open or
// not.
type FCM struct {
	projectID   string
	clientEmail string
	key         *rsa.PrivateKey
	tokenURL    string
	sendBase    string
	client      *http.Client

	mu      sync.Mutex
	access  string
	expires time.Time
}

type serviceAccount struct {
	Type        string `json:"type"`
	ProjectID   string `json:"project_id"`
	PrivateKey  string `json:"private_key"`
	ClientEmail string `json:"client_email"`
	TokenURI    string `json:"token_uri"`
}

// LoadFCM reads FCM_SERVICE_ACCOUNT_JSON (the service account key file's
// contents). Unset means FCM is off: it returns nil and no error.
// FCM_API_BASE replaces https://fcm.googleapis.com, for running against a
// stand-in locally; leave it unset everywhere else.
func LoadFCM() (*FCM, error) {
	raw := strings.TrimSpace(os.Getenv(fcmEnvVar))
	if raw == "" {
		return nil, nil
	}
	f, err := NewFCM([]byte(raw))
	if err != nil {
		return nil, err
	}
	if base := strings.TrimRight(os.Getenv(fcmBaseEnvVar), "/"); base != "" {
		f.sendBase = base
	}
	return f, nil
}

// NewFCM builds a sender from a service account key file.
func NewFCM(serviceAccountJSON []byte) (*FCM, error) {
	var sa serviceAccount
	if err := json.Unmarshal(serviceAccountJSON, &sa); err != nil {
		return nil, fmt.Errorf("fcm: service account JSON: %w", err)
	}
	if sa.Type != "service_account" || sa.ProjectID == "" || sa.ClientEmail == "" || sa.PrivateKey == "" {
		return nil, errors.New("fcm: service account JSON needs type service_account, project_id, client_email and private_key")
	}
	key, err := jwt.ParseRSAPrivateKeyFromPEM([]byte(sa.PrivateKey))
	if err != nil {
		return nil, fmt.Errorf("fcm: private key: %w", err)
	}
	tokenURL := sa.TokenURI
	if tokenURL == "" {
		tokenURL = fcmTokenURL
	}
	return &FCM{
		projectID:   sa.ProjectID,
		clientEmail: sa.ClientEmail,
		key:         key,
		tokenURL:    tokenURL,
		sendBase:    fcmSendBase,
		client:      &http.Client{Timeout: 15 * time.Second},
	}, nil
}

// ProjectID is the Firebase project messages are sent through.
func (f *FCM) ProjectID() string { return f.projectID }

// Send delivers m to one registration token.
func (f *FCM) Send(ctx context.Context, token string, m Message) error {
	err := f.send(ctx, token, m)
	var unauth errUnauthorized
	if errors.As(err, &unauth) {
		// The cached access token was revoked or expired early: get a new
		// one and try once more.
		f.mu.Lock()
		f.access = ""
		f.mu.Unlock()
		err = f.send(ctx, token, m)
	}
	return err
}

type errUnauthorized struct{ body string }

func (e errUnauthorized) Error() string { return "fcm: unauthorized: " + e.body }

func (f *FCM) send(ctx context.Context, token string, m Message) error {
	access, err := f.accessToken(ctx)
	if err != nil {
		return err
	}
	data := map[string]string{"title": m.Title, "body": m.Body}
	for k, v := range m.Data {
		data[k] = v
	}
	android := map[string]any{"priority": "HIGH"}
	if m.TTL > 0 {
		android["ttl"] = fmt.Sprintf("%ds", int(m.TTL.Seconds()))
	}
	body, _ := json.Marshal(map[string]any{
		"message": map[string]any{
			"token":   token,
			"data":    data,
			"android": android,
		},
	})
	endpoint := fmt.Sprintf("%s/v1/projects/%s/messages:send", f.sendBase, url.PathEscape(f.projectID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.client.Do(req)
	if err != nil {
		return fmt.Errorf("fcm: send: %w", err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
	switch {
	case resp.StatusCode == http.StatusOK:
		return nil
	case resp.StatusCode == http.StatusUnauthorized:
		return errUnauthorized{body: string(out)}
	case resp.StatusCode == http.StatusNotFound || bytes.Contains(out, []byte("UNREGISTERED")):
		return ErrUnregistered
	default:
		return fmt.Errorf("fcm: send: HTTP %d: %s", resp.StatusCode, out)
	}
}

func (f *FCM) accessToken(ctx context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.access != "" && time.Until(f.expires) > time.Minute {
		return f.access, nil
	}
	now := time.Now()
	assertion, err := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss":   f.clientEmail,
		"scope": fcmScope,
		"aud":   f.tokenURL,
		"iat":   now.Unix(),
		"exp":   now.Add(tokenLifetime).Unix(),
	}).SignedString(f.key)
	if err != nil {
		return "", fmt.Errorf("fcm: signing assertion: %w", err)
	}
	form := url.Values{
		"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
		"assertion":  {assertion},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := f.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("fcm: token: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("fcm: token: HTTP %d: %s", resp.StatusCode, raw)
	}
	var tok struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(raw, &tok); err != nil || tok.AccessToken == "" {
		return "", fmt.Errorf("fcm: token response: %s", raw)
	}
	f.access = tok.AccessToken
	f.expires = now.Add(time.Duration(tok.ExpiresIn) * time.Second)
	return f.access, nil
}
