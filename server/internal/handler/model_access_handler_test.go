package handler

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jobshout/server/internal/entitlement"
	"github.com/jobshout/server/internal/repository"
)

// fixtureKey is assembled at runtime: no credential-looking literal in git.
var fixtureKey = strings.Join([]string{"sk", "ant", "fixture", "0123456789abcd"}, "-")

func TestProviderAccessViewNeverCarriesTheKey(t *testing.T) {
	v := repository.ProviderAccessView{Provider: "claude", AccessMode: entitlement.ModeOwnKey,
		HasKey: true, KeyLast4: entitlement.Last4(fixtureKey), KeyStatus: entitlement.KeyValid}
	b, _ := json.Marshal(v)
	if strings.Contains(string(b), fixtureKey) || strings.Contains(string(b), "api_key") {
		t.Fatalf("view leaks the key: %s", b)
	}
	if !strings.Contains(string(b), `"key_last4":"abcd"`) {
		t.Fatalf("last four missing: %s", b)
	}
}

func TestRedactKeyRemovesAnEchoedKey(t *testing.T) {
	msg := redactKey("401: invalid x-api-key "+fixtureKey, fixtureKey)
	if strings.Contains(msg, fixtureKey) || !strings.Contains(msg, "••••abcd") {
		t.Fatalf("redacted = %q", msg)
	}
}

func TestRespondAccessDenied(t *testing.T) {
	for _, tc := range []struct {
		reason string
		status int
	}{
		{entitlement.ReasonSubscriptionRequired, 402},
		{entitlement.ReasonPlanUpgradeRequired, 402},
		{entitlement.ReasonOwnKeyMissing, 403},
		{entitlement.ReasonOwnKeyInvalid, 403},
	} {
		w := httptest.NewRecorder()
		err := &entitlement.DeniedError{Provider: "claude", Model: "m",
			Decision: entitlement.Decision{Reason: tc.reason, Message: "msg", APIKey: fixtureKey}}
		if !RespondAccessDenied(w, errors.Join(errors.New("wrapped"), err)) {
			t.Fatal("not recognised")
		}
		var body map[string]string
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		if w.Code != tc.status || body["code"] != tc.reason || strings.Contains(w.Body.String(), fixtureKey) {
			t.Fatalf("%s: status %d body %s", tc.reason, w.Code, w.Body.String())
		}
	}
	if RespondAccessDenied(httptest.NewRecorder(), errors.New("other")) {
		t.Fatal("ordinary error treated as a denial")
	}
}
