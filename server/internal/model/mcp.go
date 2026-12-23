package model

import (
	"encoding/json"
	"net/url"
	"time"

	"github.com/google/uuid"
)

// Transport constants for MCP servers. Only the Streamable HTTP transport is
// supported today; the CHECK constraint in the migration enforces this.
const (
	MCPTransportHTTP = "http"
)

// MCPServer represents a Model Context Protocol server an organization has
// configured. Agents connect to the org's enabled servers at execution time to
// discover and invoke their tools.
//
// AuthHeader and the full URL (which may carry a key in its path or query) are
// write-only: MarshalJSON never sends them back, to anyone.
type MCPServer struct {
	ID         uuid.UUID  `json:"id"`
	OrgID      uuid.UUID  `json:"org_id"`
	Name       string     `json:"name"`
	Transport  string     `json:"transport"`
	URL        string     `json:"url"`
	AuthHeader string     `json:"-"`
	Enabled    bool       `json:"enabled"`
	CreatedBy  *uuid.UUID `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// MarshalJSON leaves the credential out and says only whether there is one.
func (m MCPServer) MarshalJSON() ([]byte, error) {
	type plain MCPServer
	p := plain(m)
	p.URL = m.PublicURL()
	return json.Marshal(struct {
		plain
		HasAuthHeader bool `json:"has_auth_header"`
	}{p, m.AuthHeader != ""})
}

// PublicURL is the server's address without anything that could be a key:
// "https://host/…" when there is more to it than the host.
func (m MCPServer) PublicURL() string {
	u, err := url.Parse(m.URL)
	if err != nil || u.Host == "" {
		return ""
	}
	base := u.Scheme + "://" + u.Host
	if u.User == nil && u.RawQuery == "" && u.Fragment == "" && (u.Path == "" || u.Path == "/") {
		return base + u.Path
	}
	return base + "/…"
}

// CreateMCPServerRequest is the payload for registering an MCP server.
type CreateMCPServerRequest struct {
	Name       string `json:"name" validate:"required"`
	Transport  string `json:"transport" validate:"omitempty,oneof=http"`
	URL        string `json:"url" validate:"required,url"`
	AuthHeader string `json:"auth_header"`
}

// UpdateMCPServerRequest is the payload for updating an MCP server.
type UpdateMCPServerRequest struct {
	Name       *string `json:"name,omitempty"`
	URL        *string `json:"url,omitempty"`
	AuthHeader *string `json:"auth_header,omitempty"`
	Enabled    *bool   `json:"enabled,omitempty"`
}
