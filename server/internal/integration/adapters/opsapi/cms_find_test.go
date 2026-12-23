package opsapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFindPost(t *testing.T) {
	const other = `{"uuid":"o","title":"Rotate keys safely","slug":"rotate-keys-safely"}`
	tests := []struct {
		name, data, want string
		status           int
		wantErr          bool
	}{
		{name: "exact", data: `[` + other + `,{"uuid":"a","title":"Rotate keys","slug":"rotate-keys","status":"published"}]`, want: "a"},
		{name: "slug was taken", data: `[{"uuid":"b","title":"Rotate keys","slug":"rotate-keys-2"}]`, want: "b"},
		{name: "similar title only", data: `[` + other + `]`},
		{name: "same slug, other title", data: `[{"uuid":"c","title":"Something else","slug":"rotate-keys"}]`},
		{name: "empty list as Lua encodes it", data: `{}`},
		{name: "refused", data: `[]`, status: http.StatusForbidden, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/api/v2/cms/posts" ||
					r.URL.Query().Get("search") != "Rotate keys" || r.Header.Get("X-Namespace-Slug") != "acme" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				if tt.status != 0 {
					w.WriteHeader(tt.status)
				}
				_, _ = w.Write([]byte(`{"success":true,"data":` + tt.data + `}`))
			}))
			defer srv.Close()
			c := NewClient(Config{BaseURL: srv.URL, APIKey: "k", Namespace: "acme"})
			got, err := c.FindPost(context.Background(), "rotate-keys", "Rotate keys")
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, want error %v", err, tt.wantErr)
			}
			id := ""
			if got != nil {
				id = got.UUID
			}
			if id != tt.want {
				t.Errorf("found %q, want %q", id, tt.want)
			}
		})
	}
}
