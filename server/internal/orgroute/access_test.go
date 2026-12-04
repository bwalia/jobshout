package orgroute

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/model"
)

type namedClient struct {
	name, model string
	calls       int
	lastSource  string
}

func (c *namedClient) Generate(ctx context.Context, _ llm.GenerateRequest) (*llm.GenerateResponse, error) {
	c.calls++
	c.lastSource = llm.KeySourceFrom(ctx)
	return &llm.GenerateResponse{Content: c.name}, nil
}
func (c *namedClient) ProviderName() string { return c.name }
func (c *namedClient) ModelName() string    { return c.model }

type emptyStore struct{}

func (emptyStore) ListActiveWithSecrets(context.Context, uuid.UUID) ([]model.LLMProviderConfig, error) {
	return nil, nil
}
func (emptyStore) Get(context.Context, uuid.UUID) (*model.OrgLLMRouting, error) { return nil, nil }

func TestAccess_RoutesEnvCallsByDecision(t *testing.T) {
	org := uuid.New()
	platform := &namedClient{name: "claude", model: "claude-sonnet-5-5"}
	own := &namedClient{name: "claude-own"}
	var gotProvider, gotModel string
	denied := errors.New("denied")

	cases := []struct {
		name       string
		access     AccessFunc
		wantClient *namedClient
		wantErr    error
		wantSource string
	}{
		{"platform key", func(_ context.Context, _ uuid.UUID, p, m string) (llm.Client, string, error) {
			gotProvider, gotModel = p, m
			return nil, "platform", nil
		}, platform, nil, "platform"},
		{"own key", func(context.Context, uuid.UUID, string, string) (llm.Client, string, error) {
			return own, "customer", nil
		}, own, nil, "customer"},
		{"denied", func(context.Context, uuid.UUID, string, string) (llm.Client, string, error) {
			return nil, "", denied
		}, nil, denied, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			platform.calls, own.calls = 0, 0
			res := NewResolver(emptyStore{}, Options{Access: tc.access})
			c := res.Wrap(platform)
			_, err := c.Generate(WithOrg(context.Background(), org), llm.GenerateRequest{})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v", err)
			}
			if tc.wantClient == nil {
				if platform.calls+own.calls != 0 {
					t.Fatal("a denied call reached a provider")
				}
				return
			}
			if tc.wantClient.calls != 1 || tc.wantClient.lastSource != tc.wantSource {
				t.Fatalf("calls=%d source=%q", tc.wantClient.calls, tc.wantClient.lastSource)
			}
		})
	}
	if gotProvider != "claude" || gotModel != "claude-sonnet-5-5" {
		t.Errorf("access asked about %s/%s, want the client's default model", gotProvider, gotModel)
	}
}

// A call with no org is the server's own: it is still put to the access
// check (which logs it and returns the platform key) so a call that lost its
// org is visible, and it runs on the platform client.
func TestAccess_NoOrgIsCheckedAsTheServers(t *testing.T) {
	platform := &namedClient{name: "claude"}
	var asked uuid.UUID = uuid.New()
	res := NewResolver(emptyStore{}, Options{Access: func(_ context.Context, org uuid.UUID, _, _ string) (llm.Client, string, error) {
		asked = org
		return nil, "platform", nil
	}})
	if _, err := res.Wrap(platform).Generate(context.Background(), llm.GenerateRequest{}); err != nil || platform.calls != 1 {
		t.Fatalf("err=%v calls=%d", err, platform.calls)
	}
	if asked != uuid.Nil {
		t.Fatalf("asked for org %s, want none", asked)
	}
}

// Chat, intent, research and the other API-driven calls carry the signed-in
// user's org only on the request context: it must reach the access check.
func TestOrgFromContext_RequestOrg(t *testing.T) {
	want := uuid.New()
	ctx := context.WithValue(context.Background(), middleware.ContextKeyOrgID, want.String())
	if got, ok := OrgFromContext(ctx); !ok || got != want {
		t.Fatalf("got %s %v", got, ok)
	}
}
