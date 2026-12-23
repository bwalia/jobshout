package handler

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/agentpack"
	"github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/model"
)

// templatePrefix marks a built-in agent offered as a template; its id is
// templatePrefix + the module's builtin name.
const templatePrefix = "builtin:"

// AgentCloner copies an org's agent (keeps a clonable builtin's marker).
type AgentCloner interface {
	Clone(ctx context.Context, orgID, createdBy, id uuid.UUID, name string) (*model.Agent, error)
}

// MarketplaceHandler handles agent marketplace endpoints.
type MarketplaceHandler struct {
	pool   *pgxpool.Pool
	agents AgentCloner
	logger *zap.Logger
}

// NewMarketplaceHandler constructs a MarketplaceHandler.
func NewMarketplaceHandler(pool *pgxpool.Pool, agents AgentCloner, logger *zap.Logger) *MarketplaceHandler {
	return &MarketplaceHandler{pool: pool, agents: agents, logger: logger}
}

// marketplaceAgentRow is a marketplace listing: a community agent, or one of
// the platform's built-in agents offered as a template.
type marketplaceAgentRow struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Role          string    `json:"role"`
	Description   string    `json:"description"`
	Category      string    `json:"category"`
	ModelProvider string    `json:"model_provider"`
	ModelName     string    `json:"model_name"`
	SystemPrompt  string    `json:"system_prompt,omitempty"`
	AuthorID      *string   `json:"author_id"`
	Downloads     int       `json:"downloads"`
	Rating        float64   `json:"rating"`
	IsPublic      bool      `json:"is_public"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
	// Template fields: the module it comes from, whether a copy keeps its
	// tools (else it's offered as the org's own agent), and that agent.
	Builtin  string `json:"builtin,omitempty"`
	Clonable bool   `json:"clonable,omitempty"`
	AgentID  string `json:"agent_id,omitempty"`
}

// Nullable text columns read as "" (scanning NULL into a string failed, and
// the row was skipped without a word).
const marketplaceColumns = `id::text, name, COALESCE(role, ''), COALESCE(description, ''), COALESCE(category, ''),
	COALESCE(model_provider, ''), COALESCE(model_name, ''), COALESCE(system_prompt, ''),
	author_id::text, downloads, COALESCE(rating, 0)::float8, is_public, created_at, updated_at`

func scanMarketplace(row interface{ Scan(...any) error }, a *marketplaceAgentRow) error {
	return row.Scan(&a.ID, &a.Name, &a.Role, &a.Description, &a.Category, &a.ModelProvider,
		&a.ModelName, &a.SystemPrompt, &a.AuthorID, &a.Downloads, &a.Rating, &a.IsPublic,
		&a.CreatedAt, &a.UpdatedAt)
}

// templates are the registered built-in agents, read from the module
// registry (never a per-agent list), with the org's own copy of each.
func (h *MarketplaceHandler) templates(ctx context.Context, orgID string) []marketplaceAgentRow {
	own := map[string]string{}
	if orgID != "" {
		rows, err := h.pool.Query(ctx, `SELECT DISTINCT ON (metadata->>'builtin') metadata->>'builtin', id::text
			FROM agents WHERE org_id = $1 AND metadata ? 'builtin'
			ORDER BY metadata->>'builtin', created_at ASC`, orgID)
		if err == nil {
			for rows.Next() {
				var b, id string
				if rows.Scan(&b, &id) == nil {
					own[b] = id
				}
			}
			rows.Close()
		}
	}
	out := []marketplaceAgentRow{}
	org, _ := uuid.Parse(orgID)
	for _, m := range agentmodule.AllFor(org) {
		if m.Seed == nil {
			continue
		}
		seed := m.Seed(uuid.Nil)
		if seed == nil {
			continue
		}
		category, _ := seed.Metadata[model.MetadataKeyCategory].(string)
		desc := ""
		if seed.Description != nil {
			desc = *seed.Description
		}
		out = append(out, marketplaceAgentRow{
			ID: templatePrefix + m.Builtin, Name: seed.Name, Role: seed.Role, Description: desc,
			Category: category, IsPublic: true, Builtin: m.Builtin, Clonable: agentpack.Clonable(m.Builtin),
			AgentID: own[m.Builtin],
		})
	}
	return out
}

// List returns marketplace agents with optional category filter: community
// listings first (most downloaded), then the built-in templates.
func (h *MarketplaceHandler) List(w http.ResponseWriter, r *http.Request) {
	category := r.URL.Query().Get("category")

	query := `SELECT ` + marketplaceColumns + `
		FROM marketplace_agents WHERE is_public = true`
	args := []any{}

	if category != "" {
		query += " AND category = $1"
		args = append(args, category)
	}
	query += " ORDER BY downloads DESC LIMIT 50"

	rows, err := h.pool.Query(r.Context(), query, args...)
	if err != nil {
		h.logger.Error("failed to list marketplace agents", zap.Error(err))
		RespondError(w, http.StatusInternalServerError, "failed to list marketplace agents")
		return
	}
	defer rows.Close()

	agents := []marketplaceAgentRow{}
	for rows.Next() {
		var a marketplaceAgentRow
		if err := scanMarketplace(rows, &a); err != nil {
			h.logger.Error("failed to scan marketplace agent", zap.Error(err))
			RespondError(w, http.StatusInternalServerError, "failed to list marketplace agents")
			return
		}
		agents = append(agents, a)
	}
	if err := rows.Err(); err != nil {
		RespondError(w, http.StatusInternalServerError, "failed to list marketplace agents")
		return
	}
	for _, t := range h.templates(r.Context(), middleware.GetOrgID(r.Context())) {
		if category == "" || strings.EqualFold(t.Category, category) {
			agents = append(agents, t)
		}
	}

	RespondJSON(w, http.StatusOK, agents)
}

// GetByID returns a single marketplace agent.
func (h *MarketplaceHandler) GetByID(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "agentID")

	if strings.HasPrefix(id, templatePrefix) {
		for _, t := range h.templates(r.Context(), middleware.GetOrgID(r.Context())) {
			if t.ID == id {
				RespondJSON(w, http.StatusOK, t)
				return
			}
		}
		RespondError(w, http.StatusNotFound, "marketplace agent not found")
		return
	}
	if _, err := uuid.Parse(id); err != nil {
		RespondError(w, http.StatusNotFound, "marketplace agent not found")
		return
	}
	var a marketplaceAgentRow
	err := scanMarketplace(h.pool.QueryRow(r.Context(),
		`SELECT `+marketplaceColumns+` FROM marketplace_agents WHERE id = $1`, id), &a)
	if err != nil {
		RespondError(w, http.StatusNotFound, "marketplace agent not found")
		return
	}

	RespondJSON(w, http.StatusOK, a)
}

// Import copies a marketplace agent into the user's org as a new agent.
func (h *MarketplaceHandler) Import(w http.ResponseWriter, r *http.Request) {
	marketplaceID := chi.URLParam(r, "agentID")
	orgID, _ := r.Context().Value(middleware.ContextKeyOrgID).(string)

	if orgID == "" {
		RespondError(w, http.StatusUnauthorized, "missing organization context")
		return
	}
	if strings.HasPrefix(marketplaceID, templatePrefix) {
		h.importTemplate(w, r, orgID, strings.TrimPrefix(marketplaceID, templatePrefix))
		return
	}
	if _, err := uuid.Parse(marketplaceID); err != nil {
		RespondError(w, http.StatusNotFound, "marketplace agent not found")
		return
	}

	// Fetch marketplace agent
	var name, description, modelProvider, modelName, systemPrompt string
	err := h.pool.QueryRow(r.Context(),
		`SELECT name, COALESCE(description, ''), COALESCE(model_provider, ''), COALESCE(model_name, ''),
			COALESCE(system_prompt, '') FROM marketplace_agents WHERE id = $1`, marketplaceID,
	).Scan(&name, &description, &modelProvider, &modelName, &systemPrompt)
	if err != nil {
		RespondError(w, http.StatusNotFound, "marketplace agent not found")
		return
	}

	// Create the agent in the user's org
	var newID string
	err = h.pool.QueryRow(r.Context(),
		`INSERT INTO agents (name, description, model_provider, model_name, system_prompt, org_id, status)
			VALUES ($1, $2, $3, $4, $5, $6, 'idle')
			RETURNING id`,
		name, description, modelProvider, modelName, systemPrompt, orgID,
	).Scan(&newID)
	if err != nil {
		h.logger.Error("failed to import marketplace agent", zap.Error(err))
		RespondError(w, http.StatusInternalServerError, "failed to import agent")
		return
	}

	// Increment download counter
	_, _ = h.pool.Exec(r.Context(),
		`UPDATE marketplace_agents SET downloads = downloads + 1 WHERE id = $1`, marketplaceID)

	RespondJSON(w, http.StatusCreated, map[string]string{
		"id":      newID,
		"message": "agent imported successfully",
	})
}

// importTemplate adds a built-in template to the team: a copy of the org's
// own agent when a copy keeps its tools (it's a specialist, not a prompt),
// else that agent itself, which every org already has.
func (h *MarketplaceHandler) importTemplate(w http.ResponseWriter, r *http.Request, orgID, builtin string) {
	var tpl *marketplaceAgentRow
	for _, t := range h.templates(r.Context(), orgID) {
		if t.Builtin == builtin {
			t := t
			tpl = &t
			break
		}
	}
	if tpl == nil {
		RespondError(w, http.StatusNotFound, "marketplace agent not found")
		return
	}
	if tpl.AgentID == "" {
		RespondError(w, http.StatusConflict, tpl.Name+" isn't set up for this organisation")
		return
	}
	if !tpl.Clonable || h.agents == nil {
		RespondJSON(w, http.StatusOK, map[string]any{"id": tpl.AgentID, "existing": true,
			"message": tpl.Name + " is already on your team"})
		return
	}
	org, err1 := uuid.Parse(orgID)
	user, err2 := uuid.Parse(middleware.GetUserID(r.Context()))
	src, err3 := uuid.Parse(tpl.AgentID)
	if err1 != nil || err2 != nil || err3 != nil {
		RespondError(w, http.StatusBadRequest, "invalid organisation or user")
		return
	}
	agent, err := h.agents.Clone(r.Context(), org, user, src, "")
	if err != nil {
		h.logger.Error("failed to copy built-in agent", zap.String("builtin", builtin), zap.Error(err))
		RespondError(w, http.StatusInternalServerError, "failed to import agent")
		return
	}
	RespondJSON(w, http.StatusCreated, map[string]any{"id": agent.ID.String(), "message": "agent imported successfully"})
}
