package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// ErrWebhookAddress is a notification address that is not Slack's or Teams'.
// The server posts to these addresses from inside the cluster, so anything else
// would let whoever sets one reach services that are not public.
var ErrWebhookAddress = errors.New("the address must be an incoming webhook from Slack or Microsoft Teams")

// webhookPlace is a host (or, with a leading dot, any host under it) and the
// paths its incoming webhooks live at.
type webhookPlace struct {
	host  string
	paths []string
}

var webhookPlaces = map[string][]webhookPlace{
	"slack": {{"hooks.slack.com", []string{"/services/", "/workflows/", "/triggers/"}}},
	"teams": {
		{".webhook.office.com", []string{"/webhook"}},
		{"outlook.office.com", []string{"/webhook"}},
		{"outlook.office365.com", []string{"/webhook"}},
		// Teams Workflows (Power Automate), the replacement for connectors.
		{".logic.azure.com", []string{"/workflows/"}},
		{".environment.api.powerplatform.com", []string{"/powerautomate/"}},
	},
}

// CheckWebhookURL reports whether raw is one of the channel's own webhooks.
func CheckWebhookURL(channel, raw string) error {
	places, ok := webhookPlaces[channel]
	if !ok {
		return fmt.Errorf("%w (unknown channel type)", ErrWebhookAddress)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || (u.Port() != "" && u.Port() != "443") {
		return ErrWebhookAddress
	}
	host := strings.ToLower(u.Hostname())
	for _, p := range places {
		if host != p.host && !(p.host[0] == '.' && strings.HasSuffix(host, p.host)) {
			continue
		}
		for _, path := range p.paths {
			if strings.HasPrefix(u.Path, path) && !strings.Contains(u.Path, "..") {
				return nil
			}
		}
	}
	return ErrWebhookAddress
}

// notPublic are ranges netip has no name for that are still not the internet:
// carrier NAT (some clouds keep metadata there), protocol, documentation and
// benchmark ranges, reserved space, and IPv6 forms that carry an IPv4 address.
var notPublic = func() (out []netip.Prefix) {
	for _, s := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24",
		"203.0.113.0/24", "240.0.0.0/4", "64:ff9b::/96", "64:ff9b:1::/48", "2001::/32", "2001:db8::/32", "2002::/16", "fec0::/10"} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// publicOnly refuses a connection to an address that is not public. It runs on
// the address actually dialled, after DNS, so a name that resolves inside the
// network is refused too.
func publicOnly(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return ErrWebhookAddress
	}
	ip := ap.Addr().Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return ErrWebhookAddress
	}
	for _, p := range notPublic {
		if p.Contains(ip) {
			return ErrWebhookAddress
		}
	}
	return nil
}

// webhookClient follows no redirects, which could lead anywhere, and uses no
// proxy, which would do the connecting out of publicOnly's sight.
var webhookClient = &http.Client{
	Timeout: 15 * time.Second,
	Transport: &http.Transport{
		DialContext:         (&net.Dialer{Timeout: 10 * time.Second, Control: publicOnly}).DialContext,
		TLSHandshakeTimeout: 10 * time.Second,
		ForceAttemptHTTP2:   true,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// PostWebhook sends payload to a channel's webhook. The address is checked here
// as well as on saving, for channels saved before the check existed. Errors
// never contain the address: it is a secret, and they reach logs and agents.
func PostWebhook(ctx context.Context, channel, address string, payload any) error {
	if err := CheckWebhookURL(channel, address); err != nil {
		return err
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(b))
	if err != nil {
		return fmt.Errorf("%s webhook: %w", channel, withoutURL(err))
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := webhookClient.Do(req)
	if err != nil {
		return fmt.Errorf("%s webhook: %w", channel, withoutURL(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return fmt.Errorf("%s webhook: status %d: %s", channel, resp.StatusCode, body)
	}
	return nil
}

// withoutURL is err without the address net/http puts in it.
func withoutURL(err error) error {
	var u *url.Error
	if errors.As(err, &u) {
		return u.Err
	}
	return err
}
