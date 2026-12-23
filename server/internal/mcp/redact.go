package mcp

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	neturl "net/url"
	"slices"
	"strings"
)

// Servers and proxies sometimes quote a request back in an error page. What
// they say reaches members, agents and logs, so the credentials this client
// sent are taken out of it first.

const (
	hidden = "[hidden]"
	// Shorter values are likelier to be ordinary words than keys.
	minSecret = 4
	// A path segment this long is taken for a key (https://host/s/<key>/mcp).
	minPathSecret = 16
)

// secretsIn lists what is secret in a server's address and credential.
func secretsIn(address, credential string) []string {
	var out []string
	add := func(s string) {
		if s = strings.TrimSpace(s); len(s) >= minSecret {
			out = append(out, s, neturl.QueryEscape(s), neturl.PathEscape(s))
		}
	}
	basic := func(user, password string) {
		add(password)
		add(base64.StdEncoding.EncodeToString([]byte(user + ":" + password)))
	}
	add(credential)
	if scheme, token, ok := strings.Cut(strings.TrimSpace(credential), " "); ok {
		add(token)
		if raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(token)); err == nil && strings.EqualFold(scheme, "basic") {
			user, password, _ := strings.Cut(string(raw), ":")
			basic(user, password)
			add(string(raw))
		}
	}
	if u, err := neturl.Parse(address); err == nil {
		if u.User != nil {
			password, ok := u.User.Password()
			basic(u.User.Username(), password)
			if !ok {
				add(u.User.Username())
			}
		}
		// As written too: an address may escape only some characters.
		for _, pair := range strings.Split(u.RawQuery, "&") {
			if _, v, ok := strings.Cut(pair, "="); ok {
				add(v)
			} else {
				add(pair)
			}
		}
		for _, values := range u.Query() {
			for _, v := range values {
				add(v)
			}
		}
		for _, part := range strings.Split(u.Path+"/"+u.EscapedPath(), "/") {
			if len(part) >= minPathSecret {
				add(part)
			}
		}
	}
	return out
}

// AddressHasSecret reports whether a server's address seems to hold a key.
func AddressHasSecret(address string) bool { return len(secretsIn(address, "")) > 0 }

func (c *Client) redactText(s string) string {
	// Longest first, so a key inside a longer secret doesn't leave the rest.
	secrets := slices.Clone(c.secrets)
	slices.SortFunc(secrets, func(a, b string) int { return len(b) - len(a) })
	for _, secret := range secrets {
		s = strings.ReplaceAll(s, secret, hidden)
	}
	return s
}

// redact cleans a reply. JSON is cleaned string by string, so that a key
// written with escapes (\/ or \u002B) is recognised and the JSON stays valid.
func (c *Client) redact(raw []byte) []byte {
	if len(c.secrets) == 0 {
		return raw
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if !json.Valid(raw) || dec.Decode(&v) != nil {
		return []byte(c.redactText(string(raw)))
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if enc.Encode(c.redactValue(v)) != nil {
		return []byte(c.redactText(string(raw)))
	}
	return bytes.TrimSpace(out.Bytes())
}

func (c *Client) redactValue(v any) any {
	switch v := v.(type) {
	case string:
		return c.redactText(v)
	case []any:
		for i := range v {
			v[i] = c.redactValue(v[i])
		}
	case map[string]any:
		clean := make(map[string]any, len(v))
		for k, item := range v {
			clean[c.redactText(k)] = c.redactValue(item)
		}
		return clean
	}
	return v
}

// redactLocation keeps enough of a redirect's target to recognise it.
func (c *Client) redactLocation(loc string) string {
	u, err := neturl.Parse(loc)
	if err != nil {
		return "an invalid address"
	}
	u.User, u.RawQuery, u.Fragment = nil, "", ""
	return c.redactText(u.String())
}

// checkRedirect keeps the credential on the host it was entered for.
func (c *Client) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	from := via[0].URL
	if len(c.secrets) > 0 && (req.URL.Host != from.Host || (from.Scheme == "https" && req.URL.Scheme != "https")) {
		return errors.New("refusing to follow a redirect to another address with a credential")
	}
	return nil
}
