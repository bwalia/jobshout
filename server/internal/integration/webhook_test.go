package integration

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// slackHook builds a webhook address at runtime: written out, it looks like a
// real credential to secret scanners.
func slackHook(key string) string {
	return "https://" + strings.Join([]string{"hooks.slack.com", "services", "T0", "B0", key}, "/")
}

func TestCheckWebhookURL(t *testing.T) {
	for raw, channel := range map[string]string{
		slackHook("x"): "slack",
		"https://HOOKS.slack.com:443/triggers/T0/1/x":                                                                            "slack",
		"https://contoso.webhook.office.com/webhookb2/a@b/IncomingWebhook/c/d":                                                   "teams",
		"https://outlook.office.com/webhook/a@b/IncomingWebhook/c/d":                                                             "teams",
		"https://prod-12.uksouth.logic.azure.com:443/workflows/ab/triggers/manual/paths/invoke?sig=x":                            "teams",
		"https://default0a.1b.environment.api.powerplatform.com:443/powerautomate/automations/direct/workflows/a/triggers?sig=x": "teams",
	} {
		if err := CheckWebhookURL(channel, raw); err != nil {
			t.Errorf("%s refused: %v", raw, err)
		}
		other := map[string]string{"slack": "teams", "teams": "slack"}[channel]
		if CheckWebhookURL(other, raw) == nil || CheckWebhookURL("email", raw) == nil || CheckWebhookURL("", raw) == nil {
			t.Errorf("%s accepted for another channel type", raw)
		}
	}
	for _, raw := range []string{
		"", "nonsense", "//hooks.slack.com/services/x", "http://hooks.slack.com/services/x", "ftp://hooks.slack.com/services/x", "file:///etc/passwd",
		"https://hooks.slack.com/", "https://hooks.slack.com/api/x", "https://hooks.slack.com/services/../api", "https://hooks.slack.com:8443/services/x", "https://hooks.slack.com./services/x",
		"https://hooks.slack.com@10.0.0.1/services/x", "https://u:p@hooks.slack.com/services/x", "https://10.0.0.1/services/x#hooks.slack.com", `https://10.0.0.1\@hooks.slack.com/services/x`,
		"https://hooks.slack.com.evil.example/services/x", "https://evilhooks.slack.com/services/x", "https://slack.com/services/x",
		"https://evilwebhook.office.com/webhook/x", "https://webhook.office.com.evil.example/webhook/x", "https://evillogic.azure.com/workflows/x", "https://evil.blob.core.windows.net/workflows/x",
		"https://127.0.0.1/services/x", "https://localhost/services/x", "https://[::1]/services/x", "https://169.254.169.254/latest", "https://2130706433/services/x", "https://redis.int.svc.cluster.local/services/x",
	} {
		for _, channel := range []string{"slack", "teams"} {
			if err := CheckWebhookURL(channel, raw); !errors.Is(err, ErrWebhookAddress) {
				t.Errorf("%s accepted %q: %v", channel, raw, err)
			}
		}
	}
}

// Even an allowed name must not lead inside, whatever DNS says about it.
func TestPublicOnly(t *testing.T) {
	for _, a := range []string{"127.0.0.1:443", "10.1.2.3:443", "172.16.0.1:443", "192.168.1.1:443", "169.254.169.254:443", "100.64.0.1:443", "100.100.100.200:443", "0.0.0.0:443", "0.1.2.3:443", "224.0.0.1:443", "255.255.255.255:443", "198.18.0.1:443", "240.0.0.1:443",
		"[::1]:443", "[::]:443", "[fc00::1]:443", "[fe80::1]:443", "[ff02::1]:443", "[::ffff:127.0.0.1]:443", "[::ffff:10.0.0.1]:443", "[64:ff9b::a00:1]:443", "[2002:a00:1::]:443", "nonsense"} {
		if publicOnly("tcp", a, nil) == nil {
			t.Errorf("%s allowed", a)
		}
	}
	for _, a := range []string{"3.68.170.153:443", "52.112.0.1:443", "[2603:1000::1]:443"} {
		if err := publicOnly("tcp", a, nil); err != nil {
			t.Errorf("%s refused", a)
		}
	}
	// The client really uses it: a listening local server is never reached.
	reached := false
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer srv.Close()
	for _, address := range []string{srv.URL, strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)} {
		if _, err := webhookClient.Get(address); !errors.Is(err, ErrWebhookAddress) || reached {
			t.Errorf("%s: %v, reached %v", address, err, reached)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPostWebhook(t *testing.T) {
	address := slackHook("topsecret")
	was := webhookClient.Transport
	defer func() { webhookClient.Transport = was }()
	calls := 0
	answer := func(status int, header http.Header, err error) {
		calls = 0
		webhookClient.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
			calls++
			if err != nil {
				return nil, err
			}
			return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader("no_service")), Request: r}, nil
		})
	}
	post := func(channel, a string) error {
		return PostWebhook(context.Background(), channel, a, map[string]string{"text": "x"})
	}

	answer(200, nil, nil)
	if err := post("slack", address); err != nil || calls != 1 {
		t.Fatalf("%v, %d calls", err, calls)
	}
	// An address saved before the rule existed is refused when used.
	answer(200, nil, nil)
	if err := post("slack", "http://10.0.0.1/topsecret"); !errors.Is(err, ErrWebhookAddress) || calls != 0 {
		t.Errorf("internal: %v, %d calls", err, calls)
	}
	answer(302, http.Header{"Location": {"http://169.254.169.254/"}}, nil)
	if err := post("slack", address); err == nil || calls != 1 {
		t.Errorf("redirect: %v, %d calls", err, calls)
	}
	for _, status := range []int{0, 404} {
		answer(status, nil, map[bool]error{true: errors.New("connection refused")}[status == 0])
		if err := post("slack", address); err == nil || strings.Contains(err.Error(), "topsecret") || !strings.HasPrefix(err.Error(), "slack webhook: ") {
			t.Errorf("%d: %v", status, err)
		}
	}
	if err := post("slack", "https://hooks.slack.com/services/%zz-topsecret"); err == nil || strings.Contains(err.Error(), "topsecret") {
		t.Errorf("malformed: %v", err)
	}
}
