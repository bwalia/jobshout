package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/repository"
)

type oneMCPServer struct {
	repository.MCPRepository
	m model.MCPServer
}

func (r *oneMCPServer) FindByID(context.Context, uuid.UUID) (*model.MCPServer, error) {
	m := r.m
	return &m, nil
}
func (r *oneMCPServer) Update(_ context.Context, m *model.MCPServer) error { r.m = *m; return nil }

func TestMCPServerJSONHasNoCredential(t *testing.T) {
	key := strings.Repeat("s3cret", 4)
	for address, shown := range map[string]string{
		"https://h.test": "https://h.test", "https://h.test/": "https://h.test/", "https://h.test/s/" + key: "https://h.test/…",
		"https://h.test?k=" + key: "https://h.test/…", "https://u:" + key + "@h.test": "https://h.test/…", "https://h.test#" + key: "https://h.test/…",
		"http://[" + key: "", key: "",
	} {
		m := model.MCPServer{Name: "n", URL: address, AuthHeader: key}
		for _, v := range []any{m, &m, []model.MCPServer{m}, map[string]any{"x": m}} {
			raw, err := json.Marshal(v)
			if err != nil || strings.Contains(string(raw), key) || !strings.Contains(string(raw), `"has_auth_header":true`) {
				t.Errorf("%s: %s %v", address, raw, err)
			}
		}
		if got := m.PublicURL(); got != shown {
			t.Errorf("%s shown as %q, want %q", address, got, shown)
		}
	}
}

// A saved credential goes only to the address it was entered for.
func TestMCPUpdateAddress(t *testing.T) {
	const saved = "https://h.test/mcp"
	s := func(v string) *string { return &v }
	for _, c := range []struct {
		name, url string
		auth      *string
		wantURL   string
		wantAuth  string
		refused   bool
	}{
		{"as shown", "https://h.test/…", nil, saved, "old", false},
		{"same host", "https://H.test/v2", nil, "https://H.test/v2", "old", false},
		{"other host", "https://evil.test/mcp", nil, saved, "old", true},
		{"other port", "https://h.test:444/mcp", nil, saved, "old", true},
		{"unencrypted", "http://h.test/mcp", nil, saved, "old", true},
		{"host in user part", "https://h.test@evil.test/mcp", nil, saved, "old", true},
		{"unreadable", "http://[", nil, saved, "old", true},
		{"with a new credential", "https://new.test/", s("new"), "https://new.test/", "new", false},
		{"credential removed", "https://new.test/", s(""), "https://new.test/", "", false},
	} {
		repo := &oneMCPServer{m: model.MCPServer{URL: saved, AuthHeader: "old"}}
		_, err := NewMCPService(repo, nil, true).Update(context.Background(), uuid.New(), model.UpdateMCPServerRequest{URL: &c.url, AuthHeader: c.auth})
		if errors.Is(err, ErrMCPCredentialNeeded) != c.refused || repo.m.URL != c.wantURL || repo.m.AuthHeader != c.wantAuth {
			t.Errorf("%s: err=%v saved %s %q", c.name, err, repo.m.URL, repo.m.AuthHeader)
		}
	}
}

func (r *oneMCPServer) Create(_ context.Context, m *model.MCPServer) error { r.m = *m; return nil }

// A server that can't encrypt takes no new credential, and none may pose as
// already encrypted.
func TestMCPNewCredentials(t *testing.T) {
	key := strings.Repeat("s3cret", 4)
	for _, c := range []struct {
		name, url, auth string
		noKey, withKey  error
	}{
		{"nothing secret", "https://h.test/mcp", "", nil, nil},
		{"credential", "https://h.test/mcp", "Bearer " + key, ErrSecretsNotSealed, nil},
		{"key in address", "https://h.test/mcp?k=" + key, "", ErrSecretsNotSealed, nil},
		{"posing as encrypted", "https://h.test/mcp", "enc:v1:" + key, ErrMCPCredentialInvalid, ErrMCPCredentialInvalid},
		{"address posing as encrypted", "enc:v1:" + key, "", ErrMCPCredentialInvalid, ErrMCPCredentialInvalid},
	} {
		for seals, want := range map[bool]error{false: c.noKey, true: c.withKey} {
			repo := &oneMCPServer{}
			svc := NewMCPService(repo, nil, seals)
			_, err := svc.Create(context.Background(), uuid.New(), uuid.New(), model.CreateMCPServerRequest{Name: "n", URL: c.url, AuthHeader: c.auth})
			if !errors.Is(err, want) || (want != nil && repo.m.Name != "") || (err != nil && strings.Contains(err.Error(), key)) {
				t.Errorf("create %s, seals=%v: %v, saved %+v", c.name, seals, err, repo.m)
			}
			was := model.MCPServer{Name: "old", URL: "https://old.test", AuthHeader: "old"}
			repo.m = was
			_, err = svc.Update(context.Background(), uuid.New(), model.UpdateMCPServerRequest{URL: &c.url, AuthHeader: &c.auth})
			if !errors.Is(err, want) || (want != nil && repo.m != was) || (err != nil && strings.Contains(err.Error(), key)) {
				t.Errorf("update %s, seals=%v: %v, saved %+v", c.name, seals, err, repo.m)
			}
		}
	}
	// Without a key, a server saved earlier can still be renamed.
	repo, name := &oneMCPServer{m: model.MCPServer{URL: "https://h.test/mcp", AuthHeader: "old"}}, "new"
	if _, err := NewMCPService(repo, nil, false).Update(context.Background(), uuid.New(), model.UpdateMCPServerRequest{Name: &name}); err != nil || repo.m.Name != "new" || repo.m.AuthHeader != "old" {
		t.Errorf("rename: %v %+v", err, repo.m)
	}
}
