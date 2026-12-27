package receptionist

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"go.uber.org/zap"
)

func TestTicket_isOnlyATicket(t *testing.T) {
	secret, now := strings.Repeat("s", minSecret), time.Now()
	sc := Scope{OrgID: uuid.New(), BusinessID: uuid.New()}
	ticket, err := mintTicket(secret, sc, uuid.New(), "", now)
	if err != nil {
		t.Fatal(err)
	}
	if c, err := parseTicket(secret, ticket); err != nil || c.scope() != sc {
		t.Fatalf("%v %v", c, err)
	}
	if _, err := parseCallToken(secret, ticket); err == nil {
		t.Error("a ticket was accepted as a call token")
	}
	if checkServiceToken(secret, ticket) == nil {
		t.Error("a ticket was accepted as a service token")
	}
	call, _ := mintCallToken(secret, sc, uuid.New(), time.Hour, now)
	if _, err := parseTicket(secret, call); err == nil {
		t.Error("a call token was accepted as a ticket")
	}
	old, _ := mintTicket(secret, sc, uuid.New(), "", now.Add(-time.Minute))
	if _, err := parseTicket(secret, old); err == nil {
		t.Error("an old ticket was accepted")
	}
}

func TestRelay(t *testing.T) {
	for _, tc := range []struct {
		name, says, want string
		busy             bool
	}{
		{"finished", "done", "done", false},
		{"put through, number kept back", "transfer:07700900123", "transfer", false},
		{"put through to someone in JobShout", "transfer:user:1", "transfer:user:1", false},
		{"broke", "failed", "failed", false},
		{"no line free", "", "busy", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			voice := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if u, p, _ := r.BasicAuth(); u != "asterisk" || p != "pw" {
					t.Errorf("signed in as %q", u)
				}
				if r.URL.Path == "/outcome/web-1" {
					_, _ = w.Write([]byte(tc.says))
					return
				}
				if got := r.URL.Query().Get("call"); got != "100||web-1" {
					t.Errorf("call = %q", got)
				}
				if tc.busy {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				c, err := talkUpgrader.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer c.Close()
				kind, data, _ := c.ReadMessage()
				_ = c.WriteMessage(kind, append(data, '!'))
				_ = c.WriteJSON(map[string]string{"command": "HANGUP"})
				_, _, _ = c.ReadMessage()
			}))
			defer voice.Close()
			svc := &Service{log: zap.NewNop(), cfg: Config{VoiceURL: voice.URL, VoiceUser: "asterisk", VoicePassword: "pw"}}
			got := make(chan string, 1)
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				c, err := talkUpgrader.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer c.Close()
				got <- svc.relay(context.Background(), c, "100", "web-1")
			}))
			defer api.Close()
			b, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(api.URL, "http"), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			_ = b.WriteMessage(websocket.BinaryMessage, []byte("hi"))
			if !tc.busy {
				if _, data, err := b.ReadMessage(); err != nil || string(data) != "hi!" {
					t.Errorf("heard %q, %v", data, err)
				}
			}
			select {
			case o := <-got:
				if o != tc.want {
					t.Errorf("outcome %q, want %q", o, tc.want)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("did not end")
			}
		})
	}
}
