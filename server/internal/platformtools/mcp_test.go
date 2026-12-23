package platformtools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/mcp"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/service"
)

type fakeMCP struct {
	service.MCPService
	servers []model.MCPServer
}

func (f fakeMCP) List(context.Context, uuid.UUID) ([]model.MCPServer, error) { return f.servers, nil }
func (f fakeMCP) ListTools(context.Context, uuid.UUID) ([]mcp.Tool, error) {
	return nil, errors.New("down")
}

// Chat may name the servers, and never their keys.
func TestChatMCPListHasNoCredential(t *testing.T) {
	org, key := uuid.New(), strings.Repeat("s3cret", 4)
	reg := NewRegistry()
	registerConfig(reg, Deps{MCP: fakeMCP{servers: []model.MCPServer{{ID: uuid.New(), OrgID: org, Name: "Docs", URL: "https://h.test/s/" + key, AuthHeader: "Bearer " + key}}}})
	tool, ok := reg.Get("mcp_list_tools")
	if !ok {
		t.Fatal("mcp_list_tools missing")
	}
	ctx := WithIdentity(context.Background(), Identity{OrgID: org, UserID: uuid.New()})
	res, err := tool.Run(ctx, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(res)
	if strings.Contains(string(raw), key) || !strings.Contains(string(raw), "https://h.test/…") {
		t.Errorf("chat shows: %s", raw)
	}
}
