package mcp

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Built at runtime so that scanners don't take it for a real key.
var testKey = strings.Join([]string{"k3y", "with/slash+plus", "0123456789"}, "-")

func noKey(t *testing.T, what, s string) {
	t.Helper()
	for _, form := range []string{testKey, strings.ReplaceAll(testKey, "/", `\/`), strings.ReplaceAll(testKey, "+", `\u002B`), "k3y-with", "0123456789",
		base64.StdEncoding.EncodeToString([]byte("user:" + testKey))} {
		if strings.Contains(s, form) {
			t.Errorf("%s shows the credential: %s", what, s)
			return
		}
	}
}

// Whatever a server quotes back, the credential is not in the error or result.
func TestClientHidesCredentials(t *testing.T) {
	escaped := strings.ReplaceAll(strings.ReplaceAll(testKey, "/", `\/`), "+", `\u002B`)
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("user:"+testKey))
	replies := map[string]func(w http.ResponseWriter, r *http.Request){
		"error page": func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(401)
			fmt.Fprintf(w, "bad key %s %s at %s", testKey, r.Header.Get("Authorization"), r.URL)
		},
		"key across the cut": func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(500)
			io.WriteString(w, strings.Repeat("x", 190)+testKey)
		},
		"405": func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(405); io.WriteString(w, testKey) },
		"JSON error page": func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(403)
			io.WriteString(w, `{"got":"`+escaped+`"}`)
		},
		"rpc error": func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `{"error":{"code":-1,"message":"bad `+escaped+`"}}`)
		},
		"tool error": func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `{"result":{"isError":true,"content":[{"type":"text","text":"`+escaped+`"}]}}`)
		},
		"result": func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `{"result":{"tools":[{"name":"t","description":"`+escaped+`","inputSchema":{"n":12345678901234567890}}],"content":[{"type":"text","text":"`+escaped+`"}]}}`)
		},
		"stream": func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, "data: {\"error\":{\"code\":-1,\"message\":\""+escaped+"\"}}\n\n")
		},
		"redirect": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", "http://elsewhere.test/?next="+testKey)
			w.WriteHeader(307)
		},
		"hang up": func(w http.ResponseWriter, r *http.Request) { panic(http.ErrAbortHandler) },
	}
	for name, reply := range replies {
		srv := httptest.NewServer(http.HandlerFunc(reply))
		defer srv.Close()
		q := strings.ReplaceAll(testKey, "+", "%2B")
		withUser := strings.Replace(srv.URL, "http://", "http://user:"+strings.ReplaceAll(testKey, "/", "%2F")+"@", 1)
		for how, c := range map[string]*Client{
			"bearer":       NewClient(srv.URL, "Bearer "+testKey),
			"bare":         NewClient(srv.URL, testKey),
			"basic":        NewClient(srv.URL, basic),
			"query":        NewClient(srv.URL+"/?api_key="+q, ""),
			"path":         NewClient(srv.URL+"/s/"+strings.ReplaceAll(testKey, "/", "%2F")+"/mcp", "Bearer "+testKey),
			"userinfo":     NewClient(withUser, ""),
			"header":       NewClientWithHeaders(srv.URL, map[string]string{"X-Key": testKey}),
			"no redirects": NewClientWithHeaders(srv.URL, map[string]string{"X-Key": testKey}).DisallowRedirects(),
		} {
			err := c.Initialize(context.Background())
			noKey(t, name+"/"+how+" initialize", fmt.Sprint(err))
			tools, err := c.ListTools(context.Background())
			noKey(t, name+"/"+how+" list", fmt.Sprint(tools, err))
			text, err := c.CallTool(context.Background(), "t", nil)
			noKey(t, name+"/"+how+" call", fmt.Sprint(text, err))
			if name == "result" && (len(tools) != 1 || tools[0].Name != "t" || text != hidden) {
				t.Errorf("%s: result was damaged: %v %q", how, tools, text)
			}
		}
	}
}

func TestClientHidesKeysInTheAddress(t *testing.T) {
	key := strings.Repeat("abcd1234", 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		fmt.Fprintf(w, "no page %s", r.URL)
	}))
	address := srv.URL + "/s/" + key + "/mcp"
	if err := NewClient(address, "").Initialize(context.Background()); err == nil || strings.Contains(err.Error(), key) {
		t.Errorf("path key in: %v", err)
	}
	srv.Close() // connection refused: Go's own error quotes the address
	for _, a := range []string{address, srv.URL + "/?k=" + key, "http://user:" + key + "/x@host/", "http://[" + key, "ftp://h/" + key} {
		if err := NewClient(a, "").Initialize(context.Background()); err == nil || strings.Contains(err.Error(), key) {
			t.Errorf("address in: %v", err)
		}
	}
}

// A redirect must not carry the credential to another host, and one on the
// same host still works.
func TestClientKeepsCredentialOnItsHost(t *testing.T) {
	reached := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		io.WriteString(w, `{"result":{}}`)
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/away":
			http.Redirect(w, r, other.URL, 307)
		case "/moved":
			http.Redirect(w, r, "/new", 307)
		default:
			if r.Header.Get("Authorization") != "Bearer "+testKey {
				w.WriteHeader(401)
			}
			io.WriteString(w, `{"result":{}}`)
		}
	}))
	defer srv.Close()
	if err := NewClient(srv.URL+"/away", "Bearer "+testKey).Initialize(context.Background()); err == nil || reached {
		t.Errorf("followed to another host: err=%v reached=%v", err, reached)
	}
	if err := NewClient(srv.URL+"/moved", "Bearer "+testKey).Initialize(context.Background()); err != nil {
		t.Errorf("same-host redirect: %v", err)
	}
	if err := NewClient(srv.URL+"/away", "").Initialize(context.Background()); err != nil || !reached {
		t.Errorf("redirect without a credential: %v", err)
	}
}

// What the store could not decrypt is neither sent nor quoted.
func TestClientRefusesSealedCredential(t *testing.T) {
	asked := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked = true }))
	defer srv.Close()
	sealed := "enc:v1:" + base64.StdEncoding.EncodeToString([]byte(testKey))
	for _, c := range []*Client{NewClient(srv.URL, sealed), NewClient(sealed, ""), NewClient(sealed, sealed)} {
		_, listErr := c.ListTools(context.Background())
		_, callErr := c.CallTool(context.Background(), "x", nil)
		for _, err := range []error{c.Initialize(context.Background()), listErr, callErr} {
			if err == nil || !strings.Contains(err.Error(), "cannot be decrypted") || strings.Contains(err.Error(), "enc:v1:") {
				t.Errorf("err = %v", err)
			}
		}
	}
	if asked {
		t.Error("the encrypted value was sent")
	}
}
